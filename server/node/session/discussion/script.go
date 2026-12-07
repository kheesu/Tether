package discussion

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

const maxStarlarkSteps uint64 = 1_000_000

var errScriptCanceled = errors.New("script canceled")

type scriptPhase int

const (
	phaseRun scriptPhase = iota
	phaseFinale
)

type scriptReqKind int

const (
	reqReadState scriptReqKind = iota
	reqStage
	reqSay
	reqAsk
	reqAskUser
	reqLink
	reqMark
)

type seeKind int

const (
	seeNone seeKind = iota
	seeNew
	seeAll
	seeExplicit
	seePerParticipant
)

type askRequest struct {
	speakerIDs     []string
	prompt         string
	see            seeKind
	explicitIDs    []string
	perParticipant map[string][]string
	outputs        []OutputSpec
	parallel       bool
	group          string
}

type askUserRequest struct {
	question string
	options  []string
}

type linkRequest struct {
	fromEntryID string
	toEntryID   string
	label       string
	kind        string
}

type markRequest struct {
	entryID string
	state   string
}

type scriptStateSnap struct {
	topic        string
	participants []*nodev1.DiscussionParticipant
	chair        *nodev1.DiscussionParticipant
	entries      []entrySnap
	rounds       int
	cost         float64
	elapsed      int
	maxRounds    int
	maxWallSec   int
	maxCostUSD   float64
	steers       []string
}

type entrySnap struct {
	id          string
	participant *nodev1.DiscussionParticipant
	stage       string
	text        string
	outputKeys  []string
	typedFields map[string]any
}

type askUserAnswer struct {
	choice string
	text   string
}

type scriptResp struct {
	state   scriptStateSnap
	entries []entrySnap
	answer  askUserAnswer
	err     error
}

type scriptReq struct {
	kind    scriptReqKind
	text    string
	ask     askRequest
	askUser askUserRequest
	link    linkRequest
	mark    markRequest
	reply   chan scriptResp
}

type scriptDone struct {
	phase scriptPhase
	err   error
}

// compileModeScript parses and compiles src once, reporting whether it defines
// a top-level `def finale`.
func compileModeScript(filename, src string) (*starlark.Program, bool, error) {
	file, prog, err := starlark.SourceProgramOptions(&StarlarkOptions, filename, src, func(string) bool { return false })
	if err != nil {
		return nil, false, err
	}
	var hasFinale bool
	for _, stmt := range file.Stmts {
		if def, ok := stmt.(*syntax.DefStmt); ok && def.Name.Name == "finale" {
			hasFinale = true
			break
		}
	}
	return prog, hasFinale, nil
}

// runScriptPhase executes either `run(room)` or `finale(room)` on its own
// goroutine and reports completion on doneCh.
func runScriptPhase(
	ctx context.Context,
	thread *starlark.Thread,
	phase scriptPhase,
	prog *starlark.Program,
	reqCh chan<- scriptReq,
	doneCh chan<- scriptDone,
) {
	thread.SetMaxExecutionSteps(maxStarlarkSteps)
	var loadedHelper starlark.StringDict
	thread.Load = func(th *starlark.Thread, module string) (starlark.StringDict, error) {
		if module != HelperModule {
			return nil, fmt.Errorf("disallowed load %q", module)
		}
		if loadedHelper != nil {
			return loadedHelper, nil
		}
		pre := starlark.StringDict{
			"normalize_stance": starlark.NewBuiltin("normalize_stance", builtinNormalizeStance),
		}
		g, err := starlark.ExecFileOptions(&StarlarkOptions, th, "discussion.star", HelperScript(), pre)
		if err != nil {
			return nil, err
		}
		loadedHelper = g
		return loadedHelper, nil
	}

	globals, err := prog.Init(thread, nil)
	if err != nil {
		doneCh <- scriptDone{phase: phase, err: formatStarlarkError(err)}
		return
	}

	var fn starlark.Value
	if phase == phaseRun {
		fn = globals["run"]
	} else {
		fn = globals["finale"]
	}

	room := &roomVal{ctx: ctx, reqCh: reqCh}
	_, err = starlark.Call(thread, fn, starlark.Tuple{room}, nil)
	doneCh <- scriptDone{
		phase: phase,
		err:   formatStarlarkError(err),
	}
}

func formatStarlarkError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errScriptCanceled) {
		return errScriptCanceled
	}
	var evalErr *starlark.EvalError
	if errors.As(err, &evalErr) {
		if errors.Is(evalErr.Unwrap(), errScriptCanceled) {
			return errScriptCanceled
		}
		return errors.New(evalErr.Backtrace())
	}
	return err
}

func builtinNormalizeStance(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var s string
	if err := starlark.UnpackPositionalArgs("normalize_stance", args, kwargs, 1, &s); err != nil {
		return nil, err
	}
	return starlark.String(NormalizeStance(s)), nil
}

// roomVal is the Starlark `room` object passed to `run(room)` and `finale(room)`.
type roomVal struct {
	ctx   context.Context
	reqCh chan<- scriptReq
}

var _ starlark.HasAttrs = (*roomVal)(nil)

func (r *roomVal) String() string        { return "<room>" }
func (r *roomVal) Type() string          { return "room" }
func (r *roomVal) Freeze()               {}
func (r *roomVal) Truth() starlark.Bool  { return starlark.True }
func (r *roomVal) Hash() (uint32, error) { return 0, errors.New("unhashable type: room") }

func (r *roomVal) AttrNames() []string {
	return []string{
		"ask", "ask_user", "budget", "by_role", "chair",
		"cost", "elapsed", "entries", "link", "mark",
		"participants", "rounds", "say", "stage", "steers", "topic",
	}
}

func (r *roomVal) send(req scriptReq) (scriptResp, error) {
	req.reply = make(chan scriptResp, 1)
	select {
	case r.reqCh <- req:
	case <-r.ctx.Done():
		return scriptResp{}, errScriptCanceled
	}
	select {
	case resp := <-req.reply:
		return resp, resp.err
	case <-r.ctx.Done():
		return scriptResp{}, errScriptCanceled
	}
}

func (r *roomVal) readState() (scriptStateSnap, error) {
	resp, err := r.send(scriptReq{kind: reqReadState})
	return resp.state, err
}

func (r *roomVal) Attr(name string) (starlark.Value, error) {
	switch name {
	case "by_role":
		return starlark.NewBuiltin("room.by_role", r.builtinByRole), nil
	case "ask":
		return starlark.NewBuiltin("room.ask", r.builtinAsk), nil
	case "ask_user":
		return starlark.NewBuiltin("room.ask_user", r.builtinAskUser), nil
	case "say":
		return starlark.NewBuiltin("room.say", r.builtinSay), nil
	case "stage":
		return starlark.NewBuiltin("room.stage", r.builtinStage), nil
	case "link":
		return starlark.NewBuiltin("room.link", r.builtinLink), nil
	case "mark":
		return starlark.NewBuiltin("room.mark", r.builtinMark), nil
	}

	st, err := r.readState()
	if err != nil {
		return nil, err
	}
	switch name {
	case "topic":
		return starlark.String(st.topic), nil
	case "participants":
		return participantList(st.participants), nil
	case "chair":
		return &participantVal{p: st.chair}, nil
	case "entries":
		return entryList(st.entries), nil
	case "rounds":
		return starlark.MakeInt(st.rounds), nil
	case "cost":
		return starlark.Float(st.cost), nil
	case "elapsed":
		return starlark.MakeInt(st.elapsed), nil
	case "budget":
		return &budgetVal{
			maxRounds:  st.maxRounds,
			maxWallSec: st.maxWallSec,
			maxCostUSD: st.maxCostUSD,
		}, nil
	case "steers":
		elems := make([]starlark.Value, len(st.steers))
		for i, s := range st.steers {
			elems[i] = starlark.String(s)
		}
		return starlark.NewList(elems), nil
	default:
		return nil, nil
	}
}

func (r *roomVal) builtinByRole(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var roleID string
	if err := starlark.UnpackPositionalArgs("room.by_role", args, kwargs, 1, &roleID); err != nil {
		return nil, err
	}
	st, err := r.readState()
	if err != nil {
		return nil, err
	}
	var matched []*nodev1.DiscussionParticipant
	for _, p := range st.participants {
		if p.Role == roleID {
			matched = append(matched, p)
		}
	}
	return participantList(matched), nil
}

func (r *roomVal) builtinStage(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackPositionalArgs("room.stage", args, kwargs, 1, &name); err != nil {
		return nil, err
	}
	_, err := r.send(scriptReq{kind: reqStage, text: name})
	return starlark.None, err
}

func (r *roomVal) builtinSay(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var text string
	if err := starlark.UnpackPositionalArgs("room.say", args, kwargs, 1, &text); err != nil {
		return nil, err
	}
	_, err := r.send(scriptReq{kind: reqSay, text: text})
	return starlark.None, err
}

func (r *roomVal) builtinLink(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var aVal, bVal starlark.Value
	var label string
	kind := "link"
	if err := starlark.UnpackArgs("room.link", args, kwargs,
		"a", &aVal,
		"b", &bVal,
		"label?", &label,
		"kind?", &kind,
	); err != nil {
		return nil, err
	}
	a, ok := aVal.(*entryVal)
	if !ok {
		return nil, fmt.Errorf("room.link: a must be Entry, got %s", aVal.Type())
	}
	b, ok := bVal.(*entryVal)
	if !ok {
		return nil, fmt.Errorf("room.link: b must be Entry, got %s", bVal.Type())
	}
	if kind == "" {
		kind = "link"
	}
	if kind != "link" && kind != "advance" {
		return nil, fmt.Errorf("room.link: invalid kind %q (expected \"link\" or \"advance\")", kind)
	}
	_, err := r.send(scriptReq{
		kind: reqLink,
		link: linkRequest{
			fromEntryID: a.e.id,
			toEntryID:   b.e.id,
			label:       label,
			kind:        kind,
		},
	})
	return starlark.None, err
}

func (r *roomVal) builtinMark(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var entryArg starlark.Value
	var state string
	if err := starlark.UnpackArgs("room.mark", args, kwargs,
		"entry", &entryArg,
		"state", &state,
	); err != nil {
		return nil, err
	}
	ev, ok := entryArg.(*entryVal)
	if !ok {
		return nil, fmt.Errorf("room.mark: entry must be Entry, got %s", entryArg.Type())
	}
	switch state {
	case "winner", "eliminated", "highlight":
	default:
		return nil, fmt.Errorf("room.mark: invalid state %q (expected \"winner\", \"eliminated\", or \"highlight\")", state)
	}
	_, err := r.send(scriptReq{
		kind: reqMark,
		mark: markRequest{entryID: ev.e.id, state: state},
	})
	return starlark.None, err
}

func (r *roomVal) builtinAskUser(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var question string
	var optsVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("room.ask_user", args, kwargs,
		"question", &question,
		"options?", &optsVal,
	); err != nil {
		return nil, err
	}
	var options []string
	if optsVal != starlark.None {
		seq, ok := asListOrTuple(optsVal)
		if !ok {
			return nil, fmt.Errorf("room.ask_user: options must be a list of strings, got %s", optsVal.Type())
		}
		iter := seq.Iterate()
		defer iter.Done()
		var item starlark.Value
		for iter.Next(&item) {
			s, ok := item.(starlark.String)
			if !ok {
				return nil, fmt.Errorf("room.ask_user: option must be string, got %s", item.Type())
			}
			options = append(options, string(s))
		}
	}
	resp, err := r.send(scriptReq{
		kind:    reqAskUser,
		askUser: askUserRequest{question: question, options: options},
	})
	if err != nil {
		return nil, err
	}
	return &askUserResultVal{choice: resp.answer.choice, text: resp.answer.text}, nil
}

func (r *roomVal) builtinAsk(th *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var whoVal starlark.Value
	var prompt string
	var seeVal starlark.Value = starlark.String("new")
	var outputsVal starlark.Value = starlark.None
	parallel := true
	var group string
	if err := starlark.UnpackArgs("room.ask", args, kwargs,
		"who", &whoVal,
		"prompt", &prompt,
		"see?", &seeVal,
		"outputs?", &outputsVal,
		"parallel?", &parallel,
		"group?", &group,
	); err != nil {
		return nil, err
	}

	speakers, err := unpackParticipants(whoVal)
	if err != nil {
		return nil, err
	}
	if len(speakers) == 0 {
		return starlark.NewList(nil), nil
	}

	outputs, err := unpackOutputs(outputsVal)
	if err != nil {
		return nil, err
	}

	req := askRequest{
		speakerIDs: make([]string, len(speakers)),
		prompt:     prompt,
		outputs:    outputs,
		parallel:   parallel,
		group:      strings.TrimSpace(group),
	}
	for i, sp := range speakers {
		req.speakerIDs[i] = sp.p.Id
	}

	switch s := seeVal.(type) {
	case starlark.String:
		switch string(s) {
		case "none":
			req.see = seeNone
		case "new":
			req.see = seeNew
		case "all":
			req.see = seeAll
		default:
			return nil, fmt.Errorf("room.ask: unknown see mode %q (expected none, new, all, list[Entry], or callable)", string(s))
		}
	case starlark.Callable:
		// Evaluate fn(participant) inside the Starlark goroutine since Starlark
		// functions cannot be invoked across goroutines.
		req.see = seePerParticipant
		req.perParticipant = make(map[string][]string, len(speakers))
		for _, sp := range speakers {
			res, err := starlark.Call(th, s, starlark.Tuple{sp}, nil)
			if err != nil {
				return nil, err
			}
			ids, err := unpackEntryIDs(res)
			if err != nil {
				return nil, fmt.Errorf("room.ask: see callback for %s: %w", sp.p.Id, err)
			}
			req.perParticipant[sp.p.Id] = ids
		}
	default:
		ids, err := unpackEntryIDs(seeVal)
		if err != nil {
			return nil, fmt.Errorf("room.ask: invalid see argument: %w", err)
		}
		req.see = seeExplicit
		req.explicitIDs = ids
	}

	resp, err := r.send(scriptReq{kind: reqAsk, ask: req})
	if err != nil {
		return nil, err
	}
	return entryList(resp.entries), nil
}

func asListOrTuple(v starlark.Value) (starlark.Sequence, bool) {
	switch s := v.(type) {
	case *starlark.List:
		return s, true
	case starlark.Tuple:
		return s, true
	default:
		return nil, false
	}
}

func unpackParticipants(v starlark.Value) ([]*participantVal, error) {
	if pv, ok := v.(*participantVal); ok {
		return []*participantVal{pv}, nil
	}
	seq, ok := asListOrTuple(v)
	if !ok {
		return nil, fmt.Errorf("room.ask: who must be Participant or list[Participant], got %s", v.Type())
	}
	seen := make(map[string]bool)
	var out []*participantVal
	iter := seq.Iterate()
	defer iter.Done()
	var item starlark.Value
	for iter.Next(&item) {
		pv, ok := item.(*participantVal)
		if !ok {
			return nil, fmt.Errorf("room.ask: who element must be Participant, got %s", item.Type())
		}
		if !seen[pv.p.Id] {
			seen[pv.p.Id] = true
			out = append(out, pv)
		}
	}
	return out, nil
}

func unpackEntryIDs(v starlark.Value) ([]string, error) {
	seq, ok := asListOrTuple(v)
	if !ok {
		return nil, fmt.Errorf("expected list[Entry], got %s", v.Type())
	}
	var ids []string
	iter := seq.Iterate()
	defer iter.Done()
	var item starlark.Value
	for iter.Next(&item) {
		ev, ok := item.(*entryVal)
		if !ok {
			return nil, fmt.Errorf("expected Entry element, got %s", item.Type())
		}
		ids = append(ids, ev.e.id)
	}
	return ids, nil
}

func unpackOutputs(v starlark.Value) ([]OutputSpec, error) {
	if v == starlark.None {
		return nil, nil
	}
	d, ok := v.(*starlark.Dict)
	if !ok {
		return nil, fmt.Errorf("room.ask: outputs must be dict, got %s", v.Type())
	}
	items := d.Items()
	specs := make([]OutputSpec, 0, len(items))
	for _, kv := range items {
		k, ok := kv[0].(starlark.String)
		if !ok || strings.TrimSpace(string(k)) == "" {
			return nil, fmt.Errorf("room.ask: outputs key must be non-empty string, got %s", kv[0].Type())
		}
		key := strings.TrimSpace(string(k))
		switch val := kv[1].(type) {
		case starlark.String:
			switch string(val) {
			case "text":
				specs = append(specs, OutputSpec{Key: key, Kind: OutputText})
			case "number":
				specs = append(specs, OutputSpec{Key: key, Kind: OutputNumber})
			case "bool":
				specs = append(specs, OutputSpec{Key: key, Kind: OutputBool})
			default:
				return nil, fmt.Errorf("room.ask: outputs[%q] unknown type %q (expected text, number, bool, or list of enum strings)", key, string(val))
			}
		case *starlark.List, starlark.Tuple:
			seq := val.(starlark.Sequence)
			var choices []string
			iter := seq.Iterate()
			var elem starlark.Value
			for iter.Next(&elem) {
				s, ok := elem.(starlark.String)
				if !ok {
					iter.Done()
					return nil, fmt.Errorf("room.ask: outputs[%q] enum values must be strings, got %s", key, elem.Type())
				}
				choices = append(choices, string(s))
			}
			iter.Done()
			if len(choices) == 0 {
				return nil, fmt.Errorf("room.ask: outputs[%q] enum list must not be empty", key)
			}
			specs = append(specs, OutputSpec{Key: key, Kind: OutputEnum, Values: choices})
		default:
			return nil, fmt.Errorf("room.ask: outputs[%q] invalid spec type %s", key, kv[1].Type())
		}
	}
	return specs, nil
}

type participantVal struct {
	p *nodev1.DiscussionParticipant
}

var (
	_ starlark.HasAttrs   = (*participantVal)(nil)
	_ starlark.Comparable = (*participantVal)(nil)
)

func (pv *participantVal) String() string        { return fmt.Sprintf("<participant %s>", pv.p.Id) }
func (pv *participantVal) Type() string          { return "participant" }
func (pv *participantVal) Freeze()               {}
func (pv *participantVal) Truth() starlark.Bool  { return starlark.True }
func (pv *participantVal) Hash() (uint32, error) { return starlark.String(pv.p.Id).Hash() }
func (pv *participantVal) AttrNames() []string {
	return []string{"agent", "id", "model", "name", "role"}
}

func (pv *participantVal) Attr(name string) (starlark.Value, error) {
	switch name {
	case "id":
		return starlark.String(pv.p.Id), nil
	case "name":
		return starlark.String(pv.p.Name), nil
	case "role":
		return starlark.String(pv.p.Role), nil
	case "agent":
		return starlark.String(pv.p.Agent), nil
	case "model":
		return starlark.String(pv.p.Model), nil
	default:
		return nil, nil
	}
}

func (pv *participantVal) CompareSameType(op syntax.Token, y starlark.Value, _ int) (bool, error) {
	other := y.(*participantVal)
	switch op {
	case syntax.EQL:
		return pv.p.Id == other.p.Id, nil
	case syntax.NEQ:
		return pv.p.Id != other.p.Id, nil
	default:
		return false, fmt.Errorf("%s not implemented for participant", op)
	}
}

type entryVal struct {
	e      entrySnap
	fields *starlark.Dict
}

var _ starlark.HasAttrs = (*entryVal)(nil)

func newEntryVal(e entrySnap) *entryVal {
	d := starlark.NewDict(len(e.outputKeys))
	for _, k := range e.outputKeys {
		_ = d.SetKey(starlark.String(k), starlark.None)
	}
	keys := make([]string, 0, len(e.typedFields))
	for k := range e.typedFields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_ = d.SetKey(starlark.String(k), goToStarlark(e.typedFields[k]))
	}
	d.Freeze()
	return &entryVal{e: e, fields: d}
}

func goToStarlark(v any) starlark.Value {
	switch x := v.(type) {
	case string:
		return starlark.String(x)
	case float64:
		return starlark.Float(x)
	case bool:
		return starlark.Bool(x)
	default:
		return starlark.None
	}
}

func (ev *entryVal) String() string        { return fmt.Sprintf("<entry %s>", ev.e.id) }
func (ev *entryVal) Type() string          { return "entry" }
func (ev *entryVal) Freeze()               {}
func (ev *entryVal) Truth() starlark.Bool  { return starlark.True }
func (ev *entryVal) Hash() (uint32, error) { return starlark.String(ev.e.id).Hash() }
func (ev *entryVal) AttrNames() []string {
	return []string{"fields", "id", "participant", "stage", "text"}
}

func (ev *entryVal) Attr(name string) (starlark.Value, error) {
	switch name {
	case "id":
		return starlark.String(ev.e.id), nil
	case "participant":
		return &participantVal{p: ev.e.participant}, nil
	case "stage":
		return starlark.String(ev.e.stage), nil
	case "text":
		return starlark.String(ev.e.text), nil
	case "fields":
		return ev.fields, nil
	default:
		return nil, nil
	}
}

type budgetVal struct {
	maxRounds  int
	maxWallSec int
	maxCostUSD float64
}

var _ starlark.HasAttrs = (*budgetVal)(nil)

func (b *budgetVal) String() string        { return "<budget>" }
func (b *budgetVal) Type() string          { return "budget" }
func (b *budgetVal) Freeze()               {}
func (b *budgetVal) Truth() starlark.Bool  { return starlark.True }
func (b *budgetVal) Hash() (uint32, error) { return 0, errors.New("unhashable type: budget") }
func (b *budgetVal) AttrNames() []string {
	return []string{"max_cost_usd", "max_rounds", "max_wall_seconds"}
}

func (b *budgetVal) Attr(name string) (starlark.Value, error) {
	switch name {
	case "max_rounds":
		return starlark.MakeInt(b.maxRounds), nil
	case "max_wall_seconds":
		return starlark.MakeInt(b.maxWallSec), nil
	case "max_cost_usd":
		return starlark.Float(b.maxCostUSD), nil
	default:
		return nil, nil
	}
}

type askUserResultVal struct {
	choice string
	text   string
}

var _ starlark.HasAttrs = (*askUserResultVal)(nil)

func (a *askUserResultVal) String() string       { return fmt.Sprintf("<ask_user choice=%q>", a.choice) }
func (a *askUserResultVal) Type() string         { return "ask_user_result" }
func (a *askUserResultVal) Freeze()              {}
func (a *askUserResultVal) Truth() starlark.Bool { return starlark.True }
func (a *askUserResultVal) Hash() (uint32, error) {
	return 0, errors.New("unhashable type: ask_user_result")
}
func (a *askUserResultVal) AttrNames() []string { return []string{"choice", "text"} }

func (a *askUserResultVal) Attr(name string) (starlark.Value, error) {
	switch name {
	case "choice":
		return starlark.String(a.choice), nil
	case "text":
		return starlark.String(a.text), nil
	default:
		return nil, nil
	}
}

func participantList(ps []*nodev1.DiscussionParticipant) *starlark.List {
	elems := make([]starlark.Value, len(ps))
	for i, p := range ps {
		elems[i] = &participantVal{p: p}
	}
	return starlark.NewList(elems)
}

func entryList(es []entrySnap) *starlark.List {
	elems := make([]starlark.Value, len(es))
	for i, e := range es {
		elems[i] = newEntryVal(e)
	}
	return starlark.NewList(elems)
}
