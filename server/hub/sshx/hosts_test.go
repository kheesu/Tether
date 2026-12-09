package sshx

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHosts(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	config := filepath.Join(dir, "config")
	os.WriteFile(config, []byte(`# comment
Include conf.d/*
Host deck laptop
  HostName 10.0.0.2
Host *.internal !bad
Host=vps
Match host x
Host deck
`), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "a"), []byte("Host lab\n"), 0o600)
	t.Setenv("HOME", dir)
	// A relative Include is in ~/.ssh; this config stands in for it.
	os.MkdirAll(filepath.Join(dir, ".ssh"), 0o700)
	os.Rename(filepath.Join(dir, "conf.d"), filepath.Join(dir, ".ssh", "conf.d"))
	got, err := (&Client{ConfigFile: config}).Hosts()
	if err != nil || !slices.Equal(got, []string{"lab", "deck", "laptop", "vps"}) {
		t.Fatalf("hosts %v %v", got, err)
	}
	if got, err := (&Client{ConfigFile: filepath.Join(dir, "missing")}).Hosts(); err != nil || len(got) != 0 {
		t.Fatalf("missing config: %v %v", got, err)
	}
}
