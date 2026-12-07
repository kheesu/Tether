package hub

import (
	"archive/tar"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"filippo.io/age"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const backupHeader = "trizano-backup-v1\n"

// Backup writes the hub's state in dataDir, identity.pem and a consistent
// snapshot of hub.db, to a new file at outPath: backupHeader, then a tar
// archive encrypted with passphrase by age. The hub may be running.
func Backup(dataDir, outPath, passphrase string) error {
	identity, err := os.ReadFile(filepath.Join(dataDir, "identity.pem"))
	if err != nil {
		return err
	}
	snapDir, err := os.MkdirTemp("", "trizano-backup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(snapDir)
	snap := filepath.Join(snapDir, "hub.db")
	if err := snapshotDB(filepath.Join(dataDir, "hub.db"), snap); err != nil {
		return fmt.Errorf(l10n.T("Couldn't snapshot the database: %w"), err)
	}
	db, err := os.ReadFile(snap)
	if err != nil {
		return err
	}

	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.WriteString(out, backupHeader); err != nil {
		return err
	}
	enc, err := age.Encrypt(out, recipient)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(enc)
	for _, f := range []struct {
		name string
		data []byte
	}{{"identity.pem", identity}, {"hub.db", db}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data))}); err != nil {
			return err
		}
		if _, err := tw.Write(f.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return out.Close()
}

// snapshotDB copies the SQLite database at src to dst with VACUUM INTO,
// which reads one consistent state while the hub keeps writing.
func snapshotDB(src, dst string) error {
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`VACUUM INTO ?`, dst)
	return err
}

// Restore unpacks the backup at inPath into dataDir. It refuses while a hub
// runs on dataDir, and refuses a non-empty dataDir unless force, which moves
// the old directory aside to <dataDir>.bak-<time>. A wrong passphrase fails
// before dataDir is touched.
func Restore(dataDir, inPath, passphrase string, force bool) error {
	if conn, err := net.Dial("unix", AdminSocket(dataDir)); err == nil {
		conn.Close()
		return fmt.Errorf(l10n.T("The hub is running (%s answers); stop the hub before restoring"), AdminSocket(dataDir))
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(entries) > 0 && !force {
		return fmt.Errorf(l10n.T("The data directory %s isn't empty; add --force to overwrite it"), dataDir)
	}

	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer f.Close()
	header := make([]byte, len(backupHeader))
	if _, err := io.ReadFull(f, header); err != nil {
		return fmt.Errorf(l10n.T("Couldn't read the backup file header: %w"), err)
	}
	if string(header) != backupHeader {
		return fmt.Errorf(l10n.T("%s isn't a trizano-backup-v1 backup"), inPath)
	}
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}
	dec, err := age.Decrypt(f, id)
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't decrypt the backup (wrong passphrase or damaged file): %w"), err)
	}

	if len(entries) > 0 {
		if err := os.Rename(dataDir, dataDir+".bak-"+time.Now().Format("20060102-150405")); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(dec)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf(l10n.T("%s in the backup isn't a regular file"), h.Name)
		}
		out, err := root.OpenFile(h.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
}
