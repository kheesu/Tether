package discussion

import (
	"fmt"
	"math"
	"slices"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	graphNodeW  float32 = 200
	graphNodeH  float32 = 56
	graphColGap float32 = 56
	graphRowGap float32 = 12
	graphPad    float32 = 16
)

type runTree struct {
	runID       string
	topic       string
	stages      []*treeStage
	stageVisits map[string]int
	activeStage int
	crossEdges  []treeCrossEdge
	nodesByID   map[string]*treeLeaf
	byEntryID   map[string]*treeLeaf
	nextNodeSeq int
}

type treeStage struct {
	id           string
	title        string
	items        []treeChild
	groupsByName map[string]*treeGroup
	lastGroup    *treeGroup
	askCount     int
}

type treeChild struct {
	group   *treeGroup
	askUser *treeLeaf
}

type treeGroup struct {
	id       string
	name     string
	explicit bool
	round    int32
	entries  []*treeLeaf
}

type treeLeaf struct {
	id       string
	kind     string // "entry" | "ask_user"
	title    string
	subtitle string
	state    string // "active" | "done" | "failed" | "winner" | "eliminated" | "highlight"
	agent    string
	entryID  string
	itemID   string
	session  string
}

type treeCrossEdge struct {
	fromNodeID string
	toNodeID   string
	label      string
	kind       string // "reply" | "link" | "advance"
}

func newRunTree(runID, topic string) *runTree {
	return &runTree{
		runID:       runID,
		topic:       strings.TrimSpace(topic),
		stageVisits: make(map[string]int),
		activeStage: -1,
		nodesByID:   make(map[string]*treeLeaf),
		byEntryID:   make(map[string]*treeLeaf),
	}
}

func (t *runTree) nextID(prefix string) string {
	t.nextNodeSeq++
	return fmt.Sprintf("%s-%d", prefix, t.nextNodeSeq)
}

func (t *runTree) enterStage(name string) *treeStage {
	name = strings.TrimSpace(name)
	if name == "" {
		name = l10n.T("Discussion")
	}
	t.stageVisits[name]++
	title := name
	if n := t.stageVisits[name]; n > 1 {
		title = fmt.Sprintf(l10n.T("%s (#%d)"), name, n)
	}
	st := &treeStage{
		id:           t.nextID("stage"),
		title:        title,
		groupsByName: make(map[string]*treeGroup),
	}
	t.stages = append(t.stages, st)
	t.activeStage = len(t.stages) - 1
	return st
}

func (t *runTree) currentStage(fallback string) *treeStage {
	if len(t.stages) == 0 {
		return t.enterStage(fallback)
	}
	return t.stages[len(t.stages)-1]
}

func (t *runTree) openGroup(stageFallback, groupName string, round int32) *treeGroup {
	st := t.currentStage(stageFallback)
	if groupName != "" {
		if g, ok := st.groupsByName[groupName]; ok {
			st.lastGroup = g
			return g
		}
		g := &treeGroup{
			id:       t.nextID("group"),
			name:     groupName,
			explicit: true,
			round:    round,
		}
		st.groupsByName[groupName] = g
		st.items = append(st.items, treeChild{group: g})
		st.lastGroup = g
		st.askCount++
		return g
	}
	g := &treeGroup{
		id:    t.nextID("group"),
		round: round,
	}
	st.items = append(st.items, treeChild{group: g})
	st.lastGroup = g
	st.askCount++
	return g
}

func (t *runTree) addEntry(g *treeGroup, p *nodev1.DiscussionParticipant, roleLabel, state string) *treeLeaf {
	leaf := &treeLeaf{
		id:       t.nextID("entry"),
		kind:     "entry",
		title:    p.Name,
		subtitle: roleLabel,
		state:    state,
		agent:    p.Agent,
		session:  p.Session,
	}
	g.entries = append(g.entries, leaf)
	t.nodesByID[leaf.id] = leaf
	return leaf
}

func (t *runTree) settleEntry(nodeID, entryID, itemID, subtitle string) {
	leaf, ok := t.nodesByID[nodeID]
	if !ok {
		return
	}
	leaf.state = "done"
	leaf.entryID = entryID
	leaf.itemID = itemID
	leaf.subtitle = subtitle
	t.byEntryID[entryID] = leaf
}

func (t *runTree) failNode(nodeID string) {
	if leaf, ok := t.nodesByID[nodeID]; ok && leaf.state == "active" {
		leaf.state = "failed"
	}
}

func (t *runTree) addAskUser(stageFallback, question, itemID string) *treeLeaf {
	st := t.currentStage(stageFallback)
	leaf := &treeLeaf{
		id:     t.nextID("askuser"),
		kind:   "ask_user",
		title:  question,
		state:  "active",
		itemID: itemID,
	}
	if st.lastGroup != nil {
		st.lastGroup.entries = append(st.lastGroup.entries, leaf)
	} else {
		st.items = append(st.items, treeChild{askUser: leaf})
	}
	t.nodesByID[leaf.id] = leaf
	return leaf
}

func (t *runTree) settleAskUser(nodeID, answer string) {
	leaf, ok := t.nodesByID[nodeID]
	if !ok {
		return
	}
	leaf.state = "done"
	leaf.subtitle = answer
}

func (t *runTree) addCrossEdge(fromEntryID, toEntryID, label, kind string) {
	from, okFrom := t.byEntryID[fromEntryID]
	to, okTo := t.byEntryID[toEntryID]
	if !okFrom || !okTo || from.id == to.id {
		return
	}
	t.crossEdges = append(t.crossEdges, treeCrossEdge{
		fromNodeID: from.id,
		toNodeID:   to.id,
		label:      label,
		kind:       kind,
	})
}

func (t *runTree) markEntry(entryID, state string) {
	if leaf, ok := t.byEntryID[entryID]; ok {
		leaf.state = state
	}
}

func (t *runTree) finish() {
	for _, leaf := range t.nodesByID {
		if leaf.state == "active" {
			leaf.state = "failed"
		}
	}
	t.activeStage = -1
}

func showGroupNode(st *treeStage, g *treeGroup) bool {
	return g.explicit || st.askCount > 1
}

func groupTitle(g *treeGroup) string {
	if g.explicit {
		return g.name
	}
	return fmt.Sprintf(l10n.T("Round %d"), g.round)
}

func leafGraphNode(leaf *treeLeaf, x, y float32) *nodev1.GraphNode {
	return &nodev1.GraphNode{
		Id:       leaf.id,
		Kind:     leaf.kind,
		Title:    leaf.title,
		Subtitle: leaf.subtitle,
		State:    leaf.state,
		Agent:    leaf.agent,
		ItemId:   leaf.itemID,
		Session:  leaf.session,
		X:        x,
		Y:        y,
		W:        graphNodeW,
		H:        graphNodeH,
	}
}

func colX(col int) float32 {
	return graphPad + float32(col)*(graphNodeW+graphColGap)
}

// layoutTree computes a deterministic left-to-right tidy tree layout for t.
// Cross edges do not affect node coordinates; right-side padding is reserved
// so right-bowing cross-edge arcs never clip outside the graph width.
func layoutTree(t *runTree) *nodev1.DiscussionGraph {
	var (
		nodes      []*nodev1.GraphNode
		edges      []*nodev1.GraphEdge
		stageNames = make([]string, len(t.stages))
		entryCount int32
		nextY      = graphPad
		posByID    = make(map[string]*nodev1.GraphNode)
	)

	allocLeafY := func() float32 {
		y := nextY
		nextY += graphNodeH + graphRowGap
		return y
	}

	addNode := func(n *nodev1.GraphNode) *nodev1.GraphNode {
		nodes = append(nodes, n)
		posByID[n.Id] = n
		return n
	}

	hasAnyGroup := false
	for _, st := range t.stages {
		for _, ch := range st.items {
			if ch.group != nil && showGroupNode(st, ch.group) {
				hasAnyGroup = true
				break
			}
		}
		if hasAnyGroup {
			break
		}
	}
	leafCol := 2
	if hasAnyGroup {
		leafCol = 3
	}

	topicNode := addNode(&nodev1.GraphNode{
		Id:    "topic",
		Kind:  "topic",
		Title: t.topic,
		X:     colX(0),
		W:     graphNodeW,
		H:     graphNodeH,
	})

	stageYs := make([]float32, 0, len(t.stages))
	for si, st := range t.stages {
		stageNames[si] = st.title
		stNode := addNode(&nodev1.GraphNode{
			Id:    st.id,
			Kind:  "stage",
			Title: st.title,
			X:     colX(1),
			W:     graphNodeW,
			H:     graphNodeH,
		})
		edges = append(edges, &nodev1.GraphEdge{
			From: topicNode.Id,
			To:   stNode.Id,
			Kind: "tree",
		})

		var childYs []float32
		for _, ch := range st.items {
			if ch.askUser != nil {
				u := ch.askUser
				y := allocLeafY()
				addNode(leafGraphNode(u, colX(leafCol), y))
				edges = append(edges, &nodev1.GraphEdge{
					From: stNode.Id,
					To:   u.id,
					Kind: "tree",
				})
				childYs = append(childYs, y)
				continue
			}

			g := ch.group
			if showGroupNode(st, g) {
				gNode := addNode(&nodev1.GraphNode{
					Id:    g.id,
					Kind:  "group",
					Title: groupTitle(g),
					X:     colX(2),
					W:     graphNodeW,
					H:     graphNodeH,
				})
				edges = append(edges, &nodev1.GraphEdge{
					From: stNode.Id,
					To:   gNode.Id,
					Kind: "tree",
				})
				if len(g.entries) == 0 {
					gNode.Y = allocLeafY()
				} else {
					firstY := float32(0)
					lastY := float32(0)
					for ei, e := range g.entries {
						y := allocLeafY()
						if ei == 0 {
							firstY = y
						}
						lastY = y
						if e.entryID != "" {
							entryCount++
						}
						addNode(leafGraphNode(e, colX(leafCol), y))
						edges = append(edges, &nodev1.GraphEdge{
							From: gNode.Id,
							To:   e.id,
							Kind: "tree",
						})
					}
					gNode.Y = (firstY + lastY) / 2
				}
				childYs = append(childYs, gNode.Y)
				continue
			}

			for _, e := range g.entries {
				y := allocLeafY()
				if e.entryID != "" {
					entryCount++
				}
				addNode(leafGraphNode(e, colX(leafCol), y))
				edges = append(edges, &nodev1.GraphEdge{
					From: stNode.Id,
					To:   e.id,
					Kind: "tree",
				})
				childYs = append(childYs, y)
			}
		}

		if len(childYs) == 0 {
			stNode.Y = allocLeafY()
		} else {
			stNode.Y = (childYs[0] + childYs[len(childYs)-1]) / 2
		}
		stageYs = append(stageYs, stNode.Y)
	}

	if len(stageYs) == 0 {
		topicNode.Y = allocLeafY()
	} else {
		topicNode.Y = (stageYs[0] + stageYs[len(stageYs)-1]) / 2
	}

	var maxCrossSpan float32
	var hasCrossLabel bool
	for _, ce := range t.crossEdges {
		from := posByID[ce.fromNodeID]
		to := posByID[ce.toNodeID]
		edges = append(edges, &nodev1.GraphEdge{
			From:  ce.fromNodeID,
			To:    ce.toNodeID,
			Label: ce.label,
			Kind:  ce.kind,
		})
		if span := float32(math.Abs(float64(from.Y - to.Y))); span > maxCrossSpan {
			maxCrossSpan = span
		}
		if ce.label != "" {
			hasCrossLabel = true
		}
	}

	var maxRight, maxBottom float32
	for _, n := range nodes {
		if r := n.X + n.W; r > maxRight {
			maxRight = r
		}
		if b := n.Y + n.H; b > maxBottom {
			maxBottom = b
		}
	}

	rightPad := graphPad
	if len(t.crossEdges) > 0 {
		arcMargin := float32(48) + maxCrossSpan*0.14
		if arcMargin > 160 {
			arcMargin = 160
		}
		if hasCrossLabel && arcMargin < 96 {
			arcMargin = 96
		}
		rightPad += arcMargin
	}

	return &nodev1.DiscussionGraph{
		RunId:       t.runID,
		Stages:      stageNames,
		ActiveStage: int32(t.activeStage),
		EntryCount:  entryCount,
		Width:       maxRight + rightPad,
		Height:      maxBottom + graphPad,
		Nodes:       nodes,
		Edges:       edges,
	}
}

// renderASCIITree prints the discussion tree as indented text for `--dry-run`,
// sharing the exact same runTree hierarchy without depending on layout coords.
func renderASCIITree(t *runTree) string {
	var b strings.Builder
	title := t.topic
	if title == "" {
		title = t.runID
	}
	b.WriteString(title + "\n")

	for si, st := range t.stages {
		lastStage := si == len(t.stages)-1
		b.WriteString(branchPrefix(lastStage) + st.title + "\n")
		stIndent := childIndent(lastStage)

		// Flatten visible children of this stage so last-branch markers are exact.
		type stageLine struct {
			group *treeGroup
			leaf  *treeLeaf
		}
		var lines []stageLine
		for _, ch := range st.items {
			if ch.askUser != nil {
				lines = append(lines, stageLine{leaf: ch.askUser})
				continue
			}
			if showGroupNode(st, ch.group) {
				lines = append(lines, stageLine{group: ch.group})
				continue
			}
			for _, e := range ch.group.entries {
				lines = append(lines, stageLine{leaf: e})
			}
		}

		for li, line := range lines {
			lastLine := li == len(lines)-1
			if line.leaf != nil {
				b.WriteString(stIndent + branchPrefix(lastLine) + formatASCIILeaf(line.leaf) + "\n")
				continue
			}
			b.WriteString(stIndent + branchPrefix(lastLine) + groupTitle(line.group) + "\n")
			gIndent := stIndent + childIndent(lastLine)
			for ei, e := range line.group.entries {
				b.WriteString(gIndent + branchPrefix(ei == len(line.group.entries)-1) + formatASCIILeaf(e) + "\n")
			}
		}
	}

	if len(t.crossEdges) > 0 {
		b.WriteString(l10n.T("Cross edges:\n"))
		for _, ce := range t.crossEdges {
			fromLabel := asciiNodeRef(t.nodesByID[ce.fromNodeID])
			toLabel := asciiNodeRef(t.nodesByID[ce.toNodeID])
			tag := ce.kind
			if ce.label != "" {
				tag += ": " + ce.label
			}
			fmt.Fprintf(&b, "  %s --[%s]--> %s\n", fromLabel, tag, toLabel)
		}
	}
	return b.String()
}

func branchPrefix(last bool) string {
	if last {
		return "└── "
	}
	return "├── "
}

func childIndent(last bool) string {
	if last {
		return "    "
	}
	return "│   "
}

func formatASCIILeaf(leaf *treeLeaf) string {
	if leaf.kind == "ask_user" {
		s := fmt.Sprintf(l10n.T("[question] %s"), leaf.title)
		if leaf.subtitle != "" {
			s += " -> " + leaf.subtitle
		}
		if leaf.state != "" && leaf.state != "done" {
			s += " [" + leaf.state + "]"
		}
		return s
	}
	var parts []string
	if leaf.entryID != "" {
		parts = append(parts, leaf.entryID)
	}
	parts = append(parts, leaf.title)
	if leaf.subtitle != "" {
		parts = append(parts, "("+leaf.subtitle+")")
	}
	if leaf.state != "" && leaf.state != "done" {
		parts = append(parts, "["+leaf.state+"]")
	}
	return strings.Join(parts, " ")
}

func asciiNodeRef(leaf *treeLeaf) string {
	if leaf == nil {
		return "?"
	}
	if leaf.entryID != "" {
		return leaf.entryID
	}
	return leaf.title
}

func formatEntryGraphSubtitle(roleLabel string, e *nodev1.DiscussionEntry) string {
	var parts []string
	if roleLabel != "" {
		parts = append(parts, roleLabel)
	}
	var extra []string
	for k := range e.Fields {
		switch strings.ToUpper(k) {
		case "STANCE", "CONFIDENCE", "STATUS":
			continue
		default:
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		slices.Sort(extra)
		for _, k := range extra {
			parts = append(parts, k+"="+e.Fields[k])
		}
	} else {
		if e.Stance != "" {
			parts = append(parts, e.Stance)
		}
		if st := e.Fields["STATUS"]; st != "" {
			parts = append(parts, st)
		}
	}
	return strings.Join(parts, " · ")
}
