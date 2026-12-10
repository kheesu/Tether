package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver/rpc"
)

// ReadRateLimits launches a short-lived app-server and asks account/read and
// account/rateLimits/read for the signed-in account's rate limits.
func (d *Driver) ReadRateLimits(ctx context.Context) (*nodev1.AgentRateLimits, error) {
	var (
		acctResp accountResponse
		rlResp   rateLimitsReadResponse
		billed   bool
	)
	err := d.withAppServer(ctx, func(peer *rpc.Peer, _ string) error {
		if err := callInto(ctx, peer, "account/read", struct{}{}, &acctResp); err != nil {
			return err
		}
		if parseAccount(acctResp.Account).Type == "apiKey" {
			billed = true
			return nil
		}
		return callInto(ctx, peer, "account/rateLimits/read", struct{}{}, &rlResp)
	})
	if err != nil {
		return nil, err
	}
	now := timestamppb.Now()
	if billed {
		return &nodev1.AgentRateLimits{
			Agent:      "codex",
			Status:     nodev1.RateLimitStatus_RATE_LIMIT_STATUS_USAGE_BILLED,
			UpdateTime: now,
		}, nil
	}
	return readToRateLimits(parseAccount(acctResp.Account), &rlResp, now), nil
}

func parseAccount(raw json.RawMessage) accountInfo {
	var a accountInfo
	if len(raw) > 0 && string(raw) != "null" {
		_ = json.Unmarshal(raw, &a)
	}
	return a
}

func readToRateLimits(acct accountInfo, resp *rateLimitsReadResponse, now *timestamppb.Timestamp) *nodev1.AgentRateLimits {
	main := resp.RateLimitsByLimitID["codex"]
	if main == nil && resp.RateLimits != nil && (resp.RateLimits.LimitID == "" || resp.RateLimits.LimitID == "codex") {
		main = resp.RateLimits
	}
	var windows []*nodev1.RateLimitWindow
	var mainPlan string
	var credits *nodev1.RateLimitCredits
	if main != nil {
		windows = appendSnapshotWindows(windows, "codex", "", main)
		mainPlan = main.PlanType
		credits = creditsProto(main.Credits)
	}
	if len(resp.RateLimitsByLimitID) > 0 {
		for _, id := range slices.Sorted(maps.Keys(resp.RateLimitsByLimitID)) {
			if id == "codex" {
				continue
			}
			snap := resp.RateLimitsByLimitID[id]
			if snap == nil {
				continue
			}
			windows = appendSnapshotWindows(windows, id, cmp.Or(snap.LimitName, id), snap)
			if mainPlan == "" {
				mainPlan = snap.PlanType
			}
		}
	} else if main == nil && resp.RateLimits != nil {
		id := cmp.Or(resp.RateLimits.LimitID, "codex")
		name := ""
		if id != "codex" {
			name = cmp.Or(resp.RateLimits.LimitName, id)
		}
		windows = appendSnapshotWindows(windows, id, name, resp.RateLimits)
		mainPlan = resp.RateLimits.PlanType
		credits = creditsProto(resp.RateLimits.Credits)
	}
	plan := cmp.Or(acct.PlanType, mainPlan)
	return &nodev1.AgentRateLimits{
		Agent:        "codex",
		AccountKey:   acct.Email,
		AccountLabel: cmp.Or(acct.Email, plan),
		Plan:         plan,
		Status:       nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK,
		Windows:      windows,
		Credits:      credits,
		UpdateTime:   now,
	}
}

func notificationRateLimits(snap *rateLimitSnapshot, now time.Time) *nodev1.AgentRateLimits {
	id := cmp.Or(snap.LimitID, "codex")
	name := ""
	if id != "codex" {
		name = cmp.Or(snap.LimitName, id)
	}
	windows := appendSnapshotWindows(nil, id, name, snap)
	credits := creditsProto(snap.Credits)
	if len(windows) == 0 && credits == nil && snap.PlanType == "" {
		return nil
	}
	return &nodev1.AgentRateLimits{
		Agent:      "codex",
		Plan:       snap.PlanType,
		Status:     nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK,
		Windows:    windows,
		Credits:    credits,
		UpdateTime: timestamppb.New(now),
	}
}

func appendSnapshotWindows(dst []*nodev1.RateLimitWindow, limitID, name string, snap *rateLimitSnapshot) []*nodev1.RateLimitWindow {
	if snap.Primary != nil {
		dst = append(dst, windowProto(limitID+"/primary", name, snap.Primary))
	}
	if snap.Secondary != nil {
		dst = append(dst, windowProto(limitID+"/secondary", name, snap.Secondary))
	}
	if snap.IndividualLimit != nil {
		var reset *timestamppb.Timestamp
		if snap.IndividualLimit.ResetsAt > 0 {
			reset = timestamppb.New(time.Unix(snap.IndividualLimit.ResetsAt, 0))
		}
		dst = append(dst, &nodev1.RateLimitWindow{
			Id:          limitID + "/individual",
			Name:        cmp.Or(name, "Monthly credit limit"),
			UsedPercent: clampPercent(100 - snap.IndividualLimit.RemainingPercent),
			ResetTime:   reset,
		})
	}
	return dst
}

func windowProto(id, name string, w *rateLimitWindow) *nodev1.RateLimitWindow {
	var reset *timestamppb.Timestamp
	if w.ResetsAt > 0 {
		reset = timestamppb.New(time.Unix(w.ResetsAt, 0))
	}
	return &nodev1.RateLimitWindow{
		Id:            id,
		Name:          name,
		WindowMinutes: w.WindowDurationMins,
		UsedPercent:   clampPercent(w.UsedPercent),
		ResetTime:     reset,
	}
}

func creditsProto(c *creditsSnapshot) *nodev1.RateLimitCredits {
	if c == nil {
		return nil
	}
	return &nodev1.RateLimitCredits{
		HasCredits: c.HasCredits,
		Unlimited:  c.Unlimited,
		Balance:    c.Balance,
	}
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// exhaustedReset is when the account's used-up windows all reset: the latest
// reset among the windows at 100%. Zero when none is known to be used up.
func exhaustedReset(lim *nodev1.AgentRateLimits) time.Time {
	var at time.Time
	if lim == nil {
		return at
	}
	for _, w := range lim.Windows {
		if w.UsedPercent < 100 || w.ResetTime == nil {
			continue
		}
		if t := w.ResetTime.AsTime(); t.After(at) {
			at = t
		}
	}
	return at
}
