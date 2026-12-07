package acp

import (
	"math"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestParseAntigravityUsage(t *testing.T) {
	const sample = `{"status":"SUCCESS","response":"...","command":{"name":"usage","data":{"description":"...","groups":[
 {"name":"Gemini Models","description":"Models within this group: ...","buckets":[
   {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.458,"reset_time":"2026-12-08T06:05:29Z"},
   {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.917,"reset_time":"2026-12-05T07:46:34Z"}]},
 {"name":"Claude and GPT models","buckets":[
   {"id":"3p-weekly","window":"weekly","remaining_fraction":0.97,"reset_time":"2026-12-08T13:52:21Z"},
   {"id":"3p-5h","window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"}]}]}}}`

	now := time.Date(2026, 12, 5, 7, 0, 0, 0, time.UTC)
	got, err := parseAntigravityUsage([]byte(sample), now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != "antigravity" || got.Status != nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK ||
		got.AccountKey != "" || got.AccountLabel != "" || got.Plan != "" ||
		!got.UpdateTime.AsTime().Equal(now) {
		t.Fatalf("unexpected header: %+v", got)
	}

	want := []struct {
		id    string
		name  string
		mins  int32
		used  float64
		reset string // empty means nil
	}{
		{"gemini-weekly", "Gemini Models", 10080, 54.2, "2026-12-08T06:05:29Z"},
		{"gemini-5h", "Gemini Models", 300, 8.3, "2026-12-05T07:46:34Z"},
		{"3p-weekly", "Claude and GPT models", 10080, 3.0, "2026-12-08T13:52:21Z"},
		{"3p-5h", "Claude and GPT models", 300, 0.0, ""},
	}
	if len(got.Windows) != len(want) {
		t.Fatalf("got %d windows, want %d", len(got.Windows), len(want))
	}
	for i, w := range want {
		gw := got.Windows[i]
		if gw.Id != w.id || gw.Name != w.name || gw.WindowMinutes != w.mins || math.Abs(gw.UsedPercent-w.used) > 1e-9 {
			t.Errorf("window[%d] = %+v, want %+v", i, gw, w)
		}
		if w.reset == "" {
			if gw.ResetTime != nil {
				t.Errorf("window[%d].ResetTime = %v, want nil", i, gw.ResetTime.AsTime())
			}
			continue
		}
		wantTime, _ := time.Parse(time.RFC3339, w.reset)
		if gw.ResetTime == nil || !gw.ResetTime.AsTime().Equal(wantTime) {
			t.Errorf("window[%d].ResetTime = %v, want %v", i, gw.ResetTime, wantTime)
		}
	}
}
