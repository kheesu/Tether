package node

import (
	"context"
	"os/exec"
	"sync"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/driver/acp"
	"github.com/kheesu/tether/server/node/driver/claude"
	"github.com/kheesu/tether/server/node/driver/codex"

	"github.com/kheesu/tether/server/internal/l10n"
)

// factory makes an agent's driver that runs command, or the agent's usual
// one when command is empty.
type factory func(command string) driver.Driver

// factories returns the driver factories by agent id and the ids in the
// order agents are presented.
func factories(layout Layout) (map[string]factory, []string) {
	fs := map[string]factory{
		"claude": func(c string) driver.Driver { return claude.New(c) },
		"codex":  func(c string) driver.Driver { return codex.New(c) },
	}
	order := []string{"claude", "codex"}
	for _, a := range acp.Agents {
		fs[a.ID] = func(c string) driver.Driver { return acp.New(a, layout.Probe(), c) }
		order = append(order, a.ID)
	}
	return fs, order
}

// nodeSettings holds the settings the node acts on whichever client is open.
type nodeSettings struct {
	mu      sync.Mutex
	current *nodev1.NodeSettings
	fleet   *nodev1.FleetConfig
}

func (n *Node) Settings() *nodev1.NodeSettings {
	n.settings.mu.Lock()
	defer n.settings.mu.Unlock()
	return n.settings.current
}

// UpdateSettings replaces the settings: agents whose command changed get a
// new driver and are probed again, and the agents turned off are no longer
// offered.
func (n *Node) UpdateSettings(ctx context.Context, next *nodev1.NodeSettings) (*nodev1.NodeSettings, error) {
	for id, a := range next.Agents {
		if n.factories[id] == nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "unknown agent %q", id)
		}
		if a.Command == "" {
			continue
		}
		if _, err := exec.LookPath(a.Command); err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Executable %s not found"), a.Command)
		}
	}
	n.settings.mu.Lock()
	defer n.settings.mu.Unlock()
	if err := n.store.PutNodeSettings(next); err != nil {
		return nil, err
	}
	prev := n.settings.current
	n.settings.current = next
	var changed []string
	for id, f := range n.factories {
		if c := next.Agents[id].GetCommand(); c != prev.Agents[id].GetCommand() {
			n.sessions.SetDriver(id, f(c))
			changed = append(changed, id)
		}
	}
	n.sessions.ApplySettings(next)
	n.applyPluginsLocked(next, n.settings.fleet)
	for _, id := range changed {
		n.sessions.Reprobe(id)
	}
	for id := range n.factories {
		if next.Agents[id].GetCommand() != prev.Agents[id].GetCommand() ||
			next.Agents[id].GetDisabled() != prev.Agents[id].GetDisabled() {
			n.rateLimits.RefreshAgent(id)
		}
	}
	n.publish(&nodev1.Event{Kind: &nodev1.Event_Settings{Settings: &nodev1.SettingsChanged{Settings: next}}})
	return next, nil
}

// drivers makes each agent's driver with the command the settings give it.
func drivers(fs map[string]factory, ns *nodev1.NodeSettings) map[string]driver.Driver {
	ds := make(map[string]driver.Driver, len(fs))
	for id, f := range fs {
		ds[id] = f(ns.Agents[id].GetCommand())
	}
	return ds
}

func disabled(ns *nodev1.NodeSettings) map[string]bool {
	off := make(map[string]bool)
	for id, a := range ns.Agents {
		off[id] = a.Disabled
	}
	return off
}
