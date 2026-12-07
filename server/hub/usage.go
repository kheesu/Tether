package hub

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub/store"
	"github.com/kheesu/tether/server/internal/pricing"
)

type usageService struct{ h *Hub }

func (s usageService) GetPricing(ctx context.Context, _ *hubv1.GetPricingRequest) (*hubv1.GetPricingResponse, error) {
	custom, err := s.h.customPrices()
	if err != nil {
		return nil, err
	}
	return &hubv1.GetPricingResponse{Prices: pricing.All(custom)}, nil
}

func (s usageService) SetPricing(ctx context.Context, req *hubv1.SetPricingRequest) (*hubv1.SetPricingResponse, error) {
	custom := pricing.FromProto(req.CustomPrices)
	rows := make([]store.ModelPriceRow, 0, len(custom))
	for _, p := range custom {
		rows = append(rows, store.ModelPriceRow{
			ModelPattern:         p.ModelPattern,
			InputPerMillion:      p.InputPerMillion,
			OutputPerMillion:     p.OutputPerMillion,
			CacheReadPerMillion:  p.CacheReadPerMillion,
			CacheWritePerMillion: p.CacheWritePerMillion,
		})
	}
	if err := s.h.store.ReplaceCustomPrices(rows); err != nil {
		return nil, err
	}
	return &hubv1.SetPricingResponse{Prices: pricing.All(custom)}, nil
}

func (h *Hub) customPrices() ([]pricing.Price, error) {
	rows, err := h.store.CustomPrices()
	if err != nil {
		return nil, err
	}
	out := make([]pricing.Price, 0, len(rows))
	for _, r := range rows {
		out = append(out, pricing.Price{
			ModelPattern:         r.ModelPattern,
			InputPerMillion:      r.InputPerMillion,
			OutputPerMillion:     r.OutputPerMillion,
			CacheReadPerMillion:  r.CacheReadPerMillion,
			CacheWritePerMillion: r.CacheWritePerMillion,
			Custom:               true,
		})
	}
	return out, nil
}

type nodeUsageBatch struct {
	nodeID    string
	nodeTitle string
	records   []*nodev1.UsageRecord
	offline   bool
}

func (s usageService) GetUsageSummary(ctx context.Context, req *hubv1.GetUsageSummaryRequest) (*hubv1.GetUsageSummaryResponse, error) {
	custom, err := s.h.customPrices()
	if err != nil {
		return nil, err
	}
	allNodes := s.h.nodes.List()
	var targets []*hubv1.Node
	for _, n := range allNodes {
		id := strings.TrimPrefix(n.Name, "nodes/")
		if req.NodeId != "" && id != req.NodeId {
			continue
		}
		targets = append(targets, n)
	}

	batches := make([]nodeUsageBatch, len(targets))
	var wg sync.WaitGroup
	for i, n := range targets {
		id := strings.TrimPrefix(n.Name, "nodes/")
		batches[i] = nodeUsageBatch{nodeID: id, nodeTitle: cmp.Or(n.Title, id)}
		if n.State != hubv1.NodeState_NODE_STATE_ONLINE {
			batches[i].offline = true
			continue
		}
		wg.Add(1)
		go func(idx int, nodeID string) {
			defer wg.Done()
			c, err := s.h.nodes.Client(nodeID)
			if err != nil {
				batches[idx].offline = true
				return
			}
			res, err := nodev1connect.NewUsageServiceClient(c).QueryUsage(ctx, &nodev1.QueryUsageRequest{
				Since: req.Since,
				Until: req.Until,
				Agent: req.Agent,
			})
			if err != nil {
				batches[idx].offline = true
				return
			}
			batches[idx].records = res.Records
		}(i, id)
	}
	wg.Wait()

	return aggregateUsage(batches, custom), nil
}

type bucketAcc struct {
	b        *hubv1.UsageBucket
	tpsSum   float64
	tpsCount int64
}

func aggregateUsage(batches []nodeUsageBatch, custom []pricing.Price) *hubv1.GetUsageSummaryResponse {
	res := &hubv1.GetUsageSummaryResponse{}
	byAgent := make(map[string]*bucketAcc)
	byModel := make(map[string]*bucketAcc)
	byNode := make(map[string]*bucketAcc)
	byDay := make(map[string]*hubv1.DailyUsage)

	addBucket := func(m map[string]*bucketAcc, key, label string, rec *nodev1.UsageRecord, inputTokens int64, cost float64) {
		acc, ok := m[key]
		if !ok {
			acc = &bucketAcc{b: &hubv1.UsageBucket{Key: key, Label: label}}
			m[key] = acc
		}
		acc.b.Turns++
		acc.b.InputTokens += inputTokens
		acc.b.OutputTokens += rec.OutputTokens
		acc.b.CacheReadTokens += rec.CacheReadTokens
		acc.b.CacheWriteTokens += rec.CacheWriteTokens
		acc.b.CostUsd += cost
		if rec.OutputTokensPerSec > 0 {
			acc.tpsSum += rec.OutputTokensPerSec
			acc.tpsCount++
		}
	}

	var totalTPSSum float64
	var totalTPSCount int64

	for _, batch := range batches {
		if batch.offline {
			res.UnavailableNodes = append(res.UnavailableNodes, batch.nodeTitle)
			continue
		}
		for _, rec := range batch.records {
			inputTokens := normalizedRecordInputTokens(rec)
			cost := rec.CostUsd
			customApplied := false
			if len(custom) > 0 {
				if p, ok := pricing.Lookup(rec.Model, custom); ok && p.Custom {
					cost = pricing.EstimateUSD(rec.Model, inputTokens, rec.OutputTokens, rec.CacheReadTokens, rec.CacheWriteTokens, custom)
					customApplied = true
				}
			}
			if !customApplied && cost == 0 && (inputTokens > 0 || rec.OutputTokens > 0) {
				cost = pricing.EstimateUSD(rec.Model, inputTokens, rec.OutputTokens, rec.CacheReadTokens, rec.CacheWriteTokens, custom)
			}

			res.TotalTurns++
			res.TotalInputTokens += inputTokens
			res.TotalOutputTokens += rec.OutputTokens
			res.TotalCacheReadTokens += rec.CacheReadTokens
			res.TotalCacheWriteTokens += rec.CacheWriteTokens
			res.TotalCostUsd += cost
			if rec.OutputTokensPerSec > 0 {
				totalTPSSum += rec.OutputTokensPerSec
				totalTPSCount++
			}

			agentKey := cmp.Or(rec.Agent, "unknown")
			addBucket(byAgent, agentKey, agentDisplayTitle(agentKey), rec, inputTokens, cost)
			modelKey := cmp.Or(rec.Model, "default")
			addBucket(byModel, modelKey, modelKey, rec, inputTokens, cost)
			addBucket(byNode, batch.nodeID, batch.nodeTitle, rec, inputTokens, cost)

			if rec.CreateTime != nil {
				day := rec.CreateTime.AsTime().In(time.Local).Format("2006-01-02")
				d, ok := byDay[day]
				if !ok {
					d = &hubv1.DailyUsage{Date: day}
					byDay[day] = d
				}
				d.Turns++
				d.InputTokens += inputTokens
				d.OutputTokens += rec.OutputTokens
				d.CacheReadTokens += rec.CacheReadTokens
				d.CostUsd += cost
			}
		}
	}

	if res.TotalInputTokens > 0 {
		res.CacheHitRate = min(float64(res.TotalCacheReadTokens)/float64(res.TotalInputTokens), 1.0)
	}
	if totalTPSCount > 0 {
		res.AvgTokensPerSec = totalTPSSum / float64(totalTPSCount)
	}

	finalize := func(m map[string]*bucketAcc) []*hubv1.UsageBucket {
		out := make([]*hubv1.UsageBucket, 0, len(m))
		for _, acc := range m {
			if acc.tpsCount > 0 {
				acc.b.AvgTokensPerSec = acc.tpsSum / float64(acc.tpsCount)
			}
			out = append(out, acc.b)
		}
		slices.SortFunc(out, func(a, b *hubv1.UsageBucket) int {
			if c := cmp.Compare(b.CostUsd, a.CostUsd); c != 0 {
				return c
			}
			if c := cmp.Compare(b.InputTokens+b.OutputTokens, a.InputTokens+a.OutputTokens); c != 0 {
				return c
			}
			return strings.Compare(a.Key, b.Key)
		})
		return out
	}

	res.ByAgent = finalize(byAgent)
	res.ByModel = finalize(byModel)
	res.ByNode = finalize(byNode)

	days := make([]*hubv1.DailyUsage, 0, len(byDay))
	for _, d := range byDay {
		days = append(days, d)
	}
	slices.SortFunc(days, func(a, b *hubv1.DailyUsage) int {
		return strings.Compare(a.Date, b.Date)
	})
	res.ByDay = days
	return res
}

// normalizedRecordInputTokens ensures inputTokens represents total prompt
// tokens (uncached + cacheRead + cacheWrite). Historical ACP records persisted
// before driver-side normalization stored uncached input only, leaving
// cacheRead + cacheWrite > inputTokens and inflating cache hit rates above 100%.
func normalizedRecordInputTokens(rec *nodev1.UsageRecord) int64 {
	in := max(rec.InputTokens, 0)
	cached := max(rec.CacheReadTokens, 0) + max(rec.CacheWriteTokens, 0)
	if cached > in {
		return in + cached
	}
	return in
}

func agentDisplayTitle(id string) string {
	switch id {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "antigravity":
		return "Antigravity"
	case "gemini":
		return "Gemini CLI"
	case "opencode":
		return "OpenCode"
	case "copilot":
		return "GitHub Copilot"
	default:
		return id
	}
}
