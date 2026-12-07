package review

import (
	"io"
	"os"
	"path/filepath"

	"github.com/kheesu/tether/server/internal/ids"
	"github.com/kheesu/tether/server/node/files"
)

// blobStore stores immutable baseline file contents addressed by SHA-256 under
// <root>/review/blobs/<sha[:2]>/<sha>.
type blobStore struct {
	dir string
}

func (b *blobStore) path(sha string) string {
	return filepath.Join(b.dir, sha[:2], sha)
}

func (b *blobStore) put(data []byte) (string, error) {
	sha := files.SHA256(data)
	dst := b.path(sha)
	if _, err := os.Stat(dst); err == nil {
		return sha, nil
	}
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	tmp := filepath.Join(parent, ".tmp-"+ids.New())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		// Another directory's owner stored the same bytes meanwhile.
		if _, serr := os.Stat(dst); serr == nil {
			return sha, nil
		}
		return "", err
	}
	return sha, nil
}

// get reads at most limit bytes of the blob sha.
func (b *blobStore) get(sha string, limit int64) ([]byte, error) {
	f, err := os.Open(b.path(sha))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}
