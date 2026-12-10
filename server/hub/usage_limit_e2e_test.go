package hub_test

import (
	"path/filepath"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestUsageLimitThroughHub checks that a turn the account's usage limit
// stops leaves Claude and Codex sessions failed with usage_limit set to
// when the limit resets, and that the next turn clears it.
func TestUsageLimitThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	api := th.client("/nodes/" + th.local)
	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sessions := nodev1connect.NewSessionServiceClient(api)

	for _, tc := range []struct {
		agent string
		reset time.Time
	}{
		// The rejected rate_limit_event's resetsAt.
		{"claude", time.Unix(1796392800, 0)},
		// The used-up window's resetsAt.
		{"codex", time.Unix(1796392800, 0)},
	} {
		created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{Workspace: ws.Workspace.Name, Agent: tc.agent, Text: "limit-hit"})
		if err != nil {
			t.Fatalf("CreateSession(%s): %v", tc.agent, err)
		}
		name := created.Session.Name
		ev := waitFor(t, th.events, tc.agent+" failed on the limit", func(ev *hubv1.Event) bool {
			s := ev.GetNodeEvent().GetEvent().GetSession().GetSession()
			return s.GetName() == name && s.GetState() == nodev1.SessionState_SESSION_STATE_FAILED
		})
		s := ev.GetNodeEvent().GetEvent().GetSession().GetSession()
		if got := s.GetUsageLimit().GetResetTime(); got == nil || !got.AsTime().Equal(tc.reset) {
			t.Fatalf("%s: usage_limit = %v, want reset %v", tc.agent, s.GetUsageLimit(), tc.reset)
		}

		if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{Session: name, Text: "hello"}); err != nil {
			t.Fatalf("SendMessage(%s): %v", tc.agent, err)
		}
		ev = waitFor(t, th.events, tc.agent+" running again", func(ev *hubv1.Event) bool {
			s := ev.GetNodeEvent().GetEvent().GetSession().GetSession()
			return s.GetName() == name && s.GetState() == nodev1.SessionState_SESSION_STATE_RUNNING
		})
		if lim := ev.GetNodeEvent().GetEvent().GetSession().GetSession().GetUsageLimit(); lim != nil {
			t.Fatalf("%s: usage_limit = %v while running", tc.agent, lim)
		}
		waitFor(t, th.events, tc.agent+" idle", sessionIdle(name))
	}
}
