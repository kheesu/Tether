package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver/proc"
	"github.com/1molchuan/trizano/server/node/driver/rpc"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// updateGrace is how long Probe waits for an agent that tells its models
	// only after the session is open.
	updateGrace = 3 * time.Second
	// commandsGrace briefly waits for async available_commands_update after opening.
	commandsGrace = 400 * time.Millisecond
	// learnBudget bounds opening each model to read its options.
	learnBudget = 30 * time.Second
	// cleanupTimeout bounds putting the probe session back and removing it.
	cleanupTimeout = 5 * time.Second
)

// authRequired is ACP's error for a request that needs the user signed in.
const authRequired = -32000

// Probe opens a session without a prompt, which spends no tokens, reads what
// it offers, and opens each model in it to read the model's options.
func (d *Driver) Probe(ctx context.Context) (*nodev1.Agent, error) {
	agent := d.Agent(ctx)
	if err := os.MkdirAll(d.probeDir, 0o700); err != nil {
		return nil, err
	}
	env := append(append([]string(nil), d.agent.Env...), d.agent.ProbeEnv...)
	p, err := proc.StartWithEnv(d.probeDir, env, d.agent.Command, d.agent.Args...)
	if err != nil {
		return nil, err
	}
	pr := &probe{
		peer:        rpc.New(p, p.Exited(), "2.0"),
		updated:     make(chan struct{}, 1),
		commandsGot: make(chan struct{}, 1),
	}
	read := make(chan struct{})
	go func() {
		p.ReadLines(func(line []byte) error { return pr.peer.Dispatch(line, pr) })
		close(read)
	}()
	defer func() {
		p.Close()
		<-read
	}()

	init, err := initialize(ctx, pr.peer, clientCapabilities{
		Session: &sessionClientCapabilities{
			ConfigOptions: &configOptionsCapabilities{Boolean: &struct{}{}},
		},
	})
	if err != nil {
		return nil, err
	}
	raw, err := pr.peer.CallContext(ctx, "session/new", newSessionParams{Cwd: d.probeDir, McpServers: []any{}})
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.Code == authRequired {
		agent.Warning = fmt.Sprintf(l10n.T("%s needs sign-in: run %s in a terminal"), d.agent.Title, d.agent.Command)
		return agent, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	var setup sessionSetup
	if err := json.Unmarshal(raw, &setup); err != nil {
		return nil, err
	}
	defer pr.remove(init, setup.SessionID)

	pr.set(setup.ConfigOptions)
	o := parseOffer(d.agent.ID, setup.ConfigOptions, setup.Modes, setup.Models)
	if o.catalog.Models == nil {
		select {
		case <-pr.updated:
		case <-time.After(updateGrace):
		}
		o = parseOffer(d.agent.ID, pr.latest(), setup.Modes, setup.Models)
	}
	if o.modelConfig != "" {
		pr.learnModels(ctx, setup.SessionID, o)
	}
	if len(pr.commandList()) == 0 {
		select {
		case <-pr.commandsGot:
		case <-time.After(commandsGrace):
		}
	}
	agent.Models, agent.Modes, agent.Options = o.catalog.Models, o.catalog.Modes, o.catalog.Options
	if d.agent.ID == "antigravity" && len(agent.Modes) > 0 {
		agent.Modes = appendAntigravitySkipMode(agent.Modes)
	}
	agent.DefaultModel, agent.DefaultMode = o.selection.Model, o.selection.Mode
	agent.Commands = pr.commandList()
	return agent, nil
}

// probe is the client of a session opened only to read what the agent offers.
type probe struct {
	peer        *rpc.Peer
	updated     chan struct{} // signalled on each config_option_update
	commandsGot chan struct{} // signalled on available_commands_update

	mu       sync.Mutex
	config   []configOption // the option set as the agent last told it
	commands []*nodev1.SlashCommand
}

func (pr *probe) set(config []configOption) {
	pr.mu.Lock()
	pr.config = config
	pr.mu.Unlock()
}

func (pr *probe) latest() []configOption {
	pr.mu.Lock()
	defer pr.mu.Unlock()
	return pr.config
}

// commandList is the commands the agent told by now: agents tell them
// after opening the session, mostly before Probe is done with the models.
func (pr *probe) commandList() []*nodev1.SlashCommand {
	pr.mu.Lock()
	defer pr.mu.Unlock()
	return pr.commands
}

// learnModels opens each model in the probe session to read its options,
// since agents tell them only for the current model. Models left when the
// budget runs out keep none; a conversation learns them once it opens one.
func (pr *probe) learnModels(ctx context.Context, sessionID string, o offer) {
	budget, cancel := context.WithTimeout(ctx, learnBudget)
	defer cancel()
	switched := false
	for _, m := range o.catalog.Models {
		if m.Id == o.selection.Model {
			continue
		}
		if budget.Err() != nil {
			break
		}
		switched = true
		// A model the agent refuses keeps no options.
		if pr.selectModel(budget, sessionID, o.modelConfig, m.Id) != nil {
			continue
		}
		if learned := parseOffer("", pr.latest(), nil, nil); learned.selection.Model == m.Id {
			m.Options = learned.model(m.Id).GetOptions()
		}
	}
	if switched && o.selection.Model != "" {
		// Some agents keep the last model chosen as the user's default.
		restore, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		pr.selectModel(restore, sessionID, o.modelConfig, o.selection.Model)
	}
}

func (pr *probe) selectModel(ctx context.Context, sessionID, config, model string) error {
	raw, err := pr.peer.CallContext(ctx, "session/set_config_option", setConfigOptionParams{SessionID: sessionID, ConfigID: config, Value: model})
	if err != nil {
		return err
	}
	var res configOptionUpdate
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	// An agent may push the new set as config_option_update instead.
	if res.ConfigOptions != nil {
		pr.set(res.ConfigOptions)
	}
	return nil
}

// remove deletes the probe session, which agents that keep sessions (OpenCode)
// would otherwise list, or at least closes it.
func (pr *probe) remove(init initializeResult, sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	switch caps := init.AgentCapabilities.SessionCapabilities; {
	case caps.Delete != nil:
		pr.peer.CallContext(ctx, "session/delete", sessionParams{SessionID: sessionID})
	case caps.Close != nil:
		pr.peer.CallContext(ctx, "session/close", sessionParams{SessionID: sessionID})
	}
}

// Request declines what the agent asks; a probe runs no turn.
func (pr *probe) Request(id json.RawMessage, method string, _ json.RawMessage) error {
	return pr.peer.ReplyError(id, rpc.MethodNotFound, "Trizano does not handle "+method)
}

func (pr *probe) Notification(method string, params json.RawMessage) error {
	if method != "session/update" {
		return nil
	}
	var n struct {
		Update struct {
			updateKind
			configOptionUpdate
			commandsUpdate
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &n); err != nil {
		return nil
	}
	switch n.Update.SessionUpdate {
	case "config_option_update":
		pr.set(n.Update.ConfigOptions)
		select {
		case pr.updated <- struct{}{}:
		default:
		}
	case "available_commands_update":
		pr.mu.Lock()
		pr.commands = slashCommands(&n.Update.commandsUpdate)
		pr.mu.Unlock()
		select {
		case pr.commandsGot <- struct{}{}:
		default:
		}
	}
	return nil
}
