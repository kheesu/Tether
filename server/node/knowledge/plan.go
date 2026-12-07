package knowledge

import (
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const maxSlugLen = 40

// parseResource splits "workspaces/{ws}/{kind}/{id}" into ("workspaces/{ws}", id).
func parseResource(name, kind string) (workspace, id string, err error) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "workspaces" || parts[1] == "" || parts[2] != kind || parts[3] == "" {
		return "", "", connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid resource name: %q"), name)
	}
	return "workspaces/" + parts[1], parts[3], nil
}

// parsePin splits a note or plan resource name into (workspace, kind, id).
func parsePin(name string) (workspace, kind, id string, err error) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "workspaces" || parts[1] == "" || (parts[2] != "notes" && parts[2] != "plans") || parts[3] == "" {
		return "", "", "", connect.Errorf(connect.CodeInvalidArgument, l10n.T("An attachment must be a note or a plan: %q"), name)
	}
	return "workspaces/" + parts[1], parts[2], parts[3], nil
}

func resourceName(workspace, kind, id string) string {
	return workspace + "/" + kind + "/" + id
}

// noteTitle extracts a note's title from its first non-empty line.
func noteTitle(body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if s == "" {
			continue
		}
		if hashes := leadingHashes(s); hashes > 0 && hashes < len(s) && (s[hashes] == ' ' || s[hashes] == '\t') {
			if t := strings.TrimSpace(s[hashes:]); t != "" {
				return t
			}
		}
		return s
	}
	return ""
}

// planSlug turns a plan title into an ASCII filename slug, defaulting to "plan".
func planSlug(title string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(title) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case !prevDash:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= maxSlugLen {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "plan"
	}
	return s
}

// parsePlan extracts the first "# " heading as title (or fallbackTitle if none)
// and counts "- [ ]" / "- [x]" items under the "## Steps" section only.
func parsePlan(text, fallbackTitle string) (string, *nodev1.PlanProgress) {
	var (
		title       string
		done, total int
		inSteps     bool
		fenceChar   byte
		fenceLen    int
	)
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimLeft(line, " \t")

		if fenceChar != 0 {
			if n := countLeading(trimmed, fenceChar); n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			if n := countLeading(trimmed, trimmed[0]); n >= 3 {
				fenceChar, fenceLen = trimmed[0], n
				continue
			}
		}

		if hashes := leadingHashes(trimmed); hashes > 0 && hashes <= 6 && (hashes == len(trimmed) || trimmed[hashes] == ' ' || trimmed[hashes] == '\t') {
			heading := strings.TrimSpace(strings.TrimRight(trimmed[hashes:], "# \t"))
			if hashes == 1 && title == "" && heading != "" {
				title = heading
			}
			if hashes == 2 && strings.EqualFold(heading, "Steps") {
				inSteps = true
			} else if hashes <= 2 {
				inSteps = false
			}
			continue
		}

		if !inSteps {
			continue
		}
		if tick, ok := parseCheckbox(trimmed); ok {
			total++
			if tick {
				done++
			}
		}
	}
	if title == "" {
		title = fallbackTitle
	}
	if total == 0 {
		return title, nil
	}
	return title, &nodev1.PlanProgress{Done: int32(done), Total: int32(total)}
}

func leadingHashes(s string) int {
	return countLeading(s, '#')
}

func countLeading(s string, ch byte) int {
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	return n
}

func parseCheckbox(trimmed string) (done, ok bool) {
	if len(trimmed) < 5 || trimmed[0] != '-' || trimmed[1] != ' ' || trimmed[2] != '[' || trimmed[4] != ']' {
		return false, false
	}
	if len(trimmed) > 5 && trimmed[5] != ' ' && trimmed[5] != '\t' {
		return false, false
	}
	switch trimmed[3] {
	case ' ':
		return false, true
	case 'x', 'X':
		return true, true
	default:
		return false, false
	}
}
