package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/session/discussion"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// DiscussionAgentID is the virtual session agent identifier for multi-agent
// discussion rooms. It is intentionally NOT registered in factories/ListAgents/Probe.
const DiscussionAgentID = "discussion"

type localDiscussionBackend struct {
	mgr *Manager
}

var _ discussion.Backend = (*localDiscussionBackend)(nil)

func (b *localDiscussionBackend) LocalNodeID() string {
	return b.mgr.LocalNodeID()
}

func (b *localDiscussionBackend) SessionExists(_ context.Context, _, sessionName string) bool {
	_, err := b.mgr.Get(sessionName)
	return err == nil
}

func (b *localDiscussionBackend) CreateParticipant(ctx context.Context, spec discussion.CreateParticipantSpec) (discussion.ParticipantSession, error) {
	agent, err := b.mgr.agent(spec.Agent)
	if err != nil {
		return discussion.ParticipantSession{}, err
	}
	if agent.UnavailableReason != "" {
		return discussion.ParticipantSession{}, connect.NewError(connect.CodeFailedPrecondition, agent.UnavailableReason)
	}
	defModel, _ := b.mgr.DelegationDefault(agent.Id)
	model := ResolveDelegationModel(agent, spec.Model, defModel)
	var mode string
	var plan bool
	if spec.CanEdit {
		mode = cmp.Or(spec.Mode, agent.DefaultMode)
	} else {
		mode, plan = ResolveDiscussionMode(agent, spec.Mode, false)
	}

	title := spec.ParticipantName
	if spec.RoleLabel != "" {
		title = fmt.Sprintf("%s · %s", spec.ParticipantName, spec.RoleLabel)
	}
	created, err := b.mgr.createSession(ctx, &nodev1.CreateSessionRequest{
		Workspace: spec.Workspace,
		Agent:     spec.Agent,
		Model:     model,
		Mode:      mode,
		Plan:      plan,
		Title:     title,
		ReadOnly:  !spec.CanEdit,
		Parent: &nodev1.SessionParent{
			NodeId:   b.mgr.LocalNodeID(),
			Session:  spec.RoomSession,
			HopCount: spec.ParentHopCount,
		},
	}, false)
	if err != nil {
		return discussion.ParticipantSession{}, err
	}
	return discussion.ParticipantSession{
		NodeID:  b.mgr.LocalNodeID(),
		Session: created.Name,
		Model:   created.Model,
		Mode:    created.Mode,
	}, nil
}

func (b *localDiscussionBackend) Send(ctx context.Context, _, sessionName, text string, attachments []driver.Attachment) (int64, error) {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return 0, err
	}
	return s.sendExclusiveTurn(ctx, text, attachments, true)
}

func (b *localDiscussionBackend) Watch(ctx context.Context, _, sessionName, notifySession string, armedTurn int64, note string) (string, error) {
	res, err := b.mgr.Watch(ctx, &nodev1.WatchSessionRequest{
		Session:       sessionName,
		NotifyNodeId:  b.mgr.LocalNodeID(),
		NotifySession: notifySession,
		ArmedTurn:     armedTurn,
		Note:          note,
	})
	if err != nil {
		return "", err
	}
	return res.WatchId, nil
}

func (b *localDiscussionBackend) Unwatch(_ context.Context, _, sessionName, notifySession, watchID string) error {
	_, err := b.mgr.Unwatch(&nodev1.UnwatchSessionRequest{
		WatchId:       watchID,
		Session:       sessionName,
		NotifyNodeId:  b.mgr.LocalNodeID(),
		NotifySession: notifySession,
	})
	return err
}

func (b *localDiscussionBackend) ReadUsage(ctx context.Context, _, sessionName string) (*nodev1.ContextUsage, error) {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return nil, err
	}
	return s.readUsage(ctx)
}

func (b *localDiscussionBackend) ReadTurnResult(ctx context.Context, _, sessionName string, turnSeq int64) (discussion.TurnResult, error) {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return discussion.TurnResult{}, err
	}
	return s.readTurnResult(ctx, turnSeq)
}

func (b *localDiscussionBackend) ReadPendingPrompts(ctx context.Context, _, sessionName string) ([]*nodev1.WatchPrompt, error) {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return nil, err
	}
	view, err := s.watchView(ctx)
	if err != nil {
		return nil, err
	}
	return toWatchPrompts(view.PendingPrompts), nil
}

func (b *localDiscussionBackend) AnswerPrompt(ctx context.Context, _, sessionName, itemID, option, text string, answers []*nodev1.QuestionAnswer) error {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return err
	}
	return s.Answer(ctx, itemID, option, text, answers)
}

func (b *localDiscussionBackend) Interrupt(ctx context.Context, _, sessionName string) error {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return err
	}
	err = s.Interrupt(ctx)
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return nil
	}
	return err
}

func (b *localDiscussionBackend) WaitIdle(ctx context.Context, _, sessionName string, timeout time.Duration) error {
	s, err := b.mgr.Get(sessionName)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		snap, err := s.watchView(ctx)
		if err != nil {
			return err
		}
		if snap.State != nodev1.SessionState_SESSION_STATE_RUNNING {
			return nil
		}
		if time.Now().After(deadline) {
			return connect.NewError(connect.CodeDeadlineExceeded, l10n.T("Timed out waiting for participants to stop"))
		}
		select {
		case <-time.After(30 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *Manager) normalizeDiscussionConfig(workspace string, raw *nodev1.DiscussionConfig) (*nodev1.DiscussionConfig, *nodev1.DiscussionMode, error) {
	wsDir, err := m.workspaces.Path(workspace)
	if err != nil {
		return nil, nil, err
	}
	if raw == nil {
		return nil, nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Creating a discussion room needs a discussion config"))
	}
	modeID := strings.TrimSpace(raw.Preset)
	if modeID == "" {
		modeID = "committee"
	}
	mode, err := discussion.ResolveMode(discussion.LoadModes(m.NodeRoot(), wsDir), modeID)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := discussion.NormalizeAndValidateConfig(raw, mode, m.LocalNodeID(), func(agentID string) (string, error) {
		a, err := m.agent(agentID)
		if err != nil {
			return "", err
		}
		if a.UnavailableReason != "" {
			return "", connect.Errorf(connect.CodeFailedPrecondition, l10n.T("Participant agent %s is unavailable: %s"), a.Title, a.UnavailableReason)
		}
		return a.Title, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return cfg, mode, nil
}

// PreviewDiscussion dry-runs a discussion configuration with fake participants
// and returns the resulting discussion tree as a setup-page illustration.
func (m *Manager) PreviewDiscussion(req *nodev1.PreviewDiscussionRequest) (*nodev1.DiscussionGraph, error) {
	cfg, _, err := m.normalizeDiscussionConfig(req.Workspace, req.Discussion)
	if err != nil {
		return nil, err
	}
	res, err := discussion.DryRunConfig(cfg, 1, l10n.T("(discussion topic)"))
	if err != nil {
		return nil, err
	}
	if res.Err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("The mode script failed: %v"), res.Err)
	}
	for _, n := range res.Graph.Nodes {
		n.ItemId = ""
		n.Session = ""
	}
	return res.Graph, nil
}

// CreateDiscussionMode writes a workspace override or new custom mode into `<workspace>/.trizano/`.
func (m *Manager) CreateDiscussionMode(req *nodev1.CreateDiscussionModeRequest) (*nodev1.CreateDiscussionModeResponse, error) {
	wsDir, err := m.workspaces.Path(req.Workspace)
	if err != nil {
		return nil, err
	}
	return discussion.CreateMode(m.NodeRoot(), wsDir, req)
}

// DeleteDiscussionMode removes a workspace mode override or custom mode from `<workspace>/.trizano/`.
func (m *Manager) DeleteDiscussionMode(req *nodev1.DeleteDiscussionModeRequest) ([]string, error) {
	wsDir, err := m.workspaces.Path(req.Workspace)
	if err != nil {
		return nil, err
	}
	return discussion.DeleteMode(wsDir, req.Id)
}

func (m *Manager) createDiscussion(ctx context.Context, req *nodev1.CreateSessionRequest) (*nodev1.Session, error) {
	if req.Model != "" || req.Mode != "" || req.Plan || len(req.Options) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Discussion rooms don't support setting a single model or mode"))
	}
	cfg, mode, err := m.normalizeDiscussionConfig(req.Workspace, req.Discussion)
	if err != nil {
		return nil, err
	}

	// Validate each participant's optional workspace, model, and mode at the boundary.
	for _, p := range cfg.Participants {
		if p.Workspace != "" {
			if _, err := m.workspaces.Path(p.Workspace); err != nil {
				return nil, err
			}
		}
		a, err := m.agent(p.Agent)
		if err != nil {
			return nil, err
		}
		if p.Model != "" || p.Mode != "" {
			want := driver.Settings{
				Model: firstNonEmpty(p.Model, a.DefaultModel),
				Mode:  firstNonEmpty(p.Mode, a.DefaultMode),
			}
			if err := validate(a, driver.Settings{}, want); err != nil {
				return nil, err
			}
		}
	}

	resolved, err := m.resolveAttachments(req.Attachments)
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		if strings.TrimSpace(req.Text) != "" || len(resolved) > 0 {
			title = titleFrom(req.Text, resolved)
		} else {
			title = mode.Title
		}
	}

	now := timestamppb.Now()
	data := &nodev1.Session{
		Name:       ids.Name("sessions", ids.New()),
		Workspace:  req.Workspace,
		Agent:      DiscussionAgentID,
		Title:      title,
		State:      nodev1.SessionState_SESSION_STATE_IDLE,
		CreateTime: now,
		UpdateTime: now,
		Parent:     proto.Clone(req.Parent).(*nodev1.SessionParent),
		Handoff:    proto.Clone(req.Handoff).(*nodev1.SessionHandoff),
		Discussion: cfg,
	}
	s := newSession(m, data, "", req.PendingContext, nil)
	s.titleLocked = strings.TrimSpace(req.Title) != ""
	if err := m.store.PutSession(s.id, data, ""); err != nil {
		return nil, err
	}
	if err := cmp.Or(m.store.PutPendingContext(s.id, req.PendingContext), m.store.PutAttachments(s.id, req.Attachments)); err != nil {
		_ = m.store.DeleteSession(s.id)
		return nil, err
	}
	m.mu.Lock()
	m.sessions[s.id] = s
	m.mu.Unlock()
	go s.run()
	m.publish(&nodev1.Event{Kind: &nodev1.Event_Session{Session: &nodev1.SessionChanged{Session: proto.Clone(data).(*nodev1.Session)}}})
	if req.Text != "" || len(resolved) > 0 {
		s.sendResolved(ctx, req.Text, resolved)
	}
	return s.snapshot(), nil
}

// archiveDiscussionParticipants archives all bound participant child sessions
// when a discussion room is deleted instead of hard-deleting their records.
func (m *Manager) archiveDiscussionParticipants(ctx context.Context, roomName string, cfg *nodev1.DiscussionConfig) error {
	seen := make(map[string]bool)
	var targets []string
	for _, p := range cfg.GetParticipants() {
		if p.Session != "" && !seen[p.Session] {
			seen[p.Session] = true
			targets = append(targets, p.Session)
		}
	}
	for _, s := range m.all() {
		snap, err := s.Snapshot(ctx)
		if err != nil || snap == nil {
			continue
		}
		if snap.GetParent().GetSession() == roomName && !seen[snap.Name] {
			seen[snap.Name] = true
			targets = append(targets, snap.Name)
		}
	}
	archived := true
	var errs []error
	for _, childName := range targets {
		child, err := m.Get(childName)
		if err != nil {
			if connect.CodeOf(err) == connect.CodeNotFound {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", childName, err))
			continue
		}
		snap, err := child.Snapshot(ctx)
		if err != nil {
			if errors.Is(err, errStopped) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", childName, err))
			continue
		}
		if snap.ArchiveTime != nil {
			continue
		}
		if _, err := child.Update(ctx, &nodev1.UpdateSessionRequest{
			Name:     childName,
			Archived: &archived,
		}); err != nil {
			slog.Error("archive discussion participant", "room", roomName, "child", childName, "err", err)
			errs = append(errs, fmt.Errorf("%s: %w", childName, err))
		}
	}
	return errors.Join(errs...)
}
