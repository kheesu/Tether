package node

import (
	"context"
	"os"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"
	"github.com/1molchuan/trizano/server/node/ports"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

type portService struct{ n *Node }

func (s portService) WatchPorts(ctx context.Context, _ *nodev1.WatchPortsRequest, stream nodev1connect.PortServiceWatchPortsServerStream) error {
	list, err := ports.Scan(ctx, s.n.workspaces.list(), s.n.excludedPortPIDs())
	if err != nil {
		return err
	}
	if err := stream.Send(&nodev1.WatchPortsResponse{Ports: list}); err != nil {
		return err
	}
	prev := list

	ticker := time.NewTicker(ports.ScanInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			list, err := ports.Scan(ctx, s.n.workspaces.list(), s.n.excludedPortPIDs())
			if err != nil {
				return err
			}
			if ports.Equal(prev, list) {
				continue
			}
			prev = list
			if err := stream.Send(&nodev1.WatchPortsResponse{Ports: list}); err != nil {
				return err
			}
		}
	}
}

func (s portService) KillPort(_ context.Context, req *nodev1.KillPortRequest) (*nodev1.KillPortResponse, error) {
	if int(req.Pid) == os.Getpid() {
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The node daemon can't be stopped"))
	}
	return &nodev1.KillPortResponse{}, ports.Kill(req.Pid)
}
