package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

const (
	DefaultStandalonePort uint16 = 47910
	StandaloneHubID              = "standalone"

	defaultRemoteHubID    = "existing-local"
	defaultRemoteHubTitle = "Local hub (47900)"
	defaultRemoteHubURL   = "http://127.0.0.1:47900"
)

type DesktopMode string

const (
	ModeUnset      DesktopMode = "unset"
	ModeStandalone DesktopMode = "standalone"
	ModeRemote     DesktopMode = "remote"
)

func (m *DesktopMode) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch DesktopMode(s) {
	case ModeUnset, ModeStandalone, ModeRemote:
		*m = DesktopMode(s)
		return nil
	default:
		return fmt.Errorf(l10n.T("Invalid desktop mode: %q"), s)
	}
}

type StandaloneConfig struct {
	Port       uint16 `json:"port"`
	ListenAll  bool   `json:"listenAll"`
	DeviceName string `json:"deviceName,omitempty"`
	Token      string `json:"token,omitempty"`
}

// StoredHub is one remote hub group persisted in hubs.json.
type StoredHub struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	URL        string     `json:"url"`
	DeviceName string     `json:"deviceName,omitempty"`
	Token      string     `json:"token,omitempty"`
	Key        string     `json:"key,omitempty"`
	Entries    []EntryRef `json:"entries"`
	Current    int        `json:"current"`
}

// EntryRef is another entry of a hub's group listed by DeviceService.ListEntries.
type EntryRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Origin string `json:"origin"`
	Key    string `json:"key"`
}

// Entry is one upstream origin and its pinned SPKI key (empty if not yet pinned).
type Entry struct {
	Origin string
	Key    string
}

// Route is the active or requested target group for the reverse proxy.
type Route struct {
	HubID   string
	Entries []Entry
	Current int
	Token   string
}

// IsRemote reports whether the route points at a remote hub rather than standalone.
func (r Route) IsRemote() bool {
	return r.HubID != StandaloneHubID
}

func (h *StoredHub) route() Route {
	entries := make([]Entry, 1+len(h.Entries))
	entries[0] = Entry{Origin: h.URL, Key: h.Key}
	for i, e := range h.Entries {
		entries[i+1] = Entry{Origin: e.Origin, Key: e.Key}
	}
	return Route{
		HubID:   h.ID,
		Entries: entries,
		Current: h.Current,
		Token:   h.Token,
	}
}

func (h *StoredHub) position(origin string) (int, bool) {
	if origin == h.URL {
		return 0, true
	}
	for i, e := range h.Entries {
		if e.Origin == origin {
			return i + 1, true
		}
	}
	return 0, false
}

func (h *StoredHub) currentOriginAndTitle() (string, string) {
	if h.Current == 0 {
		return h.URL, h.Title
	}
	e := h.Entries[h.Current-1]
	return e.Origin, e.Title
}

type persistedConfig struct {
	Mode       DesktopMode      `json:"mode"`
	Standalone StandaloneConfig `json:"standalone"`
	ActiveID   string           `json:"activeId"`
	Hubs       []StoredHub      `json:"hubs"`
}

// PublicHub is the JSON shape for each hub in /_desktop/state (DesktopHub in web/src/lib/desktop.ts).
type PublicHub struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	URL           string `json:"url"`
	CurrentOrigin string `json:"currentOrigin"`
	CurrentTitle  string `json:"currentTitle"`
	DeviceName    string `json:"deviceName,omitempty"`
	HasToken      bool   `json:"hasToken"`
}

// StandaloneStatus is the JSON shape for standalone state in /_desktop/state.
type StandaloneStatus struct {
	Running          bool   `json:"running"`
	Port             uint16 `json:"port"`
	ListenAll        bool   `json:"listenAll"`
	URL              string `json:"url"`
	WebURL           string `json:"webUrl"`
	DataDir          string `json:"dataDir"`
	BundledAvailable bool   `json:"bundledAvailable"`
	DeviceName       string `json:"deviceName,omitempty"`
	HasToken         bool   `json:"hasToken"`
	LastError        string `json:"lastError,omitempty"`
}

// DesktopStateSnapshot is the JSON response for /_desktop/state (DesktopState in web/src/lib/desktop.ts).
type DesktopStateSnapshot struct {
	Mode               DesktopMode      `json:"mode"`
	ActiveID           string           `json:"activeId"`
	Hubs               []PublicHub      `json:"hubs"`
	Standalone         StandaloneStatus `json:"standalone"`
	DevicePublicKeyB64 string           `json:"devicePublicKeyB64"`
	Hostname           string           `json:"hostname"`
	DeviceTitle        string           `json:"deviceTitle"`
}

// HubStore manages thread-safe persistence of hubs.json.
type HubStore struct {
	path string
	mu   sync.RWMutex
	cfg  persistedConfig
}

// LoadHubStore reads hubs.json from path (creating defaults when absent),
// migrates legacy v0.4.5 configs, and persists the normalized file.
func LoadHubStore(path string) (*HubStore, error) {
	cfg := persistedConfig{
		Mode:       ModeUnset,
		Standalone: StandaloneConfig{Port: DefaultStandalonePort},
		ActiveID:   defaultRemoteHubID,
	}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read hub config: %w", err)
	}
	if err == nil {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("parse hub config: %w", err)
		}
	}
	if len(cfg.Hubs) == 0 {
		cfg.Hubs = defaultRemoteHubs()
		cfg.ActiveID = defaultRemoteHubID
	}
	for i := range cfg.Hubs {
		// The default title was saved in the language of the time.
		if t := cfg.Hubs[i].Title; t == defaultRemoteHubTitle || t == l10n.Chinese(defaultRemoteHubTitle) {
			cfg.Hubs[i].Title = l10n.T(defaultRemoteHubTitle)
		}
		if cfg.Hubs[i].Entries == nil {
			cfg.Hubs[i].Entries = []EntryRef{}
		}
	}
	// Migrate legacy v0.4.5 config: if mode is unset and a remote hub already has a token, stay remote.
	if cfg.Mode == ModeUnset {
		for _, h := range cfg.Hubs {
			if h.Token != "" {
				cfg.Mode = ModeRemote
				break
			}
		}
	}

	s := &HubStore{path: path, cfg: cfg}
	if err := s.persistLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *HubStore) Mode() DesktopMode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Mode
}

func (s *HubStore) StandaloneConfig() StandaloneConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Standalone
}

func (s *HubStore) SetMode(mode DesktopMode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Mode = mode
	return s.persistLocked()
}

func (s *HubStore) UpdateStandaloneSettings(port uint16, listenAll bool) error {
	if port < 1024 {
		return errors.New(l10n.T("The port must be between 1024 and 65535"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Standalone.Port = port
	s.cfg.Standalone.ListenAll = listenAll
	s.cfg.Mode = ModeStandalone
	return s.persistLocked()
}

func (s *HubStore) ActiveRoute() (Route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch s.cfg.Mode {
	case ModeUnset:
		return Route{}, false
	case ModeStandalone:
		return Route{
			HubID: StandaloneHubID,
			Entries: []Entry{{
				Origin: fmt.Sprintf("http://127.0.0.1:%d", s.cfg.Standalone.Port),
			}},
			Current: 0,
			Token:   s.cfg.Standalone.Token,
		}, true
	case ModeRemote:
		for i := range s.cfg.Hubs {
			if s.cfg.Hubs[i].ID == s.cfg.ActiveID {
				return s.cfg.Hubs[i].route(), true
			}
		}
		return s.cfg.Hubs[0].route(), true
	default:
		return Route{}, false
	}
}

// HubRoute returns the route of a remote hub, active or not.
func (s *HubStore) HubRoute(hubID string) (Route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.cfg.Hubs {
		if s.cfg.Hubs[i].ID == hubID {
			return s.cfg.Hubs[i].route(), true
		}
	}
	return Route{}, false
}

// SetCurrent records the entry at origin as the one to try first, unless the
// entry list changed meanwhile and dropped it.
func (s *HubStore) SetCurrent(hubID, origin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hub, err := findHub(s.cfg.Hubs, hubID)
	if err != nil {
		return err
	}
	if i, ok := hub.position(origin); ok {
		hub.Current = i
	}
	return s.persistLocked()
}

// PinKey pins the identity key of the hub's entry at origin.
func (s *HubStore) PinKey(hubID, origin, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hub, err := findHub(s.cfg.Hubs, hubID)
	if err != nil {
		return err
	}
	pos, ok := hub.position(origin)
	if !ok {
		return fmt.Errorf(l10n.T("%s isn't one of this hub's entries"), origin)
	}
	if pos == 0 {
		hub.Key = key
	} else {
		hub.Entries[pos-1].Key = key
	}
	return s.persistLocked()
}

// SetEntries replaces the other entries of the hub's group with the roster's
// list. The entry at url stays first; the current entry stays current while listed.
func (s *HubStore) SetEntries(hubID string, listed []EntryRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hub, err := findHub(s.cfg.Hubs, hubID)
	if err != nil {
		return err
	}
	currentOrigin, _ := hub.currentOriginAndTitle()
	entries := make([]EntryRef, 0, len(listed))
	for _, e := range listed {
		if hub.Key != "" && hub.Key == e.Key {
			continue
		}
		entries = append(entries, e)
	}
	hub.Entries = entries
	if pos, ok := hub.position(currentOrigin); ok {
		hub.Current = pos
	} else {
		hub.Current = 0
	}
	return s.persistLocked()
}

func (s *HubStore) Snapshot(standalone StandaloneStatus, publicKeyB64, hostname, deviceTitle string) DesktopStateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	hubs := make([]PublicHub, len(s.cfg.Hubs))
	for i := range s.cfg.Hubs {
		h := &s.cfg.Hubs[i]
		origin, title := h.currentOriginAndTitle()
		hubs[i] = PublicHub{
			ID:            h.ID,
			Title:         h.Title,
			URL:           h.URL,
			CurrentOrigin: origin,
			CurrentTitle:  title,
			DeviceName:    h.DeviceName,
			HasToken:      h.Token != "",
		}
	}
	return DesktopStateSnapshot{
		Mode:               s.cfg.Mode,
		ActiveID:           s.cfg.ActiveID,
		Hubs:               hubs,
		Standalone:         standalone,
		DevicePublicKeyB64: publicKeyB64,
		Hostname:           hostname,
		DeviceTitle:        deviceTitle,
	}
}

// SaveHub creates or updates a remote hub and activates remote mode.
// Pass an empty id to match by normalized URL or create a new entry.
func (s *HubStore) SaveHub(id, title, rawURL string) error {
	cleanURL, err := NormalizeHubURL(rawURL)
	if err != nil {
		return err
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = strings.TrimPrefix(strings.TrimPrefix(cleanURL, "https://"), "http://")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" {
		existing, err := findHub(s.cfg.Hubs, id)
		if err != nil {
			return err
		}
		urlChanged := existing.URL != cleanURL
		existing.Title = cleanTitle
		existing.URL = cleanURL
		if urlChanged {
			existing.Token = ""
			existing.DeviceName = ""
			existing.Key = ""
			existing.Entries = []EntryRef{}
			existing.Current = 0
		}
		s.cfg.ActiveID = id
	} else if idx := slices.IndexFunc(s.cfg.Hubs, func(h StoredHub) bool { return h.URL == cleanURL }); idx >= 0 {
		s.cfg.Hubs[idx].Title = cleanTitle
		s.cfg.ActiveID = s.cfg.Hubs[idx].ID
	} else {
		newID := newUUID()
		s.cfg.Hubs = append(s.cfg.Hubs, StoredHub{
			ID:      newID,
			Title:   cleanTitle,
			URL:     cleanURL,
			Entries: []EntryRef{},
		})
		s.cfg.ActiveID = newID
	}
	s.cfg.Mode = ModeRemote
	return s.persistLocked()
}

func (s *HubStore) SelectHub(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := findHub(s.cfg.Hubs, id); err != nil {
		return err
	}
	s.cfg.ActiveID = id
	s.cfg.Mode = ModeRemote
	return s.persistLocked()
}

func (s *HubStore) RemoveHub(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cfg.Hubs) <= 1 {
		return errors.New(l10n.T("Keep at least one remote hub"))
	}
	s.cfg.Hubs = slices.DeleteFunc(s.cfg.Hubs, func(h StoredHub) bool { return h.ID == id })
	if !slices.ContainsFunc(s.cfg.Hubs, func(h StoredHub) bool { return h.ID == s.cfg.ActiveID }) {
		s.cfg.ActiveID = s.cfg.Hubs[0].ID
	}
	return s.persistLocked()
}

func (s *HubStore) SetHubAuth(hubID, token, deviceName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hubID == StandaloneHubID {
		s.cfg.Standalone.Token = token
		if deviceName != "" {
			s.cfg.Standalone.DeviceName = deviceName
		}
	} else {
		target, err := findHub(s.cfg.Hubs, hubID)
		if err != nil {
			return err
		}
		target.Token = token
		if deviceName != "" {
			target.DeviceName = deviceName
		}
	}
	return s.persistLocked()
}

// ClearHubToken clears the stored token for hubID (empty string targets the active mode/hub).
func (s *HubStore) ClearHubToken(hubID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	isStandalone := hubID == StandaloneHubID || (hubID == "" && s.cfg.Mode == ModeStandalone)
	if isStandalone {
		s.cfg.Standalone.Token = ""
	} else {
		id := hubID
		if id == "" {
			id = s.cfg.ActiveID
		}
		if target, err := findHub(s.cfg.Hubs, id); err == nil {
			target.Token = ""
		}
	}
	return s.persistLocked()
}

func (s *HubStore) persistLocked() error {
	data, err := json.MarshalIndent(&s.cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hub config: %w", err)
	}
	return writePrivateFile(s.path, data)
}

func defaultRemoteHubs() []StoredHub {
	return []StoredHub{{
		ID:      defaultRemoteHubID,
		Title:   l10n.T(defaultRemoteHubTitle),
		URL:     defaultRemoteHubURL,
		Entries: []EntryRef{},
	}}
}

func findHub(hubs []StoredHub, id string) (*StoredHub, error) {
	for i := range hubs {
		if hubs[i].ID == id {
			return &hubs[i], nil
		}
	}
	return nil, errors.New(l10n.T("No such hub"))
}

// NormalizeHubURL validates and normalizes a user-supplied Hub URL at the input boundary.
func NormalizeHubURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New(l10n.T("Enter a hub address"))
	}
	candidate := trimmed
	if !strings.Contains(trimmed, "://") {
		candidate = "http://" + trimmed
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", fmt.Errorf(l10n.T("Invalid hub address: %w"), err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New(l10n.T("The hub address must start with http:// or https://"))
	}
	if parsed.Hostname() == "" {
		return "", errors.New(l10n.T("The hub address has no host name"))
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
