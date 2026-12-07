package hub_test

import (
	"path/filepath"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestRateLimitsThroughHub checks that GetRateLimits{refresh:true} returns
// both Claude and Codex limits through the hub, and that running a turn on
// each agent publishes RateLimitsChanged from their passive events.
func TestRateLimitsThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("FAKECODEX_EMAIL", "codex@example.com")

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	api := th.client("/nodes/" + th.local)
	usage := nodev1connect.NewUsageServiceClient(api)

	res, err := usage.GetRateLimits(th.ctx, &nodev1.GetRateLimitsRequest{Refresh: true})
	if err != nil {
		t.Fatalf("GetRateLimits: %v", err)
	}
	byAgent := map[string]*nodev1.AgentRateLimits{}
	for _, a := range res.Agents {
		byAgent[a.Agent] = a
	}

	cl := byAgent["claude"]
	if cl == nil || cl.Status != nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK ||
		cl.AccountKey != "dev@example.com" || cl.AccountLabel != "dev@example.com" || cl.Plan != "max" ||
		len(cl.Windows) != 2 || cl.Windows[0].Id != "five_hour" || cl.Windows[0].UsedPercent != 42 ||
		cl.Windows[0].WindowMinutes != 300 || cl.Windows[1].Id != "seven_day" || cl.Windows[1].UsedPercent != 18 ||
		cl.UpdateTime == nil {
		t.Fatalf("claude rate limits = %v", cl)
	}

	cx := byAgent["codex"]
	if cx == nil || cx.Status != nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK ||
		cx.AccountKey != "codex@example.com" || cx.AccountLabel != "codex@example.com" || cx.Plan != "pro" ||
		cx.Credits == nil || len(cx.Windows) != 3 ||
		cx.Windows[0].Id != "codex/primary" || cx.Windows[0].UsedPercent != 12 || cx.Windows[0].Name != "" ||
		cx.Windows[1].Id != "codex/secondary" || cx.Windows[1].UsedPercent != 24 ||
		cx.Windows[2].Id != "codex_bengalfox/primary" || cx.Windows[2].Name != "GPT-5.3-Codex-Spark" || cx.Windows[2].UsedPercent != 5 ||
		cx.UpdateTime == nil {
		t.Fatalf("codex rate limits = %v", cx)
	}

	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sessions := nodev1connect.NewSessionServiceClient(api)

	runAndAwaitRateLimit := func(agent, wantWinID string, wantPct float64, wantWindows int) {
		t.Helper()
		created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
			Workspace: ws.Workspace.Name,
			Agent:     agent,
			Text:      "hello",
		})
		if err != nil {
			t.Fatalf("CreateSession(%s): %v", agent, err)
		}
		var sawRL, sawIdle bool
		deadline := time.After(30 * time.Second)
		for !sawRL || !sawIdle {
			select {
			case ev, ok := <-th.events:
				if !ok {
					t.Fatalf("%s: event stream closed (sawRL=%v sawIdle=%v)", agent, sawRL, sawIdle)
				}
				if rl := ev.GetNodeEvent().GetEvent().GetRateLimits().GetLimits(); rl != nil && rl.Agent == agent {
					for _, w := range rl.Windows {
						if w.Id == wantWinID && w.UsedPercent == wantPct && len(rl.Windows) == wantWindows {
							sawRL = true
						}
					}
				}
				if sessionIdle(created.Session.Name)(ev) {
					sawIdle = true
				}
			case <-deadline:
				t.Fatalf("%s: timed out waiting for RateLimitsChanged and idle (sawRL=%v sawIdle=%v)", agent, sawRL, sawIdle)
			}
		}
	}

	runAndAwaitRateLimit("claude", "five_hour", 45, 2)
	runAndAwaitRateLimit("codex", "codex/primary", 18, 3)

	// Drain is not needed; verify a non-refresh read still returns both agents.
	cached, err := usage.GetRateLimits(th.ctx, &nodev1.GetRateLimitsRequest{})
	if err != nil {
		t.Fatalf("cached GetRateLimits: %v", err)
	}
	cachedByAgent := map[string]*nodev1.AgentRateLimits{}
	for _, a := range cached.Agents {
		cachedByAgent[a.Agent] = a
	}
	if cachedByAgent["claude"] == nil || cachedByAgent["codex"] == nil {
		t.Fatalf("cached GetRateLimits = %v", cached)
	}
}
