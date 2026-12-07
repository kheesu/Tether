package hub_test

import (
	"strings"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/node"
)

// TestNodeOutlivesHub stops the hub while two sessions wait for approval.
// The owner approves one on the node, whose session runs on; the other
// keeps waiting. A new hub shows both as the node left them.
func TestNodeOutlivesHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	approved := createSession(t, th, th.local, "please run it")
	approvedPrompt := pendingPrompt(t, th, approved)
	waiting := createSession(t, th, th.local, "please run it")
	waitingPrompt := pendingPrompt(t, th, waiting)
	th.stop()

	admin := func(args ...string) string {
		var out strings.Builder
		if err := node.RunAdminCLI(t.Context(), append([]string{"--root", th.cfg.Local.Root}, args...), &out); err != nil {
			t.Fatalf("admin %v: %v", args, err)
		}
		return out.String()
	}
	admin("answer", approved, approvedPrompt)
	for deadline := time.Now().Add(15 * time.Second); !strings.Contains(admin("show", approved), "[轮次结束]"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session did not run on without the hub")
		}
	}

	th = th.restart(t)
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: approved})
	if err != nil {
		t.Fatal(err)
	}
	assertTurnEnd(t, view)
	view, err = sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: waiting})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range view.Items {
		if it.Id == waitingPrompt && it.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_PENDING {
			t.Fatalf("prompt %v after the hub was down, want pending", it)
		}
	}
	if _, err := sessions.AnswerPrompt(th.ctx, &nodev1.AnswerPromptRequest{Session: waiting, Item: waitingPrompt, Option: "allow"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "the waiting session's turn to end", turnEnded(waiting))
}

// pendingPrompt waits for a prompt of the session to be pending and returns
// its id.
func pendingPrompt(t *testing.T, th *testHub, session string) string {
	t.Helper()
	var id string
	waitFor(t, th.events, "pending prompt", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		for _, it := range items.GetUpsert() {
			if items.GetSession() == session && it.GetPrompt().GetState() == nodev1.PromptState_PROMPT_STATE_PENDING {
				id = it.Id
				return true
			}
		}
		return false
	})
	return id
}
