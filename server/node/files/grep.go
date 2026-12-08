package files

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

const (
	// maxLineBytes caps a single returned LineMatch.Text around its first match
	// so minified files do not bloat responses.
	maxLineBytes = 400
	// lineContextBefore is how many bytes of leading context windowLine keeps
	// before the first match when trimming a long line.
	lineContextBefore = 80
)

// GrepOptions configures Index.SearchContent.
type GrepOptions struct {
	Query         string
	Regex         bool
	CaseSensitive bool
	WholeWord     bool
	IncludeGlob   string
	ExcludeGlob   string
	MaxMatches    int
}

// SearchContent searches text files in the workspace at dir for lines matching
// opts.Query. Binary files, files over MaxText bytes, and files git ignores
// are skipped.
func (x *Index) SearchContent(ctx context.Context, dir string, opts GrepOptions) (*nodev1.SearchContentResponse, error) {
	if opts.Query == "" {
		return &nodev1.SearchContentResponse{}, nil
	}
	matcher, err := newContentMatcher(opts)
	if err != nil {
		return nil, err
	}
	includes, err := parseGlobs(opts.IncludeGlob)
	if err != nil {
		return nil, err
	}
	excludes, err := parseGlobs(opts.ExcludeGlob)
	if err != nil {
		return nil, err
	}

	cands, err := x.candidates(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var targets []string
	for _, c := range cands {
		if c.directory {
			continue
		}
		if len(includes) > 0 && !matchAnyGlob(includes, c.path) {
			continue
		}
		if len(excludes) > 0 && matchAnyGlob(excludes, c.path) {
			continue
		}
		targets = append(targets, c.path)
	}
	if len(targets) == 0 {
		return &nodev1.SearchContentResponse{}, nil
	}

	t := target.FromContext(ctx)
	if _, local := t.(target.Local); !local {
		if targets, err = prefilter(ctx, t, dir, opts, targets); err != nil {
			return nil, err
		}
		if len(targets) == 0 {
			return &nodev1.SearchContentResponse{}, nil
		}
	}
	root, err := t.OpenRoot(dir)
	if err != nil {
		return nil, fileError(err)
	}
	defer root.Close()

	maxMatches := cmp.Or(opts.MaxMatches, 500)
	workers := min(runtime.GOMAXPROCS(0), len(targets))
	jobs := make(chan string, min(len(targets), 256))
	results := make([][]*nodev1.ContentMatchGroup, workers)
	var total atomic.Int64
	var truncated atomic.Bool
	fileCap := maxMatches + 1

	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, MaxText+1)
			var lowerBuf []byte
			if matcher.foldASCII {
				lowerBuf = make([]byte, MaxText)
			}
			for rel := range jobs {
				if ctx.Err() != nil || truncated.Load() {
					return
				}
				data, ok := readTextFile(root, rel, buf)
				if !ok {
					continue
				}
				matches, hits := scanFile(data, lowerBuf, matcher, fileCap)
				if len(matches) == 0 {
					continue
				}
				results[w] = append(results[w], &nodev1.ContentMatchGroup{Path: rel, Matches: matches})
				if total.Add(int64(hits)) > int64(maxMatches) {
					truncated.Store(true)
				}
			}
		}()
	}

feed:
	for _, rel := range targets {
		if ctx.Err() != nil || truncated.Load() {
			break
		}
		select {
		case jobs <- rel:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var groups []*nodev1.ContentMatchGroup
	for _, part := range results {
		groups = append(groups, part...)
	}
	slices.SortFunc(groups, func(a, b *nodev1.ContentMatchGroup) int {
		return cmp.Compare(a.Path, b.Path)
	})

	out := make([]*nodev1.ContentMatchGroup, 0, len(groups))
	count := 0
	isTruncated := truncated.Load()
	for _, g := range groups {
		if count >= maxMatches {
			isTruncated = true
			break
		}
		kept := make([]*nodev1.LineMatch, 0, len(g.Matches))
		for _, m := range g.Matches {
			if count >= maxMatches {
				isTruncated = true
				break
			}
			if rem := maxMatches - count; len(m.Ranges) > rem {
				m.Ranges = m.Ranges[:rem]
				isTruncated = true
			}
			kept = append(kept, m)
			count += len(m.Ranges)
		}
		if len(kept) > 0 {
			g.Matches = kept
			out = append(out, g)
		}
	}
	return &nodev1.SearchContentResponse{Files: out, Truncated: isTruncated}, nil
}

// prefilter narrows the files of dir on another machine to those grep finds
// the query in there, so that only they are read over the connection. Only
// a fixed string is found by grep as the matcher would find it; a regular
// expression, or an ASCII-insensitive search of a non-ASCII string, reads
// every file.
func prefilter(ctx context.Context, t target.Target, dir string, opts GrepOptions, files []string) ([]string, error) {
	if opts.Regex || (!opts.CaseSensitive && !isASCII(opts.Query)) {
		return files, nil
	}
	argv := []string{"xargs", "-0", "grep", "-l", "-F"}
	if !opts.CaseSensitive {
		argv = append(argv, "-i")
	}
	argv = append(argv, "-e", opts.Query, "--")
	var stdin bytes.Buffer
	for _, f := range files {
		stdin.WriteString(f + "\x00")
	}
	r, err := target.Run(ctx, t, target.ExecSpec{Argv: argv, Dir: dir, Env: []string{"LC_ALL=C"}, Stdin: &stdin})
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	}
	// grep exits 1 when it finds nothing, and xargs 123 when a grep did not
	// exit 0.
	if r.Code != 0 && r.Code != 1 && r.Code != 123 {
		return nil, connect.Errorf(connect.CodeUnavailable, "grep on %s: %s", t.ID(), strings.TrimSpace(string(r.Stderr)))
	}
	var found []string
	for line := range strings.SplitSeq(string(r.Stdout), "\n") {
		if line != "" {
			found = append(found, line)
		}
	}
	return found, nil
}

// readTextFile reads rel from root into buf, returning false when rel is
// missing, outside root, not a regular file, larger than MaxText, or binary.
func readTextFile(root target.Root, rel string, buf []byte) ([]byte, bool) {
	info, err := root.Stat(rel)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxText {
		return nil, false
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, false
	}
	n, err := io.ReadFull(f, buf)
	f.Close()
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, false
	}
	if n > MaxText {
		return nil, false
	}
	data := buf[:n]
	if isBinary(data, false) {
		return nil, false
	}
	return data, true
}

type contentMatcher struct {
	re        *regexp.Regexp
	needle    []byte
	foldASCII bool
	wholeWord bool
	// checkWord applies Unicode word-boundary filtering to regex matches (used
	// for non-ASCII case-insensitive literals with WholeWord).
	checkWord bool
}

func newContentMatcher(opts GrepOptions) (*contentMatcher, error) {
	if opts.Regex {
		pat := "(?m)"
		if !opts.CaseSensitive {
			pat += "(?i)"
		}
		if opts.WholeWord {
			pat += `\b(?:` + opts.Query + `)\b`
		} else {
			pat += opts.Query
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			if _, qerr := regexp.Compile(opts.Query); qerr != nil {
				err = qerr
			}
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid regular expression: %v"), err)
		}
		return &contentMatcher{re: re}, nil
	}
	if !opts.CaseSensitive && !isASCII(opts.Query) {
		re, err := regexp.Compile("(?mi)" + regexp.QuoteMeta(opts.Query))
		if err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid search: %v"), err)
		}
		return &contentMatcher{re: re, checkWord: opts.WholeWord}, nil
	}
	needle := []byte(opts.Query)
	foldASCII := !opts.CaseSensitive
	if foldASCII {
		asciiLower(needle, needle)
	}
	return &contentMatcher{needle: needle, foldASCII: foldASCII, wholeWord: opts.WholeWord}, nil
}

func scanFile(data, lowerBuf []byte, m *contentMatcher, cap int) ([]*nodev1.LineMatch, int) {
	var lower []byte
	switch {
	case m.re != nil:
		// Skip whole-file prefilter on CRLF files so $ matches after trimming \r.
		if bytes.IndexByte(data, '\r') < 0 && !m.re.Match(data) {
			return nil, 0
		}
	case m.foldASCII:
		lower = lowerBuf[:len(data)]
		asciiLower(lower, data)
		if !bytes.Contains(lower, m.needle) {
			return nil, 0
		}
	default:
		if !bytes.Contains(data, m.needle) {
			return nil, 0
		}
	}

	var matches []*nodev1.LineMatch
	total := 0
	var lineNo int32 = 1
	for off := 0; off < len(data); {
		nl := bytes.IndexByte(data[off:], '\n')
		var lineEnd, nextOff int
		if nl < 0 {
			lineEnd = len(data)
			nextOff = len(data)
		} else {
			lineEnd = off + nl
			nextOff = lineEnd + 1
		}
		if lineEnd > off && data[lineEnd-1] == '\r' {
			lineEnd--
		}
		line := data[off:lineEnd]
		var ranges []*nodev1.IntRange
		if m.re != nil {
			for _, loc := range m.re.FindAllIndex(line, -1) {
				if m.checkWord && !hasWordBoundary(line, loc[0], loc[1]) {
					continue
				}
				ranges = append(ranges, &nodev1.IntRange{Start: int32(loc[0]), End: int32(loc[1])})
			}
		} else {
			hay := line
			if m.foldASCII {
				hay = lower[off:lineEnd]
			}
			for pos := 0; pos <= len(hay)-len(m.needle); {
				idx := bytes.Index(hay[pos:], m.needle)
				if idx < 0 {
					break
				}
				start := pos + idx
				end := start + len(m.needle)
				if !m.wholeWord || hasWordBoundary(line, start, end) {
					ranges = append(ranges, &nodev1.IntRange{Start: int32(start), End: int32(end)})
					pos = end
				} else {
					pos = start + 1
				}
			}
		}
		if len(ranges) > 0 {
			text, trimmed := windowLine(line, ranges)
			matches = append(matches, &nodev1.LineMatch{Line: lineNo, Text: text, Ranges: trimmed})
			total += len(trimmed)
			if total >= cap {
				return matches, total
			}
		}
		off = nextOff
		lineNo++
	}
	return matches, total
}

func windowLine(line []byte, ranges []*nodev1.IntRange) (string, []*nodev1.IntRange) {
	if len(line) <= maxLineBytes {
		return string(line), ranges
	}
	winStart := max(0, int(ranges[0].Start)-lineContextBefore)
	for winStart < len(line) && !utf8.RuneStart(line[winStart]) {
		winStart++
	}
	winEnd := min(len(line), winStart+maxLineBytes)
	if winEnd < len(line) {
		for winEnd > winStart && !utf8.RuneStart(line[winEnd]) {
			winEnd--
		}
	}
	var prefix, suffix string
	if winStart > 0 {
		prefix = "…"
	}
	if winEnd < len(line) {
		suffix = "…"
	}
	shift := int32(len(prefix) - winStart)
	minOff := int32(len(prefix))
	maxOff := int32(len(prefix) + winEnd - winStart)
	kept := make([]*nodev1.IntRange, 0, len(ranges))
	for _, r := range ranges {
		if int(r.End) < winStart || int(r.Start) > winEnd {
			continue
		}
		s := max(minOff, r.Start+shift)
		e := min(maxOff, r.End+shift)
		if s < e || (r.Start == r.End && s == e) {
			kept = append(kept, &nodev1.IntRange{Start: s, End: e})
		}
	}
	return prefix + string(line[winStart:winEnd]) + suffix, kept
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiLower(dst, src []byte) {
	for i, b := range src {
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		dst[i] = b
	}
}

func hasWordBoundary(line []byte, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRune(line[:start])
		if isWordRune(r) {
			return false
		}
	}
	if end < len(line) {
		r, _ := utf8.DecodeRune(line[end:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

type globPattern struct {
	parts    []string
	dirParts []string
	hasSlash bool
}

func parseGlobs(raw string) ([]globPattern, error) {
	var out []globPattern
	for tok := range strings.SplitSeq(raw, ",") {
		p := strings.TrimSpace(tok)
		if p == "" {
			continue
		}
		p = strings.ReplaceAll(p, `\`, "/")
		p = strings.TrimPrefix(p, "./")
		p = strings.TrimPrefix(p, "/")
		dirOnly := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			continue
		}
		parts := strings.Split(p, "/")
		for _, seg := range parts {
			if seg == "**" {
				continue
			}
			if _, err := path.Match(seg, ""); err != nil {
				return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid file filter %q: %v"), tok, err)
			}
		}
		if dirOnly {
			parts = append(parts, "**")
		}
		hasSlash := len(parts) > 1
		var dirParts []string
		if last := parts[len(parts)-1]; hasSlash && !dirOnly && last != "**" && !strings.ContainsAny(last, "*?[") {
			dirParts = append(slices.Clone(parts), "**")
		}
		out = append(out, globPattern{parts: parts, dirParts: dirParts, hasSlash: hasSlash})
	}
	return out, nil
}

func matchAnyGlob(globs []globPattern, rel string) bool {
	segs := strings.Split(rel, "/")
	for _, g := range globs {
		if g.match(segs) {
			return true
		}
	}
	return false
}

func (g globPattern) match(segs []string) bool {
	if !g.hasSlash {
		for _, seg := range segs {
			if ok, _ := path.Match(g.parts[0], seg); ok {
				return true
			}
		}
		return false
	}
	return matchParts(g.parts, segs) || (len(g.dirParts) > 0 && matchParts(g.dirParts, segs))
}

// matchParts matches path segments against glob segments, where "**" matches
// zero or more path segments and other segments use path.Match.
func matchParts(pat, segs []string) bool {
	dp := make([]bool, len(segs)+1)
	dp[0] = true
	for _, p := range pat {
		if p == "**" {
			for j := 1; j <= len(segs); j++ {
				dp[j] = dp[j] || dp[j-1]
			}
			continue
		}
		for j := len(segs); j >= 1; j-- {
			ok, _ := path.Match(p, segs[j-1])
			dp[j] = dp[j-1] && ok
		}
		dp[0] = false
	}
	return dp[len(segs)]
}
