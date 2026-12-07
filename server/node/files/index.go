package files

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

const (
	// maxCandidates and listTime bound the listing of a workspace's files,
	// whichever comes first.
	maxCandidates = 50_000
	listTime      = 2 * time.Second
	// indexTTL is how long a listing is reused, so that typing an @ mention
	// does not run git on every key.
	indexTTL = 15 * time.Second
)

// Index searches the files of workspaces. Its zero value is ready to use.
type Index struct {
	mu       sync.Mutex
	listings map[string]listing
}

// listing is a workspace's searchable paths as of a time.
type listing struct {
	time  time.Time
	cands []candidate
}

// Invalidate drops the cached listing of dir, so the next search sees newly
// uploaded files right away.
func (x *Index) Invalidate(dir string) {
	x.mu.Lock()
	delete(x.listings, dir)
	x.mu.Unlock()
}

// Search fuzzy-matches the paths of the files and directories in the
// workspace at dir, best match first.
func (x *Index) Search(ctx context.Context, dir, query string, limit int) ([]*nodev1.FileMatch, error) {
	cands, err := x.candidates(ctx, dir)
	if err != nil {
		return nil, err
	}
	return rank(cands, query, limit), nil
}

// candidates returns the workspace's paths, listed at most indexTTL ago.
func (x *Index) candidates(ctx context.Context, dir string) ([]candidate, error) {
	x.mu.Lock()
	l, ok := x.listings[dir]
	x.mu.Unlock()
	if ok && time.Since(l.time) < indexTTL {
		return l.cands, nil
	}
	files, err := list(ctx, dir)
	if err != nil {
		return nil, err
	}
	l = listing{time.Now(), withDirectories(files)}
	x.mu.Lock()
	if x.listings == nil {
		x.listings = make(map[string]listing)
	}
	x.listings[dir] = l
	x.mu.Unlock()
	return l.cands, nil
}

// list lists the files of the workspace at dir that git does not ignore,
// or, outside a work tree, all files but those in .git and node_modules.
func list(ctx context.Context, dir string) ([]string, error) {
	// A listing cut short by a canceled request would be reused.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listTime)
	defer cancel()
	out, err := git(ctx, dir, nil, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil && ctx.Err() == nil {
		return walk(ctx, dir)
	}
	// What git listed before the time ran out ends in a partial path.
	files := strings.Split(string(out), "\x00")
	files = files[:len(files)-1]
	return files[:min(len(files), maxCandidates)], nil
}

// walk lists the files under dir until it has maxCandidates or ctx ends.
func walk(ctx context.Context, dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fileError(err)
	}
	defer root.Close()
	var files []string
	fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case len(files) == maxCandidates || ctx.Err() != nil:
			return fs.SkipAll
		case err != nil:
			// An unreadable directory has nothing to find.
			return nil
		case d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules"):
			return fs.SkipDir
		case !d.IsDir():
			files = append(files, p)
		}
		return nil
	})
	return files, nil
}

// withDirectories makes files candidates, adding the directories they lie in.
func withDirectories(files []string) []candidate {
	cands := make([]candidate, 0, len(files))
	seen := make(map[string]bool)
	for _, f := range files {
		cands = append(cands, candidate{path: f})
		for d := path.Dir(f); d != "." && !seen[d]; d = path.Dir(d) {
			seen[d] = true
			cands = append(cands, candidate{path: d, directory: true})
		}
	}
	return cands
}
