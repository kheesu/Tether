package elicitation

import (
	"encoding/json"
	"reflect"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestAntigravityMultiQuestionWithOtherCompanion(t *testing.T) {
	raw := json.RawMessage(`{
		"sessionId": "s1",
		"mode": "form",
		"message": "The agent has 2 questions.",
		"requestedSchema": {
			"type": "object",
			"properties": {
				"q_0": {
					"type": "string",
					"title": "本次“Web 端上传文件”需要覆盖哪些场景?",
					"oneOf": [
						{"const": "both", "title": "(Recommended) 两者都做", "description": "输入框附件 + 文件面板上传"},
						{"const": "composer", "title": "仅做对话输入框附件"}
					]
				},
				"q_0_other": {"type": "string", "title": "Other"},
				"q_1": {
					"type": "array",
					"title": "需要支持哪些端?",
					"items": {
						"anyOf": [
							{"const": "web", "title": "Web 端"},
							{"const": "android", "title": "Android 端"}
						]
					}
				},
				"q_1__other": {"type": "string", "title": "Other"}
			}
		}
	}`)

	form, err := Parse(raw, "Antigravity 想问你")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(form.Prompt.Questions); got != 2 {
		t.Fatalf("got %d questions, want 2: %v", got, form.Prompt.Questions)
	}
	q0, q1 := form.Prompt.Questions[0], form.Prompt.Questions[1]
	// Generic "The agent has 2 questions." banner is omitted, and order is preserved.
	if q0.Question != "本次“Web 端上传文件”需要覆盖哪些场景?" || q0.Header != "" || q0.MultiSelect || q0.Optional {
		t.Errorf("q0 %v", q0)
	}
	if len(q0.Choices) != 2 || q0.Choices[0].Label != "(Recommended) 两者都做" || q0.Choices[0].Description != "输入框附件 + 文件面板上传" {
		t.Errorf("q0 choices %v", q0.Choices)
	}
	if q1.Question != "需要支持哪些端?" || !q1.MultiSelect || q1.Optional {
		t.Errorf("q1 %v", q1)
	}

	// Pick choice on q0, pick one choice + custom text on q1.
	q0.Answer = []string{"(Recommended) 两者都做"}
	q1.Answer = []string{"Web 端", "iOS 端"}
	res, err := form.Reply(form.Prompt, OptionAllow)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		Action: "accept",
		Content: map[string]any{
			"q_0":        "both",
			"q_1":        []string{"web"},
			"q_1__other": "iOS 端",
		},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("reply %#v, want %#v", res, want)
	}

	// Write-in on q0 uses q_0_other instead of q_0.
	q0.Answer = []string{"自定义场景"}
	q1.Answer = []string{"Android 端"}
	res, err = form.Reply(form.Prompt, OptionAllow)
	if err != nil {
		t.Fatal(err)
	}
	want2 := Result{
		Action: "accept",
		Content: map[string]any{
			"q_0_other": "自定义场景",
			"q_1":       []string{"android"},
		},
	}
	if !reflect.DeepEqual(res, want2) {
		t.Errorf("write-in reply %#v, want %#v", res, want2)
	}

	// Declining sends action: decline.
	if decl, err := form.Reply(form.Prompt, OptionDeny); err != nil || decl.Action != "decline" || decl.Content != nil {
		t.Errorf("decline %#v, %v", decl, err)
	}
}

func TestDroidOtherChoiceAndOptionalFields(t *testing.T) {
	raw := json.RawMessage(`{
		"mode": "form",
		"message": "Configure deploy",
		"requestedSchema": {
			"type": "object",
			"properties": {
				"color": {
					"type": "string",
					"title": "Color",
					"oneOf": [
						{"const": "blue", "title": "Blue"},
						{"const": "other", "title": "Other"}
					]
				},
				"color_other": {"type": "string", "title": "Other color"},
				"confirm": {"type": "boolean", "title": "Deploy now?"},
				"note": {"type": "string", "title": "Optional note"}
			},
			"required": ["color", "confirm"]
		}
	}`)

	form, err := Parse(raw, "OpenCode 想问你")
	if err != nil {
		t.Fatal(err)
	}
	if len(form.Prompt.Questions) != 3 {
		t.Fatalf("questions %v", form.Prompt.Questions)
	}
	if len(form.Prompt.Questions[0].Choices) != 1 || form.Prompt.Questions[0].Choices[0].Label != "Blue" {
		t.Errorf("other choice should be hidden: %v", form.Prompt.Questions[0].Choices)
	}
	if form.Prompt.Questions[0].Optional || form.Prompt.Questions[1].Optional || !form.Prompt.Questions[2].Optional {
		t.Errorf("optional flags %v %v %v", form.Prompt.Questions[0].Optional, form.Prompt.Questions[1].Optional, form.Prompt.Questions[2].Optional)
	}

	form.Prompt.Questions[0].Answer = []string{"Teal"}
	form.Prompt.Questions[1].Answer = []string{"是"}
	form.Prompt.Questions[2].Answer = nil // skipped optional field
	res, err := form.Reply(form.Prompt, OptionAllow)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		Action: "accept",
		Content: map[string]any{
			"color":       "other",
			"color_other": "Teal",
			"confirm":     true,
		},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("reply %#v, want %#v", res, want)
	}

	// Rejects non-form (URL) elicitation.
	if _, err := Parse(json.RawMessage(`{"mode":"url","message":"Sign in","url":"https://example.com"}`), "x"); err == nil {
		t.Error("expected URL mode error")
	}
	// Missing required answer errors cleanly.
	form.Prompt.Questions[1].Answer = nil
	if _, err := form.Reply(&nodev1.Prompt{Questions: form.Prompt.Questions}, OptionAllow); err == nil {
		t.Error("expected error for missing required question")
	}
}
