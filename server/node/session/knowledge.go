package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// PinnedItem is a resolved workspace note or plan attached to a session.
type PinnedItem struct {
	Name  string
	Kind  string // "note" or "plan"
	Title string
	Path  string // absolute slash path for plans
	Body  string
}

// Knowledge validates and resolves pinned notes and plans for a workspace.
type Knowledge interface {
	ValidatePins(workspace string, names []string) error
	ResolvePins(workspace string, names []string) ([]PinnedItem, error)
}

type sessionPinEntry struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type sessionPinState struct {
	Hash  string            `json:"hash"`
	Items []sessionPinEntry `json:"items,omitempty"`
}

func decodePinnedState(raw string) sessionPinState {
	if raw == "" {
		return sessionPinState{}
	}
	var st sessionPinState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		slog.Error("decode pinned state; pinned notes and plans will be attached again", "err", err)
	}
	return st
}

func encodePinnedState(st sessionPinState) string {
	if st.Hash == "" && len(st.Items) == 0 {
		return ""
	}
	b, _ := json.Marshal(st)
	return string(b)
}

func dedupPinNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func hashPinnedItems(items []PinnedItem) string {
	if len(items) == 0 {
		return ""
	}
	h := sha256.New()
	for _, it := range items {
		fmt.Fprintf(h, "%d:%s|%d:%s|%d:%s|%d:%s|%d:%s\n",
			len(it.Name), it.Name,
			len(it.Kind), it.Kind,
			len(it.Title), it.Title,
			len(it.Path), it.Path,
			len(it.Body), it.Body,
		)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func formatPinnedBlock(items []PinnedItem, detached []sessionPinEntry) string {
	var b strings.Builder
	b.WriteString("<tether-pinned>\n")
	if len(items) > 0 {
		b.WriteString("The user attached these notes and plans of this workspace to the conversation. They replace any versions attached earlier.\n")
		for _, it := range items {
			if it.Kind == "plan" {
				fmt.Fprintf(&b, "<plan title=%q path=%q>%s</plan>\n", it.Title, it.Path, it.Body)
			} else {
				fmt.Fprintf(&b, "<note title=%q>%s</note>\n", it.Title, it.Body)
			}
		}
	}
	if len(detached) > 0 {
		titles := make([]string, len(detached))
		for i, d := range detached {
			titles[i] = d.Title
		}
		fmt.Fprintf(&b, "No longer attached: %s (stop relying on them)\n", strings.Join(titles, ", "))
	}
	b.WriteString("</tether-pinned>")
	return b.String()
}

// preparePinsLocked computes the <tether-pinned> prefix and UserMessage.pinned
// metadata when the session's pinned set or its content hash changed since the
// last attached message.
func (s *Session) preparePinsLocked() (block string, pinned []*nodev1.PinnedKnowledge, next *sessionPinState, err error) {
	k := s.mgr.getKnowledge()
	if k == nil {
		return "", nil, nil, nil
	}
	items, err := k.ResolvePins(s.data.Workspace, s.data.KnowledgePins)
	if err != nil {
		return "", nil, nil, err
	}
	hash := hashPinnedItems(items)
	if hash == s.pinnedState.Hash {
		return "", nil, nil, nil
	}
	current := make(map[string]bool, len(items))
	nextEntries := make([]sessionPinEntry, len(items))
	for i, it := range items {
		current[it.Name] = true
		nextEntries[i] = sessionPinEntry{Name: it.Name, Title: it.Title}
		pinned = append(pinned, &nodev1.PinnedKnowledge{
			Name:     it.Name,
			Title:    it.Title,
			Attached: true,
		})
	}
	var detached []sessionPinEntry
	for _, prev := range s.pinnedState.Items {
		if !current[prev.Name] {
			detached = append(detached, prev)
			pinned = append(pinned, &nodev1.PinnedKnowledge{
				Name:     prev.Name,
				Title:    prev.Title,
				Attached: false,
			})
		}
	}
	block = formatPinnedBlock(items, detached)
	next = &sessionPinState{Hash: hash, Items: nextEntries}
	return block, pinned, next, nil
}

func (s *Session) commitPinsLocked(next *sessionPinState) {
	if next == nil {
		return
	}
	s.pinnedState = *next
	if err := s.mgr.store.PutPinnedState(s.id, encodePinnedState(*next)); err != nil {
		slog.Error("persist pinned state", "session", s.id, "err", err)
	}
}
