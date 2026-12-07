package files

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// Scores of a matched character.
const (
	scoreChar        = 1
	scoreConsecutive = 4
	scoreBoundary    = 3
	scoreFileName    = 2
)

// candidate is a path that can be searched for.
type candidate struct {
	path      string
	directory bool
}

// rank returns the at most limit candidates query matches, best first.
func rank(cands []candidate, query string, limit int) []*nodev1.FileMatch {
	type scored struct {
		*nodev1.FileMatch
		score int
	}
	var found []scored
	for _, c := range cands {
		if score, positions, ok := match(query, c.path); ok {
			found = append(found, scored{&nodev1.FileMatch{Path: c.path, Directory: c.directory, Positions: positions}, score})
		}
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(len(a.Path), len(b.Path)), cmp.Compare(a.Path, b.Path))
	})
	matches := make([]*nodev1.FileMatch, 0, min(limit, len(found)))
	for _, s := range found[:min(limit, len(found))] {
		matches = append(matches, s.FileMatch)
	}
	return matches
}

// char is a character of a path, lowercased, with its byte offset.
type char struct {
	r, orig rune
	off     int32
}

// match reports whether query is a subsequence of path, ignoring case, and
// scores the match: matches that run on, start words and lie in the file
// name score higher. positions are the byte offsets of the matched
// characters.
func match(query, path string) (score int, positions []int32, ok bool) {
	q := []rune(strings.Map(unicode.ToLower, query))
	p := make([]char, 0, len(path))
	for i, r := range path {
		p = append(p, char{unicode.ToLower(r), r, int32(i)})
	}
	// The match ending last starts where the characters lie latest, which
	// keeps them in the file name when they can be.
	i, start := len(q)-1, len(p)-1
	for ; start >= 0 && i >= 0; start-- {
		if p[start].r == q[i] {
			i--
		}
	}
	if i >= 0 {
		return 0, nil, false
	}
	name := int32(strings.LastIndexByte(path, '/') + 1)
	prev := -2
	for j, k := start+1, 0; k < len(q); j++ {
		if p[j].r != q[k] {
			continue
		}
		score += scoreChar
		if j == prev+1 {
			score += scoreConsecutive
		}
		if j == 0 || strings.ContainsRune("/-_. ", p[j-1].orig) || unicode.IsLower(p[j-1].orig) && unicode.IsUpper(p[j].orig) {
			score += scoreBoundary
		}
		if p[j].off >= name {
			score += scoreFileName
		}
		positions = append(positions, p[j].off)
		prev, k = j, k+1
	}
	return score, positions, true
}
