//go:build !windows

package node

import nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"

// rootsPath is what stands above the filesystem's root: nothing on Unix.
const rootsPath = ""

func browseRoots(string) (*nodev1.BrowseDirectoryResponse, bool, error) { return nil, false, nil }

// checkDirName refuses directory names the filesystem would not keep as
// given: none on Unix.
func checkDirName(string) error { return nil }
