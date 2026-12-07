package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	watchStatusWatching      = "watching"
	watchStatusUndeliverable = "undeliverable"

	stallAfter             = 15 * time.Minute
	defaultDeliveryWindow  = 6 * time.Hour
	watchRetryInterval     = 2 * time.Second
	watchViewTimeout       = 2 * time.Second
	maxRetainedUndelivered = 50
)

// WatchDeliverer delivers coalesced watch callbacks to a remote node via Hub.
type WatchDeliverer func(ctx context.Context, targetNodeID, targetSession string, callbacks []*nodev1.WatchCallback) (busy bool, err error)

type watchManager struct {
	mgr   *Manager
	nudge chan struct{}
	stop  chan struct{}
	done  chan struct{}

	mu      sync.Mutex
	watches map[string]*nodev1.SessionWatch
}

func newWatchManager(mgr *Manager) *watchManager {
	return &watchManager{
		mgr:     mgr,
		nudge:   make(chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		watches: make(map[string]*nodev1.SessionWatch),
	}
}

func (wm *watchManager) start(stored []*nodev1.SessionWatch) {
	wm.mu.Lock()
	for _, w := range stored {
		// Migrate legacy pending_delivery rows from older node builds so the
		// first reconciliation derives their current state cleanly.
		if w.Status == "pending_delivery" {
			w.Status = watchStatusWatching
			w.Outcome = nodev1.WatchOutcome_WATCH_OUTCOME_UNSPECIFIED
			_ = wm.mgr.store.PutWatch(w.Id, idOf(w.Session), w)
		}
		wm.watches[w.Id] = w
	}
	wm.mu.Unlock()
	wm.trigger()
	go wm.run()
}

func (wm *watchManager) close() {
	close(wm.stop)
	<-wm.done
}

func (wm *watchManager) trigger() {
	select {
	case wm.nudge <- struct{}{}:
	default:
	}
}

func (wm *watchManager) Register(ctx context.Context, req *nodev1.WatchSessionRequest) (*nodev1.WatchSessionResponse, error) {
	if req.Session == "" || req.NotifySession == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("session and notify_session can't be empty"))
	}
	localID := wm.mgr.LocalNodeID()
	if sameTargetNode(req.NotifyNodeId, "", localID) && req.Session == req.NotifySession {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("A session can't watch itself"))
	}
	sess, err := wm.mgr.Get(req.Session)
	if err != nil {
		return nil, err
	}

	view, err := sess.watchView(ctx)
	if err != nil {
		return nil, err
	}

	if req.ArmedTurn > 0 {
		watchID, err := wm.upsertWatch(req, req.ArmedTurn, "", localID)
		if err != nil {
			return nil, err
		}
		wm.trigger()
		return &nodev1.WatchSessionResponse{
			WatchId: watchID,
			State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING,
		}, nil
	}

	// Explicit watch (armed_turn == 0): attach to the currently running turn,
	// or short-circuit if the session is already idle with completed history.
	if view.State != nodev1.SessionState_SESSION_STATE_RUNNING {
		if view.TurnSeq > 0 || view.State == nodev1.SessionState_SESSION_STATE_FAILED {
			return &nodev1.WatchSessionResponse{
				State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_ALREADY_TERMINAL,
				Outcome: terminalWatchOutcome(view.State, view.LastTurnOutcome),
			}, nil
		}
		// Sessions imported or forked before running a turn on this node have
		// TurnSeq == 0 but TotalTurns > 0.
		sum, err := sess.Summary(ctx, &nodev1.ReadSessionSummaryRequest{
			Session:         req.Session,
			IncludeMessages: true,
			FromTurn:        1 << 30,
			ToTurn:          1 << 30,
		})
		if err != nil {
			return nil, err
		}
		if sum.TotalTurns > 0 {
			return &nodev1.WatchSessionResponse{
				State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_ALREADY_TERMINAL,
				Outcome: terminalOutcome(sum),
			}, nil
		}
		// Brand-new empty idle session: arm for its first turn.
		watchID, err := wm.upsertWatch(req, 1, "", localID)
		if err != nil {
			return nil, err
		}
		wm.trigger()
		return &nodev1.WatchSessionResponse{
			WatchId: watchID,
			State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING,
		}, nil
	}

	armedTurn := view.TurnSeq
	if len(view.PendingPrompts) > 0 {
		fp := needsInputFingerprint(view.PendingPrompts)
		watchID, err := wm.upsertWatch(req, armedTurn, fp, localID)
		if err != nil {
			return nil, err
		}
		return &nodev1.WatchSessionResponse{
			WatchId:          watchID,
			State:            nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_ALREADY_NEEDS_INPUT,
			Outcome:          nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT,
			PendingQuestions: view.PendingPrompts,
		}, nil
	}

	watchID, err := wm.upsertWatch(req, armedTurn, "", localID)
	if err != nil {
		return nil, err
	}
	wm.trigger()
	return &nodev1.WatchSessionResponse{
		WatchId: watchID,
		State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING,
	}, nil
}

func (wm *watchManager) upsertWatch(req *nodev1.WatchSessionRequest, armedTurn int64, delivered, localID string) (string, error) {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	now := timestamppb.New(wm.mgr.now())
	for _, existing := range wm.watches {
		if existing.Status == watchStatusWatching &&
			existing.Session == req.Session &&
			existing.NotifySession == req.NotifySession &&
			sameTargetNode(existing.NotifyNodeId, req.NotifyNodeId, localID) {
			if armedTurn > existing.ArmedTurn {
				existing.ArmedTurn = armedTurn
			}
			if req.Note != "" {
				existing.Note = req.Note
			}
			existing.Delivered = delivered
			existing.UndeliveredSince = nil
			existing.LastError = ""
			existing.UpdateTime = now
			if err := wm.mgr.store.PutWatch(existing.Id, idOf(existing.Session), existing); err != nil {
				return "", err
			}
			return existing.Id, nil
		}
	}
	w := &nodev1.SessionWatch{
		Id:            ids.New(),
		Session:       req.Session,
		NotifyNodeId:  req.NotifyNodeId,
		NotifySession: req.NotifySession,
		Note:          req.Note,
		Status:        watchStatusWatching,
		ArmedTurn:     armedTurn,
		Delivered:     delivered,
		CreateTime:    now,
		UpdateTime:    now,
	}
	if err := wm.mgr.store.PutWatch(w.Id, idOf(w.Session), w); err != nil {
		return "", err
	}
	wm.watches[w.Id] = w
	return w.Id, nil
}

func (wm *watchManager) Unwatch(req *nodev1.UnwatchSessionRequest) (*nodev1.UnwatchSessionResponse, error) {
	if req.WatchId == "" && (req.Session == "" || req.NotifySession == "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("watch_id or (session, notify_session) can't be empty"))
	}
	localID := wm.mgr.LocalNodeID()
	wm.mu.Lock()
	defer wm.mu.Unlock()
	removed := false
	if req.WatchId != "" {
		if _, ok := wm.watches[req.WatchId]; ok {
			delete(wm.watches, req.WatchId)
			_ = wm.mgr.store.DeleteWatch(req.WatchId)
			removed = true
		}
		return &nodev1.UnwatchSessionResponse{Removed: removed}, nil
	}
	for id, w := range wm.watches {
		if w.Session == req.Session &&
			w.NotifySession == req.NotifySession &&
			sameTargetNode(w.NotifyNodeId, req.NotifyNodeId, localID) {
			delete(wm.watches, id)
			_ = wm.mgr.store.DeleteWatch(id)
			removed = true
		}
	}
	return &nodev1.UnwatchSessionResponse{Removed: removed}, nil
}

func (wm *watchManager) List(notifySession string) []*nodev1.SessionWatch {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	var out []*nodev1.SessionWatch
	for _, w := range wm.watches {
		if notifySession != "" && w.NotifySession != notifySession {
			continue
		}
		out = append(out, proto.Clone(w).(*nodev1.SessionWatch))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreateTime.AsTime().Before(out[j].CreateTime.AsTime())
	})
	return out
}

func (wm *watchManager) OnTurnEnded() {
	wm.trigger()
}

func (wm *watchManager) OnQuestionPending() {
	wm.trigger()
}

func (wm *watchManager) OnSessionDeleted(sessionName string) {
	wm.mu.Lock()
	localID := wm.mgr.LocalNodeID()
	for id, w := range wm.watches {
		if sameTargetNode(w.NotifyNodeId, "", localID) && w.NotifySession == sessionName {
			delete(wm.watches, id)
			_ = wm.mgr.store.DeleteWatch(id)
		}
	}
	wm.mu.Unlock()
	wm.trigger()
}

func (wm *watchManager) run() {
	defer close(wm.done)
	ticker := time.NewTicker(watchRetryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-wm.nudge:
			wm.reconcile()
		case <-ticker.C:
			wm.reconcile()
		case <-wm.stop:
			return
		}
	}
}

type observationKind int

const (
	obsQuiet observationKind = iota
	obsTerminal
	obsNeedsInput
	obsInputCleared
	obsStalled
)

type observation struct {
	kind        observationKind
	outcome     nodev1.WatchOutcome
	fingerprint string
	detail      string
}

// observe derives what a watch should report from the child session's current
// snapshot. Priority: Terminal > NeedsInput > Stalled > Quiet.
func observe(snap *watchSnapshot, armedTurn int64, stall time.Duration, now time.Time) observation {
	if snap == nil {
		return observation{
			kind:        obsTerminal,
			outcome:     nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED,
			fingerprint: "terminal:deleted",
			detail:      l10n.T("The child session was deleted"),
		}
	}
	if snap.State != nodev1.SessionState_SESSION_STATE_RUNNING && snap.TurnSeq >= armedTurn {
		outcome := terminalWatchOutcome(snap.State, snap.LastTurnOutcome)
		return observation{
			kind:        obsTerminal,
			outcome:     outcome,
			fingerprint: fmt.Sprintf("terminal:%d:%s", snap.TurnSeq, watchOutcomeLabel(outcome)),
		}
	}
	if len(snap.PendingPrompts) > 0 {
		return observation{
			kind:        obsNeedsInput,
			outcome:     nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT,
			fingerprint: needsInputFingerprint(snap.PendingPrompts),
			detail:      formatNeedsInputDetail(snap.PendingPrompts),
		}
	}
	if snap.State == nodev1.SessionState_SESSION_STATE_RUNNING && !snap.LastProgress.IsZero() && now.Sub(snap.LastProgress) >= stall {
		mins := int(now.Sub(snap.LastProgress) / time.Minute)
		return observation{
			kind:        obsStalled,
			outcome:     nodev1.WatchOutcome_WATCH_OUTCOME_STALLED,
			fingerprint: fmt.Sprintf("stalled:%d", snap.LastProgress.UnixNano()),
			detail:      formatStalledDetail(mins),
		}
	}
	return observation{kind: obsQuiet}
}

type watchTarget struct {
	nodeID  string
	session string
}

func (wm *watchManager) reconcile() {
	wm.mu.Lock()
	var active []*nodev1.SessionWatch
	for _, w := range wm.watches {
		if w.Status == watchStatusWatching {
			active = append(active, proto.Clone(w).(*nodev1.SessionWatch))
		}
	}
	wm.mu.Unlock()
	if len(active) == 0 {
		return
	}

	now := wm.mgr.now()
	type snapResult struct {
		snap *watchSnapshot
		skip bool
	}
	snaps := make(map[string]snapResult)
	for _, w := range active {
		if _, seen := snaps[w.Session]; seen {
			continue
		}
		sess, err := wm.mgr.Get(w.Session)
		if err != nil {
			if connect.CodeOf(err) == connect.CodeNotFound {
				snaps[w.Session] = snapResult{snap: nil}
			} else {
				snaps[w.Session] = snapResult{skip: true}
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), watchViewTimeout)
		snap, err := sess.watchView(ctx)
		cancel()
		if err != nil {
			if errors.Is(err, errStopped) {
				snaps[w.Session] = snapResult{snap: nil}
			} else {
				snaps[w.Session] = snapResult{skip: true}
			}
			continue
		}
		snaps[w.Session] = snapResult{snap: snap}
	}

	type deliverable struct {
		watch          *nodev1.SessionWatch
		obs            observation
		title          string
		agent          string
		turnSeq        int64
		pendingPrompts []*nodev1.WatchPrompt
	}
	localID := wm.mgr.LocalNodeID()
	groups := make(map[watchTarget][]deliverable)
	var clearUndelivered []string

	for _, w := range active {
		sr := snaps[w.Session]
		if sr.skip {
			continue
		}
		obs := observe(sr.snap, w.ArmedTurn, stallAfter, now)
		if obs.kind == obsQuiet && strings.HasPrefix(w.Delivered, "needs_input:") {
			obs = observation{
				kind:        obsInputCleared,
				outcome:     nodev1.WatchOutcome_WATCH_OUTCOME_INPUT_CLEARED,
				fingerprint: "",
			}
		} else if obs.kind == obsQuiet || obs.fingerprint == w.Delivered {
			if w.UndeliveredSince != nil {
				clearUndelivered = append(clearUndelivered, w.Id)
			}
			continue
		}
		title, agent := w.Session, ""
		turnSeq := w.ArmedTurn
		var pendingPrompts []*nodev1.WatchPrompt
		if sr.snap != nil {
			title, agent, turnSeq = sr.snap.Title, sr.snap.Agent, sr.snap.TurnSeq
			if obs.kind == obsNeedsInput {
				pendingPrompts = toWatchPrompts(sr.snap.PendingPrompts)
			}
		}
		key := watchTarget{nodeID: normalizeTargetNode(w.NotifyNodeId, localID), session: w.NotifySession}
		groups[key] = append(groups[key], deliverable{
			watch:          w,
			obs:            obs,
			title:          title,
			agent:          agent,
			turnSeq:        turnSeq,
			pendingPrompts: pendingPrompts,
		})
	}

	if len(clearUndelivered) > 0 {
		wm.mu.Lock()
		ts := timestamppb.New(wm.mgr.now())
		for _, id := range clearUndelivered {
			if cur, ok := wm.watches[id]; ok && cur.Status == watchStatusWatching && cur.UndeliveredSince != nil {
				cur.UndeliveredSince = nil
				cur.UpdateTime = ts
				_ = wm.mgr.store.PutWatch(cur.Id, idOf(cur.Session), cur)
			}
		}
		wm.mu.Unlock()
	}

	for target, batch := range groups {
		sort.Slice(batch, func(i, j int) bool {
			return batch[i].watch.CreateTime.AsTime().Before(batch[j].watch.CreateTime.AsTime())
		})
		callbacks := make([]*nodev1.WatchCallback, 0, len(batch))
		for _, item := range batch {
			callbacks = append(callbacks, &nodev1.WatchCallback{
				NodeId:         localID,
				Session:        item.watch.Session,
				Title:          item.title,
				Agent:          item.agent,
				Outcome:        item.obs.outcome,
				Note:           item.watch.Note,
				Detail:         item.obs.detail,
				TurnSeq:        item.turnSeq,
				PendingPrompts: item.pendingPrompts,
			})
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var busy bool
		var err error
		if target.nodeID == "" {
			busy, err = wm.mgr.DeliverWatchNotice(ctx, target.session, callbacks)
		} else {
			busy, err = wm.mgr.deliverRemoteWatch(ctx, target.nodeID, target.session, callbacks)
		}
		cancel()

		if err == nil && !busy {
			wm.mu.Lock()
			ts := timestamppb.New(wm.mgr.now())
			for _, item := range batch {
				cur, ok := wm.watches[item.watch.Id]
				if !ok || cur.Status != watchStatusWatching || cur.ArmedTurn != item.watch.ArmedTurn {
					continue
				}
				if item.obs.kind == obsTerminal {
					delete(wm.watches, cur.Id)
					_ = wm.mgr.store.DeleteWatch(cur.Id)
					continue
				}
				cur.Delivered = item.obs.fingerprint
				cur.UndeliveredSince = nil
				cur.LastError = ""
				cur.UpdateTime = ts
				if perr := wm.mgr.store.PutWatch(cur.Id, idOf(cur.Session), cur); perr != nil {
					slog.Error("persist watch delivery", "watch", cur.Id, "err", perr)
				}
			}
			wm.mu.Unlock()
			continue
		}

		permanent := err != nil && (connect.CodeOf(err) == connect.CodeNotFound || connect.CodeOf(err) == connect.CodeInvalidArgument)
		wm.mu.Lock()
		now := wm.mgr.now()
		ts := timestamppb.New(now)
		for _, item := range batch {
			cur, ok := wm.watches[item.watch.Id]
			if !ok || cur.Status != watchStatusWatching {
				continue
			}
			justStarted := false
			if cur.UndeliveredSince == nil {
				cur.UndeliveredSince = ts
				justStarted = true
			}
			if permanent || now.Sub(cur.UndeliveredSince.AsTime()) > defaultDeliveryWindow {
				cur.Status = watchStatusUndeliverable
				if err != nil {
					cur.LastError = err.Error()
				} else {
					cur.LastError = l10n.T("The target session stayed busy past the delivery window")
				}
				cur.UpdateTime = ts
				_ = wm.mgr.store.PutWatch(cur.Id, idOf(cur.Session), cur)
			} else if justStarted {
				cur.UpdateTime = ts
				_ = wm.mgr.store.PutWatch(cur.Id, idOf(cur.Session), cur)
			}
		}
		wm.pruneUndeliverableLocked()
		wm.mu.Unlock()
	}
}

func (wm *watchManager) pruneUndeliverableLocked() {
	var dead []*nodev1.SessionWatch
	for _, w := range wm.watches {
		if w.Status == watchStatusUndeliverable {
			dead = append(dead, w)
		}
	}
	if len(dead) <= maxRetainedUndelivered {
		return
	}
	sort.Slice(dead, func(i, j int) bool {
		return dead[i].UpdateTime.AsTime().Before(dead[j].UpdateTime.AsTime())
	})
	for _, w := range dead[:len(dead)-maxRetainedUndelivered] {
		delete(wm.watches, w.Id)
		_ = wm.mgr.store.DeleteWatch(w.Id)
	}
}

func normalizeTargetNode(nodeID, localID string) string {
	if nodeID == "" || (localID != "" && nodeID == localID) {
		return ""
	}
	return nodeID
}

func sameTargetNode(a, b, localID string) bool {
	return normalizeTargetNode(a, localID) == normalizeTargetNode(b, localID)
}

func needsInputFingerprint(prompts []*nodev1.PendingQuestionSummary) string {
	itemIDs := make([]string, len(prompts))
	for i, p := range prompts {
		itemIDs[i] = p.ItemId
	}
	slices.Sort(itemIDs)
	return "needs_input:" + strings.Join(itemIDs, ",")
}

func formatNeedsInputDetail(prompts []*nodev1.PendingQuestionSummary) string {
	var b strings.Builder
	for _, p := range prompts {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = l10n.T("Pending request")
		}
		fmt.Fprintf(&b, "- %s (item=%s)", title, p.ItemId)
		if len(p.Options) > 0 {
			opts := make([]string, len(p.Options))
			for i, o := range p.Options {
				if o.Label != "" {
					opts[i] = fmt.Sprintf("%s (%s)", o.Id, o.Label)
				} else {
					opts[i] = o.Id
				}
			}
			fmt.Fprintf(&b, " | options: %s", strings.Join(opts, ", "))
		}
		for _, q := range p.Questions {
			fmt.Fprintf(&b, "\n  Q: %s", q.Question)
			if len(q.Choices) > 0 {
				choices := make([]string, len(q.Choices))
				for i, c := range q.Choices {
					choices[i] = c.Label
				}
				fmt.Fprintf(&b, " [%s]", strings.Join(choices, " / "))
			}
		}
		b.WriteByte('\n')
	}
	b.WriteString(l10n.T("This watch is still active; no need to watch again after answering."))
	return b.String()
}

func formatStalledDetail(mins int) string {
	return fmt.Sprintf(l10n.T("No progress for %d minutes. Use thread read to look, thread send to nudge, or thread cancel to interrupt; this watch is still active."), mins)
}

func terminalWatchOutcome(state nodev1.SessionState, last nodev1.TurnOutcome) nodev1.WatchOutcome {
	if state == nodev1.SessionState_SESSION_STATE_FAILED {
		return nodev1.WatchOutcome_WATCH_OUTCOME_FAILED
	}
	return turnOutcomeToWatch(last)
}

func terminalOutcome(sum *nodev1.ReadSessionSummaryResponse) nodev1.WatchOutcome {
	if sum.Session.State == nodev1.SessionState_SESSION_STATE_FAILED {
		return nodev1.WatchOutcome_WATCH_OUTCOME_FAILED
	}
	if len(sum.Turns) > 0 {
		return turnOutcomeToWatch(sum.Turns[len(sum.Turns)-1].Outcome)
	}
	return nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED
}

func turnOutcomeToWatch(o nodev1.TurnOutcome) nodev1.WatchOutcome {
	switch o {
	case nodev1.TurnOutcome_TURN_OUTCOME_FAILED:
		return nodev1.WatchOutcome_WATCH_OUTCOME_FAILED
	case nodev1.TurnOutcome_TURN_OUTCOME_INTERRUPTED:
		return nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED
	default:
		return nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED
	}
}

// FormatWatchNotice builds the prompt sent to a parent session when watched
// child sessions need input, appear stalled, or finish their turn.
func FormatWatchNotice(callbacks []*nodev1.WatchCallback) string {
	var b strings.Builder
	b.WriteString("[trizano watch] Read each watched session's result via \"$TRIZANO_CLI\" thread read <ref>, then continue:\n")
	for _, cb := range callbacks {
		ref := cb.Session
		if cb.NodeId != "" {
			ref = cb.NodeId + "/" + cb.Session
		}
		title := cb.Title
		if title == "" {
			title = ref
		}
		fmt.Fprintf(&b, "\n- [%s](trizano-session://%s): %s", title, ref, watchOutcomeLabel(cb.Outcome))
		if cb.Note != "" {
			fmt.Fprintf(&b, " (%s)", cb.Note)
		}
		if cb.Detail != "" {
			for _, line := range strings.Split(cb.Detail, "\n") {
				fmt.Fprintf(&b, "\n  %s", line)
			}
		}
	}
	return b.String()
}

func watchOutcomeLabel(o nodev1.WatchOutcome) string {
	switch o {
	case nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED:
		return "completed"
	case nodev1.WatchOutcome_WATCH_OUTCOME_FAILED:
		return "failed"
	case nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED:
		return "interrupted"
	case nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT:
		return "needs_input"
	case nodev1.WatchOutcome_WATCH_OUTCOME_TIMED_OUT:
		return "timed_out"
	case nodev1.WatchOutcome_WATCH_OUTCOME_STALLED:
		return "stalled"
	case nodev1.WatchOutcome_WATCH_OUTCOME_INPUT_CLEARED:
		return "input_cleared"
	default:
		return "completed"
	}
}

func toWatchPrompts(list []*nodev1.PendingQuestionSummary) []*nodev1.WatchPrompt {
	if len(list) == 0 {
		return nil
	}
	out := make([]*nodev1.WatchPrompt, 0, len(list))
	for _, pq := range list {
		out = append(out, &nodev1.WatchPrompt{
			ItemId:    pq.ItemId,
			Kind:      pq.Kind,
			Title:     pq.Title,
			Body:      pq.Body,
			Questions: pq.Questions,
			Options:   pq.Options,
		})
	}
	return out
}
