package discussion

import (
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestLayoutTreeNoOverlapDeterministic(t *testing.T) {
	p1 := &nodev1.DiscussionParticipant{Id: "p1", Name: "Alice", Agent: "claude", Role: "contender", Session: "sessions/1"}
	p2 := &nodev1.DiscussionParticipant{Id: "p2", Name: "Bob", Agent: "codex", Role: "contender", Session: "sessions/2"}
	judge := &nodev1.DiscussionParticipant{Id: "p3", Name: "Judge", Agent: "opencode", Role: "judge", Session: "sessions/3"}

	tree := newRunTree("run-1", "方案淘汰赛")
	tree.enterStage("第 1 轮")
	g1 := tree.openGroup("第 1 轮", "Alice vs Bob", 1)
	n1 := tree.addEntry(g1, p1, "选手", "active")
	n2 := tree.addEntry(g1, p2, "选手", "active")
	tree.settleEntry(n1.id, "e1", "dentry-1", "选手")
	tree.settleEntry(n2.id, "e2", "dentry-2", "选手")
	// Second ask with the same explicit group merges into g1.
	g1Again := tree.openGroup("第 1 轮", "Alice vs Bob", 2)
	if g1Again != g1 {
		t.Fatalf("expected same-stage same-name group to merge")
	}
	n3 := tree.addEntry(g1Again, judge, "裁判", "active")
	tree.settleEntry(n3.id, "e3", "dentry-3", "裁判 · WINNER=p1")
	u := tree.addAskUser("第 1 轮", "确认胜者？", "askuser-1")
	tree.settleAskUser(u.id, "Alice")
	tree.markEntry("e1", "winner")
	tree.markEntry("e2", "eliminated")

	tree.enterStage("总结")
	g2 := tree.openGroup("总结", "", 3)
	n4 := tree.addEntry(g2, judge, "裁判", "active")
	tree.settleEntry(n4.id, "e4", "dentry-4", "裁判")

	tree.addCrossEdge("e1", "e4", "晋级", "advance")
	tree.addCrossEdge("e3", "e1", "", "reply")
	tree.finish()

	gA := layoutTree(tree)
	gB := layoutTree(tree)
	if !proto.Equal(gA, gB) {
		t.Fatalf("layoutTree is not deterministic:\nA=%+v\nB=%+v", gA, gB)
	}

	byID := make(map[string]*nodev1.GraphNode, len(gA.Nodes))
	var maxRight float32
	for _, n := range gA.Nodes {
		byID[n.Id] = n
		if r := n.X + n.W; r > maxRight {
			maxRight = r
		}
	}

	// No two nodes may overlap.
	for i := 0; i < len(gA.Nodes); i++ {
		a := gA.Nodes[i]
		for j := i + 1; j < len(gA.Nodes); j++ {
			b := gA.Nodes[j]
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Fatalf("nodes %q (%v,%v,%v,%v) and %q (%v,%v,%v,%v) overlap",
					a.Id, a.X, a.Y, a.W, a.H, b.Id, b.X, b.Y, b.W, b.H)
			}
		}
	}

	// Every tree edge goes strictly left-to-right; ask_user after a group hangs under that group.
	parentOf := make(map[string]string, len(gA.Edges))
	for _, e := range gA.Edges {
		if e.Kind != "tree" {
			continue
		}
		parentOf[e.To] = e.From
		from, to := byID[e.From], byID[e.To]
		if from == nil || to == nil {
			t.Fatalf("dangling tree edge %+v", e)
		}
		if !(from.X < to.X) {
			t.Fatalf("tree edge %s(%v) -> %s(%v) does not increase X", e.From, from.X, e.To, to.X)
		}
	}
	if parentOf[u.id] != g1.id {
		t.Fatalf("ask_user parent = %q, want group %q", parentOf[u.id], g1.id)
	}

	if gA.Width <= maxRight+graphPad {
		t.Fatalf("width=%v should reserve right-side margin for cross edges beyond %v", gA.Width, maxRight+graphPad)
	}

	// All leaves (entries + ask_user) align on the same rightmost column when any group exists.
	var leafX float32 = -1
	for _, n := range gA.Nodes {
		if n.Kind != "entry" && n.Kind != "ask_user" {
			continue
		}
		if leafX < 0 {
			leafX = n.X
		} else if n.X != leafX {
			t.Fatalf("leaf %q (%s) x=%v, want aligned %v", n.Id, n.Kind, n.X, leafX)
		}
	}
}
