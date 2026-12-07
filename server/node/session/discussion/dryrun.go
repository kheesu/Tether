package discussion

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

var dryRunDefaultAgents = []string{"claude", "codex", "opencode", "copilot"}

// dryRunTextValues gives text outputs a few distinct values so stance-based
// convergence varies with the seed.
var dryRunTextValues = []string{l10n.T("View A"), l10n.T("View B"), l10n.T("View C")}

// DryRunOptions configures an offline scripted mode dry-run.
type DryRunOptions struct {
	Participants []string // agent ids; auto-populated from role minCount when empty
	Seed         int64
	Topic        string
}

// DryRunSpeaker records one participant turn during a dry-run batch.
type DryRunSpeaker struct {
	ParticipantID string
	Agent         string
	Role          string
	EntryID       string
	SeenIDs       []string
	Fields        map[string]string
}

// DryRunBatch records one stage/round batch executed during a dry-run.
type DryRunBatch struct {
	Stage    string
	Round    int32
	InFinale bool
	Speakers []DryRunSpeaker
}

// DryRunStep is one chronological event in the dry-run trace (either a batch,
// an ask_user interaction, or a room.say notice).
type DryRunStep struct {
	Batch    *DryRunBatch
	Question string
	Options  []string
	Answer   string
	Notice   string
}

// DryRunResult summarizes a completed dry-run.
type DryRunResult struct {
	ModeID       string
	ModeTitle    string
	Seed         int64
	Participants []*nodev1.DiscussionParticipant
	ChairID      string
	Budget       *nodev1.DiscussionBudget
	Steps        []DryRunStep
	Graph        *nodev1.DiscussionGraph
	TreeASCII    string
	EndReason    string
	Err          error
}

// Format renders the dry-run trajectory as plain text for humans and agents.
func (r *DryRunResult) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, l10n.T("Mode: %s (%s)  seed: %d\n"), r.ModeID, r.ModeTitle, r.Seed)

	parts := make([]string, len(r.Participants))
	for i, p := range r.Participants {
		role := p.Role
		if p.Id == r.ChairID {
			role += l10n.T(", chair")
		}
		parts[i] = fmt.Sprintf("%s=%s(%s)", p.Id, p.Agent, role)
	}
	fmt.Fprintf(&b, l10n.T("Participants: %s\n"), strings.Join(parts, ", "))
	fmt.Fprintf(&b, l10n.T("Budget: max_rounds=%d, max_wall_seconds=%d, max_cost_usd=%.2f\n"),
		r.Budget.GetMaxRounds(), r.Budget.GetMaxWallSeconds(), r.Budget.GetMaxCostUsd())

	for _, step := range r.Steps {
		switch {
		case step.Batch != nil:
			batch := step.Batch
			tag := fmt.Sprintf(l10n.T("Round %d"), batch.Round)
			if batch.InFinale {
				tag = l10n.T("Wrap-up")
			}
			fmt.Fprintf(&b, l10n.T("\n[stage] %s (%s)\n"), batch.Stage, tag)
			for _, sp := range batch.Speakers {
				seen := l10n.T("(none)")
				if len(sp.SeenIDs) > 0 {
					seen = strings.Join(sp.SeenIDs, ", ")
				}
				fmt.Fprintf(&b, l10n.T("  - %s (%s/%s) -> %s | sees: %s"),
					sp.ParticipantID, sp.Agent, sp.Role, sp.EntryID, seen)
				if len(sp.Fields) > 0 {
					keys := make([]string, 0, len(sp.Fields))
					for k := range sp.Fields {
						keys = append(keys, k)
					}
					slices.Sort(keys)
					kvs := make([]string, len(keys))
					for i, k := range keys {
						kvs[i] = k + "=" + sp.Fields[k]
					}
					fmt.Fprintf(&b, l10n.T(" | fields: %s"), strings.Join(kvs, ", "))
				}
				b.WriteByte('\n')
			}
		case step.Question != "":
			if len(step.Options) > 0 {
				fmt.Fprintf(&b, l10n.T("\n[question] %s | options: [%s] -> chose: %s\n"),
					step.Question, strings.Join(step.Options, ", "), step.Answer)
			} else {
				fmt.Fprintf(&b, l10n.T("\n[question] %s -> answered: %s\n"), step.Question, step.Answer)
			}
		case step.Notice != "":
			fmt.Fprintf(&b, l10n.T("\n[notice] %s\n"), step.Notice)
		}
	}

	fmt.Fprintf(&b, l10n.T("\nEnd reason: %s\n"), r.EndReason)
	if r.Err != nil {
		fmt.Fprintf(&b, "%s\n", r.Err.Error())
	}
	if r.TreeASCII != "" {
		b.WriteString(l10n.T("\nDiscussion tree:\n"))
		b.WriteString(r.TreeASCII)
	}
	return b.String()
}

// DryRun executes mode locally through the real Conn engine with a deterministic
// zero-token fake backend and returns the recorded trajectory.
func DryRun(mode *nodev1.DiscussionMode, opts DryRunOptions) (*DryRunResult, error) {
	rawParticipants := buildDryRunParticipants(mode, opts.Participants)
	cfg, err := NormalizeAndValidateConfig(
		&nodev1.DiscussionConfig{
			Preset:       mode.Id,
			Participants: rawParticipants,
		},
		mode,
		"dryrun",
		func(agentID string) (string, error) { return agentID, nil },
	)
	if err != nil {
		return nil, err
	}
	return DryRunConfig(cfg, opts.Seed, opts.Topic)
}

// DryRunConfig executes an already-normalized DiscussionConfig (with a
// populated ModeSnapshot) through the real Conn engine with fake participants.
func DryRunConfig(cfg *nodev1.DiscussionConfig, seed int64, topic string) (*DryRunResult, error) {
	mode := cfg.ModeSnapshot
	backend := newDryRunBackend(seed)
	var (
		traceMu    sync.Mutex
		seenQueues = make(map[string][][]string)
		stopReason string
		runErr     error
		finalTree  *runTree
	)

	conn, err := NewConn(Options{
		RoomSession: "sessions/dryrun",
		RoomTitle:   mode.Title,
		Workspace:   "workspaces/dryrun",
		Config:      cfg,
		Backend:     backend,
		onDispatch: func(dt dispatchTrace) {
			traceMu.Lock()
			seenQueues[dt.participantID] = append(seenQueues[dt.participantID], dt.seenIDs)
			traceMu.Unlock()
			backend.setPendingOutputs(dt.participantID, dt.outputs)
		},
		onFinish: func(reason string, ferr error, tree *runTree) {
			traceMu.Lock()
			stopReason = reason
			runErr = ferr
			finalTree = tree
			traceMu.Unlock()
		},
	})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	backend.setConn(conn)

	topic = strings.TrimSpace(topic)
	if topic == "" {
		topic = l10n.T("dry-run test topic")
	}
	if err := conn.Send(driver.Input{Text: topic}); err != nil {
		return nil, err
	}

	var steps []DryRunStep
	for ev := range conn.Events() {
		switch e := ev.(type) {
		case driver.Upsert:
			if entry := e.Item.GetDiscussion(); entry != nil {
				traceMu.Lock()
				var seen []string
				if q := seenQueues[entry.ParticipantId]; len(q) > 0 {
					seen = q[0]
					seenQueues[entry.ParticipantId] = q[1:]
				}
				traceMu.Unlock()

				inFinale := entry.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS
				sp := DryRunSpeaker{
					ParticipantID: entry.ParticipantId,
					Agent:         entry.Agent,
					Role:          entry.Role,
					EntryID:       entry.EntryId,
					SeenIDs:       seen,
					Fields:        entry.Fields,
				}
				if n := len(steps); n > 0 && steps[n-1].Batch != nil &&
					steps[n-1].Batch.Stage == entry.StageName &&
					steps[n-1].Batch.Round == entry.Round &&
					steps[n-1].Batch.InFinale == inFinale {
					steps[n-1].Batch.Speakers = append(steps[n-1].Batch.Speakers, sp)
				} else {
					steps = append(steps, DryRunStep{
						Batch: &DryRunBatch{
							Stage:    entry.StageName,
							Round:    entry.Round,
							InFinale: inFinale,
							Speakers: []DryRunSpeaker{sp},
						},
					})
				}
			} else if p := e.Item.GetPrompt(); p != nil && p.State == nodev1.PromptState_PROMPT_STATE_PENDING {
				var question string
				var options []string
				if len(p.Questions) > 0 {
					question = p.Questions[0].Question
					for _, ch := range p.Questions[0].Choices {
						options = append(options, ch.Label)
					}
				}
				ans := l10n.T("placeholder answer")
				if len(options) > 0 {
					ans = options[0]
				}
				cp := proto.Clone(e.Item).(*nodev1.Item)
				if len(cp.GetPrompt().GetQuestions()) > 0 {
					cp.GetPrompt().Questions[0].Answer = []string{ans}
				}
				if err := conn.Answer(cp, "allow", ans); err != nil {
					return nil, err
				}
				steps = append(steps, DryRunStep{
					Question: question,
					Options:  options,
					Answer:   ans,
				})
			} else if n := e.Item.GetNotice(); n != nil {
				steps = append(steps, DryRunStep{Notice: n.Text})
			}
		case driver.TurnEnded:
			traceMu.Lock()
			reason := stopReason
			ferr := runErr
			tree := finalTree
			traceMu.Unlock()
			if ferr == nil {
				ferr = e.Err
			}
			if ferr != nil {
				reason = l10n.T("error")
			} else if reason == "" {
				reason = l10n.T("finished normally")
			}
			var treeASCII string
			var graph *nodev1.DiscussionGraph
			if tree != nil {
				treeASCII = renderASCIITree(tree)
				graph = layoutTree(tree)
			}
			return &DryRunResult{
				ModeID:       mode.Id,
				ModeTitle:    mode.Title,
				Seed:         seed,
				Participants: cfg.Participants,
				ChairID:      cfg.ChairParticipantId,
				Budget: &nodev1.DiscussionBudget{
					MaxRounds:      cfg.MaxRounds,
					MaxWallSeconds: cfg.MaxWallSeconds,
					MaxCostUsd:     cfg.MaxCostUsd,
				},
				Steps:     steps,
				Graph:     graph,
				TreeASCII: treeASCII,
				EndReason: reason,
				Err:       ferr,
			}, nil
		}
	}
	return nil, fmt.Errorf("dry-run event stream closed unexpectedly")
}

func buildDryRunParticipants(mode *nodev1.DiscussionMode, agents []string) []*nodev1.DiscussionParticipant {
	if len(agents) > 0 {
		out := make([]*nodev1.DiscussionParticipant, len(agents))
		for i, a := range agents {
			out[i] = &nodev1.DiscussionParticipant{Agent: strings.TrimSpace(a)}
		}
		return out
	}
	var sumMin int
	for _, r := range mode.Roles {
		sumMin += int(r.MinCount)
	}
	n := max(2, sumMin)
	out := make([]*nodev1.DiscussionParticipant, n)
	for i := range n {
		out[i] = &nodev1.DiscussionParticipant{
			Agent: dryRunDefaultAgents[i%len(dryRunDefaultAgents)],
		}
	}
	return out
}

type dryRunBackend struct {
	mu             sync.Mutex
	conn           *Conn
	rng            *rand.Rand
	nextSession    int
	sessions       map[string]string           // session -> participantID
	pendingOutputs map[string][]OutputSpec     // participantID -> outputs for next Send
	turnSeq        map[string]int64            // session -> latest turnSeq
	results        map[string]map[int64]string // session -> turnSeq -> raw reply
}

func newDryRunBackend(seed int64) *dryRunBackend {
	return &dryRunBackend{
		rng:            rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15)),
		sessions:       make(map[string]string),
		pendingOutputs: make(map[string][]OutputSpec),
		turnSeq:        make(map[string]int64),
		results:        make(map[string]map[int64]string),
	}
}

func (b *dryRunBackend) setConn(c *Conn) {
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
}

func (b *dryRunBackend) setPendingOutputs(participantID string, specs []OutputSpec) {
	b.mu.Lock()
	b.pendingOutputs[participantID] = specs
	b.mu.Unlock()
}

func (b *dryRunBackend) LocalNodeID() string { return "dryrun" }

func (b *dryRunBackend) SessionExists(_ context.Context, _, session string) bool {
	b.mu.Lock()
	_, ok := b.sessions[session]
	b.mu.Unlock()
	return ok
}

func (b *dryRunBackend) CreateParticipant(_ context.Context, spec CreateParticipantSpec) (ParticipantSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSession++
	sess := fmt.Sprintf("sessions/dry-%d-%s", b.nextSession, spec.ParticipantID)
	b.sessions[sess] = spec.ParticipantID
	b.results[sess] = make(map[int64]string)
	return ParticipantSession{
		NodeID:  "dryrun",
		Session: sess,
		Model:   "dry-run",
		Mode:    "read-only",
	}, nil
}

func (b *dryRunBackend) Send(_ context.Context, _, session, _ string, _ []driver.Attachment) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pid := b.sessions[session]
	specs := b.pendingOutputs[pid]
	delete(b.pendingOutputs, pid)

	b.turnSeq[session]++
	seq := b.turnSeq[session]
	b.results[session][seq] = b.generateReply(pid, seq, specs)
	return seq, nil
}

func (b *dryRunBackend) generateReply(pid string, seq int64, specs []OutputSpec) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[dry-run %s #%d]", pid, seq)
	if len(specs) > 0 {
		sb.WriteString("\n" + metaMarker + "\n")
		for _, spec := range specs {
			var val string
			switch spec.Kind {
			case OutputEnum:
				val = spec.Values[b.rng.IntN(len(spec.Values))]
			case OutputNumber:
				val = strconv.Itoa(b.rng.IntN(10) + 1)
			case OutputBool:
				if b.rng.IntN(2) == 0 {
					val = "true"
				} else {
					val = "false"
				}
			case OutputText:
				val = dryRunTextValues[b.rng.IntN(len(dryRunTextValues))]
			}
			fmt.Fprintf(&sb, "%s: %s\n", spec.Key, val)
		}
	}
	return sb.String()
}

func (b *dryRunBackend) Watch(_ context.Context, _, session, _ string, armedTurn int64, _ string) (string, error) {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	c.DeliverWatch([]*nodev1.WatchCallback{{
		Session: session,
		TurnSeq: armedTurn,
		Outcome: nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED,
	}})
	return fmt.Sprintf("w-%s-%d", session, armedTurn), nil
}

func (b *dryRunBackend) Unwatch(_ context.Context, _, _, _, _ string) error { return nil }

func (b *dryRunBackend) ReadUsage(_ context.Context, _, _ string) (*nodev1.ContextUsage, error) {
	return &nodev1.ContextUsage{}, nil
}

func (b *dryRunBackend) ReadTurnResult(_ context.Context, _, session string, turnSeq int64) (TurnResult, error) {
	b.mu.Lock()
	text := b.results[session][turnSeq]
	b.mu.Unlock()
	return TurnResult{Text: text, Context: &nodev1.ContextUsage{}}, nil
}

func (b *dryRunBackend) ReadPendingPrompts(_ context.Context, _, _ string) ([]*nodev1.WatchPrompt, error) {
	return nil, nil
}

func (b *dryRunBackend) AnswerPrompt(_ context.Context, _, _, _, _, _ string, _ []*nodev1.QuestionAnswer) error {
	return nil
}

func (b *dryRunBackend) Interrupt(_ context.Context, _, _ string) error { return nil }

func (b *dryRunBackend) WaitIdle(_ context.Context, _, _ string, _ time.Duration) error { return nil }
