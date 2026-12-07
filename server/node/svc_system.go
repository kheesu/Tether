package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// ownerKey marks request contexts arriving over the daemon's owner unix socket.
type ownerKey struct{}

func withOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownerKey{}, true)
}

func isOwner(ctx context.Context) bool {
	ok, _ := ctx.Value(ownerKey{}).(bool)
	return ok
}

// The Connect handlers of SystemService. They only translate requests.

type systemService struct{ n *Node }

func (s systemService) GetInfo(ctx context.Context, _ *nodev1.GetInfoRequest) (*nodev1.GetInfoResponse, error) {
	info := proto.Clone(s.n.info).(*nodev1.NodeInfo)
	if h, err := s.n.health.Snapshot(ctx); err == nil {
		info.Health = h
	}
	return &nodev1.GetInfoResponse{Info: info}, nil
}

func (s systemService) GetHealth(ctx context.Context, _ *nodev1.GetHealthRequest) (*nodev1.GetHealthResponse, error) {
	h, err := s.n.health.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return &nodev1.GetHealthResponse{Health: h}, nil
}

func (s systemService) WatchHealth(ctx context.Context, req *nodev1.WatchHealthRequest, stream nodev1connect.SystemServiceWatchHealthServerStream) error {
	ch, unsub, err := s.n.health.Subscribe(ctx, req.Detail)
	if err != nil {
		return err
	}
	defer unsub()
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(msg); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// shutdownDelay lets the Shutdown or InstallBuild response reach the hub before the daemon exits.
const shutdownDelay = 200 * time.Millisecond

func (s systemService) Shutdown(ctx context.Context, _ *nodev1.ShutdownRequest) (*nodev1.ShutdownResponse, error) {
	if !isOwner(ctx) {
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The node can only be shut down through the local socket"))
	}
	s.n.sessions.Close()
	s.n.bridge.Shutdown()
	time.AfterFunc(shutdownDelay, s.n.stop)
	return &nodev1.ShutdownResponse{}, nil
}

// InstallBuild installs the build an entry streams, then has Serve return
// Restart so main switches to it (decentralization-spec S17).
func (s systemService) InstallBuild(ctx context.Context, stream nodev1connect.SystemServiceInstallBuildServerStream) (*nodev1.InstallBuildResponse, error) {
	first, err := stream.Receive()
	if err != nil {
		return nil, err
	}
	start := first.GetStart()
	bin := filepath.Join(s.n.layout.Root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(bin, ".trizano-h3-*")
	if err != nil {
		return nil, err
	}
	// After the rename there is nothing left to remove.
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	var size uint64
	for {
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if _, err := io.MultiWriter(tmp, h).Write(msg.GetChunk()); err != nil {
			return nil, err
		}
		size += uint64(len(msg.GetChunk()))
	}
	sum := h.Sum(nil)
	build := hex.EncodeToString(sum)[:12]
	if size != start.Size || !bytes.Equal(sum, start.Sha256) || build != start.Build {
		return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("The received program doesn't match what was declared (%d bytes, build %s)"), size, build)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	dst := s.n.layout.BuildBin(build)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	if start.Version != "" {
		if err := os.WriteFile(filepath.Join(filepath.Dir(dst), "version"), []byte(start.Version+"\n"), 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return nil, err
	}
	s.n.restart.Store(&dst)
	s.n.sessions.Close()
	s.n.bridge.Shutdown()
	time.AfterFunc(shutdownDelay, s.n.stop)
	return &nodev1.InstallBuildResponse{}, nil
}

func (s systemService) OpenControlBridge(ctx context.Context, stream nodev1connect.SystemServiceOpenControlBridgeServerStream) error {
	return s.n.bridge.Serve(ctx, stream, func(hello *nodev1.BridgeHello) (func(), error) {
		if id := hello.GetNodeId(); id != "" {
			s.n.roster.hello(id)
		}
		if err := s.n.sessions.RenameNodes(ctx, hello.GetRenamed()); err != nil {
			return nil, err
		}
		if !isOwner(ctx) {
			return func() {}, nil
		}
		// A reverse connection to an entry already reaching the node over
		// the owner socket would be its second link (decentralization-spec
		// S9.2).
		return s.n.connectors.skip(hello.GetEntryKey()), nil
	})
}

func (s systemService) SyncRoster(ctx context.Context, req *nodev1.SyncRosterRequest) (*nodev1.SyncRosterResponse, error) {
	statements, err := s.n.roster.sync(isOwner(ctx), req)
	if err != nil {
		return nil, err
	}
	return &nodev1.SyncRosterResponse{Statements: statements}, nil
}
