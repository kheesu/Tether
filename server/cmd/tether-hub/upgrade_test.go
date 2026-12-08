package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type tarEntry struct {
	name, body string
	mode       int64
	dir        bool
}

func makeTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.dir {
			hdr.Typeflag, hdr.Size = tar.TypeDir, 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// serveRelease serves files as a release directory and points
// TETHER_RELEASE_BASE at it.
func serveRelease(t *testing.T, files map[string][]byte) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("TETHER_RELEASE_BASE", srv.URL)
}

func sumLine(name string, b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]) + "  " + name + "\n"
}

func TestInstallRelease(t *testing.T) {
	platform := runtime.GOOS + "_" + runtime.GOARCH
	asset := "tether_9.9.9_" + platform + ".tar.gz"
	archive := makeTarGz(t, []tarEntry{
		{name: "tether_" + platform + "/", dir: true, mode: 0o755},
		{name: "tether_" + platform + "/tether-hub", body: "new hub", mode: 0o755},
		{name: "tether_" + platform + "/tether-node", body: "new node", mode: 0o755},
		{name: "tether_" + platform + "/dist/tether-node_linux_arm64", body: "dist", mode: 0o755},
	})

	root := t.TempDir()
	app := filepath.Join(root, "app")
	os.MkdirAll(app, 0o755)
	os.WriteFile(filepath.Join(app, "tether-hub"), []byte("old hub"), 0o755)

	t.Run("swaps the programs and keeps the previous ones", func(t *testing.T) {
		serveRelease(t, map[string][]byte{
			"SHA256SUMS": []byte(sumLine("other.tar.gz", nil) + sumLine(asset, archive)),
			asset:        archive,
		})
		if err := installRelease(context.Background(), "9.9.9", app); err != nil {
			t.Fatal(err)
		}
		for file, want := range map[string]string{
			"app/tether-hub":                   "new hub",
			"app/tether-node":                  "new node",
			"app/dist/tether-node_linux_arm64": "dist",
			"app.prev/tether-hub":              "old hub",
		} {
			got, err := os.ReadFile(filepath.Join(root, file))
			if err != nil || string(got) != want {
				t.Errorf("%s = %q, %v; want %q", file, got, err, want)
			}
		}
		if runtime.GOOS != "windows" {
			if st, _ := os.Stat(filepath.Join(app, "tether-hub")); st.Mode().Perm()&0o100 == 0 {
				t.Errorf("tether-hub is not executable: %v", st.Mode())
			}
		}
		left, _ := filepath.Glob(filepath.Join(root, ".app-stage-*"))
		if len(left) != 0 {
			t.Errorf("staging directories left behind: %v", left)
		}
	})

	t.Run("refuses a checksum mismatch and leaves the install alone", func(t *testing.T) {
		serveRelease(t, map[string][]byte{
			"SHA256SUMS": []byte(sumLine(asset, []byte("something else"))),
			asset:        archive,
		})
		err := installRelease(context.Background(), "9.9.9", app)
		if err == nil || !strings.Contains(err.Error(), asset) {
			t.Fatalf("err = %v, want a checksum error", err)
		}
		if got, _ := os.ReadFile(filepath.Join(app, "tether-hub")); string(got) != "new hub" {
			t.Errorf("install changed: %q", got)
		}
	})

	t.Run("refuses a release without this platform's archive", func(t *testing.T) {
		serveRelease(t, map[string][]byte{"SHA256SUMS": []byte(sumLine("tether_9.9.9_plan9_mips.tar.gz", nil))})
		if err := installRelease(context.Background(), "9.9.9", app); err == nil {
			t.Fatal("no error")
		}
	})
}

func TestExtractTarGzRefusesEscapes(t *testing.T) {
	for _, name := range []string{"../evil", "/etc/evil", "a/../../evil"} {
		dir := t.TempDir()
		f := filepath.Join(dir, "a.tar.gz")
		os.WriteFile(f, makeTarGz(t, []tarEntry{{name: name, body: "x", mode: 0o644}}), 0o644)
		if err := extractTarGz(f, filepath.Join(dir, "out")); err == nil {
			t.Errorf("%s: extracted", name)
		}
	}
}

func TestLookupSum(t *testing.T) {
	sums := []byte("AB12  *tether_1.0.0_linux_arm64.tar.gz\ncd34  ./tether-node_linux_arm64\n")
	for name, want := range map[string]string{
		"tether_1.0.0_linux_arm64.tar.gz": "ab12",
		"tether-node_linux_arm64":         "cd34",
	} {
		if got, err := lookupSum(sums, name); err != nil || got != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := lookupSum(sums, "missing"); err == nil {
		t.Error("missing asset found")
	}
}
