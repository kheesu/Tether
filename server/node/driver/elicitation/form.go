// Package elicitation converts MCP/ACP form elicitation requests into
// normalized PromptQuestion items and encodes the user's answers back into
// form content.
package elicitation

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	OptionAllow = "allow"
	OptionDeny  = "deny"
)

var (
	// ErrUnsupported marks an elicitation request this client does not handle
	// (e.g. URL mode or an empty/unsupported schema).
	ErrUnsupported = errors.New("unsupported elicitation form")

	// Antigravity opens question forms with only a count; each field's title is the real question.
	genericCountMessage = regexp.MustCompile(`^The agent has (?:a question|\d+ questions)\.$`)
	otherSuffixes       = []string{"__other", "_custom", "_other"}
)

type rawForm struct {
	Mode            string `json:"mode"`
	Message         string `json:"message"`
	ToolCallID      string `json:"toolCallId"`
	RequestedSchema struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	} `json:"requestedSchema"`
}

type schemaChoice struct {
	Const       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type schemaProperty struct {
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Format      string         `json:"format"`
	Enum        []string       `json:"enum"`
	EnumNames   []string       `json:"enumNames"`
	OneOf       []schemaChoice `json:"oneOf"`
	Items       *struct {
		Enum      []string       `json:"enum"`
		EnumNames []string       `json:"enumNames"`
		AnyOf     []schemaChoice `json:"anyOf"`
	} `json:"items"`
}

type orderedProp struct {
	key  string
	prop schemaProperty
}

type choice struct {
	value       string
	label       string
	description string
}

type field struct {
	key            string
	propType       string // string | boolean | array | number | integer
	otherKey       string
	hasOtherChoice bool
	choices        []choice
	optional       bool
}

// Form holds the parsed schema of a form elicitation so answers from the UI
// map back to the exact field keys and wire types the agent expects.
type Form struct {
	Prompt *nodev1.Prompt
	fields []field
}

// Result is the ACP/MCP elicitation response payload.
type Result struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
	Meta    map[string]any `json:"_meta,omitempty"`
}

// Cancel returns the cancellation payload used when a turn is interrupted.
func Cancel() Result { return Result{Action: "cancel"} }

// Parse decodes a form elicitation request into a Prompt of kind QUESTION.
func Parse(raw json.RawMessage, title string) (*Form, error) {
	var in rawForm
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	switch in.Mode {
	case "", "form", "openai/form", "openaiForm":
	default:
		return nil, fmt.Errorf("%w: mode %q", ErrUnsupported, in.Mode)
	}
	props, err := parseOrderedProperties(in.RequestedSchema.Properties)
	if err != nil || len(props) == 0 {
		return nil, ErrUnsupported
	}

	byKey := make(map[string]schemaProperty, len(props))
	for _, p := range props {
		byKey[p.key] = p.prop
	}
	required := make(map[string]bool, len(in.RequestedSchema.Required))
	for _, r := range in.RequestedSchema.Required {
		required[r] = true
	}

	isTextCompanion := func(k string) bool {
		p, ok := byKey[k]
		return ok && p.Type == "string" && len(p.Enum) == 0 && len(p.OneOf) == 0 && p.Format == "" && !required[k]
	}

	otherKeys := make(map[string]string)
	otherChoiceKeys := make(map[string]bool)
	companions := make(map[string]bool)
	for _, op := range props {
		k, p := op.key, op.prop
		listed := choiceSpecs(p)
		if hasConst(listed, "other") && isTextCompanion(k+"_other") {
			otherKeys[k] = k + "_other"
			otherChoiceKeys[k] = true
			companions[k+"_other"] = true
			continue
		}
		if required[k] || (p.Type != "string" && p.Type != "array") || !hasChoicesSpec(p) {
			continue
		}
		for _, suffix := range otherSuffixes {
			if isTextCompanion(k + suffix) {
				otherKeys[k] = k + suffix
				companions[k+suffix] = true
				break
			}
		}
	}

	shared := strings.TrimSpace(in.Message)
	if genericCountMessage.MatchString(shared) {
		shared = ""
	}

	prompt := &nodev1.Prompt{
		Kind:     nodev1.PromptKind_PROMPT_KIND_QUESTION,
		State:    nodev1.PromptState_PROMPT_STATE_PENDING,
		Title:    title,
		ToolItem: in.ToolCallID,
		Options: []*nodev1.PromptOption{
			{Id: OptionAllow, Label: l10n.T("Submit answer"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
			{Id: OptionDeny, Label: l10n.T("Don't answer"), Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
		},
	}

	var fields []field
	for _, op := range props {
		if companions[op.key] {
			continue
		}
		k, p := op.key, op.prop
		otherKey := otherKeys[k]
		hasOtherChoice := otherChoiceKeys[k]
		choices, err := buildChoices(p, otherKey != "", hasOtherChoice)
		if err != nil {
			return nil, err
		}
		// Paired choice + companion-other fields leave the choice unrequired in JSON Schema
		// only so the user can fill either; the question itself still expects an answer.
		optional := !required[k] && otherKey == ""

		header, questionText := formatQuestionText(p.Title, p.Description, shared, len(fields) == 0, k)
		q := &nodev1.PromptQuestion{
			Header:      header,
			Question:    questionText,
			MultiSelect: p.Type == "array",
			Optional:    optional,
		}
		for _, c := range choices {
			q.Choices = append(q.Choices, &nodev1.PromptChoice{Label: c.label, Description: c.description})
		}
		prompt.Questions = append(prompt.Questions, q)
		fields = append(fields, field{
			key:            k,
			propType:       p.Type,
			otherKey:       otherKey,
			hasOtherChoice: hasOtherChoice,
			choices:        choices,
			optional:       optional,
		})
	}
	if len(fields) == 0 {
		return nil, ErrUnsupported
	}
	return &Form{Prompt: prompt, fields: fields}, nil
}

// Reply encodes the settled Prompt into an elicitation Result.
func (f *Form) Reply(prompt *nodev1.Prompt, option string) (Result, error) {
	if option != OptionAllow {
		return Result{Action: "decline"}, nil
	}
	if prompt == nil || len(prompt.Questions) != len(f.fields) {
		return Result{}, fmt.Errorf(l10n.T("Wrong number of answers (expected %d, got %d)"), len(f.fields), len(prompt.GetQuestions()))
	}
	content := make(map[string]any, len(f.fields))
	for i, fld := range f.fields {
		ans := trimNonEmpty(prompt.Questions[i].Answer)
		if len(ans) == 0 {
			if fld.optional {
				continue
			}
			return Result{}, fmt.Errorf(l10n.T("Question %d needs an answer"), i+1)
		}
		if len(fld.choices) == 0 {
			val, err := parseScalar(fld.propType, strings.Join(ans, ", "))
			if err != nil {
				return Result{}, err
			}
			content[fld.key] = val
			continue
		}

		var matched []string
		var writeIns []string
		for _, a := range ans {
			if v, ok := matchChoice(fld.choices, a); ok {
				matched = append(matched, v)
			} else {
				writeIns = append(writeIns, a)
			}
		}

		switch fld.propType {
		case "boolean":
			raw := ans[0]
			if len(matched) > 0 {
				raw = matched[0]
			}
			b, err := parseBool(raw)
			if err != nil {
				return Result{}, err
			}
			content[fld.key] = b
		case "array":
			vals := append([]string{}, matched...)
			if len(writeIns) > 0 {
				other := strings.Join(writeIns, ", ")
				if fld.otherKey != "" {
					content[fld.otherKey] = other
					if fld.hasOtherChoice {
						vals = append(vals, "other")
					}
				} else {
					vals = append(vals, other)
				}
			}
			if len(vals) > 0 {
				content[fld.key] = vals
			}
		default:
			if len(writeIns) > 0 {
				other := strings.Join(writeIns, ", ")
				if fld.otherKey != "" {
					content[fld.otherKey] = other
					if fld.hasOtherChoice {
						content[fld.key] = "other"
					}
				} else {
					content[fld.key] = other
				}
			} else if len(matched) > 0 {
				content[fld.key] = matched[0]
			}
		}
	}
	return Result{Action: "accept", Content: content}, nil
}

func parseOrderedProperties(raw json.RawMessage) ([]orderedProp, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, ErrUnsupported
	}
	var out []orderedProp
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kTok.(string)
		if !ok {
			return nil, ErrUnsupported
		}
		var prop schemaProperty
		if err := dec.Decode(&prop); err != nil {
			return nil, err
		}
		out = append(out, orderedProp{key: key, prop: prop})
	}
	if _, err := dec.Token(); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return out, nil
}

func choiceSpecs(p schemaProperty) []schemaChoice {
	if p.Type == "array" && p.Items != nil {
		return p.Items.AnyOf
	}
	if p.Type == "string" {
		return p.OneOf
	}
	return nil
}

func hasChoicesSpec(p schemaProperty) bool {
	if p.Type == "array" {
		return p.Items != nil && (len(p.Items.AnyOf) > 0 || len(p.Items.Enum) > 0)
	}
	return len(p.OneOf) > 0 || len(p.Enum) > 0
}

func hasConst(list []schemaChoice, target string) bool {
	for _, c := range list {
		if c.Const == target {
			return true
		}
	}
	return false
}

func buildChoices(p schemaProperty, hasOther, dropOtherChoice bool) ([]choice, error) {
	switch p.Type {
	case "boolean":
		return []choice{
			{value: "true", label: l10n.T("Yes")},
			{value: "false", label: l10n.T("No")},
		}, nil
	case "string", "array":
		var out []choice
		if specs := choiceSpecs(p); len(specs) > 0 {
			for _, s := range specs {
				if dropOtherChoice && s.Const == "other" {
					continue
				}
				out = append(out, choice{value: s.Const, label: cmp.Or(s.Title, s.Const), description: s.Description})
			}
		} else {
			enum := p.Enum
			enumNames := p.EnumNames
			if p.Type == "array" && p.Items != nil {
				enum = p.Items.Enum
				enumNames = p.Items.EnumNames
			}
			for i, v := range enum {
				if dropOtherChoice && v == "other" {
					continue
				}
				label := v
				if i < len(enumNames) && strings.TrimSpace(enumNames[i]) != "" {
					label = enumNames[i]
				}
				out = append(out, choice{value: v, label: label})
			}
		}
		if p.Type == "array" && len(out) == 0 && !hasOther {
			return nil, ErrUnsupported
		}
		return out, nil
	case "number", "integer":
		return nil, nil
	default:
		return nil, ErrUnsupported
	}
}

func formatQuestionText(title, desc, shared string, first bool, fallback string) (header, question string) {
	title, desc = strings.TrimSpace(title), strings.TrimSpace(desc)
	if title != "" && desc != "" && len([]rune(title)) <= 32 && (shared == "" || !first) {
		return title, desc
	}
	var parts []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, p := range parts {
			if p == s {
				return
			}
		}
		parts = append(parts, s)
	}
	if shared != "" && (first || (title == "" && desc == "")) {
		add(shared)
	}
	add(title)
	add(desc)
	if len(parts) == 0 {
		return "", fallback
	}
	return "", strings.Join(parts, "\n\n")
}

func matchChoice(choices []choice, answer string) (string, bool) {
	for _, c := range choices {
		if answer == c.label || answer == c.value {
			return c.value, true
		}
	}
	return "", false
}

func trimNonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseScalar(propType, raw string) (any, error) {
	switch propType {
	case "integer":
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf(l10n.T("Needs a whole number: %q"), raw)
		}
		return n, nil
	case "number":
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf(l10n.T("Needs a number: %q"), raw)
		}
		return n, nil
	default:
		return raw, nil
	}
}

func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "y", "1", "是": // i18n-ignore: parses replies
		return true, nil
	case "false", "no", "n", "0", "否": // i18n-ignore: parses replies
		return false, nil
	default:
		return false, fmt.Errorf(l10n.T("Needs \"Yes\" or \"No\": %q"), raw)
	}
}
