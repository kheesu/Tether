package node

import (
	"context"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

type usageService struct{ n *Node }

func (s usageService) QueryUsage(ctx context.Context, req *nodev1.QueryUsageRequest) (*nodev1.QueryUsageResponse, error) {
	var sinceMs, untilMs int64
	if req.Since != nil {
		sinceMs = req.Since.AsTime().UnixMilli()
	}
	if req.Until != nil {
		untilMs = req.Until.AsTime().UnixMilli()
	}
	records, err := s.n.store.QueryUsage(sinceMs, untilMs, req.Agent)
	if err != nil {
		return nil, err
	}
	return &nodev1.QueryUsageResponse{Records: records}, nil
}

func (s usageService) GetRateLimits(ctx context.Context, req *nodev1.GetRateLimitsRequest) (*nodev1.GetRateLimitsResponse, error) {
	agents, err := s.n.rateLimits.Get(ctx, req.Refresh)
	if err != nil {
		return nil, err
	}
	return &nodev1.GetRateLimitsResponse{Agents: agents}, nil
}
