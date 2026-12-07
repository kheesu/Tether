package hub_test

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/auth"
	"github.com/kheesu/tether/server/hub/store"
)

// TestBackupRestore backs up a data directory holding an identity key and
// one node, then restores it. The subtests run in order on the same
// directory, since each scrypt key derivation takes seconds under -race.
func TestBackupRestore(t *testing.T) {
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.New(filepath.Join(data, "identity.pem"), st, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNode(store.Node{ID: "box", Title: "box", Kind: store.NodeKindSSH, SSHHost: "box"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	identity, err := os.ReadFile(filepath.Join(data, "identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "hub.age")
	if err := hub.Backup(data, archive, "secret"); err != nil {
		t.Fatal(err)
	}

	t.Run("refused while a hub runs", func(t *testing.T) {
		ln, err := net.Listen("unix", hub.AdminSocket(data))
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		if err := hub.Restore(data, archive, "secret", true); err == nil {
			t.Fatal("restored while a hub listens on admin.sock")
		}
	})
	t.Run("wrong passphrase", func(t *testing.T) {
		if err := hub.Restore(data, archive, "wrong", true); err == nil {
			t.Fatal("restored with a wrong passphrase")
		}
		if _, err := os.Stat(filepath.Join(data, "identity.pem")); err != nil {
			t.Fatalf("data directory changed: %v", err)
		}
	})
	t.Run("round trip", func(t *testing.T) {
		if err := hub.Restore(data, archive, "secret", true); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(data, "identity.pem")); err != nil || !bytes.Equal(got, identity) {
			t.Errorf("restored identity.pem differs: %v", err)
		}
		st, err := store.Open(filepath.Join(data, "hub.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if _, err := st.Node("box"); err != nil {
			t.Errorf("restored node: %v", err)
		}
	})
}
