package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

type claudeNamed struct{ *fakeDriver }

func (d claudeNamed) Agent(ctx context.Context) *nodev1.Agent {
	a := d.fakeDriver.Agent(ctx)
	a.Id = "claude"
	return a
}

func claudeManager(t *testing.T, st *store.Store, d *fakeDriver) *Manager {
	t.Helper()
	m, err := NewManager(t.Context(), st, new(published).publish, dirs(t.TempDir()), fakeAttachments{}, map[string]driver.Driver{"claude": claudeNamed{d}}, []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	eventually(t, "the catalog", func() bool {
		a, _ := m.agent("claude")
		return len(a.Models) > 0
	})
	return m
}

// TestForkSurvivesRestart starts a Claude fork that has no conversation of
// its own yet: it forks the source's, also after the node started again.
func TestForkSurvivesRestart(t *testing.T) {
	for _, restart := range []bool{false, true} {
		st := openStore(t)
		d1 := &fakeDriver{catalog: testCatalog()}
		m := claudeManager(t, st, d1)
		created, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "claude", Text: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		src, _ := m.Get(created.Name)
		waitState(t, src, nodev1.SessionState_SESSION_STATE_IDLE)

		forked, err := m.Fork(t.Context(), &nodev1.ForkSessionRequest{Session: created.Name})
		if err != nil {
			t.Fatal(err)
		}
		d := d1
		if restart {
			m.Close() // as when the hub replaces the daemon by another build
			d = &fakeDriver{catalog: testCatalog()}
			m = claudeManager(t, st, d)
		}
		fs, err := m.Get(forked.Name)
		if err != nil {
			t.Fatal(err)
		}
		if err := fs.Send(t.Context(), "continue in the fork", nil); err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		spec := d.specs[len(d.specs)-1]
		d.mu.Unlock()
		t.Logf("restart=%v: fork starts with Resume=%q Fork=%v", restart, spec.Resume, spec.Fork)
		if spec.Resume != "h1" || !spec.Fork {
			t.Errorf("restart=%v: the fork resumes the source's own conversation %q without forking it", restart, spec.Resume)
		}
	}
}

func itemIDs(t *testing.T, s *Session) []string {
	t.Helper()
	view, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range view.Items {
		ids = append(ids, it.Id)
	}
	return ids
}

// TestRewindKeepsOrderAcrossRestart rewinds twice with turns in between: the
// timeline a restarted node loads is in the order the running one showed.
func TestRewindKeepsOrderAcrossRestart(t *testing.T) {
	st := openStore(t)
	d := &fakeDriver{catalog: testCatalog()}
	m, _ := startManager(t, st, d)
	s, created := create(t, m, &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "fake", Text: "q1"})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	turn := func(text string) {
		t.Helper()
		if err := s.Send(t.Context(), text, nil); err != nil {
			t.Fatal(err)
		}
		eventually(t, "turn "+text, func() bool {
			view, _ := s.View(t.Context(), 0)
			last := view.Items[len(view.Items)-1]
			return view.Session.State == nodev1.SessionState_SESSION_STATE_IDLE && last.GetTurnEnd() != nil
		})
	}
	rewind := func(to int32) {
		t.Helper()
		if _, _, err := s.Rewind(t.Context(), to); err != nil {
			t.Fatal(err)
		}
	}
	turn("q2")
	turn("q3")
	rewind(2) // drops turn 3, appends notice A
	turn("q3b")
	rewind(1) // drops turns 2 and 3b, keeps notice A, appends notice B
	turn("q2b")

	live := itemIDs(t, s)
	m.Close()
	m2, _ := startManager(t, st, &fakeDriver{catalog: testCatalog()})
	s2, err := m2.Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	stored := itemIDs(t, s2)
	if !slices.Equal(live, stored) {
		t.Errorf("timeline order changed across a restart\n live:   %v\n stored: %v", kinds(t, s2, live), kinds(t, s2, stored))
	}
}

// kinds names the items by what they are, for a readable failure.
func kinds(t *testing.T, s *Session, ids []string) []string {
	view, _ := s.View(t.Context(), 0)
	byID := map[string]*nodev1.Item{}
	for _, it := range view.Items {
		byID[it.Id] = it
	}
	var out []string
	for _, id := range ids {
		it := byID[id]
		switch {
		case it.GetUser() != nil:
			out = append(out, "user:"+it.GetUser().Text)
		case it.GetText() != nil:
			out = append(out, "text:"+it.GetText().Text)
		case it.GetNotice() != nil:
			out = append(out, "notice:"+it.GetNotice().Text)
		case it.GetTurnEnd() != nil:
			out = append(out, "end")
		default:
			out = append(out, "?")
		}
	}
	return out
}

// TestDeleteWhenWorktreeStays deletes a session whose worktree git will not
// remove: the session is gone all the same, and the error says what stayed.
func TestDeleteWhenWorktreeStays(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "app")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-b", "main")
	git("commit", "--allow-empty", "-m", "initial")

	st := openStore(t)
	p := new(published)
	m, err := NewManager(t.Context(), st, p.publish, dirs(repo), fakeAttachments{}, map[string]driver.Driver{"fake": &fakeDriver{catalog: testCatalog()}}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	created, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "fake", WorktreeBranch: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	git("worktree", "lock", created.WorktreePath)

	err = m.Delete(t.Context(), created.Name, true)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "会话已删除") {
		t.Errorf("Delete: %v", err)
	}
	if _, err := os.Stat(created.WorktreePath); err != nil {
		t.Errorf("the worktree: %v", err)
	}
	if _, err := m.Get(created.Name); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("the session is still there: %v", err)
	}
	if stored, _ := st.Sessions(); len(stored) != 0 {
		t.Errorf("stored sessions %v", stored)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if last := p.events[len(p.events)-1]; last.GetSessionRemoved().GetName() != created.Name {
		t.Errorf("last event %v", last)
	}
}

// TestDeleteTwiceAtOnce has two clients delete a session at the same moment:
// it is deleted once, and the other client is told it is gone.
func TestDeleteTwiceAtOnce(t *testing.T) {
	st := openStore(t)
	p := new(published)
	m, err := NewManager(t.Context(), st, p.publish, dirs(t.TempDir()), fakeAttachments{}, map[string]driver.Driver{"fake": &fakeDriver{catalog: testCatalog()}}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	for range 20 {
		created, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "fake"})
		if err != nil {
			t.Fatal(err)
		}
		var (
			wg   sync.WaitGroup
			errs [2]error
		)
		for i := range errs {
			wg.Go(func() { errs[i] = m.Delete(t.Context(), created.Name, false) })
		}
		wg.Wait()
		if errs[0] != nil {
			errs[0], errs[1] = errs[1], errs[0]
		}
		if errs[0] != nil || connect.CodeOf(errs[1]) != connect.CodeNotFound {
			t.Fatalf("Delete: %v and %v", errs[0], errs[1])
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	removed := 0
	for _, ev := range p.events {
		if ev.GetSessionRemoved() != nil {
			removed++
		}
	}
	if removed != 20 {
		t.Errorf("%d sessions removed %d times", 20, removed)
	}
}
