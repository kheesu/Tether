package files

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"

	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// WritableAgentDirs are the directories outside workspaces where
// WriteExternalFile may write agent instruction, rule and memory files.
func WritableAgentDirs(home string) []string {
	return []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".gemini"),
		filepath.Join(home, ".agents"),
		filepath.Join(home, ".config", "opencode"),
	}
}

// AgentDirs are the directories agents write plans, reports and scratch files
// to, which ReadExternal may read besides the workspaces and worktrees.
func AgentDirs(home string) []string {
	return append(WritableAgentDirs(home), "/tmp", os.TempDir())
}

// secretDirs are directories that hold nothing but credentials, wherever
// they are.
var secretDirs = []string{".ssh", ".gnupg", ".aws", ".kube", ".docker"}

// secretNames are files that hold credentials, the agents' own among them.
var secretNames = []string{
	".netrc", ".git-credentials", ".npmrc", ".pypirc",
	"credentials", ".credentials.json", "auth.json", "oauth_creds.json",
	"shadow", "gshadow", "sudoers", "master.key",
}

// secretExts are extensions of key and certificate files.
var secretExts = []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore"}

// secret reports whether path, absolute and clean, names a credential. Case
// is ignored: on macOS and Windows .ENV opens .env.
func secret(path string) bool {
	parts := strings.Split(strings.ToLower(filepath.ToSlash(path)), "/")
	if slices.ContainsFunc(parts[:len(parts)-1], func(dir string) bool { return slices.Contains(secretDirs, dir) }) {
		return true
	}
	name := parts[len(parts)-1]
	return strings.HasPrefix(name, ".env") ||
		strings.HasPrefix(name, "id_rsa") || strings.HasPrefix(name, "id_dsa") ||
		strings.HasPrefix(name, "id_ecdsa") || strings.HasPrefix(name, "id_ed25519") ||
		slices.Contains(secretNames, name) ||
		slices.Contains(secretExts, filepath.Ext(name))
}

// ReadExternal reads the file at path, absolute or "~/..." under home, when
// where its symlinks lead lies in one of roots and neither the path nor its
// target is a credential. The file is opened through an os.Root of the root
// it lies in, so a symlink swapped in meanwhile cannot lead out of it.
func ReadExternal(home, path string, roots []string) (*nodev1.ReadExternalFileResponse, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[1:])
	}
	path = filepath.Clean(filepath.FromSlash(path))
	if !filepath.IsAbs(path) {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s isn't an absolute path"), path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fileError(err)
	}
	if secret(path) || secret(real) {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s may contain credentials and can't be read"), path)
	}
	dir, rel, ok := within(real, roots)
	if !ok {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s isn't in the workspace, a worktree or an agent directory"), path)
	}
	root, err := target.Local{}.OpenRoot(dir)
	if err != nil {
		return nil, fileError(err)
	}
	defer root.Close()
	f, err := open(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fileError(err)
	}
	if info.IsDir() {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s is a directory"), path)
	}
	text, err := io.ReadAll(io.LimitReader(f, maxText+1))
	if err != nil {
		return nil, fileError(err)
	}
	if len(text) > maxText {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s is over 1 MiB and can't be previewed"), path)
	}
	l, err := os.Lstat(path)
	if err != nil {
		return nil, fileError(err)
	}
	res := &nodev1.ReadExternalFileResponse{
		File: &nodev1.FileInfo{
			Path:       filepath.ToSlash(path),
			Size:       int64(len(text)),
			ModifyTime: timestamppb.New(info.ModTime()),
			Symlink:    l.Mode()&os.ModeSymlink != 0,
		},
		MimeType: mimeType(path, text),
	}
	if res.Binary = isBinary(text, false); !res.Binary {
		res.Text = string(text)
		res.Sha256 = SHA256(text)
	}
	return res, nil
}

// WriteExternal writes text to path, absolute or "~/..." under home, when
// where its symlinks lead lies in one of roots and neither the path nor its
// target is a credential. Missing parent directories (including the matched
// root itself) are created when expectedSHA is empty; when expectedSHA is
// non-empty the file must already exist with that SHA-256.
func WriteExternal(home, path, text, expectedSHA string, roots []string) (*nodev1.WriteExternalFileResponse, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[1:])
	}
	path = filepath.Clean(filepath.FromSlash(path))
	if !filepath.IsAbs(path) {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("%s isn't an absolute path"), path)
	}
	if secret(path) {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s may contain credentials and can't be written"), path)
	}
	real, err := evalPrefix(path)
	if err != nil {
		return nil, fileError(err)
	}
	if secret(real) {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s may contain credentials and can't be written"), path)
	}
	dir, rel, ok := withinPrefix(real, roots)
	if !ok || rel == "." {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s isn't in an agent directory that may be written"), path)
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if expectedSHA != "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s no longer exists"), filepath.ToSlash(path))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fileError(err)
		}
	} else if err != nil {
		return nil, fileError(err)
	}
	root, err := target.Local{}.OpenRoot(dir)
	if err != nil {
		return nil, fileError(err)
	}
	defer root.Close()
	perm := fs.FileMode(0o644)
	existed := false
	info, err := root.Stat(rel)
	if err == nil {
		if info.IsDir() {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s is a directory"), filepath.ToSlash(path))
		}
		if !info.Mode().IsRegular() {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s isn't a regular file"), filepath.ToSlash(path))
		}
		existed = true
		perm = info.Mode().Perm()
		if expectedSHA == "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s already exists"), filepath.ToSlash(path))
		}
		cur, err := root.ReadFile(rel)
		if err != nil {
			return nil, fileError(err)
		}
		if SHA256(cur) != expectedSHA {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s was changed; reload it"), filepath.ToSlash(path))
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		if l, lerr := root.Lstat(rel); lerr == nil && l.Mode()&os.ModeSymlink != 0 {
			return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s points to an invalid target"), filepath.ToSlash(path))
		}
		if expectedSHA != "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s no longer exists"), filepath.ToSlash(path))
		}
	} else {
		return nil, connect.Errorf(connect.CodePermissionDenied, l10n.T("%s isn't in an agent directory that may be written"), filepath.ToSlash(path))
	}
	data := []byte(text)
	if err := WriteBytes(root, rel, data, perm, existed); err != nil {
		return nil, err
	}
	info, err = root.Stat(rel)
	if err != nil {
		return nil, fileError(err)
	}
	l, err := os.Lstat(path)
	if err != nil {
		return nil, fileError(err)
	}
	return &nodev1.WriteExternalFileResponse{
		File: &nodev1.FileInfo{
			Path:       filepath.ToSlash(path),
			Size:       info.Size(),
			ModifyTime: timestamppb.New(info.ModTime()),
			Symlink:    l.Mode()&os.ModeSymlink != 0,
		},
		Sha256: SHA256(data),
	}, nil
}

// evalPrefix resolves symlinks in the longest existing prefix of p and rejoins
// the remaining components that do not exist yet.
func evalPrefix(p string) (string, error) {
	var tail []string
	cur := p
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// withinPrefix finds the root real lies in, resolving symlinks in each root's
// existing prefix so missing roots (such as ~/.config/opencode before first
// write) still match.
func withinPrefix(real string, roots []string) (dir, rel string, ok bool) {
	for _, r := range roots {
		dir, err := evalPrefix(r)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, real)
		if err == nil && filepath.IsLocal(rel) {
			return dir, rel, true
		}
	}
	return "", "", false
}

// within finds the root real lies in, by the root's own real path, and real
// relative to it. Roots that do not exist hold nothing.
func within(real string, roots []string) (dir, rel string, ok bool) {
	for _, r := range roots {
		dir, err := filepath.EvalSymlinks(r)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, real)
		if err == nil && filepath.IsLocal(rel) {
			return dir, rel, true
		}
	}
	return "", "", false
}
