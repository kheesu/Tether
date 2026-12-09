package node

import (
	"cmp"
	"context"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// The settings methods of systemService: GetSettings, UpdateSettings. They
// only translate requests.

func (s systemService) GetSettings(ctx context.Context, _ *nodev1.GetSettingsRequest) (*nodev1.GetSettingsResponse, error) {
	return &nodev1.GetSettingsResponse{Settings: s.n.Settings()}, nil
}

func (s systemService) UpdateSettings(ctx context.Context, req *nodev1.UpdateSettingsRequest) (*nodev1.UpdateSettingsResponse, error) {
	// An absent message is the empty one: no agent's settings.
	ns, err := s.n.UpdateSettings(ctx, cmp.Or(req.Settings, new(nodev1.NodeSettings)))
	if err != nil {
		return nil, err
	}
	return &nodev1.UpdateSettingsResponse{Settings: ns}, nil
}

func (s systemService) ListPlugins(ctx context.Context, _ *nodev1.ListPluginsRequest) (*nodev1.ListPluginsResponse, error) {
	return s.n.ListPlugins(), nil
}

func (s systemService) SyncFleetConfig(ctx context.Context, req *nodev1.SyncFleetConfigRequest) (*nodev1.SyncFleetConfigResponse, error) {
	if err := s.n.SyncFleetConfig(ctx, req.Config); err != nil {
		return nil, err
	}
	return &nodev1.SyncFleetConfigResponse{}, nil
}
