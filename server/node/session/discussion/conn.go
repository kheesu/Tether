package discussion

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"go.starlark.net/starlark"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/node/driver"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const defaultSynthesisGrace = 5 * time.Minute

// CreateParticipantSpec describes how the host node should create a bound
// participant child session.
type CreateParticipantSpec struct {
	Workspace         string
	RoomSession       string
	ParentHopCount    int32
	ParticipantID     string
	ParticipantName   string
	Agent             string
	Model             string
	Mode              string
	CanEdit           bool
	PresetTitle       string
	RoleLabel         string
	CustomInstruction string
}

// ParticipantSession is the created child session metadata returned by Backend.
type ParticipantSession struct {
	NodeID  string
	Session string
	Model   string
	Mode    string
}

// TurnResult holds the exact output and usage snapshot of a single armed turn.
type TurnResult struct {
	Text         string
	SessionError string
	Context      *nodev1.ContextUsage
	AutoDenied   int
}

// Backend abstracts participant session operations so the discussion engine
// schedules every participant uniformly via Send -> Watch(armed_turn).
type Backend interface {
	LocalNodeID() string
	SessionExists(ctx context.Context, nodeID, session string) bool
	CreateParticipant(ctx context.Context, spec CreateParticipantSpec) (ParticipantSession, error)
	Send(ctx context.Context, nodeID, session, text string, attachments []driver.Attachment) (turnSeq int64, err error)
	Watch(ctx context.Context, nodeID, session, notifySession string, armedTurn int64, note string) (watchID string, err error)
	Unwatch(ctx context.Context, nodeID, session, notifySession, watchID string) error
	ReadUsage(ctx context.Context, nodeID, session string) (*nodev1.ContextUsage, error)
	ReadTurnResult(ctx context.Context, nodeID, session string, turnSeq int64) (TurnResult, error)
	ReadPendingPrompts(ctx context.Context, nodeID, session string) ([]*nodev1.WatchPrompt, error)
	AnswerPrompt(ctx context.Context, nodeID, session, itemID, option, text string, answers []*nodev1.QuestionAnswer) error
	Interrupt(ctx context.Context, nodeID, session string) error
	WaitIdle(ctx context.Context, nodeID, session string, timeout time.Duration) error
}

type dispatchTrace struct {
	participantID string
	seenIDs       []string
	outputs       []OutputSpec
}

// Options configures a discussion Conn instance. Config must already carry a
// populated ModeSnapshot.
type Options struct {
	RoomSession     string
	RoomTitle       string
	Workspace       string
	ParentHopCount  int32
	Config          *nodev1.DiscussionConfig
	ExistingEntries []*nodev1.DiscussionEntry
	Backend         Backend
	Clock           func() time.Time
	SynthesisGrace  time.Duration

	onDispatch func(dispatchTrace)
	onFinish   func(stopReason string, err error, tree *runTree)
}

type transcriptRecord struct {
	seq         int64
	runID       string
	entry       *nodev1.DiscussionEntry
	outputKeys  []string
	typedFields map[string]any
}

type proxyPromptRef struct {
	proxyID        string
	participantID  string
	nodeID         string
	session        string
	childItemID    string
	readOnlyPlan   bool
	allowedOptions map[string]nodev1.PromptOptionKind
	item           *nodev1.Item
}

type userPromptRef struct {
	itemID  string
	options []string
	item    *nodev1.Item
}

type userAnswerEvent struct {
	itemID string
	answer askUserAnswer
}

type activeSpeaker struct {
	participant              *nodev1.DiscussionParticipant
	armedTurn                int64
	watchID                  string
	startedAt                time.Time
	baseInput                int64
	baseOutput               int64
	baseCacheR               int64
	baseCacheW               int64
	baseCost                 float64
	state                    string
	graphNodeID              string
	lastVisibleByParticipant map[string]string
}

type connCmdKind int

const (
	cmdSend connCmdKind = iota
	cmdSteer
	cmdInterrupt
)

type connCmd struct {
	kind  connCmdKind
	in    driver.Input
	reply chan error
}

type runState int

const (
	stateIdle runState = iota
	stateScript
	stateAwaiting
	stateWaitingUser
	stateStopping
)

type activeRun struct {
	id                  string
	userText            string
	attachments         []driver.Attachment
	startedAt           time.Time
	pausedWall          time.Duration
	waitUserItemID      string
	waitUserGraphNodeID string
	waitUserStarted     time.Time
	synthStartedAt      time.Time
	targetedIDs         map[string]bool
	singleDirect        bool
	summarizeOnly       bool
	stageName           string
	totalRounds         int
	finaleAsks          int
	askUserSeq          int
	effectiveMaxRounds  int
	maxWall             time.Duration
	maxCostUSD          float64
	stopReason          string
	progressItemID      string
	progress            *nodev1.DiscussionProgress
	tree                *runTree
	currentGroup        *treeGroup
	currentAsk          askRequest
	pendingSpeakers     []*nodev1.DiscussionParticipant
	active              map[string]*activeSpeaker // keyed by child session name
	roundEntries        []entrySnap
	pendingSteers       []string
	usage               driver.Usage
	failedInit          map[string]bool
	inFinale            bool
	stoppingForFinale   bool
	finaleTimeout       bool
	interrupted         bool
	abortErr            error
	scriptRunning       bool
	phaseCtx            context.Context
	phaseCancel         context.CancelFunc
	thread              *starlark.Thread
	pendingReply        chan scriptResp
}

// Conn implements driver.Conn, driver.Steerer, and driver.WatchReceiver for a
// discussion room session driven by a Starlark mode script.
type Conn struct {
	roomSession    string
	roomTitle      string
	workspace      string
	parentHopCount int32
	backend        Backend
	mode           *nodev1.DiscussionMode
	prog           *starlark.Program
	hasFinale      bool
	cfg            *nodev1.DiscussionConfig
	clock          func() time.Time
	synthGrace     time.Duration
	onDispatch     func(dispatchTrace)
	onFinish       func(stopReason string, err error, tree *runTree)

	ctx    context.Context
	cancel context.CancelFunc

	cmds         chan connCmd
	watchMu      sync.Mutex
	watchQueue   []*nodev1.WatchCallback
	watchNudge   chan struct{}
	proxyDoneCh  chan string
	userAnswerCh chan userAnswerEvent
	scriptReqCh  chan scriptReq
	scriptDoneCh chan scriptDone
	loopDone     chan struct{}
	closeOnce    sync.Once

	// Unbounded event queue feeding Events() so loop() never blocks on Session.run().
	evMu    sync.Mutex
	evQueue []driver.Event
	evNudge chan struct{}
	evClose chan struct{}
	events  chan driver.Event
	evDone  chan struct{}

	// Shared between loop() and Answer() for forwarding prompt answers without deadlocking.
	proxyMu      sync.Mutex
	proxyPrompts map[string]*proxyPromptRef
	userPrompt   *userPromptRef

	// Owned exclusively by loop().
	state      runState
	run        *activeRun
	transcript []transcriptRecord
	entrySeq   int64
}

var (
	_ driver.Conn          = (*Conn)(nil)
	_ driver.Steerer       = (*Conn)(nil)
	_ driver.WatchReceiver = (*Conn)(nil)
)

// NewConn constructs and starts a discussion room Conn.
func NewConn(opts Options) (*Conn, error) {
	cfg := proto.Clone(opts.Config).(*nodev1.DiscussionConfig)
	mode := cfg.ModeSnapshot
	clk := opts.Clock
	if clk == nil {
		clk = time.Now
	}
	synthGrace := opts.SynthesisGrace
	if synthGrace <= 0 {
		synthGrace = defaultSynthesisGrace
	}

	prog, hasFinale, err := compileModeScript(mode.Script, mode.ScriptSource)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	c := &Conn{
		roomSession:    opts.RoomSession,
		roomTitle:      opts.RoomTitle,
		workspace:      opts.Workspace,
		parentHopCount: opts.ParentHopCount,
		backend:        opts.Backend,
		mode:           mode,
		prog:           prog,
		hasFinale:      hasFinale,
		cfg:            cfg,
		clock:          clk,
		synthGrace:     synthGrace,
		onDispatch:     opts.onDispatch,
		onFinish:       opts.onFinish,
		ctx:            ctx,
		cancel:         cancel,
		cmds:           make(chan connCmd, 16),
		watchNudge:     make(chan struct{}, 1),
		proxyDoneCh:    make(chan string, 16),
		userAnswerCh:   make(chan userAnswerEvent, 4),
		scriptReqCh:    make(chan scriptReq),
		scriptDoneCh:   make(chan scriptDone, 1),
		loopDone:       make(chan struct{}),
		evNudge:        make(chan struct{}, 1),
		evClose:        make(chan struct{}),
		events:         make(chan driver.Event, 32),
		evDone:         make(chan struct{}),
		proxyPrompts:   make(map[string]*proxyPromptRef),
		state:          stateIdle,
	}

	// Restore entry sequence and history from persisted timeline entries.
	// Pre-#5 entries have empty EntryId; derive deterministic e<seq> in memory.
	for _, e := range opts.ExistingEntries {
		c.entrySeq++
		cp := proto.Clone(e).(*nodev1.DiscussionEntry)
		if cp.EntryId == "" {
			cp.EntryId = fmt.Sprintf("e%d", c.entrySeq)
		}
		typed := make(map[string]any, len(cp.Fields))
		for k, v := range cp.Fields {
			typed[k] = v
		}
		c.transcript = append(c.transcript, transcriptRecord{
			seq:         c.entrySeq,
			entry:       cp,
			typedFields: typed,
		})
	}
	for _, p := range c.cfg.Participants {
		if p.LastSeenRev > c.entrySeq {
			c.entrySeq = p.LastSeenRev
		}
		// Migrate pre-#5 delta cursor to seen_entry_ids in memory.
		if len(p.SeenEntryIds) == 0 && p.LastSeenRev > 0 {
			for _, rec := range c.transcript {
				if rec.seq <= p.LastSeenRev && rec.entry.ParticipantId != p.Id {
					p.SeenEntryIds = append(p.SeenEntryIds, rec.entry.EntryId)
				}
			}
		}
	}

	go c.pumpEvents()
	go c.loop()

	c.emit(driver.Commands{List: []*nodev1.SlashCommand{
		{
			Name:        "summarize",
			Description: l10n.T("End the discussion now and have the chair write the summary"),
		},
	}})

	return c, nil
}

func (c *Conn) Events() <-chan driver.Event { return c.events }
func (c *Conn) Err() error                  { return nil }

func (c *Conn) Send(in driver.Input) error {
	select {
	case c.cmds <- connCmd{kind: cmdSend, in: in}:
		return nil
	case <-c.ctx.Done():
		return errors.New(l10n.T("The discussion room is closed"))
	}
}

func (c *Conn) Steer(in driver.Input) error {
	reply := make(chan error, 1)
	select {
	case c.cmds <- connCmd{kind: cmdSteer, in: in, reply: reply}:
	case <-c.ctx.Done():
		return driver.ErrSteerQueue
	}
	select {
	case err := <-reply:
		return err
	case <-c.ctx.Done():
		return driver.ErrSteerQueue
	}
}

func (c *Conn) Interrupt() error {
	select {
	case c.cmds <- connCmd{kind: cmdInterrupt}:
		return nil
	case <-c.ctx.Done():
		return nil
	}
}

func (c *Conn) Apply(_ driver.Settings) <-chan error {
	ch := make(chan error, 1)
	ch <- connect.NewError(connect.CodeInvalidArgument, l10n.T("Discussion rooms can't change model or mode"))
	return ch
}

// DeliverWatch implements driver.WatchReceiver. It enqueues callbacks without
// blocking Session.run() and returns busy=false immediately.
func (c *Conn) DeliverWatch(callbacks []*nodev1.WatchCallback) bool {
	if len(callbacks) == 0 {
		return false
	}
	c.watchMu.Lock()
	for _, cb := range callbacks {
		c.watchQueue = append(c.watchQueue, proto.Clone(cb).(*nodev1.WatchCallback))
	}
	c.watchMu.Unlock()
	select {
	case c.watchNudge <- struct{}{}:
	default:
	}
	return false
}

// Answer settles either an ask_user prompt owned by the room or a proxied
// participant child prompt.
func (c *Conn) Answer(prompt *nodev1.Item, option string, text string) error {
	c.proxyMu.Lock()
	if c.userPrompt != nil && c.userPrompt.itemID == prompt.Id {
		up := c.userPrompt
		c.userPrompt = nil
		c.proxyMu.Unlock()
		ans := extractUserPromptAnswer(up.options, prompt.GetPrompt(), option, text)
		select {
		case c.userAnswerCh <- userAnswerEvent{itemID: prompt.Id, answer: ans}:
		case <-c.ctx.Done():
		}
		return nil
	}
	ref, ok := c.proxyPrompts[prompt.Id]
	c.proxyMu.Unlock()
	if !ok {
		return driver.ErrPromptNotPending
	}

	if ref.readOnlyPlan {
		kind, known := ref.allowedOptions[option]
		if !known || kind == nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE || kind == nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS {
			return connect.NewError(connect.CodeFailedPrecondition, l10n.T("A read-only discussion room can't carry out a plan and leave read-only mode; deny it or give feedback"))
		}
	}

	var answers []*nodev1.QuestionAnswer
	if p := prompt.GetPrompt(); p != nil && len(p.Questions) > 0 {
		for _, q := range p.Questions {
			answers = append(answers, &nodev1.QuestionAnswer{Answer: q.Answer})
		}
	}

	ansCtx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	if err := c.backend.AnswerPrompt(ansCtx, ref.nodeID, ref.session, ref.childItemID, option, text, answers); err != nil {
		if connect.CodeOf(err) == connect.CodeFailedPrecondition || connect.CodeOf(err) == connect.CodeNotFound {
			c.removeProxy(prompt.Id)
			return driver.ErrPromptNotPending
		}
		return err
	}
	c.removeProxy(prompt.Id)
	select {
	case c.proxyDoneCh <- ref.session:
	default:
	}
	return nil
}

func extractUserPromptAnswer(options []string, p *nodev1.Prompt, option, text string) askUserAnswer {
	for _, o := range p.GetOptions() {
		if o.Id == option && o.Kind == nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY {
			return askUserAnswer{text: strings.TrimSpace(text)}
		}
	}
	var raw string
	if len(p.GetQuestions()) > 0 && len(p.Questions[0].Answer) > 0 {
		raw = strings.TrimSpace(p.Questions[0].Answer[0])
	}
	if raw == "" {
		raw = strings.TrimSpace(text)
	}
	for _, opt := range options {
		if raw == opt {
			return askUserAnswer{choice: opt, text: opt}
		}
	}
	return askUserAnswer{text: raw}
}

func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		<-c.loopDone
		close(c.evClose)
		<-c.evDone
	})
	return nil
}

func (c *Conn) emit(ev driver.Event) {
	c.evMu.Lock()
	c.evQueue = append(c.evQueue, ev)
	c.evMu.Unlock()
	select {
	case c.evNudge <- struct{}{}:
	default:
	}
}

func (c *Conn) pumpEvents() {
	defer close(c.evDone)
	defer close(c.events)
	for {
		c.evMu.Lock()
		if len(c.evQueue) == 0 {
			c.evMu.Unlock()
			select {
			case <-c.evNudge:
				continue
			case <-c.evClose:
				return
			}
		}
		ev := c.evQueue[0]
		c.evQueue[0] = nil
		c.evQueue = c.evQueue[1:]
		c.evMu.Unlock()
		select {
		case c.events <- ev:
		case <-c.evClose:
			return
		}
	}
}

func (c *Conn) popWatchCallbacks() []*nodev1.WatchCallback {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if len(c.watchQueue) == 0 {
		return nil
	}
	out := c.watchQueue
	c.watchQueue = nil
	return out
}

func (c *Conn) loop() {
	defer close(c.loopDone)
	for {
		var wallTimer *time.Timer
		var wallExpired <-chan time.Time
		if c.state == stateAwaiting {
			if c.run.inFinale {
				rem := max(0, c.synthGrace-c.clock().Sub(c.run.synthStartedAt))
				wallTimer = time.NewTimer(rem)
				wallExpired = wallTimer.C
			} else if c.run.maxWall > 0 {
				elapsed := c.clock().Sub(c.run.startedAt) - c.run.pausedWall
				rem := max(0, c.run.maxWall-elapsed)
				wallTimer = time.NewTimer(rem)
				wallExpired = wallTimer.C
			}
		}

		select {
		case <-c.ctx.Done():
			stopTimer(wallTimer)
			if c.run != nil {
				if err := c.cancelActiveSpeakers(false, false); err != nil {
					slog.Warn("discussion shutdown cleanup", "room", c.roomSession, "err", err)
				}
				c.cancelUserPrompt()
				if c.run.scriptRunning {
					c.cancelScript("closed")
					<-c.scriptDoneCh
				}
			}
			return

		case cmd := <-c.cmds:
			stopTimer(wallTimer)
			c.handleCmd(cmd)

		case req := <-c.scriptReqCh:
			stopTimer(wallTimer)
			c.handleScriptReq(req)

		case done := <-c.scriptDoneCh:
			stopTimer(wallTimer)
			c.handleScriptDone(done)

		case ans := <-c.userAnswerCh:
			stopTimer(wallTimer)
			c.handleUserAnswer(ans)

		case <-c.watchNudge:
			stopTimer(wallTimer)
			for _, cb := range c.popWatchCallbacks() {
				c.handleWatchCallback(cb)
			}

		case childSession := <-c.proxyDoneCh:
			stopTimer(wallTimer)
			c.refreshParticipantStateAfterAnswer(childSession)

		case <-wallExpired:
			stopTimer(wallTimer)
			c.handleWallTimeout()
		}
	}
}

func stopTimer(t *time.Timer) {
	if t != nil {
		t.Stop()
	}
}

func (c *Conn) handleCmd(cmd connCmd) {
	switch cmd.kind {
	case cmdSend:
		c.startRun(cmd.in)
	case cmdSteer:
		cmd.reply <- c.handleSteer(cmd.in)
	case cmdInterrupt:
		c.handleInterrupt()
	}
}

func isSummarizeCommand(text string) bool {
	s := strings.ToLower(strings.TrimSpace(text))
	return s == "/summarize" || s == "/synthesize" || strings.HasPrefix(s, "/summarize ") || strings.HasPrefix(s, "/synthesize ")
}

func (c *Conn) startRun(in driver.Input) {
	run := &activeRun{
		id:                 ids.New(),
		userText:           strings.TrimSpace(in.Text),
		attachments:        in.Attachments,
		startedAt:          c.clock(),
		effectiveMaxRounds: int(c.cfg.MaxRounds),
		maxWall:            time.Duration(c.cfg.MaxWallSeconds) * time.Second,
		maxCostUSD:         c.cfg.MaxCostUsd,
		active:             make(map[string]*activeSpeaker),
		failedInit:         make(map[string]bool),
	}
	if run.effectiveMaxRounds == 0 {
		run.effectiveMaxRounds = int(c.mode.GetDefaults().GetMaxRounds())
	}

	if isSummarizeCommand(in.Text) {
		if len(c.transcript) == 0 {
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, l10n.T("This discussion room has no messages to summarize yet"))
			c.emit(driver.TurnEnded{})
			return
		}
		if !c.hasFinale {
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, l10n.T("This discussion mode defines no summary stage (finale)"))
			c.emit(driver.TurnEnded{})
			return
		}
		c.run = run
		run.summarizeOnly = true
		run.stopReason = l10n.T("The user asked for an immediate summary")
		if !c.prepareParticipants([]*nodev1.DiscussionParticipant{c.chairParticipant()}) {
			c.finishRun(errors.New(l10n.T("Couldn't start the chair participant")))
			return
		}
		run.tree = newRunTree(run.id, l10n.T("Summarize now"))
		c.emitGraph()
		c.startScriptPhase(phaseFinale)
		return
	}

	if mentioned := ParseMentions(in.Text, c.cfg.Participants); len(mentioned) > 0 {
		run.targetedIDs = make(map[string]bool, len(mentioned))
		for _, id := range mentioned {
			run.targetedIDs[id] = true
		}
		if len(mentioned) == 1 {
			run.singleDirect = true
			c.run = run
			if !c.prepareParticipants(c.runParticipants(run)) {
				c.finishRun(errors.New(l10n.T("The addressed participant is unavailable")))
				return
			}
			run.stageName = l10n.T("Direct reply")
			c.dispatchAsk(askRequest{
				speakerIDs: mentioned,
				prompt:     l10n.T("The user is asking you directly. Using the discussion so far, give a clear, well-founded answer."),
				see:        seeNew,
				parallel:   false,
			})
			return
		}
	}

	c.run = run
	if !c.prepareParticipants(c.runParticipants(run)) {
		c.finishRun(errors.New(l10n.T("Every participant's child session failed to start")))
		return
	}
	run.tree = newRunTree(run.id, run.userText)
	c.emitGraph()
	c.startScriptPhase(phaseRun)
}

func (c *Conn) startScriptPhase(phase scriptPhase) {
	run := c.run
	if phase == phaseFinale {
		chair := c.chairParticipant()
		if run.failedInit[chair.Id] || chair.Session == "" {
			c.finishRun(fmt.Errorf(l10n.T("Chair %s failed to start, so no summary can be written"), chair.Name))
			return
		}
		run.inFinale = true
		run.stoppingForFinale = false
		run.synthStartedAt = c.clock()
	}
	run.phaseCtx, run.phaseCancel = context.WithCancel(c.ctx)
	run.thread = &starlark.Thread{Name: c.mode.Id}
	run.scriptRunning = true
	c.state = stateScript
	go runScriptPhase(run.phaseCtx, run.thread, phase, c.prog, c.scriptReqCh, c.scriptDoneCh)
}

func (c *Conn) cancelScript(reason string) {
	c.run.phaseCancel()
	c.run.thread.Cancel(reason)
}

func (c *Conn) stopRunForFinale() {
	run := c.run
	run.stoppingForFinale = true
	run.pendingReply = nil
	c.state = stateStopping
	if !run.scriptRunning {
		c.finishRun(nil)
		return
	}
	c.cancelScript("finale")
}

func (c *Conn) abortRun(err error) {
	run := c.run
	run.abortErr = err
	run.pendingReply = nil
	c.state = stateStopping
	if run.scriptRunning {
		c.cancelScript("abort")
		return
	}
	c.finishRun(err)
}

func (c *Conn) handleScriptReq(req scriptReq) {
	run := c.run
	if run.phaseCtx.Err() != nil {
		req.reply <- scriptResp{err: errScriptCanceled}
		return
	}

	switch req.kind {
	case reqReadState:
		req.reply <- scriptResp{state: c.snapshotScriptState()}

	case reqStage:
		run.stageName = req.text
		run.tree.enterStage(req.text)
		c.emitGraph()
		req.reply <- scriptResp{}

	case reqSay:
		c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_INFO, req.text)
		req.reply <- scriptResp{}

	case reqLink:
		run.tree.addCrossEdge(req.link.fromEntryID, req.link.toEntryID, req.link.label, req.link.kind)
		c.emitGraph()
		req.reply <- scriptResp{}

	case reqMark:
		run.tree.markEntry(req.mark.entryID, req.mark.state)
		c.emitGraph()
		req.reply <- scriptResp{}

	case reqAsk:
		run.pendingReply = req.reply
		c.dispatchAsk(req.ask)

	case reqAskUser:
		run.pendingReply = req.reply
		c.dispatchAskUser(req.askUser)
	}
}

func (c *Conn) handleScriptDone(done scriptDone) {
	run := c.run
	run.scriptRunning = false
	run.phaseCancel()

	if run.interrupted {
		c.finishRun(nil)
		return
	}
	if run.abortErr != nil {
		c.finishRun(run.abortErr)
		return
	}

	if done.phase == phaseRun {
		if run.stoppingForFinale {
			if c.hasFinale {
				c.startScriptPhase(phaseFinale)
				return
			}
			c.finishRun(nil)
			return
		}
		if done.err != nil {
			c.finishRun(done.err)
			return
		}
		if c.hasFinale {
			if run.stopReason == "" {
				run.stopReason = l10n.T("The discussion flow is complete")
			}
			c.startScriptPhase(phaseFinale)
			return
		}
		c.finishRun(nil)
		return
	}

	if run.finaleTimeout {
		c.finishRun(errors.New(l10n.T("The chair's summary went past the grace period limit")))
		return
	}
	c.finishRun(done.err)
}

func (c *Conn) snapshotScriptState() scriptStateSnap {
	run := c.run
	var entries []entrySnap
	for _, rec := range c.transcript {
		if rec.runID == run.id || run.summarizeOnly {
			entries = append(entries, c.recordToSnap(rec))
		}
	}
	var participants []*nodev1.DiscussionParticipant
	for _, p := range c.runParticipants(run) {
		if !run.failedInit[p.Id] && p.Session != "" {
			participants = append(participants, proto.Clone(p).(*nodev1.DiscussionParticipant))
		}
	}
	elapsed := int((c.clock().Sub(run.startedAt) - run.pausedWall).Seconds())
	return scriptStateSnap{
		topic:        run.userText,
		participants: participants,
		chair:        proto.Clone(c.chairParticipant()).(*nodev1.DiscussionParticipant),
		entries:      entries,
		rounds:       run.totalRounds,
		cost:         run.usage.CostUSD,
		elapsed:      elapsed,
		maxRounds:    run.effectiveMaxRounds,
		maxWallSec:   int(run.maxWall.Seconds()),
		maxCostUSD:   run.maxCostUSD,
		steers:       slices.Clone(run.pendingSteers),
	}
}

func (c *Conn) recordToSnap(rec transcriptRecord) entrySnap {
	return entrySnap{
		id:          rec.entry.EntryId,
		participant: proto.Clone(c.participantByID(rec.entry.ParticipantId)).(*nodev1.DiscussionParticipant),
		stage:       rec.entry.StageName,
		text:        rec.entry.Text,
		outputKeys:  rec.outputKeys,
		typedFields: rec.typedFields,
	}
}

func (c *Conn) participantByID(id string) *nodev1.DiscussionParticipant {
	for _, p := range c.cfg.Participants {
		if p.Id == id {
			return p
		}
	}
	return &nodev1.DiscussionParticipant{Id: id}
}

func (c *Conn) runParticipants(run *activeRun) []*nodev1.DiscussionParticipant {
	if len(run.targetedIDs) == 0 {
		return c.cfg.Participants
	}
	var out []*nodev1.DiscussionParticipant
	for _, p := range c.cfg.Participants {
		if run.targetedIDs[p.Id] || (!run.singleDirect && p.Id == c.chairParticipant().Id) {
			out = append(out, p)
		}
	}
	return out
}

func (c *Conn) chairParticipant() *nodev1.DiscussionParticipant {
	for _, p := range c.cfg.Participants {
		if p.Id == c.cfg.ChairParticipantId {
			return p
		}
	}
	panic(fmt.Sprintf("discussion config invariant violated: chair %q not in participants", c.cfg.ChairParticipantId))
}

func (c *Conn) prepareParticipants(list []*nodev1.DiscussionParticipant) bool {
	var changedAny bool
	var okCount int
	for _, p := range list {
		if p.Session != "" && c.backend.SessionExists(c.ctx, p.NodeId, p.Session) {
			okCount++
			continue
		}
		roleSpec, _ := ModeRole(c.mode, p.Role)
		ws := cmp.Or(p.Workspace, c.workspace)
		ps, err := c.backend.CreateParticipant(c.ctx, CreateParticipantSpec{
			Workspace:         ws,
			RoomSession:       c.roomSession,
			ParentHopCount:    c.parentHopCount,
			ParticipantID:     p.Id,
			ParticipantName:   p.Name,
			Agent:             p.Agent,
			Model:             p.Model,
			Mode:              p.Mode,
			CanEdit:           roleSpec.GetCanEdit(),
			PresetTitle:       c.mode.Title,
			RoleLabel:         roleSpec.GetLabel(),
			CustomInstruction: p.CustomInstruction,
		})
		if err != nil {
			c.run.failedInit[p.Id] = true
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Participant %s failed to start: %v"), p.Name, err))
			continue
		}
		p.NodeId = ps.NodeID
		p.Session = ps.Session
		// Fresh or recreated child session has seen none of the room's prior entries.
		p.LastSeenRev = 0
		p.SeenEntryIds = nil
		if p.Model == "" && ps.Model != "" {
			p.Model = ps.Model
		}
		if p.Mode == "" && ps.Mode != "" {
			p.Mode = ps.Mode
		}
		changedAny = true
		okCount++
	}
	if changedAny {
		c.emit(driver.DiscussionConfigUpdate{Config: proto.Clone(c.cfg).(*nodev1.DiscussionConfig)})
	}
	return okCount > 0
}

func (c *Conn) dispatchAsk(req askRequest) {
	run := c.run
	var speakers []*nodev1.DiscussionParticipant
	for _, id := range req.speakerIDs {
		p := c.participantByID(id)
		if run.failedInit[p.Id] || p.Session == "" {
			continue
		}
		speakers = append(speakers, p)
	}
	if len(speakers) == 0 {
		reply := run.pendingReply
		run.pendingReply = nil
		c.state = stateScript
		reply <- scriptResp{}
		return
	}

	run.active = make(map[string]*activeSpeaker, len(speakers))
	run.roundEntries = nil
	run.currentAsk = req
	run.pendingSpeakers = nil

	var roundNum int32
	if run.inFinale {
		run.finaleAsks++
		roundNum = int32(run.totalRounds + run.finaleAsks)
		run.progressItemID = fmt.Sprintf("dprog-%s-synth-%d", run.id, run.finaleAsks)
	} else {
		run.totalRounds++
		roundNum = int32(run.totalRounds)
		run.progressItemID = fmt.Sprintf("dprog-%s-r%d", run.id, run.totalRounds)
	}

	batch := speakers
	if !req.parallel && len(speakers) > 1 {
		batch = speakers[:1]
		run.pendingSpeakers = speakers[1:]
	}

	prog := &nodev1.DiscussionProgress{
		Round:     roundNum,
		PhaseName: run.stageName,
	}
	for i, p := range speakers {
		state := "running"
		if !req.parallel && i > 0 {
			state = "waiting"
		}
		prog.Participants = append(prog.Participants, &nodev1.ParticipantProgress{
			ParticipantId:   p.Id,
			ParticipantName: p.Name,
			Agent:           p.Agent,
			NodeId:          p.NodeId,
			Session:         p.Session,
			State:           state,
		})
	}
	run.progress = prog
	c.emitProgress()
	if run.tree != nil {
		run.currentGroup = run.tree.openGroup(cmp.Or(run.stageName, c.mode.Title), req.group, roundNum)
	}

	c.dispatchSpeakerBatch(req, batch)
}

func (c *Conn) dispatchSpeakerBatch(req askRequest, batch []*nodev1.DiscussionParticipant) {
	run := c.run
	// Freeze the visible entry watermark BEFORE dispatching so parallel speakers
	// in this batch cannot see each other's responses.
	dispatchMaxSeq := c.entrySeq
	steers := run.pendingSteers
	run.pendingSteers = nil

	var cursorChanged bool
	var sendAttachments []driver.Attachment
	if run.totalRounds == 1 && !run.inFinale {
		sendAttachments = run.attachments
	}

	for _, p := range batch {
		c.setProgressState(p.Id, "running")
		roleSpec, _ := ModeRole(c.mode, p.Role)
		roleLabel := cmp.Or(roleSpec.GetLabel(), p.Role)
		base, uerr := c.backend.ReadUsage(c.ctx, p.NodeId, p.Session)
		if uerr != nil {
			c.setProgressState(p.Id, "failed")
			if run.tree != nil {
				run.tree.addEntry(run.currentGroup, p, roleLabel, "failed")
			}
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Couldn't read %s's usage baseline: %v"), p.Name, uerr))
			continue
		}

		visible := c.visibleEntriesFor(req, p, dispatchMaxSeq)
		if c.onDispatch != nil {
			seenIDs := make([]string, len(visible))
			for i, rec := range visible {
				seenIDs[i] = rec.entry.EntryId
			}
			c.onDispatch(dispatchTrace{
				participantID: p.Id,
				seenIDs:       seenIDs,
				outputs:       req.outputs,
			})
		}
		prompt := c.buildPrompt(req, p, visible, steers)
		turnSeq, err := c.backend.Send(c.ctx, p.NodeId, p.Session, prompt, sendAttachments)
		if err != nil {
			c.setProgressState(p.Id, "failed")
			if run.tree != nil {
				run.tree.addEntry(run.currentGroup, p, roleLabel, "failed")
			}
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Couldn't dispatch to %s: %v"), p.Name, err))
			continue
		}
		watchID, werr := c.backend.Watch(c.ctx, p.NodeId, p.Session, c.roomSession, turnSeq, fmt.Sprintf("discussion:%s:%s", p.Id, run.stageName))
		if werr != nil {
			if ierr := c.backend.Interrupt(c.ctx, p.NodeId, p.Session); ierr != nil {
				slog.Warn("interrupt after watch failure", "session", p.Session, "err", ierr)
			}
			c.setProgressState(p.Id, "failed")
			if run.tree != nil {
				run.tree.addEntry(run.currentGroup, p, roleLabel, "failed")
			}
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Couldn't subscribe to %s: %v"), p.Name, werr))
			continue
		}

		// Record newly seen entry ids only after BOTH Send and Watch succeeded.
		if req.see != seeNone && len(visible) > 0 {
			if markSeenEntries(p, visible) {
				cursorChanged = true
			}
		}

		var graphNodeID string
		var lastVisible map[string]string
		if run.tree != nil {
			graphNodeID = run.tree.addEntry(run.currentGroup, p, roleLabel, "active").id
			if len(visible) > 0 {
				lastVisible = make(map[string]string, len(visible))
				for _, rec := range visible {
					lastVisible[rec.entry.ParticipantId] = rec.entry.EntryId
				}
			}
		}

		sp := &activeSpeaker{
			participant:              p,
			armedTurn:                turnSeq,
			watchID:                  watchID,
			startedAt:                c.clock(),
			state:                    "running",
			graphNodeID:              graphNodeID,
			lastVisibleByParticipant: lastVisible,
		}
		if base != nil {
			sp.baseInput = base.TotalInputTokens
			sp.baseOutput = base.TotalOutputTokens
			sp.baseCacheR = base.CacheReadTokens
			sp.baseCacheW = base.CacheWriteTokens
			sp.baseCost = base.CostUsd
		}
		run.active[p.Session] = sp
	}

	if cursorChanged {
		c.emit(driver.DiscussionConfigUpdate{Config: proto.Clone(c.cfg).(*nodev1.DiscussionConfig)})
	}
	c.emitProgress()
	c.emitGraph()

	if len(run.active) == 0 {
		c.advanceAfterBatch()
		return
	}
	c.state = stateAwaiting
}

func (c *Conn) visibleEntriesFor(req askRequest, p *nodev1.DiscussionParticipant, maxSeq int64) []transcriptRecord {
	run := c.run
	switch req.see {
	case seeNew:
		seen := make(map[string]bool, len(p.SeenEntryIds))
		for _, id := range p.SeenEntryIds {
			seen[id] = true
		}
		var out []transcriptRecord
		for _, rec := range c.transcript {
			if rec.seq <= maxSeq && rec.entry.ParticipantId != p.Id && !seen[rec.entry.EntryId] {
				out = append(out, rec)
			}
		}
		return out
	case seeAll:
		var out []transcriptRecord
		for _, rec := range c.transcript {
			if rec.seq <= maxSeq && (rec.runID == run.id || run.summarizeOnly) {
				out = append(out, rec)
			}
		}
		return out
	case seeExplicit, seePerParticipant:
		ids := req.explicitIDs
		if req.see == seePerParticipant {
			ids = req.perParticipant[p.Id]
		}
		if len(ids) == 0 {
			return nil
		}
		want := make(map[string]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}
		var out []transcriptRecord
		for _, rec := range c.transcript {
			if rec.seq <= maxSeq && rec.entry.ParticipantId != p.Id && want[rec.entry.EntryId] {
				out = append(out, rec)
			}
		}
		return out
	}
	return nil
}

func markSeenEntries(p *nodev1.DiscussionParticipant, shown []transcriptRecord) bool {
	seen := make(map[string]bool, len(p.SeenEntryIds))
	for _, id := range p.SeenEntryIds {
		seen[id] = true
	}
	var changed bool
	for _, rec := range shown {
		if rec.entry.ParticipantId == p.Id {
			continue
		}
		if !seen[rec.entry.EntryId] {
			seen[rec.entry.EntryId] = true
			p.SeenEntryIds = append(p.SeenEntryIds, rec.entry.EntryId)
			changed = true
		}
	}
	return changed
}

func (c *Conn) advanceAfterBatch() {
	run := c.run
	if len(run.pendingSpeakers) > 0 {
		next := run.pendingSpeakers[0]
		run.pendingSpeakers = run.pendingSpeakers[1:]
		c.dispatchSpeakerBatch(run.currentAsk, []*nodev1.DiscussionParticipant{next})
		return
	}

	if run.singleDirect {
		if len(run.roundEntries) == 0 {
			c.finishRun(errors.New(l10n.T("Every participant failed this round; the discussion stopped")))
			return
		}
		c.finishRun(nil)
		return
	}

	if len(run.roundEntries) == 0 {
		err := errors.New(l10n.T("Every participant failed this round; the discussion stopped"))
		if run.inFinale {
			err = errors.New(l10n.T("Couldn't dispatch the chair's summary"))
		}
		reply := run.pendingReply
		run.pendingReply = nil
		c.state = stateScript
		reply <- scriptResp{err: err}
		return
	}

	if !run.inFinale {
		elapsed := c.clock().Sub(run.startedAt) - run.pausedWall
		if run.maxWall > 0 && elapsed >= run.maxWall {
			run.stopReason = l10n.T("Hit the time limit")
			c.stopRunForFinale()
			return
		}
		if run.maxCostUSD > 0 && run.usage.CostUSD >= run.maxCostUSD {
			run.stopReason = fmt.Sprintf(l10n.T("Hit the cost limit ($%.4f)"), run.maxCostUSD)
			c.stopRunForFinale()
			return
		}
		if run.effectiveMaxRounds > 0 && run.totalRounds >= run.effectiveMaxRounds {
			run.stopReason = fmt.Sprintf(l10n.T("Hit the round limit (%d rounds)"), run.effectiveMaxRounds)
			c.stopRunForFinale()
			return
		}
	}

	ordered := orderEntriesBySpeakers(run.roundEntries, run.currentAsk.speakerIDs)
	reply := run.pendingReply
	run.pendingReply = nil
	c.state = stateScript
	reply <- scriptResp{entries: ordered}
}

func orderEntriesBySpeakers(entries []entrySnap, speakerIDs []string) []entrySnap {
	byID := make(map[string]entrySnap, len(entries))
	for _, e := range entries {
		byID[e.participant.Id] = e
	}
	out := make([]entrySnap, 0, len(entries))
	for _, id := range speakerIDs {
		if e, ok := byID[id]; ok {
			out = append(out, e)
		}
	}
	return out
}

func (c *Conn) dispatchAskUser(req askUserRequest) {
	run := c.run
	run.askUserSeq++
	itemID := fmt.Sprintf("askuser-%s-%d", run.id, run.askUserSeq)

	choices := make([]*nodev1.PromptChoice, len(req.options))
	for i, opt := range req.options {
		choices[i] = &nodev1.PromptChoice{Label: opt}
	}
	it := &nodev1.Item{
		Id: itemID,
		Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
			Kind:  nodev1.PromptKind_PROMPT_KIND_QUESTION,
			State: nodev1.PromptState_PROMPT_STATE_PENDING,
			Title: l10n.T("Moderator's question"),
			Body:  req.question,
			Questions: []*nodev1.PromptQuestion{{
				Question: req.question,
				Choices:  choices,
			}},
			Options: []*nodev1.PromptOption{
				{Id: "allow", Label: l10n.T("Submit answer"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
				{Id: "deny", Label: l10n.T("Skip"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			},
		}},
	}

	c.proxyMu.Lock()
	c.userPrompt = &userPromptRef{
		itemID:  itemID,
		options: slices.Clone(req.options),
		item:    proto.Clone(it).(*nodev1.Item),
	}
	c.proxyMu.Unlock()

	run.waitUserItemID = itemID
	run.waitUserGraphNodeID = run.tree.addAskUser(cmp.Or(run.stageName, c.mode.Title), req.question, itemID).id
	run.waitUserStarted = c.clock()
	c.state = stateWaitingUser
	c.emit(driver.Upsert{Item: it})
	c.emitGraph()
}

func (c *Conn) handleUserAnswer(ev userAnswerEvent) {
	if c.state != stateWaitingUser || ev.itemID != c.run.waitUserItemID {
		return
	}
	d := c.clock().Sub(c.run.waitUserStarted)
	c.run.pausedWall += d
	if c.run.inFinale {
		c.run.synthStartedAt = c.run.synthStartedAt.Add(d)
	}
	c.run.tree.settleAskUser(c.run.waitUserGraphNodeID, cmp.Or(ev.answer.choice, ev.answer.text))
	c.run.waitUserGraphNodeID = ""
	c.emitGraph()
	reply := c.run.pendingReply
	c.run.pendingReply = nil
	c.state = stateScript
	reply <- scriptResp{answer: ev.answer}
}

func (c *Conn) cancelUserPrompt() {
	c.proxyMu.Lock()
	up := c.userPrompt
	c.userPrompt = nil
	c.proxyMu.Unlock()
	if up == nil {
		return
	}
	if c.run != nil && c.run.tree != nil && c.run.waitUserGraphNodeID != "" {
		c.run.tree.failNode(c.run.waitUserGraphNodeID)
		c.run.waitUserGraphNodeID = ""
		c.emitGraph()
	}
	cp := proto.Clone(up.item).(*nodev1.Item)
	cp.GetPrompt().State = nodev1.PromptState_PROMPT_STATE_CANCELED
	c.emit(driver.Upsert{Item: cp})
}

func (c *Conn) handleWatchCallback(cb *nodev1.WatchCallback) {
	if c.state != stateAwaiting {
		return
	}
	sp, ok := c.run.active[cb.Session]
	if !ok {
		return
	}
	if cb.TurnSeq > 0 && cb.TurnSeq < sp.armedTurn {
		return
	}
	p := sp.participant

	switch cb.Outcome {
	case nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT:
		sp.state = "needs_input"
		c.setProgressState(p.Id, "needs_input")
		c.emitProgress()
		c.syncPendingPrompts(sp, cb.PendingPrompts)

	case nodev1.WatchOutcome_WATCH_OUTCOME_INPUT_CLEARED:
		c.cancelProxiesForSession(p.Session)
		if sp.state == "needs_input" {
			sp.state = "running"
			c.setProgressState(p.Id, "running")
			c.emitProgress()
		}

	case nodev1.WatchOutcome_WATCH_OUTCOME_STALLED:
		sp.state = "stalled"
		c.setProgressState(p.Id, "stalled")
		c.emitProgress()
		detail := strings.TrimSpace(cb.Detail)
		if detail == "" {
			detail = l10n.T("No progress for over 15 minutes")
		}
		c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Participant %s may be stuck: %s"), p.Name, detail))

	case nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED,
		nodev1.WatchOutcome_WATCH_OUTCOME_FAILED,
		nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED:
		c.cancelProxiesForSession(p.Session)
		delete(c.run.active, cb.Session)

		res, err := c.backend.ReadTurnResult(c.ctx, p.NodeId, p.Session, sp.armedTurn)
		if err == nil {
			c.accumulateUsage(sp, res.Context)
			if res.AutoDenied > 0 {
				c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_INFO, fmt.Sprintf(l10n.T("Blocked write/restricted actions from %s (%d of them); see the child session for details"), p.Name, res.AutoDenied))
			}
		}

		durMs := max(0, c.clock().Sub(sp.startedAt).Milliseconds())
		if cb.Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED && err == nil && strings.TrimSpace(res.Text) != "" {
			snap := c.recordEntry(sp, res.Text, durMs)
			c.setProgressState(p.Id, "done")
			c.run.roundEntries = append(c.run.roundEntries, snap)
		} else {
			c.setProgressState(p.Id, "failed")
			if c.run.tree != nil {
				c.run.tree.failNode(sp.graphNodeID)
			}
			reason := cb.Outcome.String()
			if err != nil {
				reason = err.Error()
			} else if res.SessionError != "" {
				reason = res.SessionError
			} else if cb.Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
				reason = l10n.T("Empty reply")
			}
			c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Participant %s didn't finish this round (%s)"), p.Name, reason))
		}
		c.emitProgress()
		c.emitGraph()

		if len(c.run.active) == 0 {
			c.advanceAfterBatch()
		}
	}
}

func (c *Conn) recordEntry(sp *activeSpeaker, rawText string, durMs int64) entrySnap {
	p := sp.participant
	run := c.run
	var kind nodev1.DiscussionEntryKind
	var roundNum int32
	switch {
	case run.inFinale:
		kind = nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS
		roundNum = int32(run.totalRounds + run.finaleAsks)
	case run.currentAsk.see == seeNone:
		kind = nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_BLIND
		roundNum = int32(run.totalRounds)
	default:
		kind = nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_CROSS_EXAMINE
		roundNum = int32(run.totalRounds)
	}

	parsed := ParseOutputs(rawText, run.currentAsk.outputs)
	body := parsed.Body
	if run.inFinale && strings.TrimSpace(body) == "" {
		body = strings.TrimSpace(rawText)
	}
	status := parsed.Status

	c.entrySeq++
	entryID := fmt.Sprintf("e%d", c.entrySeq)

	entry := &nodev1.DiscussionEntry{
		ParticipantId:   p.Id,
		ParticipantName: p.Name,
		Agent:           p.Agent,
		Model:           p.Model,
		Role:            p.Role,
		NodeId:          p.NodeId,
		Session:         p.Session,
		Round:           roundNum,
		Kind:            kind,
		Text:            strings.ToValidUTF8(body, "\uFFFD"),
		Stance:          strings.ToValidUTF8(parsed.Stance, "\uFFFD"),
		Confidence:      parsed.Confidence,
		Status:          status,
		DurationMs:      durMs,
		EntryId:         entryID,
		StageName:       run.stageName,
		Fields:          parsed.Fields,
	}

	outKeys := make([]string, len(run.currentAsk.outputs))
	for i, s := range run.currentAsk.outputs {
		outKeys[i] = s.Key
	}
	rec := transcriptRecord{
		seq:         c.entrySeq,
		runID:       run.id,
		entry:       proto.Clone(entry).(*nodev1.DiscussionEntry),
		outputKeys:  outKeys,
		typedFields: parsed.Typed,
	}
	c.transcript = append(c.transcript, rec)

	itemID := fmt.Sprintf("dentry-%s-%d-%s", run.id, c.entrySeq, p.Id)
	if run.tree != nil {
		roleSpec, _ := ModeRole(c.mode, p.Role)
		roleLabel := cmp.Or(roleSpec.GetLabel(), p.Role)
		run.tree.settleEntry(sp.graphNodeID, entryID, itemID, formatEntryGraphSubtitle(roleLabel, entry))
		for _, targetID := range ParseMentions(entry.Text, c.cfg.Participants) {
			if targetID == p.Id {
				continue
			}
			if targetEntryID, ok := sp.lastVisibleByParticipant[targetID]; ok {
				run.tree.addCrossEdge(entryID, targetEntryID, "", "reply")
			}
		}
	}
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id:   itemID,
		Body: &nodev1.Item_Discussion{Discussion: entry},
	}})
	return c.recordToSnap(rec)
}

func (c *Conn) handleSteer(in driver.Input) error {
	if c.run == nil {
		return driver.ErrSteerQueue
	}
	if isSummarizeCommand(in.Text) {
		if c.run.inFinale || !c.hasFinale || c.run.singleDirect || c.state == stateStopping {
			return connect.NewError(connect.CodeFailedPrecondition, l10n.T("The discussion is already summarizing or doesn't support summaries"))
		}
		c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_INFO, l10n.T("Got the summarize-now instruction; the chair is summarizing the discussion so far…"))
		if err := c.cancelActiveSpeakers(true, true); err != nil {
			c.abortRun(fmt.Errorf(l10n.T("Couldn't interrupt the current round to summarize: %w"), err))
			return nil
		}
		c.cancelUserPrompt()
		c.run.stopReason = l10n.T("The user asked for an immediate summary")
		c.stopRunForFinale()
		return nil
	}
	s := strings.TrimSpace(in.Text)
	if s == "" {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The interjection can't be empty"))
	}
	if c.run.inFinale || c.run.singleDirect || c.state == stateStopping {
		return driver.ErrSteerQueue
	}
	if len(c.run.pendingSpeakers) == 0 && c.run.effectiveMaxRounds > 0 && c.run.totalRounds >= c.run.effectiveMaxRounds {
		return driver.ErrSteerQueue
	}
	c.run.pendingSteers = append(c.run.pendingSteers, s)
	return nil
}

func (c *Conn) handleInterrupt() {
	if c.run == nil {
		return
	}
	c.run.interrupted = true
	c.run.pendingReply = nil
	c.state = stateStopping
	if err := c.cancelActiveSpeakers(true, true); err != nil {
		c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Error interrupting some participants: %v"), err))
	}
	c.cancelUserPrompt()
	if c.run.scriptRunning {
		c.cancelScript("interrupted")
		return
	}
	c.finishRun(nil)
}

func (c *Conn) handleWallTimeout() {
	if c.state != stateAwaiting {
		return
	}
	if c.run.inFinale {
		if err := c.cancelActiveSpeakers(true, true); err != nil {
			slog.Warn("cancel chair after synthesis timeout", "room", c.roomSession, "err", err)
		}
		c.run.finaleTimeout = true
		c.run.pendingReply = nil
		c.state = stateStopping
		c.cancelScript("finale_timeout")
		return
	}
	msg := l10n.T("The discussion hit its time limit; stopping this round and moving to the chair's summary")
	if c.run.singleDirect || !c.hasFinale {
		msg = l10n.T("The discussion hit its time limit; this round was stopped")
	}
	c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, msg)
	if err := c.cancelActiveSpeakers(true, true); err != nil {
		c.abortRun(fmt.Errorf(l10n.T("Couldn't interrupt participants after the discussion timed out: %w"), err))
		return
	}
	c.run.stopReason = l10n.T("Hit the time limit")
	c.stopRunForFinale()
}

func (c *Conn) cancelActiveSpeakers(markProgress bool, waitIdle bool) error {
	cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var canceled []*activeSpeaker
	var errs []error
	for sessName, sp := range c.run.active {
		if err := c.backend.Unwatch(cancelCtx, sp.participant.NodeId, sessName, c.roomSession, sp.watchID); err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			errs = append(errs, fmt.Errorf(l10n.T("Unsubscribing %s: %w"), sp.participant.Name, err))
		}
		if err := c.backend.Interrupt(cancelCtx, sp.participant.NodeId, sessName); err != nil &&
			connect.CodeOf(err) != connect.CodeFailedPrecondition && connect.CodeOf(err) != connect.CodeNotFound {
			errs = append(errs, fmt.Errorf(l10n.T("Interrupting %s: %w"), sp.participant.Name, err))
		}
		c.cancelProxiesForSession(sessName)
		if markProgress {
			c.setProgressState(sp.participant.Id, "skipped")
		}
		if c.run.tree != nil {
			c.run.tree.failNode(sp.graphNodeID)
		}
		canceled = append(canceled, sp)
		delete(c.run.active, sessName)
	}
	if markProgress {
		c.emitProgress()
	}
	if len(canceled) > 0 {
		c.emitGraph()
	}
	if waitIdle {
		for _, sp := range canceled {
			if err := c.backend.WaitIdle(cancelCtx, sp.participant.NodeId, sp.participant.Session, 5*time.Second); err != nil {
				errs = append(errs, fmt.Errorf(l10n.T("Waiting for %s to stop: %w"), sp.participant.Name, err))
				continue
			}
			if after, err := c.backend.ReadUsage(cancelCtx, sp.participant.NodeId, sp.participant.Session); err == nil {
				c.accumulateUsage(sp, after)
			}
		}
	}
	return errors.Join(errs...)
}

func (c *Conn) finishRun(err error) {
	var usage driver.Usage
	var unconsumed []string
	var stopReason string
	var tree *runTree
	if c.run != nil {
		usage = c.run.usage
		stopReason = c.run.stopReason
		if !c.run.interrupted && len(c.run.pendingSteers) > 0 {
			unconsumed = c.run.pendingSteers
		}
		tree = c.run.tree
	}
	c.cancelAllProxies()
	c.cancelUserPrompt()
	if tree != nil {
		tree.finish()
		c.emitGraph()
	}
	if c.onFinish != nil {
		c.onFinish(stopReason, err, tree)
	}
	c.run = nil
	c.state = stateIdle
	c.emit(driver.TurnEnded{Err: err, Usage: usage, UnconsumedSteers: unconsumed})
}

func (c *Conn) syncPendingPrompts(sp *activeSpeaker, prompts []*nodev1.WatchPrompt) {
	p := sp.participant
	if len(prompts) == 0 {
		var err error
		prompts, err = c.backend.ReadPendingPrompts(c.ctx, p.NodeId, p.Session)
		if err != nil {
			c.failActiveSpeaker(sp, fmt.Sprintf(l10n.T("Couldn't read pending approval requests: %v"), err))
			return
		}
	}

	liveIDs := make(map[string]bool, len(prompts))
	for _, pq := range prompts {
		liveIDs[pq.ItemId] = true
	}

	var stale []*proxyPromptRef
	c.proxyMu.Lock()
	for id, ref := range c.proxyPrompts {
		if ref.session == p.Session && !liveIDs[ref.childItemID] {
			stale = append(stale, ref)
			delete(c.proxyPrompts, id)
		}
	}
	c.proxyMu.Unlock()
	for _, ref := range stale {
		cp := proto.Clone(ref.item).(*nodev1.Item)
		cp.GetPrompt().State = nodev1.PromptState_PROMPT_STATE_CANCELED
		c.emit(driver.Upsert{Item: cp})
	}

	roleSpec, _ := ModeRole(c.mode, p.Role)
	for _, pq := range prompts {
		proxyID := fmt.Sprintf("proxy-%s-%s", p.Id, pq.ItemId)
		c.proxyMu.Lock()
		_, exists := c.proxyPrompts[proxyID]
		c.proxyMu.Unlock()
		if exists {
			continue
		}

		kind := pq.Kind
		if kind == nodev1.PromptKind_PROMPT_KIND_UNSPECIFIED {
			if len(pq.Questions) > 0 {
				kind = nodev1.PromptKind_PROMPT_KIND_QUESTION
			} else {
				kind = nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL
			}
		}

		readOnlyPlan := kind == nodev1.PromptKind_PROMPT_KIND_PLAN && !roleSpec.GetCanEdit()
		title := strings.TrimSpace(pq.Title)
		if title == "" {
			title = l10n.T("Awaiting confirmation")
		}
		if readOnlyPlan {
			title += l10n.T(" (read-only discussion room: can't carry out plans)")
		}

		allowedOpts := make(map[string]nodev1.PromptOptionKind, len(pq.Options))
		var opts []*nodev1.PromptOption
		for _, o := range pq.Options {
			if readOnlyPlan && (o.Kind == nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE || o.Kind == nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ALWAYS) {
				continue
			}
			cp := proto.Clone(o).(*nodev1.PromptOption)
			opts = append(opts, cp)
			allowedOpts[cp.Id] = cp.Kind
		}
		if readOnlyPlan && len(opts) == 0 {
			deny := &nodev1.PromptOption{
				Id:    "deny",
				Label: l10n.T("Deny (stay read-only)"),
				Kind:  nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY,
			}
			opts = append(opts, deny)
			allowedOpts[deny.Id] = deny.Kind
		}

		qs := make([]*nodev1.PromptQuestion, len(pq.Questions))
		for i, q := range pq.Questions {
			qs[i] = proto.Clone(q).(*nodev1.PromptQuestion)
		}

		it := &nodev1.Item{
			Id: proxyID,
			Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
				Kind:      kind,
				State:     nodev1.PromptState_PROMPT_STATE_PENDING,
				Title:     fmt.Sprintf("[%s] %s", p.Name, title),
				Body:      pq.Body,
				Options:   opts,
				Questions: qs,
			}},
		}
		c.proxyMu.Lock()
		c.proxyPrompts[proxyID] = &proxyPromptRef{
			proxyID:        proxyID,
			participantID:  p.Id,
			nodeID:         p.NodeId,
			session:        p.Session,
			childItemID:    pq.ItemId,
			readOnlyPlan:   readOnlyPlan,
			allowedOptions: allowedOpts,
			item:           proto.Clone(it).(*nodev1.Item),
		}
		c.proxyMu.Unlock()
		c.emit(driver.Upsert{Item: it})
	}
}

func (c *Conn) failActiveSpeaker(sp *activeSpeaker, reason string) {
	p := sp.participant
	cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.backend.Unwatch(cancelCtx, p.NodeId, p.Session, c.roomSession, sp.watchID); err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		slog.Warn("unwatch failed speaker", "session", p.Session, "err", err)
	}
	if err := c.backend.Interrupt(cancelCtx, p.NodeId, p.Session); err != nil &&
		connect.CodeOf(err) != connect.CodeFailedPrecondition && connect.CodeOf(err) != connect.CodeNotFound {
		slog.Warn("interrupt failed speaker", "session", p.Session, "err", err)
	}
	c.cancelProxiesForSession(p.Session)
	delete(c.run.active, p.Session)
	c.setProgressState(p.Id, "failed")
	if c.run.tree != nil {
		c.run.tree.failNode(sp.graphNodeID)
	}
	c.emitNotice(nodev1.NoticeLevel_NOTICE_LEVEL_WARNING, fmt.Sprintf(l10n.T("Participant %s didn't finish this round (%s)"), p.Name, reason))
	c.emitProgress()
	c.emitGraph()
	if len(c.run.active) == 0 {
		c.advanceAfterBatch()
	}
}

func (c *Conn) removeProxy(proxyID string) {
	c.proxyMu.Lock()
	delete(c.proxyPrompts, proxyID)
	c.proxyMu.Unlock()
}

func (c *Conn) cancelProxiesForSession(childSession string) {
	var canceled []*proxyPromptRef
	c.proxyMu.Lock()
	for id, ref := range c.proxyPrompts {
		if ref.session == childSession {
			canceled = append(canceled, ref)
			delete(c.proxyPrompts, id)
		}
	}
	c.proxyMu.Unlock()
	for _, ref := range canceled {
		cp := proto.Clone(ref.item).(*nodev1.Item)
		cp.GetPrompt().State = nodev1.PromptState_PROMPT_STATE_CANCELED
		c.emit(driver.Upsert{Item: cp})
	}
}

func (c *Conn) cancelAllProxies() {
	var canceled []*proxyPromptRef
	c.proxyMu.Lock()
	for id, ref := range c.proxyPrompts {
		canceled = append(canceled, ref)
		delete(c.proxyPrompts, id)
	}
	c.proxyMu.Unlock()
	for _, ref := range canceled {
		cp := proto.Clone(ref.item).(*nodev1.Item)
		cp.GetPrompt().State = nodev1.PromptState_PROMPT_STATE_CANCELED
		c.emit(driver.Upsert{Item: cp})
	}
}

func (c *Conn) refreshParticipantStateAfterAnswer(childSession string) {
	if c.state != stateAwaiting {
		return
	}
	sp, ok := c.run.active[childSession]
	if !ok {
		return
	}
	c.proxyMu.Lock()
	stillPending := false
	for _, ref := range c.proxyPrompts {
		if ref.session == childSession {
			stillPending = true
			break
		}
	}
	c.proxyMu.Unlock()
	if !stillPending && sp.state == "needs_input" {
		sp.state = "running"
		c.setProgressState(sp.participant.Id, "running")
		c.emitProgress()
	}
}

func (c *Conn) accumulateUsage(sp *activeSpeaker, after *nodev1.ContextUsage) {
	if after == nil {
		return
	}
	if d := after.TotalInputTokens - sp.baseInput; d > 0 {
		c.run.usage.InputTokens += d
	}
	if d := after.TotalOutputTokens - sp.baseOutput; d > 0 {
		c.run.usage.OutputTokens += d
	}
	if d := after.CacheReadTokens - sp.baseCacheR; d > 0 {
		c.run.usage.CacheReadTokens += d
	}
	if d := after.CacheWriteTokens - sp.baseCacheW; d > 0 {
		c.run.usage.CacheWriteTokens += d
	}
	if d := after.CostUsd - sp.baseCost; d > 0 {
		c.run.usage.CostUSD += d
	}
}

func (c *Conn) setProgressState(participantID, state string) {
	if c.run.progress == nil {
		return
	}
	for _, pp := range c.run.progress.Participants {
		if pp.ParticipantId == participantID {
			pp.State = state
			return
		}
	}
}

func (c *Conn) emitProgress() {
	if c.run.progress == nil {
		return
	}
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id:   c.run.progressItemID,
		Body: &nodev1.Item_DiscussionProgress{DiscussionProgress: proto.Clone(c.run.progress).(*nodev1.DiscussionProgress)},
	}})
}

func (c *Conn) emitGraph() {
	if c.run == nil || c.run.tree == nil {
		return
	}
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id:   "dgraph-" + c.run.id,
		Body: &nodev1.Item_DiscussionGraph{DiscussionGraph: layoutTree(c.run.tree)},
	}})
}

func (c *Conn) emitNotice(level nodev1.NoticeLevel, text string) {
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id:   "notice-" + ids.New(),
		Body: &nodev1.Item_Notice{Notice: &nodev1.Notice{Level: level, Text: text}},
	}})
}

// buildPrompt constructs the bounded XML <discussion_context> prompt for one
// participant in the current ask. Attribute names (preset, round, phase, role,
// participant) remain stable for compatibility with tests and transcripts.
func (c *Conn) buildPrompt(req askRequest, p *nodev1.DiscussionParticipant, visible []transcriptRecord, steers []string) string {
	run := c.run
	roleSpec, _ := ModeRole(c.mode, p.Role)
	roleLabel := cmp.Or(roleSpec.GetLabel(), p.Role)
	roundNum := run.totalRounds
	if run.inFinale {
		roundNum = run.totalRounds + run.finaleAsks
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<discussion_context preset=%q round=%q phase=%q role=%q participant=%q>\n",
		c.mode.Id, fmt.Sprintf("%d", roundNum), run.stageName, roleLabel, p.Name)
	b.WriteString(l10n.T("Rules:\n"))
	ruleIdx := 1
	if !roleSpec.GetCanEdit() {
		fmt.Fprintf(&b, l10n.T("%d. This discussion is read-only analysis: don't modify, create or delete workspace files.\n"), ruleIdx)
		ruleIdx++
	}
	if roleSpec.GetPrompt() != "" {
		fmt.Fprintf(&b, l10n.T("%d. Your role: %s\n"), ruleIdx, roleSpec.GetPrompt())
		ruleIdx++
	}
	if p.CustomInstruction != "" {
		fmt.Fprintf(&b, l10n.T("%d. Additional instructions: %s\n"), ruleIdx, p.CustomInstruction)
	}
	if run.inFinale && run.stopReason != "" {
		fmt.Fprintf(&b, l10n.T("Reason for wrapping up: %s\n"), run.stopReason)
	}
	formatOutputsPrompt(&b, req.outputs)
	b.WriteString("</discussion_context>\n\n")

	if run.userText != "" && !isSummarizeCommand(run.userText) {
		fmt.Fprintf(&b, l10n.T("Topic:\n%s\n"), run.userText)
	}

	if len(visible) > 0 {
		if req.see == seeAll {
			b.WriteString(l10n.T("\nFull discussion record:\n"))
		} else {
			b.WriteString(l10n.T("\nOther participants' latest messages:\n"))
		}
		for _, rec := range visible {
			writeTranscriptEntry(&b, rec.entry)
		}
	}

	if len(steers) > 0 {
		b.WriteString(l10n.T("\nUser interjections added by the moderator:\n"))
		for _, s := range steers {
			fmt.Fprintf(&b, "- %s\n", s)
		}
	}

	if strings.TrimSpace(req.prompt) != "" {
		fmt.Fprintf(&b, l10n.T("\nStage requirements:\n%s\n"), strings.TrimSpace(req.prompt))
	}

	return strings.TrimSpace(b.String())
}

func writeTranscriptEntry(b *strings.Builder, e *nodev1.DiscussionEntry) {
	fmt.Fprintf(b, l10n.T("\n--- [%s | round %d"), e.ParticipantName, e.Round)
	if e.Stance != "" {
		fmt.Fprintf(b, l10n.T(" | position: %s"), e.Stance)
	}
	if e.Confidence != "" {
		fmt.Fprintf(b, l10n.T(" | confidence: %s"), e.Confidence)
	}
	b.WriteString("] ---\n")
	b.WriteString(strings.TrimSpace(e.Text))
	b.WriteByte('\n')
}
