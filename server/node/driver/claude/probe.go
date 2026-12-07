package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver/proc"
)

// probeArgs start a CLI that answers control requests without hooks, a
// transcript or a turn.
var probeArgs = []string{
	"-p",
	"--output-format", "stream-json",
	"--input-format", "stream-json",
	"--verbose",
	"--permission-prompt-tool=stdio",
	"--no-session-persistence",
	"--strict-mcp-config",
	"--settings", `{"disableAllHooks":true}`,
	// Not the settings' defaultMode: bypassPermissions there makes the CLI
	// exit when run by root.
	"--permission-mode", "default",
}

var probeEnv = []string{
	"ENABLE_CLAUDEAI_MCP_SERVERS=false",
	"CLAUDE_CODE_AUTO_CONNECT_IDE=0",
}

// Probe reads the models from initialize and their effort defaults from
// get_settings.
func (d *Driver) Probe(ctx context.Context) (*nodev1.Agent, error) {
	agent := d.Agent(ctx)
	init, settings, err := d.probe(ctx)
	if err != nil {
		return nil, err
	}
	proto.Merge(agent, catalog(init, settings))
	return agent, nil
}

var errAnswered = errors.New("all requests answered")

type probeReq struct {
	id  string
	req any
	dst any
}

func (d *Driver) probe(ctx context.Context) (*initializeResponse, *settingsResponse, error) {
	var (
		init     initializeResponse
		settings settingsResponse
	)
	err := d.probeControl(ctx, []probeReq{
		{id: "probe-init", req: initializeRequest, dst: &init},
		{id: "probe-settings", req: getSettingsRequest, dst: &settings},
	})
	if err != nil {
		return nil, nil, err
	}
	return &init, &settings, nil
}

func (d *Driver) probeControl(ctx context.Context, reqs []probeReq) error {
	dir, err := os.MkdirTemp("", "tether-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p, err := proc.StartWithEnv(dir, probeEnv, d.Bin, probeArgs...)
	if err != nil {
		return err
	}
	defer p.Close()
	defer context.AfterFunc(ctx, func() { p.Close() })()

	replies := make(map[string]any, len(reqs))
	var writeErr error
	for _, r := range reqs {
		replies[r.id] = r.dst
		writeErr = errors.Join(writeErr, p.WriteJSON(outgoingControlRequest{Type: "control_request", RequestID: r.id, Request: r.req}))
	}
	if writeErr != nil {
		return writeErr
	}
	err = p.ReadLines(func(line []byte) error {
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			return fmt.Errorf("claude wrote invalid JSON: %w", err)
		}
		if m.Type != "control_response" || m.Response == nil {
			return nil // hook and other system messages
		}
		r := m.Response
		target, ok := replies[r.RequestID]
		if !ok {
			return nil
		}
		if r.Subtype == "error" {
			return fmt.Errorf("%s: %s", r.RequestID, r.Error)
		}
		if err := json.Unmarshal(r.Response, target); err != nil {
			return err
		}
		delete(replies, r.RequestID)
		if len(replies) == 0 {
			return errAnswered
		}
		return nil
	})
	switch {
	case errors.Is(err, errAnswered):
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return err
	}
	p.Close()
	return errors.Join(errors.New("claude exited without answering"), p.Wait())
}
