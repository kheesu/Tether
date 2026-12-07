package review

import (
	"bytes"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/files"
)

// maxDiffCells bounds the work of counting changed lines: past it, every line
// between the common start and end counts as changed.
const maxDiffCells = 4_000_000

// diffStats tells how disk differs from base; a side that is not there has ok
// false.
func diffStats(base []byte, baseOK bool, disk []byte, diskOK bool) (kind nodev1.FileChangeKind, added, removed int32, binary bool) {
	kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE
	switch {
	case !baseOK:
		kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD
	case !diskOK:
		kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE
	}
	if files.IsBinary(base, false) || files.IsBinary(disk, false) {
		return kind, 0, 0, true
	}
	added, removed = diffLines(base, disk)
	return kind, added, removed, false
}

// splitLines splits b after each '\n'; the last line may lack one.
func splitLines(b []byte) [][]byte {
	lines := bytes.SplitAfter(b, []byte{'\n'})
	if len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffLines returns the number of added and removed lines turning a into b.
func diffLines(a, b []byte) (added, removed int32) {
	la, lb := splitLines(a), splitLines(b)
	// Trim common prefix and suffix before running DP.
	for len(la) > 0 && len(lb) > 0 && bytes.Equal(la[0], lb[0]) {
		la, lb = la[1:], lb[1:]
	}
	for len(la) > 0 && len(lb) > 0 && bytes.Equal(la[len(la)-1], lb[len(lb)-1]) {
		la, lb = la[:len(la)-1], lb[:len(lb)-1]
	}
	na, nb := len(la), len(lb)
	if na == 0 || nb == 0 || na*nb > maxDiffCells {
		return int32(nb), int32(na)
	}
	// Two-row LCS length DP.
	prev := make([]int, nb+1)
	curr := make([]int, nb+1)
	for i := range na {
		for j := range nb {
			if bytes.Equal(la[i], lb[j]) {
				curr[j+1] = prev[j] + 1
			} else {
				curr[j+1] = max(prev[j+1], curr[j])
			}
		}
		prev, curr = curr, prev
		clear(curr)
	}
	lcs := prev[nb]
	return int32(nb - lcs), int32(na - lcs)
}
