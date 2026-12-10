package claude

import (
	"cmp"
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"

	"github.com/kheesu/tether/server/internal/l10n"
)

const (
	sessionMins = 5 * 60
	weekMins    = 7 * 24 * 60
)

var getUsageRequest = map[string]any{"subtype": "get_usage", "skip_behaviors": true}

// ReadRateLimits launches a short-lived CLI process and asks initialize and
// get_usage for the signed-in account's rate limits.
func (d *Driver) ReadRateLimits(ctx context.Context) (*nodev1.AgentRateLimits, error) {
	var (
		init  initializeResponse
		usage usageResponse
	)
	err := d.probeControl(ctx, []probeReq{
		{id: "usage-init", req: initializeRequest, dst: &init},
		{id: "usage-read", req: getUsageRequest, dst: &usage},
	})
	if err != nil {
		return nil, err
	}
	limits, overage, err := usageToRateLimits(&init, &usage, time.Now())
	if err != nil {
		return nil, err
	}
	if overage != "" {
		d.overageName.Store(&overage)
	} else {
		d.overageName.Store(nil)
	}
	return limits, nil
}

func usageToRateLimits(init *initializeResponse, u *usageResponse, now time.Time) (*nodev1.AgentRateLimits, string, error) {
	var email, initPlan string
	if init.Account != nil {
		email = init.Account.Email
		initPlan = init.Account.SubscriptionType
	}
	var usagePlan string
	if u.SubscriptionType != nil {
		usagePlan = *u.SubscriptionType
	}
	plan := cmp.Or(usagePlan, initPlan)
	out := &nodev1.AgentRateLimits{
		Agent:        "claude",
		AccountKey:   email,
		AccountLabel: cmp.Or(email, plan),
		Plan:         plan,
		UpdateTime:   timestamppb.New(now),
	}
	if !u.RateLimitsAvailable {
		out.Status = nodev1.RateLimitStatus_RATE_LIMIT_STATUS_USAGE_BILLED
		return out, "", nil
	}
	if u.RateLimits == nil {
		return nil, "", errors.New("claude get_usage returned empty rate_limits")
	}
	out.Status = nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK
	rl := u.RateLimits
	if w := usageWindowProto("five_hour", "", sessionMins, rl.FiveHour); w != nil {
		out.Windows = append(out.Windows, w)
	}
	if w := usageWindowProto("seven_day", "", weekMins, rl.SevenDay); w != nil {
		out.Windows = append(out.Windows, w)
	}
	var overage string
	for _, entry := range rl.ModelScoped {
		if entry.DisplayName == "" || entry.Utilization == nil {
			continue
		}
		out.Windows = append(out.Windows, &nodev1.RateLimitWindow{
			Id:            "seven_day_" + scopeToken(entry.DisplayName),
			Name:          entry.DisplayName,
			WindowMinutes: weekMins,
			UsedPercent:   clampPercent(*entry.Utilization),
			ResetTime:     parseRFC3339(entry.ResetsAt),
		})
		if overage == "" {
			overage = entry.DisplayName
		}
	}
	if pct, ok := readSpendPercent(rl); ok {
		out.Windows = append(out.Windows, &nodev1.RateLimitWindow{
			Id:          "monthly_spend",
			Name:        l10n.T("Monthly extra usage"),
			UsedPercent: pct,
		})
	}
	return out, overage, nil
}

// noteRejection remembers that the account's usage limit refused a request
// of this turn, so a turn that then fails is a UsageLimitError.
func (c *conn) noteRejection(info *rateLimitInfo) {
	if info == nil || info.Status != "rejected" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limited = true
	if info.ResetsAt != nil {
		if t := time.Unix(*info.ResetsAt, 0); t.After(c.limitReset) {
			c.limitReset = t
		}
	}
}

func (c *conn) rateLimitEvent(info *rateLimitInfo) *nodev1.AgentRateLimits {
	if info == nil || info.Utilization == nil {
		return nil
	}
	var id, name string
	var mins int32
	switch info.RateLimitType {
	case "five_hour":
		id, mins = "five_hour", sessionMins
	case "seven_day":
		id, mins = "seven_day", weekMins
	case "seven_day_overage_included":
		if c.overageName == nil {
			return nil
		}
		p := c.overageName.Load()
		if p == nil || *p == "" {
			return nil
		}
		id, name, mins = "seven_day_"+scopeToken(*p), *p, weekMins
	default:
		return nil
	}
	var reset *timestamppb.Timestamp
	if info.ResetsAt != nil && *info.ResetsAt > 0 {
		reset = timestamppb.New(time.Unix(*info.ResetsAt, 0))
	}
	return &nodev1.AgentRateLimits{
		Agent:  "claude",
		Status: nodev1.RateLimitStatus_RATE_LIMIT_STATUS_OK,
		Windows: []*nodev1.RateLimitWindow{{
			Id:            id,
			Name:          name,
			WindowMinutes: mins,
			UsedPercent:   clampPercent(*info.Utilization * 100),
			ResetTime:     reset,
		}},
		UpdateTime: timestamppb.Now(),
	}
}

func usageWindowProto(id, name string, mins int32, w *usageWindow) *nodev1.RateLimitWindow {
	if w == nil || w.Utilization == nil {
		return nil
	}
	return &nodev1.RateLimitWindow{
		Id:            id,
		Name:          name,
		WindowMinutes: mins,
		UsedPercent:   clampPercent(*w.Utilization),
		ResetTime:     parseRFC3339(w.ResetsAt),
	}
}

func readSpendPercent(rl *usageRateLimits) (float64, bool) {
	if s := rl.Spend; s != nil && s.Enabled && s.Used != nil && s.Limit != nil {
		uCur, lCur := strings.TrimSpace(s.Used.Currency), strings.TrimSpace(s.Limit.Currency)
		if uCur != "" && uCur == lCur && s.Used.Exponent != nil && s.Limit.Exponent != nil && *s.Used.Exponent == *s.Limit.Exponent {
			if pct, ok := percentFromAmounts(s.Used.AmountMinor, s.Limit.AmountMinor); ok {
				return pct, true
			}
		}
	}
	if e := rl.ExtraUsage; e != nil && e.IsEnabled {
		if pct, ok := percentFromAmounts(e.UsedCredits, e.MonthlyLimit); ok {
			return pct, true
		}
		if e.Utilization != nil && !math.IsNaN(*e.Utilization) && !math.IsInf(*e.Utilization, 0) && *e.Utilization >= 0 {
			return clampPercent(*e.Utilization), true
		}
	}
	return 0, false
}

func percentFromAmounts(used, limit *float64) (float64, bool) {
	if used == nil || limit == nil || *used < 0 || *limit <= 0 {
		return 0, false
	}
	pct := (*used / *limit) * 100
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0, false
	}
	return clampPercent(pct), true
}

func parseRFC3339(raw *string) *timestamppb.Timestamp {
	if raw == nil || *raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *raw)
	if err != nil {
		return nil
	}
	return timestamppb.New(t)
}

func scopeToken(name string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			sep = false
		} else if !sep {
			b.WriteByte('_')
			sep = true
		}
	}
	return b.String()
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
