package discussion

import (
	"slices"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestDryRunCommitteeTrajectory(t *testing.T) {
	mode, ok := BuiltinMode("committee")
	if !ok {
		t.Fatal("builtin committee mode missing")
	}

	res, err := DryRun(mode, DryRunOptions{Seed: 1})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if res.Err != nil {
		t.Fatalf("DryRun run error: %v", res.Err)
	}

	var stages []string
	for _, step := range res.Steps {
		if step.Batch == nil {
			continue
		}
		if len(stages) == 0 || stages[len(stages)-1] != step.Batch.Stage {
			stages = append(stages, step.Batch.Stage)
		}
	}
	want := []string{"独立盲答", "交叉质询", "主席总结"}
	if !slices.Equal(stages, want) {
		t.Fatalf("stage trajectory = %v, want %v\nfull output:\n%s", stages, want, res.Format())
	}
}

func TestDryRunKnockoutFourAndFiveContenders(t *testing.T) {
	mode, ok := BuiltinMode("knockout")
	if !ok {
		t.Fatal("builtin knockout mode missing")
	}

	cases := []struct {
		name         string
		participants []string
		wantMatches  int
		wantStages   []string
		wantBye      bool
	}{
		{
			name:         "4 contenders + 1 judge",
			participants: []string{"claude", "codex", "opencode", "copilot", "claude"},
			wantMatches:  3,
			wantStages:   []string{"半决赛", "决赛", "冠军点评"},
			wantBye:      false,
		},
		{
			name:         "5 contenders + 1 judge (with bye)",
			participants: []string{"claude", "codex", "opencode", "copilot", "claude", "codex"},
			wantMatches:  4,
			wantStages:   []string{"四分之一决赛", "半决赛", "决赛", "冠军点评"},
			wantBye:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := DryRun(mode, DryRunOptions{
				Participants: tc.participants,
				Seed:         2,
			})
			if err != nil {
				t.Fatalf("DryRun: %v", err)
			}
			if res.Err != nil {
				t.Fatalf("DryRun run error: %v\n%s", res.Err, res.Format())
			}

			g := res.Graph
			if !slices.Equal(g.Stages, tc.wantStages) {
				t.Fatalf("stages = %v, want %v\n%s", g.Stages, tc.wantStages, res.Format())
			}
			byID := make(map[string]*nodev1.GraphNode, len(g.Nodes))
			for _, n := range g.Nodes {
				byID[n.Id] = n
			}
			parentOf := make(map[string]string, len(g.Edges))
			for _, e := range g.Edges {
				if e.Kind == "tree" {
					parentOf[e.To] = e.From
				}
			}

			var matchGroups int
			var finalStageID string
			for _, n := range g.Nodes {
				if n.Kind == "group" {
					matchGroups++
				}
				if n.Kind == "stage" && n.Title != "冠军点评" {
					finalStageID = n.Id
				}
			}
			if matchGroups != tc.wantMatches {
				t.Fatalf("match groups = %d, want %d\n%s", matchGroups, tc.wantMatches, res.Format())
			}

			// Every non-finale entry must hang under a group node; final match has exactly 1 winner.
			var finalWinners, finalEliminated int
			for _, n := range g.Nodes {
				if n.Kind != "entry" {
					continue
				}
				pNode := byID[parentOf[n.Id]]
				if pNode.Kind == "stage" {
					if pNode.Title != "冠军点评" {
						t.Fatalf("match entry %+v missing group parent", n)
					}
					continue
				}
				if pNode.Kind != "group" {
					t.Fatalf("unexpected parent kind %q for entry %+v", pNode.Kind, n)
				}
				if parentOf[pNode.Id] == finalStageID {
					switch n.State {
					case "winner":
						finalWinners++
					case "eliminated":
						finalEliminated++
					}
				}
			}
			if finalWinners != 1 || finalEliminated != 1 {
				t.Fatalf("final match winners=%d eliminated=%d, want 1 and 1\n%s", finalWinners, finalEliminated, res.Format())
			}

			var sawBye bool
			for _, st := range res.Steps {
				if strings.Contains(st.Notice, "轮空") {
					sawBye = true
				}
			}
			if sawBye != tc.wantBye {
				t.Fatalf("sawBye = %v, want %v\n%s", sawBye, tc.wantBye, res.Format())
			}
		})
	}
}

func TestDryRunModeratedAlternatesHostAndMember(t *testing.T) {
	mode, ok := BuiltinMode("moderated")
	if !ok {
		t.Fatal("builtin moderated mode missing")
	}
	res, err := DryRun(mode, DryRunOptions{Seed: 1})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if res.Err != nil {
		t.Fatalf("DryRun run error: %v\n%s", res.Err, res.Format())
	}

	var roles []string
	for _, step := range res.Steps {
		if step.Batch == nil || step.Batch.InFinale {
			continue
		}
		for _, sp := range step.Batch.Speakers {
			roles = append(roles, sp.Role)
		}
	}
	if len(roles) < 2 {
		t.Fatalf("expected at least 2 speeches in moderated run, got %v\n%s", roles, res.Format())
	}
	if roles[0] != "host" {
		t.Fatalf("first speaker role = %q, want host", roles[0])
	}
	for i := 1; i < len(roles); i++ {
		if roles[i] == roles[i-1] {
			t.Fatalf("roles did not alternate at index %d: %v\n%s", i, roles, res.Format())
		}
	}
}
