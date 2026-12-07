package browser

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"connectrpc.com/connect/v2"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// detectBinary resolves the Chromium/Chrome/Edge binary without downloading.
func detectBinary() (string, error) {
	if env := os.Getenv("TRIZANO_BROWSER_BIN"); env != "" {
		if info, err := os.Stat(env); err == nil && !info.IsDir() {
			return env, nil
		}
		return "", connect.Errorf(connect.CodeFailedPrecondition, l10n.T("The browser set in TRIZANO_BROWSER_BIN doesn't exist: %s"), env)
	}

	for _, p := range platformCandidates() {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}

	for _, name := range pathNames() {
		if found, err := exec.LookPath(name); err == nil {
			return found, nil
		}
	}

	return "", connect.NewError(connect.CodeFailedPrecondition, installHint())
}

func platformCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	case "windows":
		var list []string
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if base == "" {
				continue
			}
			list = append(list,
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
			)
		}
		if local := os.Getenv("LocalAppData"); local != "" {
			list = append(list, filepath.Join(local, "Google", "Chrome", "Application", "chrome.exe"))
		}
		return list
	default:
		return []string{
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/usr/bin/microsoft-edge",
			"/snap/bin/chromium",
		}
	}
}

func pathNames() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"msedge.exe", "chrome.exe", "chromium.exe"}
	default:
		return []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge"}
	}
}

func installHint() string {
	switch runtime.GOOS {
	case "darwin":
		return l10n.T("No usable browser found (Chrome / Chromium / Edge). Install Google Chrome or run brew install --cask chromium, or set the path with TRIZANO_BROWSER_BIN.")
	case "windows":
		return l10n.T("No usable browser found (Edge / Chrome). Install Microsoft Edge or Google Chrome, or set the path with TRIZANO_BROWSER_BIN.")
	default:
		return l10n.T("No usable browser found (Chromium / Chrome / Edge). Install a browser first (e.g. apt install chromium fonts-noto-cjk; fonts-noto-cjk keeps CJK text from showing as boxes), or set the path with TRIZANO_BROWSER_BIN.")
	}
}
