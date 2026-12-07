package discussion

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
)

// ParseMentions finds participant IDs explicitly addressed with @name or @id in
// text. Longest candidate aliases are checked first (with exact Name preferred
// over Id on ties) using case-insensitive rune matching directly against text
// so Unicode case-folding length changes never shift offsets.
func ParseMentions(text string, participants []*nodev1.DiscussionParticipant) []string {
	if !strings.ContainsAny(text, "@＠") || len(participants) == 0 { // i18n-ignore
		return nil
	}
	type alias struct {
		runes  []rune
		id     string
		isName bool
	}
	var aliases []alias
	for _, p := range participants {
		if name := strings.TrimSpace(p.Name); name != "" {
			aliases = append(aliases, alias{runes: []rune(name), id: p.Id, isName: true})
		}
		if id := strings.TrimSpace(p.Id); id != "" {
			aliases = append(aliases, alias{runes: []rune(id), id: p.Id, isName: false})
		}
	}
	sort.SliceStable(aliases, func(i, j int) bool {
		if len(aliases[i].runes) != len(aliases[j].runes) {
			return len(aliases[i].runes) > len(aliases[j].runes)
		}
		if aliases[i].isName != aliases[j].isName {
			return aliases[i].isName
		}
		return false
	})

	seen := make(map[string]bool)
	var out []string

	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '@' || r == '＠' {
			// Skip email-like substrings such as foo@bar.
			if i > 0 && isMentionWordByte(text[i-1]) {
				i += size
				continue
			}
			rest := text[i+size:]
			matched := false
			for _, a := range aliases {
				if consumed, ok := matchPrefixFold(rest, a.runes); ok && mentionBoundaryAfter(a.runes, rest[consumed:]) {
					if !seen[a.id] {
						seen[a.id] = true
						out = append(out, a.id)
					}
					i += size + consumed
					matched = true
					break
				}
			}
			if !matched {
				i += size
			}
			continue
		}
		i += size
	}
	return out
}

func matchPrefixFold(s string, target []rune) (int, bool) {
	pos := 0
	for _, want := range target {
		if pos >= len(s) {
			return 0, false
		}
		got, size := utf8.DecodeRuneInString(s[pos:])
		if !runeEqualFold(got, want) {
			return 0, false
		}
		pos += size
	}
	return pos, true
}

func runeEqualFold(a, b rune) bool {
	if a == b {
		return true
	}
	return unicode.ToLower(a) == unicode.ToLower(b)
}

func isMentionWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.'
}

func isASCIIAlphaNum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func mentionBoundaryAfter(matched []rune, rest string) bool {
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '.', ':', ';', '!', '?', ')', ']', '}', '，', '。', '：', '；', '！', '？', '、', '）':
		return true
	}
	// Allow an ASCII identifier name immediately followed by CJK text (e.g. "@Claude请分析")
	// while still rejecting ASCII continuation ("@ClaudeCode").
	if len(matched) > 0 && isASCIIAlphaNum(matched[len(matched)-1]) &&
		(unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)) {
		return true
	}
	return false
}
