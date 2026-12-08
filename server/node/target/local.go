package target

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"

	"github.com/kheesu/tether/server/internal/sysproc"
)

// Local is the machine this process runs on.
type Local struct{}

func (Local) ID() string   { return "local" }
func (Local) FS() FS       { return localFS{} }
func (Local) Close() error { return nil }

func (Local) Start(ctx context.Context, spec ExecSpec) (Proc, error) {
	if len(spec.Argv) == 0 {
		return nil, errors.New("no command")
	}
	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	if len(spec.Env) > 0 {
		cmd.Env = append(os.Environ(), spec.Env...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = spec.Stdin, spec.Stdout, spec.Stderr
	g, err := sysproc.Start(cmd)
	if err != nil {
		return nil, err
	}
	p := &localProc{g: g, done: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			g.Kill()
		case <-p.done:
		}
	}()
	return p, nil
}

type localProc struct {
	g    *sysproc.Group
	once sync.Once
	err  error
	done chan struct{}
}

func (p *localProc) Wait() error {
	p.once.Do(func() {
		p.err = p.g.Wait()
		close(p.done)
	})
	return p.err
}

func (p *localProc) Terminate() error { p.g.Terminate(); return nil }
func (p *localProc) Kill() error      { p.g.Kill(); return nil }

type localFS struct{}

func (localFS) Stat(_ context.Context, name string) (fs.FileInfo, error) { return os.Stat(name) }
func (localFS) Lstat(_ context.Context, name string) (fs.FileInfo, error) {
	return os.Lstat(name)
}

func (localFS) ReadDir(_ context.Context, name string) ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(name)
	if err != nil {
		return nil, err
	}
	infos := make([]fs.FileInfo, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed while listing
		}
		if err != nil {
			return nil, err
		}
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name() < infos[j].Name() })
	return infos, nil
}

func (localFS) ReadFile(_ context.Context, name string, limit int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f, limit)
}

func (localFS) WriteFile(_ context.Context, name string, data []byte, perm fs.FileMode) error {
	if info, err := os.Stat(name); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".tz*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

func (localFS) MkdirAll(_ context.Context, name string, perm fs.FileMode) error {
	return os.MkdirAll(name, perm)
}
func (localFS) Home(context.Context) (string, error) { return os.UserHomeDir() }

func (localFS) Open(_ context.Context, name string) (File, error) { return os.Open(name) }
func (localFS) Remove(_ context.Context, name string) error       { return os.Remove(name) }
func (localFS) RemoveAll(_ context.Context, name string) error    { return os.RemoveAll(name) }
func (localFS) MkdirTemp(_ context.Context, prefix string) (string, error) {
	return os.MkdirTemp("", prefix+"*")
}
func (localFS) Rename(_ context.Context, oldname, newname string) error {
	return os.Rename(oldname, newname)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return io.ReadAll(r)
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
