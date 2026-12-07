package node

import (
	"strings"
	"unicode/utf16"

	"connectrpc.com/connect/v2"
	"golang.org/x/sys/windows"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// rootsPath stands above the drives' roots, which it lists.
const rootsPath = "/"

// browseRoots lists the drives when path is rootsPath.
func browseRoots(path string) (*nodev1.BrowseDirectoryResponse, bool, error) {
	if path != rootsPath {
		return nil, false, nil
	}
	buf := make([]uint16, 256)
	n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
	if err != nil {
		return nil, true, err
	}
	res := &nodev1.BrowseDirectoryResponse{Path: rootsPath}
	// "C:\" NUL "D:\" NUL ... NUL
	for _, root := range strings.Split(string(utf16.Decode(buf[:n])), "\x00") {
		if root == "" {
			continue
		}
		root = strings.TrimSuffix(root, `\`)
		res.Entries = append(res.Entries, &nodev1.DirectoryEntry{Name: root, Directory: true, Path: root + "/"})
	}
	return res, true, nil
}

// checkDirName refuses directory names the filesystem would not keep as
// given: Windows drops trailing dots and spaces, so the directory made would
// not be at the path given back.
func checkDirName(name string) error {
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return connect.Errorf(connect.CodeInvalidArgument, l10n.T("Folder names on Windows can't end with a dot or a space: %q"), name)
	}
	return nil
}
