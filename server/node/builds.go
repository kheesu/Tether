package node

import (
	"cmp"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kheesu/tether/server/internal/buildid"
	"github.com/kheesu/tether/server/internal/version"
)

// buildDir is the name of a directory the hub installs a build of the node
// program in: the build id.
var buildDir = regexp.MustCompile(`^[0-9a-f]{12}$`)

// pruneBuilds removes the builds of the node program that the hub installed
// beside exe, in <remote-dir>/bin/<build>/, but the newest of them: a daemon
// of the build before may still run until its turns end, and it is what to
// roll back to. A program not in a directory named for its build, like the
// node beside the hub, has nothing to prune.
func pruneBuilds(exe string) {
	build, err := buildid.Of(exe)
	if err != nil {
		slog.Warn("could not tell the node program's build", "err", err)
		return
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != build {
		return
	}
	root := filepath.Dir(dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		slog.Warn("could not list the installed builds", "dir", root, "err", err)
		return
	}
	type installed struct {
		name string
		at   time.Time
	}
	var others []installed
	for _, e := range entries {
		if !e.IsDir() || e.Name() == build || !buildDir.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			// Removed since it was listed.
			continue
		}
		others = append(others, installed{e.Name(), info.ModTime()})
	}
	slices.SortFunc(others, func(a, b installed) int { return b.at.Compare(a.at) })
	for _, o := range others[min(1, len(others)):] {
		// On Windows the program of a daemon still running cannot go.
		if err := os.RemoveAll(filepath.Join(root, o.name)); err != nil {
			slog.Warn("could not remove an old build", "build", o.name, "err", err)
			continue
		}
		slog.Info("removed an old build", "build", o.name)
	}
}

// NewestBuild inspects <root>/bin/<build>/tether-node and returns the path of a
// newer installed build to hand off to on startup, or "" if the current binary
// should keep running.
func NewestBuild(layout Layout) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	selfBuild, err := buildid.Of(exe)
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return selectNewestBuild(filepath.Join(layout.Root, "bin"), selfBuild, version.Version, info.ModTime())
}

func selectNewestBuild(binDir, selfBuild, selfVersion string, selfModTime time.Time) string {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return ""
	}
	binName := "tether-node"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	type candidate struct {
		build   string
		exe     string
		ver     string
		modTime time.Time
	}
	var cands []candidate
	allRelease := true
	for _, e := range entries {
		if !e.IsDir() || !buildDir.MatchString(e.Name()) {
			continue
		}
		exe := filepath.Join(binDir, e.Name(), binName)
		info, err := os.Stat(exe)
		if err != nil || info.IsDir() {
			continue
		}
		var ver string
		if raw, err := os.ReadFile(filepath.Join(binDir, e.Name(), "version")); err == nil {
			ver = strings.TrimSpace(string(raw))
		}
		if !version.IsRelease(ver) {
			allRelease = false
		}
		cands = append(cands, candidate{
			build:   e.Name(),
			exe:     exe,
			ver:     ver,
			modTime: info.ModTime(),
		})
	}
	if len(cands) == 0 {
		return ""
	}
	best := slices.MaxFunc(cands, func(a, b candidate) int {
		if allRelease {
			if c := version.Compare(a.ver, b.ver); c != 0 {
				return c
			}
		}
		if c := a.modTime.Compare(b.modTime); c != 0 {
			return c
		}
		return cmp.Compare(a.build, b.build)
	})
	if best.build == selfBuild {
		return ""
	}
	if version.IsRelease(selfVersion) && version.IsRelease(best.ver) {
		if version.Compare(best.ver, selfVersion) > 0 {
			return best.exe
		}
		return ""
	}
	// A development build on either side: the one installed last wins, so a
	// program installed by hand after the entry's last push keeps running.
	if best.modTime.After(selfModTime) {
		return best.exe
	}
	return ""
}
