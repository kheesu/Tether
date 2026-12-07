package discussion

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const metaMarker = "<!-- discussion-meta -->"

// OutputKind classifies a declared structured output field.
type OutputKind string

const (
	OutputText   OutputKind = "text"
	OutputNumber OutputKind = "number"
	OutputBool   OutputKind = "bool"
	OutputEnum   OutputKind = "enum"
)

// OutputSpec declares one trailing metadata field expected from participants.
type OutputSpec struct {
	Key    string
	Kind   OutputKind
	Values []string // valid choices when Kind == OutputEnum
}

// legacyMetaSpecs matches the three historical fields used by ParseMeta.
var legacyMetaSpecs = []OutputSpec{
	{Key: "STANCE", Kind: OutputText},
	{Key: "CONFIDENCE", Kind: OutputEnum, Values: []string{"high", "medium", "low"}},
	{Key: "STATUS", Kind: OutputEnum, Values: []string{"CONTINUE", "PASS", "BLOCKED"}},
}

// ParsedMeta holds the structured footer extracted from a participant's reply.
type ParsedMeta struct {
	Body       string
	Fields     map[string]string
	Typed      map[string]any
	Stance     string
	Confidence string // "high" | "medium" | "low" | ""
	Status     nodev1.DiscussionVoteStatus
	Parsed     bool
}

// ParseMeta parses the three legacy fields (STANCE / CONFIDENCE / STATUS).
func ParseMeta(raw string) ParsedMeta {
	return ParseOutputs(raw, legacyMetaSpecs)
}

// ParseOutputs extracts the trailing discussion-meta block according to specs
// (tolerating Chinese colons, code fences, bullet prefixes, and case
// differences) and strips it from the display body. Unparseable fields are
// omitted so scripts observe None and never converge accidentally.
func ParseOutputs(raw string, specs []OutputSpec) ParsedMeta {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return ParsedMeta{Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE}
	}

	lookup := buildOutputLookup(specs)

	// Search from the LAST occurrence of the marker directly in text (without
	// strings.ToLower on the whole string, which can change UTF-8 byte lengths
	// for characters such as 'İ' and shift slice offsets).
	if idx := lastMetaMarkerIndex(text); idx >= 0 {
		prefix := text[:idx]
		tail := text[idx:]

		stripStart := idx
		trimmedPrefix := strings.TrimRight(prefix, " \t\n")
		if nl := strings.LastIndex(trimmedPrefix, "\n"); nl >= 0 {
			prevLine := strings.TrimSpace(trimmedPrefix[nl+1:])
			if strings.HasPrefix(prevLine, "```") {
				stripStart = nl
			}
		} else if strings.HasPrefix(strings.TrimSpace(trimmedPrefix), "```") {
			stripStart = 0
		}

		if endComment := strings.Index(tail, "-->"); endComment >= 0 {
			block := tail[endComment+3:]
			if closeFence := strings.Index(block, "\n```"); closeFence >= 0 {
				block = block[:closeFence]
			} else if strings.HasSuffix(strings.TrimSpace(block), "```") {
				block = strings.TrimSuffix(strings.TrimSpace(block), "```")
			}

			meta := parseOutputLines(block, lookup)
			if meta.Parsed {
				meta.Body = strings.TrimSpace(text[:stripStart])
				return meta
			}
			body := strings.TrimSpace(text[:stripStart])
			if body == "" {
				body = text
			}
			return ParsedMeta{
				Body:   body,
				Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE,
			}
		}
	}

	if len(specs) == 0 {
		return ParsedMeta{
			Body:   text,
			Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE,
		}
	}

	// Fallback 1: standalone trailing "PASS" line when STATUS is declared.
	lines := strings.Split(text, "\n")
	lastNonEmpty := len(lines) - 1
	for lastNonEmpty >= 0 && strings.TrimSpace(lines[lastNonEmpty]) == "" {
		lastNonEmpty--
	}
	if _, hasStatus := lookup["status"]; hasStatus && lastNonEmpty >= 0 {
		lastLine := strings.TrimSpace(stripDecorators(lines[lastNonEmpty]))
		if strings.EqualFold(lastLine, "PASS") {
			return ParsedMeta{
				Body:   strings.TrimSpace(strings.Join(lines[:lastNonEmpty], "\n")),
				Fields: map[string]string{"STATUS": "PASS"},
				Typed:  map[string]any{"STATUS": "PASS"},
				Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS,
				Parsed: true,
			}
		}
	}

	// Fallback 2: unlabeled trailing key:value metadata footer.
	tailWindow := max(4, len(specs)+1)
	tailStart := max(0, len(lines)-tailWindow)
	if meta := parseOutputLines(strings.Join(lines[tailStart:], "\n"), lookup); meta.Parsed && countOutputLines(lines[tailStart:], lookup) >= 2 {
		cut := tailStart
		for cut < len(lines) && !isOutputLine(lines[cut], lookup) {
			cut++
		}
		meta.Body = strings.TrimSpace(strings.Join(lines[:cut], "\n"))
		return meta
	}

	return ParsedMeta{
		Body:   text,
		Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE,
	}
}

func buildOutputLookup(specs []OutputSpec) map[string]OutputSpec {
	m := make(map[string]OutputSpec, len(specs)+4)
	for _, s := range specs {
		lower := strings.ToLower(strings.TrimSpace(s.Key))
		m[lower] = s
		// Preserve legacy Chinese key aliases for the three built-in fields.
		switch lower {
		case "stance":
			m["立场"] = s // i18n-ignore
			m["结论"] = s // i18n-ignore
		case "confidence":
			m["置信度"] = s // i18n-ignore
		case "status":
			m["状态"] = s // i18n-ignore
		}
	}
	return m
}

func lastMetaMarkerIndex(text string) int {
	pos := len(text)
	for {
		idx := strings.LastIndex(text[:pos], "<!--")
		if idx < 0 {
			return -1
		}
		end := strings.Index(text[idx:], "-->")
		if end >= 0 {
			inside := strings.TrimSpace(text[idx+4 : idx+end])
			if strings.EqualFold(inside, "discussion-meta") {
				return idx
			}
		}
		pos = idx
	}
}

func countOutputLines(lines []string, lookup map[string]OutputSpec) int {
	matched := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if isOutputLine(line, lookup) {
			matched++
		}
	}
	return matched
}

func isOutputLine(line string, lookup map[string]OutputSpec) bool {
	k, _, ok := splitMetaKV(line)
	if !ok {
		return false
	}
	_, known := lookup[k]
	return known
}

func parseOutputLines(block string, lookup map[string]OutputSpec) ParsedMeta {
	res := ParsedMeta{
		Status: nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE,
	}
	if len(lookup) == 0 {
		return res
	}
	fields := make(map[string]string)
	typed := make(map[string]any)
	var gotAny bool

	for _, rawLine := range strings.Split(block, "\n") {
		k, v, ok := splitMetaKV(rawLine)
		if !ok || isPlaceholderValue(v) {
			continue
		}
		spec, known := lookup[k]
		if !known {
			continue
		}

		// Legacy tolerance: "STANCE: PASS" marks STATUS=PASS instead of a stance.
		if strings.EqualFold(spec.Key, "STANCE") && strings.EqualFold(v, "PASS") {
			if statusSpec, hasStatus := lookup["status"]; hasStatus {
				fields[statusSpec.Key] = "PASS"
				typed[statusSpec.Key] = "PASS"
				res.Status = nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS
				gotAny = true
				continue
			}
		}

		strVal, typedVal, valid := parseOutputValue(spec, v)
		if !valid {
			continue
		}
		fields[spec.Key] = strVal
		typed[spec.Key] = typedVal
		gotAny = true

		switch strings.ToUpper(spec.Key) {
		case "STANCE":
			res.Stance = strVal
		case "CONFIDENCE":
			res.Confidence = strings.ToLower(strVal)
		case "STATUS":
			if st, ok := parseVoteStatus(strVal); ok {
				res.Status = st
			}
		}
	}

	if gotAny {
		res.Fields = fields
		res.Typed = typed
		res.Parsed = true
	}
	return res
}

func parseOutputValue(spec OutputSpec, raw string) (string, any, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil, false
	}
	switch spec.Kind {
	case OutputText:
		if strings.EqualFold(spec.Key, "STANCE") {
			v = trimStance(v)
		}
		return v, v, true
	case OutputNumber:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", nil, false
		}
		return strconv.FormatFloat(f, 'f', -1, 64), f, true
	case OutputBool:
		switch strings.ToLower(v) {
		case "true":
			return "true", true, true
		case "false":
			return "false", false, true
		default:
			return "", nil, false
		}
	case OutputEnum:
		for _, allowed := range spec.Values {
			if strings.EqualFold(v, allowed) {
				return allowed, allowed, true
			}
		}
		// Legacy Chinese aliases for CONFIDENCE and STATUS.
		switch strings.ToUpper(spec.Key) {
		case "CONFIDENCE":
			if norm := parseConfidence(v); norm != "" {
				for _, allowed := range spec.Values {
					if strings.EqualFold(norm, allowed) {
						return allowed, allowed, true
					}
				}
			}
		case "STATUS":
			if st, ok := parseVoteStatus(v); ok {
				var canonical string
				switch st {
				case nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS:
					canonical = "PASS"
				case nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_BLOCKED:
					canonical = "BLOCKED"
				case nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE:
					canonical = "CONTINUE"
				}
				for _, allowed := range spec.Values {
					if strings.EqualFold(canonical, allowed) {
						return allowed, allowed, true
					}
				}
			}
		}
		return "", nil, false
	default:
		return "", nil, false
	}
}

func formatOutputsPrompt(b *strings.Builder, specs []OutputSpec) {
	if len(specs) == 0 {
		return
	}
	b.WriteString(l10n.T("End your reply with this metadata:\n"))
	b.WriteString(metaMarker + "\n")
	for _, s := range specs {
		switch s.Kind {
		case OutputEnum:
			fmt.Fprintf(b, "%s: %s\n", s.Key, strings.Join(s.Values, "|"))
		case OutputNumber:
			fmt.Fprintf(b, l10n.T("%s: <number>\n"), s.Key)
		case OutputBool:
			fmt.Fprintf(b, "%s: true|false\n", s.Key)
		default:
			if strings.EqualFold(s.Key, "STANCE") {
				fmt.Fprintf(b, l10n.T("%s: <position in 15 words or fewer>\n"), s.Key)
			} else {
				fmt.Fprintf(b, l10n.T("%s: <text>\n"), s.Key)
			}
		}
	}
}

func splitMetaKV(line string) (key, val string, ok bool) {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "```") {
		return "", "", false
	}
	s = strings.TrimLeft(s, "-*• \t")
	idxASCII := strings.IndexByte(s, ':')
	idxCN := strings.Index(s, "：") // i18n-ignore
	var idx, sepLen int
	switch {
	case idxASCII >= 0 && (idxCN < 0 || idxASCII < idxCN):
		idx, sepLen = idxASCII, 1
	case idxCN >= 0:
		idx, sepLen = idxCN, len("：") // i18n-ignore
	default:
		return "", "", false
	}
	key = strings.ToLower(strings.TrimSpace(stripDecorators(s[:idx])))
	val = strings.TrimSpace(stripDecorators(s[idx+sepLen:]))
	return key, val, key != ""
}

func stripDecorators(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "*_`\"'“”")
	return strings.TrimSpace(s)
}

func isPlaceholderValue(v string) bool {
	if v == "" {
		return true
	}
	if strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">") {
		return true
	}
	if strings.Contains(v, "|") && (strings.Contains(strings.ToUpper(v), "PASS") || strings.Contains(strings.ToLower(v), "medium")) {
		return true
	}
	return false
}

func parseConfidence(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "high", "高": // i18n-ignore
		return "high"
	case "medium", "med", "中": // i18n-ignore
		return "medium"
	case "low", "低": // i18n-ignore
		return "low"
	default:
		return ""
	}
}

func parseVoteStatus(v string) (nodev1.DiscussionVoteStatus, bool) {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "PASS", "通过", "无新观点": // i18n-ignore
		return nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS, true
	case "BLOCKED", "阻塞": // i18n-ignore
		return nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_BLOCKED, true
	case "CONTINUE", "继续": // i18n-ignore
		return nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE, true
	default:
		return nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_CONTINUE, false
	}
}

func trimStance(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 64 {
		return string(r[:64]) + "…"
	}
	return s
}

// NormalizeStance canonicalizes a stance string for convergence comparison:
// lowercase, strip punctuation/whitespace, keep letters and digits.
func NormalizeStance(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
