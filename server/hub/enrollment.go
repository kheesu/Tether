package hub

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/hub/auth"
	"github.com/1molchuan/trizano/server/hub/nodes"
	"github.com/1molchuan/trizano/server/hub/store"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/internal/nodeauth"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// HeaderConnectID and HeaderNodeSignature authenticate GET /nodes-connect
	// before upgrading to WebSocket.
	HeaderConnectID     = nodeauth.HeaderConnectID
	HeaderNodeSignature = nodeauth.HeaderNodeSignature

	enrollmentTTL          = 3 * time.Minute
	awaitEnrollmentTimeout = 25 * time.Second
	connectChallengeTTL    = 30 * time.Second
	innerTLSHandshakeTTL   = 15 * time.Second

	// Trust-boundary length limits for unauthenticated enrollment RPCs.
	maxTitleBytes    = 64
	maxMetaBytes     = 256
	maxIDBytes       = 64
	minNonceBytes    = 16
	maxNonceBytes    = 64
	maxWrongCodeHint = 5

	// Proven pending enrollments cap what appears in approval queues and global
	// enrollment rate; unproven starts are bounded separately in memory so
	// unauthenticated spam cannot starve real nodes.
	maxPendingEnrollments  = 5
	maxUnprovenEnrollments = 64
	enrollRateWindow       = 10 * time.Minute
	maxPerIPEnrollStarts   = 10
	maxGlobalProvenEnrolls = 20
	connectRateWindow      = time.Minute
	maxPerIPConnectStarts  = 60
	maxChallengesPerNode   = 8
	maxGlobalChallenges    = 1024
	enrollmentReadMaxBytes = 8 << 10
)

type pendingEnrollment struct {
	id          string
	code        string
	title       string
	remoteAddr  string
	expires     time.Time
	publicKey   *ecdsa.PublicKey
	spki        []byte
	fingerprint string
	challenge   []byte
	metadata    *hubv1.NodeIdentityMetadata
	role        hubv1.EnrollmentRole
	// origin is an entry's.
	origin string

	proven     bool
	wrongCodes int
	state      hubv1.NodeEnrollmentState
	nodeID     string
	decided    chan struct{}
}

func (e *pendingEnrollment) proto(includeCode bool) *hubv1.NodeEnrollment {
	code := ""
	if includeCode {
		code = e.code
	}
	return &hubv1.NodeEnrollment{
		Enrollment:     e.id,
		Title:          e.title,
		Code:           code,
		RemoteAddr:     e.remoteAddr,
		Proven:         e.proven,
		ExpireTime:     timestamppb.New(e.expires),
		Metadata:       e.metadata,
		KeyFingerprint: e.fingerprint,
		Role:           e.role,
	}
}

type connectChallenge struct {
	nodeID    string
	publicKey *ecdsa.PublicKey
	spki      []byte
	challenge []byte
	expires   time.Time
}

type enrollmentManager struct {
	h *Hub

	mu           sync.Mutex
	enrollments  map[string]*pendingEnrollment
	challenges   map[string]*connectChallenge
	globalProven []time.Time
	ipStarts     map[string][]time.Time
	connectByIP  map[string][]time.Time
}

func newEnrollmentManager(h *Hub) *enrollmentManager {
	return &enrollmentManager{
		h:           h,
		enrollments: make(map[string]*pendingEnrollment),
		challenges:  make(map[string]*connectChallenge),
		ipStarts:    make(map[string][]time.Time),
		connectByIP: make(map[string][]time.Time),
	}
}

type nodeEnrollmentService struct{ m *enrollmentManager }

var _ hubv1connect.NodeEnrollmentServiceHandler = nodeEnrollmentService{}

func (s nodeEnrollmentService) StartNodeEnrollment(ctx context.Context, req *hubv1.StartNodeEnrollmentRequest) (*hubv1.StartNodeEnrollmentResponse, error) {
	if strings.TrimSpace(req.JoinKey) != "" {
		return nil, connect.NewError(connect.CodeUnimplemented, l10n.T("Pre-authorized keys aren't supported in this version; register interactively"))
	}
	if len(req.Title) > maxTitleBytes {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("title can be at most %d bytes"), maxTitleBytes)
	}
	if len(req.ClientNonce) < minNonceBytes || len(req.ClientNonce) > maxNonceBytes {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("client_nonce must be from %d to %d bytes long"), minNonceBytes, maxNonceBytes)
	}
	pub, err := nodeauth.ParseP256PublicKey(req.PublicKey)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid node public key: %v"), err)
	}
	meta, err := validateMetadata(req.Metadata)
	if err != nil {
		return nil, err
	}
	role := cmp.Or(req.Role, hubv1.EnrollmentRole_ENROLLMENT_ROLE_NODE)
	origin := ""
	switch {
	case role == hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY && req.Origin != "":
		if origin, err = nodeauth.NormalizeOrigin(req.Origin, false); err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid entry address: %v"), err)
		}
	case role != hubv1.EnrollmentRole_ENROLLMENT_ROLE_NODE && role != hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY:
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Unknown registration role %v"), req.Role)
	}
	if meta.InstanceHash != "" && meta.InstanceHash == s.m.h.localInstanceHash {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The hub's local node can't register with the same hub again (it's already connected as the local node)"))
	}

	remoteAddr := auth.ClientAddr(ctx)
	now := time.Now()

	s.m.mu.Lock()
	s.m.pruneLocked(now)
	if len(s.m.ipStarts[remoteAddr]) >= maxPerIPEnrollStarts ||
		len(s.m.provenPendingLocked()) >= maxPendingEnrollments ||
		len(s.m.globalProven) >= maxGlobalProvenEnrolls ||
		s.m.unprovenCountLocked() >= maxUnprovenEnrollments {
		s.m.mu.Unlock()
		return nil, connect.NewError(connect.CodeResourceExhausted, l10n.T("Too many node registration requests; try again later"))
	}
	hello, err := s.m.h.auth.Hello(req.ClientNonce)
	if err != nil {
		s.m.mu.Unlock()
		return nil, err
	}
	s.m.ipStarts[remoteAddr] = append(s.m.ipStarts[remoteAddr], now)

	title := cmp.Or(strings.TrimSpace(strings.ToValidUTF8(req.Title, "\uFFFD")), meta.Hostname, "node")
	code := s.m.uniqueSixDigitsLocked()
	e := &pendingEnrollment{
		id:          ids.New(),
		code:        code,
		title:       title,
		remoteAddr:  remoteAddr,
		expires:     now.Add(enrollmentTTL),
		publicKey:   pub,
		spki:        slices.Clone(req.PublicKey),
		fingerprint: nodeauth.KeyFingerprint(req.PublicKey),
		challenge:   nodeauth.RandomBytes(32),
		metadata:    meta,
		role:        role,
		origin:      origin,
		state:       hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING,
		decided:     make(chan struct{}),
	}
	s.m.enrollments[e.id] = e
	s.m.mu.Unlock()

	return &hubv1.StartNodeEnrollmentResponse{
		Enrollment:   e.id,
		Code:         e.code,
		ExpireTime:   timestamppb.New(e.expires),
		Challenge:    e.challenge,
		HubPublicKey: hello.PublicKey,
		HubTimestamp: hello.Timestamp,
		HubSignature: hello.Signature,
	}, nil
}

func (s nodeEnrollmentService) FinishNodeEnrollment(ctx context.Context, req *hubv1.FinishNodeEnrollmentRequest) (*hubv1.FinishNodeEnrollmentResponse, error) {
	if req.Enrollment == "" || len(req.Enrollment) > maxIDBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Invalid enrollment id"))
	}
	if len(req.Signature) == 0 || len(req.Signature) > nodeauth.MaxSignatureBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Invalid signature length"))
	}

	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	now := time.Now()
	s.m.pruneLocked(now)
	e, ok := s.m.enrollments[req.Enrollment]
	if !ok || e.state != hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING {
		return nil, connect.NewError(connect.CodeNotFound, l10n.T("The registration request expired; start again"))
	}
	msg := nodeauth.EnrollNodeMessage(e.id, e.challenge, s.m.h.auth.PublicKeySPKI())
	if !nodeauth.Verify(e.publicKey, msg, req.Signature) {
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The node's signature didn't verify"))
	}

	// Already proven: return current state idempotently without re-broadcasting
	// or re-logging to prevent unauthenticated amplification.
	if e.proven {
		res := &hubv1.FinishNodeEnrollmentResponse{State: e.state, NodeId: e.nodeID}
		if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED {
			res.Root = s.m.h.roster.root
		}
		return res, nil
	}

	// Idempotent re-enrollment: if this exact node key is already registered as
	// an active reverse node, return its existing node_id immediately.
	existing, err := s.m.h.store.NodeByPublicKey(e.spki)
	if err == nil && existing.Kind == store.NodeKindReverse {
		e.proven = true
		e.state = hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED
		e.nodeID = existing.ID
		close(e.decided)
		delete(s.m.enrollments, e.id)
		return &hubv1.FinishNodeEnrollmentResponse{
			State:  hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED,
			NodeId: existing.ID,
			Root:   s.m.h.roster.root,
		}, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// Proven pending slots and global enrollment rate count only proven nodes.
	if len(s.m.provenPendingLocked()) >= maxPendingEnrollments || len(s.m.globalProven) >= maxGlobalProvenEnrolls {
		return nil, connect.NewError(connect.CodeResourceExhausted, l10n.T("Too many nodes awaiting approval; try again later"))
	}
	s.m.globalProven = append(s.m.globalProven, now)
	e.proven = true
	slog.Info("a node waits for approval", "role", e.role, "title", e.title, "host", e.metadata.Hostname,
		"os", e.metadata.Os, "arch", e.metadata.Arch, "from", e.remoteAddr,
		"code", e.code, "approve", "trizano-carbon approve "+e.code)
	s.m.publishEnrollmentsLocked()
	return &hubv1.FinishNodeEnrollmentResponse{
		State: hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING,
	}, nil
}

func (s nodeEnrollmentService) AwaitNodeEnrollment(ctx context.Context, req *hubv1.AwaitNodeEnrollmentRequest) (*hubv1.AwaitNodeEnrollmentResponse, error) {
	if req.Enrollment == "" || len(req.Enrollment) > maxIDBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Invalid enrollment id"))
	}
	s.m.mu.Lock()
	s.m.pruneLocked(time.Now())
	e, ok := s.m.enrollments[req.Enrollment]
	var expires time.Time
	if ok {
		expires = e.expires
	}
	s.m.mu.Unlock()
	if !ok {
		return &hubv1.AwaitNodeEnrollmentResponse{State: hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_EXPIRED}, nil
	}
	wait := min(awaitEnrollmentTimeout, time.Until(expires))
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-e.decided:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
	}

	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	s.m.pruneLocked(time.Now())
	if s.m.enrollments[req.Enrollment] != e {
		return &hubv1.AwaitNodeEnrollmentResponse{State: hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_EXPIRED}, nil
	}
	res := &hubv1.AwaitNodeEnrollmentResponse{State: e.state, NodeId: e.nodeID}
	if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED {
		res.Root = s.m.h.roster.root
		if e.role == hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY {
			res.Statements = s.m.h.roster.statements()
		}
	}
	switch e.state {
	case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED,
		hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_DENIED:
		delete(s.m.enrollments, req.Enrollment)
	}
	return res, nil
}

// ownerChannel refuses the reverse connection of a node this entry reaches
// over its owner's channel, the local socket or ssh (decentralization-spec
// S9.2): one link to it is enough.
func ownerChannel() error {
	return connect.NewError(connect.CodeFailedPrecondition, l10n.T("This entry manages the node directly through this machine or SSH and doesn't accept its reverse connection"))
}

func (s nodeEnrollmentService) StartNodeConnect(ctx context.Context, req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
	if req.NodeId == "" || len(req.NodeId) > maxIDBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Invalid node_id"))
	}
	if len(req.ClientNonce) < minNonceBytes || len(req.ClientNonce) > maxNonceBytes {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("client_nonce must be from %d to %d bytes long"), minNonceBytes, maxNonceBytes)
	}
	remoteAddr := auth.ClientAddr(ctx)
	now := time.Now()
	s.m.mu.Lock()
	s.m.pruneLocked(now)
	if len(s.m.connectByIP[remoteAddr]) >= maxPerIPConnectStarts ||
		len(s.m.challenges) >= maxGlobalChallenges ||
		s.m.nodeChallengeCountLocked(req.NodeId) >= maxChallengesPerNode {
		s.m.mu.Unlock()
		return nil, connect.NewError(connect.CodeResourceExhausted, l10n.T("Node connection handshakes are too frequent; try again later"))
	}
	s.m.connectByIP[remoteAddr] = append(s.m.connectByIP[remoteAddr], now)
	s.m.mu.Unlock()

	if req.NodeId == s.m.h.localNode {
		return nil, ownerChannel()
	}
	n, err := s.m.h.store.Node(req.NodeId)
	if errors.Is(err, sql.ErrNoRows) {
		var listed bool
		if n, listed = s.m.h.listedNode(req.NodeId); !listed {
			if err := s.m.h.roster.learnNode(req.NodeId, req.Statements); err != nil {
				return nil, err
			}
			n, listed = s.m.h.listedNode(req.NodeId)
		}
		if !listed {
			return nil, connect.NewError(connect.CodeNotFound, l10n.T("The node isn't in this entry's roster"))
		}
	} else if err != nil {
		return nil, err
	}
	if n.Kind != store.NodeKindReverse {
		return nil, ownerChannel()
	}
	pub, err := nodeauth.ParseP256PublicKey(n.PublicKey)
	if err != nil {
		return nil, err
	}

	connectID := ids.New()
	challenge := nodeauth.RandomBytes(32)
	hubSig, err := s.m.h.auth.Sign(nodeauth.ConnectHubMessage(connectID, req.ClientNonce, challenge))
	if err != nil {
		return nil, err
	}

	s.m.mu.Lock()
	s.m.pruneLocked(now)
	if len(s.m.challenges) >= maxGlobalChallenges || s.m.nodeChallengeCountLocked(n.ID) >= maxChallengesPerNode {
		s.m.mu.Unlock()
		return nil, connect.NewError(connect.CodeResourceExhausted, l10n.T("Node connection handshakes are too frequent; try again later"))
	}
	s.m.challenges[connectID] = &connectChallenge{
		nodeID:    n.ID,
		publicKey: pub,
		spki:      slices.Clone(n.PublicKey),
		challenge: challenge,
		expires:   now.Add(connectChallengeTTL),
	}
	s.m.mu.Unlock()

	return &hubv1.StartNodeConnectResponse{
		ConnectId:    connectID,
		Challenge:    challenge,
		HubSignature: hubSig,
	}, nil
}

// HasCode reports whether code is currently held by a pending node enrollment.
func (m *enrollmentManager) HasCode(code string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	return m.hasCodeLocked(code)
}

func (m *enrollmentManager) hasCodeLocked(code string) bool {
	for _, e := range m.enrollments {
		if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING && e.code == code {
			return true
		}
	}
	return false
}

func (m *enrollmentManager) uniqueSixDigitsLocked() string {
	for {
		c := sixDigits()
		if m.hasCodeLocked(c) || m.h.auth.HasPairingCode(c) {
			continue
		}
		return c
	}
}

// List returns proven pending enrollments waiting for the owner's decision.
// Public callers receive redacted codes so approvers must read the 6-digit code
// directly from the node's terminal; admin.sock callers may view the code.
func (m *enrollmentManager) List(includeCode bool) []*hubv1.NodeEnrollment {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	var out []*hubv1.NodeEnrollment
	for _, e := range m.provenPendingLocked() {
		out = append(out, e.proto(includeCode))
	}
	return out
}

// Decide approves or denies a pending enrollment. Approval always requires the
// exact 6-digit verification code displayed on the node's terminal.
func (m *enrollmentManager) Decide(ref, code string, approve bool) (*hubv1.Node, error) {
	if len(ref) > maxIDBytes || len(code) > maxIDBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Invalid node registration parameters"))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	var e *pendingEnrollment
	for _, candidate := range m.allPendingLocked() {
		if candidate.id == ref || candidate.code == ref {
			e = candidate
			break
		}
	}
	if e == nil {
		return nil, connect.NewError(connect.CodeNotFound, l10n.T("No such node registration request; it may have expired"))
	}
	if !approve {
		e.state = hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_DENIED
		close(e.decided)
		m.publishEnrollmentsLocked()
		return nil, nil
	}
	if !e.proven {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("This node hasn't finished verifying, so it can't be approved"))
	}
	gotCode := strings.TrimSpace(code)
	if gotCode == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("Enter the 6-digit code shown in the node's terminal"))
	}
	if subtle.ConstantTimeCompare([]byte(gotCode), []byte(e.code)) != 1 {
		e.wrongCodes++
		if e.wrongCodes >= maxWrongCodeHint {
			e.state = hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_DENIED
			close(e.decided)
			m.publishEnrollmentsLocked()
			return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("Too many wrong codes in a row; this registration request is void"))
		}
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("Wrong code; check the node's terminal output"))
	}

	if e.role == hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY {
		if err := m.approveEntry(e, now); err != nil {
			return nil, err
		}
		m.approvedLocked(e, now)
		return nil, nil
	}
	var protoNode *hubv1.Node
	existing, err := m.h.store.NodeByPublicKey(e.spki)
	if err == nil && existing.Kind == store.NodeKindReverse {
		e.nodeID = existing.ID
		for _, candidate := range m.h.nodes.List() {
			if candidate.Name == "nodes/"+existing.ID {
				protoNode = candidate
				break
			}
		}
	} else {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		nameSeed := cmp.Or(e.metadata.Hostname, e.title)
		id, err := m.h.freeID(nameSeed, "")
		if err != nil {
			return nil, err
		}
		if err := m.h.roster.Admit(&rosterv1.Member{
			Role:       rosterv1.Role_ROLE_NODE,
			Id:         id,
			Title:      e.title,
			PublicKey:  e.spki,
			CreateTime: timestamppb.New(now),
		}); err != nil {
			return nil, err
		}
		// The roster says who the node is; the table keeps how this entry
		// reaches it.
		n := store.Node{
			ID:             id,
			Title:          e.title,
			Kind:           store.NodeKindReverse,
			PublicKey:      e.spki,
			KeyFingerprint: e.fingerprint,
		}
		if err := m.h.store.AddNode(n); err != nil {
			return nil, err
		}
		protoNode = m.h.addReverseNode(n)
		e.nodeID = n.ID
	}
	m.approvedLocked(e, now)
	return protoNode, nil
}

// approveEntry signs the statement admitting another entry
// (decentralization-spec S9.1), under its hostname's first label, with a
// suffix while another entry holds that id. Nothing goes into the nodes
// table: the entry reaches no one through this one.
func (m *enrollmentManager) approveEntry(e *pendingEnrollment, now time.Time) error {
	cur := m.h.roster.Current()
	base := cmp.Or(slug(shortHostname(cmp.Or(e.metadata.Hostname, e.title))), "entry")
	id := base
	for i := 2; cur.FindID(rosterv1.Role_ROLE_ENTRY, id) != nil; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return m.h.roster.Admit(&rosterv1.Member{
		Role:       rosterv1.Role_ROLE_ENTRY,
		Id:         id,
		Title:      e.title,
		PublicKey:  e.spki,
		Origin:     e.origin,
		CreateTime: timestamppb.New(now),
	})
}

// approvedLocked tells the enrollment's AwaitNodeEnrollment it was approved
// and keeps it long enough to be fetched.
func (m *enrollmentManager) approvedLocked(e *pendingEnrollment, now time.Time) {
	e.state = hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED
	e.expires = now.Add(enrollmentTTL)
	close(e.decided)
	m.publishEnrollmentsLocked()
}

// ClearNodeChallenges deletes any unused connect challenges for nodeID.
func (m *enrollmentManager) ClearNodeChallenges(nodeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, ch := range m.challenges {
		if ch.nodeID == nodeID {
			delete(m.challenges, id)
		}
	}
}

// HandleNodeConnect verifies the one-time connect challenge and hub-bound node
// signature BEFORE upgrading to WebSocket, then runs a pinned-key TLS 1.3
// mutual handshake inside the WebSocket before handing the stream to the node's
// ReverseDialer.
func (m *enrollmentManager) HandleNodeConnect(w http.ResponseWriter, r *http.Request) {
	connectID := r.Header.Get(HeaderConnectID)
	sigB64 := r.Header.Get(HeaderNodeSignature)
	if connectID == "" || sigB64 == "" || len(connectID) > maxIDBytes {
		http.Error(w, "missing node connect credentials", http.StatusBadRequest)
		return
	}
	ch, ok := m.consumeChallenge(connectID)
	if !ok {
		// Missing or expired challenge (e.g. hub restarted mid-handshake or
		// slow network >30s) is transient and retryable, never permanent REVOKED.
		http.Error(w, "connect challenge expired or unknown", http.StatusConflict)
		return
	}

	// Verify the node still exists and still owns the exact public key that
	// minted this challenge (prevents revoked-key takeover after ID reuse).
	n, err := m.h.store.Node(ch.nodeID)
	unseen := errors.Is(err, sql.ErrNoRows)
	if unseen {
		var listed bool
		if n, listed = m.h.listedNode(ch.nodeID); !listed {
			w.Header().Set(nodeauth.HeaderRevoked, "1")
			http.Error(w, "node revoked", http.StatusForbidden)
			return
		}
	} else if err != nil {
		slog.Error("lookup reverse node during connect", "node", ch.nodeID, "err", err)
		http.Error(w, "internal store error", http.StatusInternalServerError)
		return
	}
	if n.Kind != store.NodeKindReverse || !bytes.Equal(n.PublicKey, ch.spki) {
		w.Header().Set(nodeauth.HeaderRevoked, "1")
		http.Error(w, "node key mismatch", http.StatusForbidden)
		return
	}

	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) > nodeauth.MaxSignatureBytes {
		http.Error(w, "malformed node signature", http.StatusBadRequest)
		return
	}
	msg := nodeauth.ConnectNodeMessage(ch.nodeID, connectID, ch.challenge, m.h.auth.PublicKeySPKI())
	if !nodeauth.Verify(ch.publicKey, msg, sig) {
		http.Error(w, "invalid node signature", http.StatusForbidden)
		return
	}
	if unseen {
		if err := m.adopt(n); err != nil {
			slog.Error("add a node of the roster", "node", n.ID, "err", err)
			http.Error(w, "internal store error", http.StatusInternalServerError)
			return
		}
	}

	// Auth uses cryptographic P-256 signatures and inner mTLS (no cookies).
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(-1)

	connCtx, connCancel := context.WithCancel(r.Context())
	rawConn := websocket.NetConn(connCtx, ws, websocket.MessageBinary)
	tlsConn := tls.Server(rawConn, nodeauth.ServerTLSConfig(m.h.auth.TLSCert(), ch.spki))

	hsCtx, hsCancel := context.WithTimeout(connCtx, innerTLSHandshakeTTL)
	err = tlsConn.HandshakeContext(hsCtx)
	hsCancel()
	if err != nil {
		slog.Warn("reverse node inner mTLS handshake failed", "node", ch.nodeID, "err", err)
		connCancel()
		_ = tlsConn.Close()
		_ = ws.CloseNow()
		return
	}

	linkConn := newWSLinkConn(tlsConn, ws, connCancel)
	if err := m.h.nodes.AcceptReverse(ch.nodeID, linkConn); err != nil {
		linkConn.Close()
		return
	}

	select {
	case <-linkConn.done:
	case <-r.Context().Done():
		linkConn.Close()
	}
}

// listedNode returns the transport settings for the reverse node the roster
// lists under id, which another entry admitted and so this entry has no row
// of (decentralization-spec S9.2), or false when the roster lists none. The
// entry's own local node, which it reaches over the local socket, is never
// taken as a reverse node: refused here, it holds off its reverse connection
// once the entry's bridge says hello.
func (h *Hub) listedNode(id string) (store.Node, bool) {
	m := h.roster.Current().FindID(rosterv1.Role_ROLE_NODE, id)
	if m == nil || id == h.localNode {
		return store.Node{}, false
	}
	return store.Node{
		ID:             m.ID,
		Title:          m.Proto.Title,
		Kind:           store.NodeKindReverse,
		PublicKey:      m.Proto.PublicKey,
		KeyFingerprint: nodeauth.KeyFingerprint(m.Proto.PublicKey),
	}, true
}

// adopt stores the transport settings of a node of the roster that just
// proved its key here for the first time and registers it, like a reverse
// node approved here; it leaves with the roster's remove.
func (m *enrollmentManager) adopt(n store.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A connection racing this one adopted it.
	if m.h.nodes.Has(n.ID) {
		return nil
	}
	if err := m.h.store.AddNode(n); err != nil {
		return err
	}
	m.h.addReverseNode(n)
	return nil
}

func (m *enrollmentManager) consumeChallenge(connectID string) (*connectChallenge, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	ch, ok := m.challenges[connectID]
	if !ok {
		return nil, false
	}
	delete(m.challenges, connectID)
	if now.After(ch.expires) {
		return nil, false
	}
	return ch, true
}

func (m *enrollmentManager) nodeChallengeCountLocked(nodeID string) int {
	count := 0
	for _, ch := range m.challenges {
		if ch.nodeID == nodeID {
			count++
		}
	}
	return count
}

func (m *enrollmentManager) allPendingLocked() []*pendingEnrollment {
	var out []*pendingEnrollment
	for _, e := range m.enrollments {
		if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y *pendingEnrollment) int { return x.expires.Compare(y.expires) })
	return out
}

func (m *enrollmentManager) provenPendingLocked() []*pendingEnrollment {
	var out []*pendingEnrollment
	for _, e := range m.enrollments {
		if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING && e.proven {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y *pendingEnrollment) int { return x.expires.Compare(y.expires) })
	return out
}

func (m *enrollmentManager) unprovenCountLocked() int {
	count := 0
	for _, e := range m.enrollments {
		if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING && !e.proven {
			count++
		}
	}
	return count
}

func (m *enrollmentManager) pruneLocked(now time.Time) {
	changed := false
	for id, e := range m.enrollments {
		if now.After(e.expires) {
			if e.state == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING {
				e.state = hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_EXPIRED
				close(e.decided)
				if e.proven {
					changed = true
				}
			}
			delete(m.enrollments, id)
		}
	}
	for id, ch := range m.challenges {
		if now.After(ch.expires) {
			delete(m.challenges, id)
		}
	}
	m.globalProven = slices.DeleteFunc(m.globalProven, func(t time.Time) bool { return now.Sub(t) > enrollRateWindow })
	for ip, times := range m.ipStarts {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return now.Sub(t) > enrollRateWindow })
		if len(times) == 0 {
			delete(m.ipStarts, ip)
		} else {
			m.ipStarts[ip] = times
		}
	}
	for ip, times := range m.connectByIP {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return now.Sub(t) > connectRateWindow })
		if len(times) == 0 {
			delete(m.connectByIP, ip)
		} else {
			m.connectByIP[ip] = times
		}
	}
	if changed {
		m.publishEnrollmentsLocked()
	}
}

func (m *enrollmentManager) publishEnrollmentsLocked() {
	var list []*hubv1.NodeEnrollment
	for _, e := range m.provenPendingLocked() {
		list = append(list, e.proto(false))
	}
	m.h.publish(&hubv1.Event{
		Kind: &hubv1.Event_NodeEnrollments{
			NodeEnrollments: &hubv1.NodeEnrollmentsChanged{Enrollments: list},
		},
	})
}

func validateMetadata(in *hubv1.NodeIdentityMetadata) (*hubv1.NodeIdentityMetadata, error) {
	if in == nil {
		return &hubv1.NodeIdentityMetadata{}, nil
	}
	check := func(field, v string) (string, error) {
		if len(v) > maxMetaBytes {
			return "", connect.Errorf(connect.CodeInvalidArgument, l10n.T("metadata.%s can be at most %d bytes"), field, maxMetaBytes)
		}
		return strings.TrimSpace(strings.ToValidUTF8(v, "\uFFFD")), nil
	}
	hostname, err := check("hostname", in.Hostname)
	if err != nil {
		return nil, err
	}
	osName, err := check("os", in.Os)
	if err != nil {
		return nil, err
	}
	arch, err := check("arch", in.Arch)
	if err != nil {
		return nil, err
	}
	userName, err := check("user", in.User)
	if err != nil {
		return nil, err
	}
	ver, err := check("version", in.Version)
	if err != nil {
		return nil, err
	}
	instHash, err := check("instance_hash", in.InstanceHash)
	if err != nil {
		return nil, err
	}
	return &hubv1.NodeIdentityMetadata{
		Hostname:     hostname,
		Os:           osName,
		Arch:         arch,
		User:         userName,
		Version:      ver,
		InstanceHash: instHash,
	}, nil
}

// wsLinkConn binds an inner TLS-over-WebSocket conn's lifecycle to its context
// and signals HandleNodeConnect when the connection closes so the HTTP handler returns.
type wsLinkConn struct {
	net.Conn
	ws     *websocket.Conn
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

func newWSLinkConn(c net.Conn, ws *websocket.Conn, cancel context.CancelFunc) *wsLinkConn {
	return &wsLinkConn{Conn: c, ws: ws, cancel: cancel, done: make(chan struct{})}
}

func (c *wsLinkConn) Close() error {
	var err error
	c.once.Do(func() {
		c.cancel()
		err = c.Conn.Close()
		_ = c.ws.CloseNow()
		close(c.done)
	})
	return err
}

func (h *Hub) addReverseNode(n store.Node) *hubv1.Node {
	return h.nodes.AddWithMeta(h.ctx, n.ID, n.Title, h.reverseDialer(), nodes.NodeMeta{
		KeyFingerprint: n.KeyFingerprint,
		LastSeen:       n.LastSeen,
		OnSeen: func(t time.Time) {
			if err := h.store.UpdateNodeLastSeen(n.ID, t); err != nil {
				slog.Warn("record node last_seen", "node", n.ID, "err", err)
			}
		},
	})
}

func (h *Hub) reverseDialer() *nodes.ReverseDialer {
	return nodes.NewReverseDialer(h.expectedNodeBuild)
}

func sixDigits() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return fmt.Sprintf("%06d", n.Int64())
}
