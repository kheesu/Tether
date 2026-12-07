package node

import (
	"context"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// The Connect handlers of AgentService. They only translate requests; the
// behavior lives in session.Manager.

type agentService struct{ n *Node }

func (s agentService) ListAgents(ctx context.Context, req *nodev1.ListAgentsRequest) (*nodev1.ListAgentsResponse, error) {
	// Probing again looks for CLIs installed since the daemon started too.
	if req.Refresh {
		adoptLoginPath()
	}
	return &nodev1.ListAgentsResponse{Agents: s.n.sessions.RefreshAgents(ctx, req.Refresh)}, nil
}
