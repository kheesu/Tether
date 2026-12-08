package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/kheesu/tether/server/internal/l10n"
	"github.com/kheesu/tether/server/internal/service"
	"github.com/kheesu/tether/server/internal/version"
)

// releaseRepo is where release archives are published.
const releaseRepo = "kheesu/Tether"

const upgradeUsage = `usage:
  tether-hub upgrade [--version X.Y.Z] [--check] [--force] [--no-restart] [--data DIR]

Replaces the programs next to this tether-hub (the hub, the local node and
the node programs for other machines) with a release, then restarts the
background service. The hub's state directory is left alone, so devices stay
signed in. The previous programs are kept as <dir>.prev.

  --version X.Y.Z  install this release instead of the latest (may go back)
  --check          only say whether a newer release exists
  --force          reinstall the same release, or replace a development build
  --no-restart     install without restarting the service

TETHER_RELEASE_BASE overrides the download address (a mirror, or local tests).
`

func runUpgrade(defaultData string, args []string) error {
	fs := flag.NewFlagSet("upgrade", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, upgradeUsage) }
	dataDir := fs.String("data", defaultData, "the hub's state directory")
	want := fs.String("version", "", "release to install (default: the latest)")
	check := fs.Bool("check", false, "only report whether a newer release exists")
	force := fs.Bool("force", false, "reinstall the same release or replace a development build")
	noRestart := fs.Bool("no-restart", false, "do not restart the background service")
	fs.Parse(args)
	if fs.NArg() != 0 {
		fs.Usage()
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cur := version.Version
	target := strings.TrimPrefix(*want, "v")
	if target == "" {
		latest, err := latestRelease(ctx)
		if err != nil {
			return err
		}
		target = latest
	}
	if !version.IsRelease(target) {
		return fmt.Errorf(l10n.T("%q is not a release version (X.Y.Z)"), target)
	}

	switch {
	case !version.IsRelease(cur):
		fmt.Printf(l10n.T("This is a development build (%s); the latest release is %s.\n"), cur, target)
		if *check {
			return nil
		}
		if !*force {
			return errors.New(l10n.T("refusing to replace a development build; pass --force to install the release over it"))
		}
	case version.Compare(target, cur) == 0:
		fmt.Printf(l10n.T("Already at %s.\n"), cur)
		if *check || !*force {
			return nil
		}
	case version.Compare(target, cur) > 0:
		fmt.Printf(l10n.T("Upgrading %s → %s\n"), cur, target)
		if *check {
			return nil
		}
	default:
		if *want == "" {
			fmt.Printf(l10n.T("This build (%s) is newer than the latest release (%s).\n"), cur, target)
			return nil
		}
		if *check {
			fmt.Printf(l10n.T("%s is older than this build (%s).\n"), target, cur)
			return nil
		}
		fmt.Printf(l10n.T("Going back %s → %s\n"), cur, target)
	}

	appDir, err := installDir()
	if err != nil {
		return err
	}
	if err := installRelease(ctx, target, appDir); err != nil {
		return err
	}
	fmt.Printf(l10n.T("Installed %s into %s (previous programs in %s.prev)\n"), target, appDir, appDir)

	if *noRestart {
		fmt.Println(l10n.T("Restart the hub to run the new version."))
		return nil
	}
	return restartHub(ctx, *dataDir)
}

// latestRelease asks GitHub where /releases/latest redirects to, which needs
// no API token and has no rate limit.
func latestRelease(ctx context.Context) (string, error) {
	if base := os.Getenv("TETHER_RELEASE_BASE"); base != "" {
		return "", errors.New(l10n.T("with TETHER_RELEASE_BASE set, name the release with --version"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/"+releaseRepo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf(l10n.T("couldn't look up the latest release: %w"), err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	_, tag, ok := strings.Cut(loc, "/releases/tag/")
	if !ok || tag == "" {
		return "", fmt.Errorf(l10n.T("couldn't look up the latest release: unexpected answer %s %q"), resp.Status, loc)
	}
	return strings.TrimPrefix(tag, "v"), nil
}

// installDir is the directory of the running program, symlinks resolved:
// ~/.tether/app for an install made by setup.sh.
func installDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	return filepath.Dir(exe), nil
}

func releaseBase(ver string) string {
	if base := os.Getenv("TETHER_RELEASE_BASE"); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "https://github.com/" + releaseRepo + "/releases/download/v" + ver
}

// installRelease downloads the hub archive of ver for this platform, checks
// it against SHA256SUMS and swaps it in for appDir, keeping appDir.prev.
func installRelease(ctx context.Context, ver, appDir string) error {
	platform := runtime.GOOS + "_" + runtime.GOARCH
	asset := "tether_" + ver + "_" + platform + ".tar.gz"
	base := releaseBase(ver)

	sums, err := fetch(ctx, base+"/SHA256SUMS", 1<<20)
	if err != nil {
		return err
	}
	wantSum, err := lookupSum(sums, asset)
	if err != nil {
		return err
	}

	parent := filepath.Dir(appDir)
	stage, err := os.MkdirTemp(parent, ".app-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	archive := filepath.Join(stage, asset)
	fmt.Printf(l10n.T("Downloading %s\n"), base+"/"+asset)
	gotSum, err := download(ctx, base+"/"+asset, archive)
	if err != nil {
		return err
	}
	if gotSum != wantSum {
		return fmt.Errorf(l10n.T("checksum mismatch for %s: expected %s, got %s"), asset, wantSum, gotSum)
	}

	tree := filepath.Join(stage, "tree")
	if err := extractTarGz(archive, tree); err != nil {
		return fmt.Errorf(l10n.T("couldn't unpack %s: %w"), asset, err)
	}
	newDir := tree
	if sub := filepath.Join(tree, "tether_"+platform); isDir(sub) {
		newDir = sub
	}
	hubName := "tether-hub"
	if runtime.GOOS == "windows" {
		hubName += ".exe"
	}
	if !fileExists(filepath.Join(newDir, hubName)) {
		return fmt.Errorf(l10n.T("%s has no %s"), asset, hubName)
	}

	prev := appDir + ".prev"
	if err := os.RemoveAll(prev); err != nil {
		return err
	}
	if err := os.Rename(appDir, prev); err != nil {
		return err
	}
	if err := os.Rename(newDir, appDir); err != nil {
		if rerr := os.Rename(prev, appDir); rerr != nil {
			return fmt.Errorf(l10n.T("couldn't put the new programs in place (%v), nor the old ones back (%v); they are in %s"), err, rerr, prev)
		}
		return err
	}
	return nil
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// download writes url to dst and returns its SHA-256 in hex.
func download(ctx context.Context, url, dst string) (string, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		return "", fmt.Errorf(l10n.T("couldn't download %s: %w"), url, err)
	}
	return hex.EncodeToString(h.Sum(nil)), f.Close()
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf(l10n.T("couldn't download %s: %w"), url, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf(l10n.T("couldn't download %s: %s"), url, resp.Status)
	}
	return resp, nil
}

// lookupSum finds asset in a sha256sum listing ("<hex>  [*]name").
func lookupSum(sums []byte, asset string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name == asset {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf(l10n.T("the release has no %s (no hub archive for this platform?)"), asset)
}

// extractTarGz unpacks regular files and directories into dst, refusing
// entries that would land outside it.
func extractTarGz(archive, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(hdr.Name)
		if name == "." {
			continue
		}
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("unsafe path %q", hdr.Name)
		}
		out := filepath.Join(dst, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				return err
			}
			w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o755|0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(w, tr); err != nil {
				w.Close()
				return err
			}
			if err := w.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported entry %q", hdr.Name)
		}
	}
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// restartHub restarts the background service and waits for the hub to
// answer again.
func restartHub(ctx context.Context, dataDir string) error {
	st, err := service.Query("tether-hub")
	if err != nil {
		return err
	}
	if !st.Installed {
		fmt.Println(l10n.T("No background service is installed; restart the hub yourself to run the new version."))
		return nil
	}
	pidFile := filepath.Join(dataDir, "hub.pid")
	oldPID, _ := os.ReadFile(pidFile)
	fmt.Println(l10n.T("Restarting the tether-hub service. Running agent turns on this hub's own node are interrupted."))
	if err := service.Restart("tether-hub"); err != nil {
		return err
	}
	listen := "127.0.0.1:47900"
	if cfg, ok := loadSetupConfig(dataDir); ok && cfg.Listen != "" {
		listen = cfg.Listen
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	// Wait for the new process, so the probe doesn't reach the old one.
	deadline := time.Now().Add(60 * time.Second)
	for {
		cur, _ := os.ReadFile(pidFile)
		if len(cur) > 0 && string(cur) != string(oldPID) {
			break
		}
		if time.Now().After(deadline) {
			return errors.New(l10n.T("the hub didn't restart within a minute; see tether-hub logs"))
		}
		time.Sleep(250 * time.Millisecond)
	}
	if _, _, err := waitProbeHub(ctx, "http://127.0.0.1:"+port, time.Until(deadline)); err != nil {
		return fmt.Errorf(l10n.T("the hub didn't come back after the restart (%v); see tether-hub logs, or go back by moving the .prev directory into place"), err)
	}
	fmt.Println(l10n.T("The hub is running the new version."))
	return nil
}
