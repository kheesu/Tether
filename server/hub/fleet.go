package hub

import (
	"cmp"
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

const (
	fleetConfigMetaKey = "fleet_config"
	fleetSyncTimeout   = 15 * time.Second
)

var fleetSkillIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type fleetService struct{ h *Hub }

func (s fleetService) GetFleetConfig(ctx context.Context, _ *hubv1.GetFleetConfigRequest) (*hubv1.GetFleetConfigResponse, error) {
	cfg, err := s.h.fleetConfig()
	if err != nil {
		return nil, err
	}
	return &hubv1.GetFleetConfigResponse{Config: cfg}, nil
}

func (s fleetService) UpdateFleetConfig(ctx context.Context, req *hubv1.UpdateFleetConfigRequest) (*hubv1.UpdateFleetConfigResponse, error) {
	cfg := normalizeFleetConfig(req.Config)
	if err := validateFleetConfig(cfg); err != nil {
		return nil, err
	}
	data, err := proto.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	if err := s.h.store.SetMeta(fleetConfigMetaKey, data); err != nil {
		return nil, err
	}
	syncErrs := s.h.pushFleetConfigToOnlineNodes(ctx, cfg)
	return &hubv1.UpdateFleetConfigResponse{
		Config:     cfg,
		SyncErrors: syncErrs,
	}, nil
}

func (h *Hub) fleetConfig() (*nodev1.FleetConfig, error) {
	raw, err := h.store.Meta(fleetConfigMetaKey)
	if err != nil {
		return nil, err
	}
	cfg := new(nodev1.FleetConfig)
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := proto.Unmarshal(raw, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func normalizeFleetConfig(in *nodev1.FleetConfig) *nodev1.FleetConfig {
	cfg := proto.Clone(cmp.Or(in, new(nodev1.FleetConfig))).(*nodev1.FleetConfig)
	cfg.GlobalInstructions = strings.TrimSpace(cfg.GlobalInstructions)
	for _, sk := range cfg.Skills {
		sk.Id = strings.ToLower(strings.TrimSpace(sk.Id))
		sk.Title = strings.TrimSpace(sk.Title)
	}
	return cfg
}

func validateFleetConfig(cfg *nodev1.FleetConfig) error {
	seen := make(map[string]bool, len(cfg.Skills))
	for _, sk := range cfg.Skills {
		if !fleetSkillIDRe.MatchString(sk.Id) {
			return connect.Errorf(connect.CodeInvalidArgument, "invalid skill id %q (use lowercase letters, digits, '-' or '_')", sk.Id)
		}
		if sk.Id == "tether-delegation" {
			return connect.Errorf(connect.CodeInvalidArgument, "skill id %q is reserved", sk.Id)
		}
		if seen[sk.Id] {
			return connect.Errorf(connect.CodeInvalidArgument, "duplicate skill id %q", sk.Id)
		}
		seen[sk.Id] = true
	}
	return nil
}

func (h *Hub) pushFleetConfigToOnlineNodes(ctx context.Context, cfg *nodev1.FleetConfig) map[string]string {
	var onlineIDs []string
	for _, n := range h.nodes.List() {
		if n.State == hubv1.NodeState_NODE_STATE_ONLINE {
			onlineIDs = append(onlineIDs, strings.TrimPrefix(n.Name, "nodes/"))
		}
	}
	if len(onlineIDs) == 0 {
		return nil
	}
	var (
		mu   sync.Mutex
		errs = make(map[string]string)
		wg   sync.WaitGroup
	)
	for _, id := range onlineIDs {
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			if err := h.syncFleetConfig(ctx, nodeID, cfg); err != nil {
				mu.Lock()
				errs[nodeID] = err.Error()
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	if len(errs) == 0 {
		return nil
	}
	return errs
}

func (h *Hub) syncFleetConfigToNode(n *hubv1.Node) {
	if n == nil {
		return
	}
	nodeID := strings.TrimPrefix(n.Name, "nodes/")
	cfg, err := h.fleetConfig()
	if err != nil {
		slog.Warn("load fleet config for node sync", "node", nodeID, "err", err)
		return
	}
	if cfg.GlobalInstructions == "" && len(cfg.Skills) == 0 && len(cfg.PluginDefaults) == 0 {
		return
	}
	if err := h.syncFleetConfig(h.ctx, nodeID, cfg); err != nil {
		if connect.CodeOf(err) == connect.CodeUnimplemented {
			slog.Debug("node does not support SyncFleetConfig yet", "node", nodeID)
			return
		}
		slog.Warn("sync fleet config to node", "node", nodeID, "err", err)
	}
}

func (h *Hub) syncFleetConfig(ctx context.Context, nodeID string, cfg *nodev1.FleetConfig) error {
	c, err := h.nodes.Client(nodeID)
	if err != nil {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, fleetSyncTimeout)
	defer cancel()
	_, err = nodev1connect.NewSystemServiceClient(c).SyncFleetConfig(sctx, &nodev1.SyncFleetConfigRequest{
		Config: cfg,
	})
	return err
}
