package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/internal/nodeauth"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	entrySyncMaxSkew      = 5 * time.Minute
	entrySyncInterval     = 10 * time.Minute
	entrySyncTimeout      = 15 * time.Second
	entrySyncReadMaxBytes = 4 << 20
)

type entryService struct{ h *Hub }

var _ hubv1connect.EntryServiceHandler = entryService{}

// entrySyncMessage formats the proof a calling entry signs with its identity
// key (proto/trizano/hub/v1/entry.proto).
func entrySyncMessage(receiverSPKI []byte, ts int64) string {
	sum := sha256.Sum256(receiverSPKI)
	return fmt.Sprintf("trizano-entry-sync-v1\n%s\n%d", nodeauth.B64(sum[:]), ts)
}

func (s entryService) SyncRoster(ctx context.Context, req *hubv1.SyncRosterRequest) (*hubv1.SyncRosterResponse, error) {
	if time.Since(time.UnixMilli(req.Timestamp)).Abs() > entrySyncMaxSkew {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("The request timestamp is too far from this machine's clock"))
	}
	pub, err := nodeauth.ParseP256PublicKey(req.EntryKey)
	if err != nil || !nodeauth.Verify(pub, entrySyncMessage(s.h.auth.PublicKeySPKI(), req.Timestamp), req.Signature) {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Invalid entry signature"))
	}
	if !s.h.roster.Current().IsEntry(req.EntryKey) {
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The caller isn't a valid entry in the roster"))
	}
	if err := s.h.roster.merge(req.Statements); err != nil {
		return nil, err
	}
	return &hubv1.SyncRosterResponse{Statements: s.h.roster.statements()}, nil
}

// startEntrySync syncs the roster with peer entries at startup and then every
// entrySyncInterval until the hub's context ends (decentralization-spec S16).
func (r *entryRoster) startEntrySync() {
	go func() {
		r.pushEntries()
		ticker := time.NewTicker(entrySyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-r.h.ctx.Done():
				return
			case <-ticker.C:
				r.pushEntries()
			}
		}
	}()
}

// pushEntries syncs with every other effective entry that has an origin.
func (r *entryRoster) pushEntries() {
	self := r.h.auth.PublicKeySPKI()
	for _, m := range r.Current().Members(rosterv1.Role_ROLE_ENTRY) {
		if m.Proto.Origin == "" || bytes.Equal(m.Proto.PublicKey, self) {
			continue
		}
		go r.syncEntry(m.ID, m.Proto.Origin, m.Proto.PublicKey)
	}
}

func (r *entryRoster) syncEntry(id, origin string, peerSPKI []byte) {
	if err := r.callEntrySync(origin, peerSPKI); err != nil {
		slog.Warn("sync the roster with an entry", "entry", id, "origin", origin, "err", err)
	}
}

func (r *entryRoster) callEntrySync(origin string, peerSPKI []byte) error {
	ts := time.Now().UnixMilli()
	sig, err := r.h.auth.Sign(entrySyncMessage(peerSPKI, ts))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.h.ctx, entrySyncTimeout)
	defer cancel()
	client := hubv1connect.NewEntryServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, origin)))
	res, err := client.SyncRoster(ctx, &hubv1.SyncRosterRequest{
		EntryKey:   r.h.auth.PublicKeySPKI(),
		Timestamp:  ts,
		Signature:  sig,
		Statements: r.statements(),
	})
	if err != nil {
		return err
	}
	return r.merge(res.Statements)
}
