package acp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kheesu/tether/server/node/driver"
)

// configAgent stands in for an agent with config options: it answers each
// request the conn writes at once and records it.
type configAgent struct {
	c        *conn
	config   []map[string]any
	requests []request
}

type request struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func (a *configAgent) WriteJSON(v any) error {
	line, _ := json.Marshal(v)
	var m struct {
		ID json.RawMessage `json:"id"`
		request
	}
	json.Unmarshal(line, &m)
	a.requests = append(a.requests, m.request)
	result := map[string]any{}
	if m.Method == "session/set_config_option" {
		for _, opt := range a.config {
			if opt["id"] == m.Params["configId"] {
				opt["currentValue"] = m.Params["value"]
			}
		}
		result["configOptions"] = a.config
	}
	reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	return a.c.peer.Dispatch(reply, a.c)
}

// openConn is a conn whose session is open with the setup recorded in name,
// plus extra config options.
func openConn(t *testing.T, name string, extra ...map[string]any) (*conn, *configAgent) {
	t.Helper()
	var setup struct {
		ConfigOptions []map[string]any `json:"configOptions"`
	}
	json.Unmarshal(recorded(t, name)["session/new"], &setup)
	a := &configAgent{config: append(setup.ConfigOptions, extra...)}
	c := newConn(a, nil, driver.Spec{})
	a.c = c
	raw, _ := json.Marshal(a.config)
	var config []configOption
	json.Unmarshal(raw, &config)
	c.sessionID = "s1"
	c.learnConfig(config, nil, nil)
	close(c.ready)
	return c, a
}

func TestApply(t *testing.T) {
	c, a := openConn(t, "opencode_new.json", map[string]any{"id": "compact", "name": "Auto compact", "type": "boolean", "currentValue": false})
	err := <-c.Apply(driver.Settings{
		Model: "opencode/beam-free", Mode: "plan",
		Options: map[string]string{"effort": "high", "compact": "true", "gone": "x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"configId": "model", "value": "opencode/beam-free"},
		{"configId": "compact", "type": "boolean", "value": true},
		{"configId": "effort", "value": "high"},
		{"configId": "mode", "value": "plan"},
	}
	if len(a.requests) != len(want) {
		t.Fatalf("requests %v", a.requests)
	}
	for i, r := range a.requests {
		delete(r.Params, "sessionId")
		got, _ := json.Marshal(r.Params)
		exp, _ := json.Marshal(want[i])
		if r.Method != "session/set_config_option" || string(got) != string(exp) {
			t.Errorf("request %d: %s %s, want %s", i, r.Method, got, exp)
		}
	}
	if c.model != "opencode/beam-free" || c.mode != "plan" || c.values["effort"] != "high" || c.values["compact"] != "true" {
		t.Errorf("running %s %s %v", c.model, c.mode, c.values)
	}

	a.requests = nil
	if err := <-c.Apply(driver.Settings{Model: "opencode/beam-free", Mode: "plan", Options: map[string]string{"effort": "high"}}); err != nil || a.requests != nil {
		t.Errorf("applied again: %v %v", err, a.requests)
	}
}

// Without config options for them, model and mode take the older methods.
func TestApplyLegacy(t *testing.T) {
	a := &configAgent{}
	c := newConn(a, nil, driver.Spec{})
	a.c = c
	setup := recordedSetup(t, "agy_new.json")
	c.learnConfig(nil, setup.Modes, setup.Models)
	close(c.ready)
	if err := <-c.Apply(driver.Settings{Model: "gemini-3.8-flash-low", Mode: "plan"}); err != nil {
		t.Fatal(err)
	}
	if len(a.requests) != 2 || a.requests[0].Method != "session/set_model" || a.requests[0].Params["modelId"] != "gemini-3.8-flash-low" ||
		a.requests[1].Method != "session/set_mode" || a.requests[1].Params["modeId"] != "plan" {
		t.Errorf("requests %v", a.requests)
	}
}

type silent struct{}

func (silent) WriteJSON(any) error { return nil }

func TestHandshakeTimeout(t *testing.T) {
	c := newConn(silent{}, nil, driver.Spec{Cwd: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.openSession(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("open session: %v", err)
	}
}

// TestInterruptWithFullBuffer interrupts a turn with a permission prompt
// open while the session is a full buffer of events behind. Interrupt runs
// on the session's goroutine, so it must not wait for room.
func TestInterruptWithFullBuffer(t *testing.T) {
	c := newConn(silent{}, nil, driver.Spec{})
	c.sessionID = "s1"
	close(c.ready)
	params := `{"sessionId":"s1","toolCall":{"toolCallId":"t1","title":"rm x","kind":"execute","rawInput":{"command":"rm x"}},"options":[{"optionId":"a","name":"Allow","kind":"allow_once"},{"optionId":"r","name":"Reject","kind":"reject_once"}]}`
	if err := c.Request(json.RawMessage(`7`), "session/request_permission", json.RawMessage(params)); err != nil {
		t.Fatal(err)
	}
	for len(c.events) < cap(c.events) {
		c.events <- driver.Delta{}
	}
	done := make(chan error, 1)
	go func() { done <- c.Interrupt() }()
	select {
	case err := <-done:
		t.Logf("Interrupt returned: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("Interrupt waits to send events, which its caller is who takes")
	}
}
