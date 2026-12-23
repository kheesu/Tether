package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

func TestLoadTauriHubsJSONRoundTrip(t *testing.T) {
	t.Run("full Tauri v2 hubs.json preserves all fields", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hubs.json")
		tauriJSON := `{
  "mode": "remote",
  "standalone": {
    "port": 47912,
    "listenAll": true,
    "deviceName": "devices/d0",
    "token": "tt1.local-ticket"
  },
  "activeId": "hub-1",
  "hubs": [
    {
      "id": "existing-local",
      "title": "已有本机服务 (47900)",
      "url": "http://127.0.0.1:47900",
      "deviceName": null,
      "token": null,
      "key": null,
      "entries": [],
      "current": 0
    },
    {
      "id": "hub-1",
      "title": "Mac mini",
      "url": "https://entry-a.example.com",
      "deviceName": "devices/d1",
      "token": "tt1.remote-ticket",
      "key": "spki-key-a",
      "entries": [
        {
          "id": "e2",
          "title": "VPS 入口",
          "origin": "https://entry-b.example.com",
          "key": "spki-key-b"
        }
      ],
      "current": 1
    }
  ]
}`
		if err := os.WriteFile(path, []byte(tauriJSON), 0o600); err != nil {
			t.Fatal(err)
		}

		s, err := LoadHubStore(path)
		if err != nil {
			t.Fatalf("LoadHubStore: %v", err)
		}
		if s.Mode() != ModeRemote {
			t.Fatalf("mode = %q, want remote", s.Mode())
		}
		if sc := s.StandaloneConfig(); sc != (StandaloneConfig{Port: 47912, ListenAll: true, DeviceName: "devices/d0", Token: "tt1.local-ticket"}) {
			t.Fatalf("standalone = %+v", sc)
		}

		wantRoute := Route{
			HubID: "hub-1",
			Entries: []Entry{
				{Origin: "https://entry-a.example.com", Key: "spki-key-a"},
				{Origin: "https://entry-b.example.com", Key: "spki-key-b"},
			},
			Current: 1,
			Token:   "tt1.remote-ticket",
		}
		gotRoute, ok := s.ActiveRoute()
		if !ok || !reflect.DeepEqual(gotRoute, wantRoute) {
			t.Fatalf("ActiveRoute = (%+v, %v), want (%+v, true)", gotRoute, ok, wantRoute)
		}

		// Reload the rewritten file and verify zero field loss, including non-null empty entries arrays.
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("written hubs.json invalid: %v", err)
		}
		hubs := doc["hubs"].([]any)
		if _, ok := hubs[0].(map[string]any)["entries"].([]any); !ok {
			t.Fatalf("expected non-null entries array on hubs[0], got %#v", hubs[0].(map[string]any)["entries"])
		}

		reloaded, err := LoadHubStore(path)
		if err != nil {
			t.Fatalf("reload: %v", err)
		}
		got2, ok := reloaded.ActiveRoute()
		if !ok || !reflect.DeepEqual(got2, wantRoute) {
			t.Fatalf("reloaded ActiveRoute = (%+v, %v), want (%+v, true)", got2, ok, wantRoute)
		}
		if sc := reloaded.StandaloneConfig(); sc != (StandaloneConfig{Port: 47912, ListenAll: true, DeviceName: "devices/d0", Token: "tt1.local-ticket"}) {
			t.Fatalf("reloaded standalone = %+v", sc)
		}
		snap := reloaded.Snapshot(StandaloneStatus{Port: 47912}, "pk", "host", "host · Linux 桌面端")
		if snap.ActiveID != "hub-1" || len(snap.Hubs) != 2 {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
		if snap.Hubs[1].CurrentOrigin != "https://entry-b.example.com" || snap.Hubs[1].CurrentTitle != "VPS 入口" || !snap.Hubs[1].HasToken {
			t.Fatalf("unexpected hub[1] snapshot: %+v", snap.Hubs[1])
		}
	})

	t.Run("legacy v0.4.5 hubs.json migrates to remote mode", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hubs.json")
		legacy := `{"activeId":"h1","hubs":[{"id":"h1","title":"Mac mini","url":"https://code.example.com","deviceName":"devices/d1","token":"tok-old"}]}`
		if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
			t.Fatal(err)
		}

		s, err := LoadHubStore(path)
		if err != nil {
			t.Fatalf("LoadHubStore: %v", err)
		}
		if s.Mode() != ModeRemote {
			t.Fatalf("mode = %q, want remote", s.Mode())
		}
		if sc := s.StandaloneConfig(); sc.Port != DefaultStandalonePort {
			t.Fatalf("standalone port = %d, want %d", sc.Port, DefaultStandalonePort)
		}
		route, ok := s.ActiveRoute()
		want := Route{
			HubID:   "h1",
			Entries: []Entry{{Origin: "https://code.example.com"}},
			Current: 0,
			Token:   "tok-old",
		}
		if !ok || !reflect.DeepEqual(route, want) {
			t.Fatalf("ActiveRoute = (%+v, %v), want (%+v, true)", route, ok, want)
		}
	})
}

func TestMultiEntrySwitchPinAndUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hubs.json")
	s, err := LoadHubStore(path)
	if err != nil {
		t.Fatalf("LoadHubStore: %v", err)
	}
	if err := s.SaveHub("", "Mac mini", "https://entry-a.example.com/"); err != nil {
		t.Fatalf("SaveHub: %v", err)
	}
	route, ok := s.ActiveRoute()
	if !ok {
		t.Fatal("expected active route")
	}
	hubID := route.HubID

	// Pin the primary entry key, then reject pinning an unknown origin.
	if err := s.PinKey(hubID, "https://entry-a.example.com", "key-a"); err != nil {
		t.Fatalf("PinKey primary: %v", err)
	}
	if err := s.PinKey(hubID, "https://unknown.example.com", "key-x"); err == nil {
		t.Fatal("expected error pinning unknown origin")
	}

	// Update entries from roster: the entry matching the pinned primary key is omitted
	// because url stays at index 0.
	listed := []EntryRef{
		{ID: "e1", Title: "Mac mini (roster)", Origin: "https://entry-a-alt.example.com", Key: "key-a"},
		{ID: "e2", Title: "VPS 1", Origin: "https://entry-b.example.com", Key: "key-b"},
		{ID: "e3", Title: "VPS 2", Origin: "https://entry-c.example.com", Key: "key-c"},
	}
	if err := s.SetEntries(hubID, listed); err != nil {
		t.Fatalf("SetEntries: %v", err)
	}
	route, _ = s.ActiveRoute()
	wantEntries := []Entry{
		{Origin: "https://entry-a.example.com", Key: "key-a"},
		{Origin: "https://entry-b.example.com", Key: "key-b"},
		{Origin: "https://entry-c.example.com", Key: "key-c"},
	}
	if !reflect.DeepEqual(route.Entries, wantEntries) || route.Current != 0 {
		t.Fatalf("after SetEntries: route = %+v", route)
	}

	// Switch current entry to entry-b, pin its updated key, and verify Snapshot.
	if err := s.SetCurrent(hubID, "https://entry-b.example.com"); err != nil {
		t.Fatalf("SetCurrent: %v", err)
	}
	if err := s.PinKey(hubID, "https://entry-b.example.com", "key-b-v2"); err != nil {
		t.Fatalf("PinKey secondary: %v", err)
	}
	// Switching to an origin not in the list leaves current unchanged.
	if err := s.SetCurrent(hubID, "https://gone.example.com"); err != nil {
		t.Fatalf("SetCurrent dropped: %v", err)
	}
	route, _ = s.ActiveRoute()
	if route.Current != 1 || route.Entries[1].Key != "key-b-v2" {
		t.Fatalf("after SetCurrent/PinKey: route = %+v", route)
	}
	snap := s.Snapshot(StandaloneStatus{}, "", "", "")
	var activePub PublicHub
	for _, h := range snap.Hubs {
		if h.ID == hubID {
			activePub = h
		}
	}
	if activePub.CurrentOrigin != "https://entry-b.example.com" || activePub.CurrentTitle != "VPS 1" {
		t.Fatalf("snapshot active hub = %+v", activePub)
	}

	// Roster update that keeps entry-b preserves current pointing at entry-b even if its index moves.
	reordered := []EntryRef{
		{ID: "e3", Title: "VPS 2", Origin: "https://entry-c.example.com", Key: "key-c"},
		{ID: "e2", Title: "VPS 1", Origin: "https://entry-b.example.com", Key: "key-b-v2"},
	}
	if err := s.SetEntries(hubID, reordered); err != nil {
		t.Fatalf("SetEntries reordered: %v", err)
	}
	route, _ = s.ActiveRoute()
	if route.Current != 2 || route.Entries[route.Current].Origin != "https://entry-b.example.com" {
		t.Fatalf("expected current to follow entry-b to index 2, got %+v", route)
	}

	// Roster update that drops entry-b falls back to index 0 (primary url), persisted across reload.
	if err := s.SetEntries(hubID, []EntryRef{{ID: "e3", Title: "VPS 2", Origin: "https://entry-c.example.com", Key: "key-c"}}); err != nil {
		t.Fatalf("SetEntries drop current: %v", err)
	}
	reloaded, err := LoadHubStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	route, _ = reloaded.ActiveRoute()
	if route.Current != 0 || len(route.Entries) != 2 || route.Entries[1].Origin != "https://entry-c.example.com" {
		t.Fatalf("after drop + reload: route = %+v", route)
	}
}

// The default hub's title follows the language, also when an earlier run saved it in another.
func TestDefaultHubTitleFollowsLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hubs.json")
	saved := l10n.Lang
	defer func() { l10n.Lang = saved }()
	for _, c := range []struct{ lang, want string }{{"zh", "已有本机服务 (47900)"}, {"en", "Local hub (47900)"}} {
		l10n.Lang = c.lang
		s, err := LoadHubStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.cfg.Hubs[0].Title; got != c.want {
			t.Fatalf("%s: title %q, want %q", c.lang, got, c.want)
		}
	}
}
