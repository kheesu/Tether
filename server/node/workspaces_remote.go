package node

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	pathpkg "path"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	wstarget "github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// remoteDir resolves host:path, with ~ for the home directory there, to
// the host's target and an absolute clean path.
func (w *workspaces) remoteDir(ctx context.Context, host, rest string) (fsys interface {
	ReadDir(context.Context, string) ([]fs.FileInfo, error)
	Stat(context.Context, string) (fs.FileInfo, error)
	MkdirAll(context.Context, string, fs.FileMode) error
}, dir string, err error) {
	t, err := w.targets.Get("ssh:" + host)
	if err != nil {
		return nil, "", connect.Errorf(connect.CodeInvalidArgument, "%v", err)
	}
	if rest == "" || rest == "~" || strings.HasPrefix(rest, "~/") {
		home, err := t.FS().Home(ctx)
		if err != nil {
			return nil, "", connect.Errorf(connect.CodeUnavailable, "%s: %v", host, err)
		}
		rest = home + strings.TrimPrefix(rest, "~")
	}
	return t.FS(), pathpkg.Clean(rest), nil
}

// browseRemote lists a directory on an ssh host. Paths in the answer are
// host:/abs, which browse and create take back.
func (w *workspaces) browseRemote(host, rest string) (*nodev1.BrowseDirectoryResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fsys, dir, err := w.remoteDir(ctx, host, rest)
	if err != nil {
		return nil, err
	}
	infos, err := fsys.ReadDir(ctx, dir)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "%s:%s: %v", host, dir, err)
	}
	at := func(p string) string { return host + ":" + p }
	res := &nodev1.BrowseDirectoryResponse{Path: at(dir)}
	if parent := pathpkg.Dir(dir); parent != dir {
		res.Parent = at(parent)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, info := range infos {
		p := pathpkg.Join(dir, info.Name())
		isDir := info.IsDir()
		if info.Mode()&fs.ModeSymlink != 0 {
			if target, err := fsys.Stat(ctx, p); err == nil {
				isDir = target.IsDir()
			}
		}
		entry := &nodev1.DirectoryEntry{Name: info.Name(), Directory: isDir, Path: at(p)}
		res.Entries = append(res.Entries, entry)
		if isDir {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				_, err := fsys.Stat(ctx, pathpkg.Join(p, ".git"))
				mu.Lock()
				entry.GitRepository = err == nil
				mu.Unlock()
			}()
		}
	}
	wg.Wait()
	slices.SortFunc(res.Entries, func(a, b *nodev1.DirectoryEntry) int {
		if a.Directory != b.Directory {
			if a.Directory {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return res, nil
}

// createRemoteDirectory makes the directory name in host:parent.
func (w *workspaces) createRemoteDirectory(host, parent, name string) (*nodev1.DirectoryEntry, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%q can't be used as a folder name"), name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fsys, dir, err := w.remoteDir(ctx, host, parent)
	if err != nil {
		return nil, err
	}
	p := pathpkg.Join(dir, name)
	if _, err := fsys.Stat(ctx, p); err == nil {
		return nil, connect.Errorf(connect.CodeAlreadyExists, l10n.T("A file or folder named %q already exists"), name)
	}
	if _, err := fsys.Stat(ctx, dir); errors.Is(err, fs.ErrNotExist) {
		return nil, connect.Errorf(connect.CodeNotFound, "%s:%s: %v", host, dir, err)
	}
	if err := fsys.MkdirAll(ctx, p, 0o755); err != nil {
		code := connect.CodeInvalidArgument
		if errors.Is(err, fs.ErrPermission) {
			code = connect.CodePermissionDenied
		}
		return nil, connect.NewError(code, err.Error()).WithCause(err)
	}
	return &nodev1.DirectoryEntry{Name: name, Directory: true, Path: host + ":" + p}, nil
}

// Place is where the workspace's files are: its target, Local for one on
// this node, and the directory there.
func (w *workspaces) Place(name string) (t wstarget.Target, dir string, err error) {
	ws, err := w.get(name)
	if err != nil {
		return nil, "", err
	}
	if ws.Target == "" {
		return wstarget.Local{}, ws.Path, nil
	}
	t, err = w.targets.Get(ws.Target)
	if err != nil {
		return nil, "", connect.Errorf(connect.CodeFailedPrecondition, "%s: %v", ws.Target, err)
	}
	return t, ws.Path, nil
}

// At gives ctx the target of the workspace, for the git and files packages,
// and returns the workspace's directory there.
func (w *workspaces) At(ctx context.Context, name string) (context.Context, string, error) {
	t, dir, err := w.Place(name)
	if err != nil {
		return ctx, "", err
	}
	return wstarget.WithContext(ctx, t), dir, nil
}
