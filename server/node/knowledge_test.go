package node

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

func TestSessionKnowledgePinning(t *testing.T) {
	fakeClaude(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	n, err := Open(ctx, Layout{Root: t.TempDir()}, stop)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()

	srv := httptest.NewServer(n.Handler())
	defer srv.Close()
	c := connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL))
	wsClient := nodev1connect.NewWorkspaceServiceClient(c)
	knowClient := nodev1connect.NewKnowledgeServiceClient(c)
	sessClient := nodev1connect.NewSessionServiceClient(c)

	ws1, err := wsClient.CreateWorkspace(ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ws2, err := wsClient.CreateWorkspace(ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	noteRes, err := knowClient.CreateNote(ctx, &nodev1.CreateNoteRequest{
		Workspace: ws1.Workspace.Name,
		Body:      "# Auth Rules\nAlways check P-256 signatures.",
	})
	if err != nil {
		t.Fatal(err)
	}
	planRes, err := knowClient.CreatePlan(ctx, &nodev1.CreatePlanRequest{
		Workspace: ws1.Workspace.Name,
		Title:     "Sync Plan",
		Body:      "## Steps\n- [ ] wire pins\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	otherNote, err := knowClient.CreateNote(ctx, &nodev1.CreateNoteRequest{
		Workspace: ws2.Workspace.Name,
		Body:      "Other workspace note",
	})
	if err != nil {
		t.Fatal(err)
	}

	created, err := sessClient.CreateSession(ctx, &nodev1.CreateSessionRequest{
		Workspace: ws1.Workspace.Name,
		Agent:     "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessName := created.Session.Name

	// Pinning a note from another workspace must be rejected.
	if _, err := sessClient.UpdateSession(ctx, &nodev1.UpdateSessionRequest{
		Name:          sessName,
		KnowledgePins: &nodev1.KnowledgePins{Names: []string{otherNote.Note.Name}},
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cross-workspace pin: err = %v, want InvalidArgument", err)
	}

	// Pin note and plan onto session.
	updated, err := sessClient.UpdateSession(ctx, &nodev1.UpdateSessionRequest{
		Name:          sessName,
		KnowledgePins: &nodev1.KnowledgePins{Names: []string{noteRes.Note.Name, planRes.Plan.Name}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Session.KnowledgePins) != 2 {
		t.Fatalf("KnowledgePins = %v, want 2", updated.Session.KnowledgePins)
	}

	sendAndWait := func(text string, wantUserTurns int) (*nodev1.UserMessage, string) {
		t.Helper()
		if _, err := sessClient.SendMessage(ctx, &nodev1.SendMessageRequest{
			Session: sessName,
			Text:    text,
		}); err != nil {
			t.Fatal(err)
		}
		var view *nodev1.GetSessionViewResponse
		eventually(t, "turn to finish", func() bool {
			v, err := sessClient.GetSessionView(ctx, &nodev1.GetSessionViewRequest{Name: sessName})
			if err != nil {
				return false
			}
			view = v
			ends := 0
			for _, it := range v.Items {
				if it.GetTurnEnd() != nil {
					ends++
				}
			}
			return v.Session.State == nodev1.SessionState_SESSION_STATE_IDLE && ends >= wantUserTurns
		})
		var lastUser *nodev1.UserMessage
		var lastAssistant string
		for _, it := range view.Items {
			if u := it.GetUser(); u != nil {
				lastUser = u
			}
			if a := it.GetText(); a != nil {
				lastAssistant = a.Text
			}
		}
		return lastUser, lastAssistant
	}

	// Turn 1: first send attaches note and plan content and records UserMessage.pinned.
	u1, a1 := sendAndWait("hello first", 1)
	if u1.Text != "hello first" {
		t.Fatalf("turn 1 UserMessage.Text = %q, want clean original", u1.Text)
	}
	if len(u1.Pinned) != 2 || !u1.Pinned[0].Attached || u1.Pinned[0].Name != noteRes.Note.Name || !u1.Pinned[1].Attached || u1.Pinned[1].Name != planRes.Plan.Name {
		t.Fatalf("turn 1 UserMessage.Pinned = %+v", u1.Pinned)
	}
	for _, want := range []string{
		"<tether-pinned>",
		`<note title="Auth Rules">`,
		"Always check P-256 signatures.",
		`<plan title="Sync Plan" path="` + planRes.Plan.Path + `">`,
		"- [ ] wire pins",
		"</tether-pinned>",
		"hello first",
	} {
		if !strings.Contains(a1, want) {
			t.Fatalf("turn 1 agent input missing %q:\n%s", want, a1)
		}
	}

	// Turn 2: unchanged pins and content -> nothing attached.
	u2, a2 := sendAndWait("hello second", 2)
	if u2.Text != "hello second" || len(u2.Pinned) != 0 {
		t.Fatalf("turn 2 user = %+v, want clean text and no pinned", u2)
	}
	if strings.Contains(a2, "<tether-pinned>") || a2 != "echo: hello second" {
		t.Fatalf("turn 2 agent input unexpectedly carried pinned block:\n%s", a2)
	}

	// Turn 3: detach note (keep plan) -> UserMessage.pinned has plan attached=true and note attached=false.
	if _, err := sessClient.UpdateSession(ctx, &nodev1.UpdateSessionRequest{
		Name:          sessName,
		KnowledgePins: &nodev1.KnowledgePins{Names: []string{planRes.Plan.Name}},
	}); err != nil {
		t.Fatal(err)
	}
	u3, a3 := sendAndWait("hello third", 3)
	if u3.Text != "hello third" {
		t.Fatalf("turn 3 UserMessage.Text = %q", u3.Text)
	}
	if len(u3.Pinned) != 2 ||
		u3.Pinned[0].Name != planRes.Plan.Name || !u3.Pinned[0].Attached ||
		u3.Pinned[1].Name != noteRes.Note.Name || u3.Pinned[1].Attached {
		t.Fatalf("turn 3 UserMessage.Pinned = %+v, want plan(attached=true) + note(attached=false)", u3.Pinned)
	}
	if !strings.Contains(a3, "No longer attached: Auth Rules (stop relying on them)") {
		t.Fatalf("turn 3 agent input missing detach notice:\n%s", a3)
	}
}
