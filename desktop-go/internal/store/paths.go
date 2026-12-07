package store

import (
	"os"
	"path/filepath"
	"runtime"
)

// AppIdentifier is inherited from the earlier Tauri desktop so existing data
// (device_key.pem, hubs.json, standalone-hub/, standalone-node/) is read directly.
const AppIdentifier = "io.github.kheesu.tether.desktop"

// DataDir returns the application data directory (layout inherited from the
// earlier Tauri desktop so existing data is read directly):
//   - macOS:   ~/Library/Application Support/io.github.kheesu.tether.desktop
//   - Windows: %APPDATA%\io.github.kheesu.tether.desktop
//   - Linux:   $XDG_DATA_HOME/io.github.kheesu.tether.desktop (default ~/.local/share/...)
func DataDir() (string, error) {
	base, err := userDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, AppIdentifier), nil
}

func userDataDir() (string, error) {
	if runtime.GOOS != "linux" {
		return os.UserConfigDir()
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share"), nil
}

// writePrivateFile atomically writes data to path with 0600 permissions.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
