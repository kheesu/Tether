package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/driver/proc"
	"github.com/1molchuan/trizano/server/node/driver/rpc"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Conversations lists what the agent keeps for cwd with session/list. An
// agent that cannot list its sessions or load one back has none to take
// over, nor has one that wants a sign-in first, which its probe tells.
// Agents may list more than cwd's, such as those of its parents.
func (d *Driver) Conversations(ctx context.Context, cwd string) ([]driver.Conversation, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	c, err := d.open(cwd, false)
	if err != nil {
		return nil, err
	}
	defer c.closeOpened()
	init, err := initialize(ctx, c.peer, clientCapabilities{})
	if err != nil {
		return nil, err
	}
	if init.AgentCapabilities.SessionCapabilities.List == nil || !init.AgentCapabilities.LoadSession {
		return nil, nil
	}
	var out []driver.Conversation
	params := listSessionsParams{Cwd: cwd}
	for {
		raw, err := c.peer.CallContext(ctx, "session/list", params)
		var rpcErr *rpc.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == authRequired {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("session/list: %w", err)
		}
		var res listSessionsResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		for _, s := range res.Sessions {
			// updatedAt is optional; a conversation without it sorts last.
			updated, _ := time.Parse(time.RFC3339Nano, s.UpdatedAt)
			out = append(out, driver.Conversation{Handle: s.SessionID, Cwd: s.Cwd, Title: s.Title, UpdateTime: updated})
		}
		if res.NextCursor == "" {
			return out, nil
		}
		params.Cursor = res.NextCursor
	}
}

// Read loads the conversation with session/load, which replays it, and
// gathers its items as a live session would have shown them.
func (d *Driver) Read(ctx context.Context, cwd, handle string) ([]*nodev1.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	c, err := d.open(cwd, true)
	if err != nil {
		return nil, err
	}
	told := make(chan []*nodev1.Item, 1)
	go func() { told <- itemsOf(c.Events()) }()
	err = c.load(ctx, handle)
	c.goEmit(c.endStream)
	c.p.Close()
	items := <-told
	if err != nil {
		return nil, err
	}
	return items, nil
}

// open starts the agent in cwd for a conn that opens no session: one that
// lists the conversations or, with replay, reads one back. Its events end
// when its process does.
func (d *Driver) open(cwd string, replay bool) (*conn, error) {
	p, err := proc.StartWithEnv(cwd, d.agent.Env, d.agent.Command, d.agent.Args...)
	if err != nil {
		return nil, err
	}
	c := newConn(p, p.Exited(), driver.Spec{Cwd: cwd})
	c.agentID, c.agentTitle, c.p, c.replay = d.agent.ID, d.agent.Title, p, replay
	go c.run()
	return c, nil
}

// closeOpened stops the agent of a conn open started and waits for it.
func (c *conn) closeOpened() {
	c.p.Close()
	for range c.Events() {
	}
}

// load replays the conversation into the conn, which shows it as its own.
func (c *conn) load(ctx context.Context, handle string) error {
	init, err := initialize(ctx, c.peer, clientCapabilities{})
	if err != nil {
		return err
	}
	if !init.AgentCapabilities.LoadSession {
		return fmt.Errorf(l10n.T("%s can't read back the previous conversation"), c.agentTitle)
	}
	c.mu.Lock()
	c.sessionID = handle
	c.supportsChildSessions = supportsOpenCodeChildSessions(init.AgentCapabilities.Meta)
	c.mu.Unlock()
	if _, err := c.peer.CallContext(ctx, "session/load", loadSessionParams{SessionID: handle, Cwd: c.spec.Cwd, McpServers: []any{}}); err != nil {
		return fmt.Errorf("session/load: %w", err)
	}
	return nil
}

// itemsOf gathers the items of a conn's events in the order they first
// came, each as it was last told, until the events end.
func itemsOf(events <-chan driver.Event) []*nodev1.Item {
	var items []*nodev1.Item
	at := make(map[string]int)
	for ev := range events {
		up, ok := ev.(driver.Upsert)
		if !ok {
			continue
		}
		if i, ok := at[up.Item.Id]; ok {
			items[i] = up.Item
			continue
		}
		at[up.Item.Id] = len(items)
		items = append(items, up.Item)
	}
	return items
}
