package session

import (
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// TestAttachmentsGoWithTheirSessions deletes a session with an attachment
// that a fork of it shows too: the file stays until the fork is deleted.
func TestAttachmentsGoWithTheirSessions(t *testing.T) {
	files := fakeAttachments{"att-00000001": {ID: "att-00000001", Name: "shot.png"}}
	m, err := NewManager(t.Context(), openStore(t), new(published).publish, dirs(t.TempDir()), files, map[string]driver.Driver{"fake": &fakeDriver{catalog: testCatalog()}}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	eventually(t, "the catalog", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})
	s, created := create(t, m, &nodev1.CreateSessionRequest{Text: "look", Attachments: []string{"att-00000001"}})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	fork, err := m.Fork(t.Context(), &nodev1.ForkSessionRequest{Session: created.Name})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(t.Context(), created.Name, false); err != nil || len(files) != 1 {
		t.Fatalf("deleting the source: %v, files %v", err, files)
	}
	if err := m.Delete(t.Context(), fork.Name, false); err != nil || len(files) != 0 {
		t.Fatalf("deleting the fork: %v, files %v", err, files)
	}
}
