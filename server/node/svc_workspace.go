package node

import (
	"context"
	"path/filepath"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	wstarget "github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// The Connect handlers of WorkspaceService. They only translate requests;
// the behavior lives in workspaces.

type workspaceService struct{ n *Node }

func (s workspaceService) ListWorkspaces(ctx context.Context, _ *nodev1.ListWorkspacesRequest) (*nodev1.ListWorkspacesResponse, error) {
	return &nodev1.ListWorkspacesResponse{Workspaces: s.n.workspaces.list()}, nil
}

func (s workspaceService) CreateWorkspace(ctx context.Context, req *nodev1.CreateWorkspaceRequest) (*nodev1.CreateWorkspaceResponse, error) {
	ws, err := s.n.workspaces.create(req.Path, req.Title, req.Target)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateWorkspaceResponse{Workspace: ws}, nil
}

func (s workspaceService) UpdateWorkspace(ctx context.Context, req *nodev1.UpdateWorkspaceRequest) (*nodev1.UpdateWorkspaceResponse, error) {
	ws, err := s.n.workspaces.update(req.Name, req.Title, req.Scripts)
	if err != nil {
		return nil, err
	}
	return &nodev1.UpdateWorkspaceResponse{Workspace: ws}, nil
}

func (s workspaceService) DeleteWorkspace(ctx context.Context, req *nodev1.DeleteWorkspaceRequest) (*nodev1.DeleteWorkspaceResponse, error) {
	if s.n.sessions.InWorkspace(req.Name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The workspace still has sessions"))
	}
	if s.n.terminals.InWorkspace(req.Name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The workspace still has terminals"))
	}
	return &nodev1.DeleteWorkspaceResponse{}, s.n.workspaces.delete(req.Name)
}

func (s workspaceService) BrowseDirectory(ctx context.Context, req *nodev1.BrowseDirectoryRequest) (*nodev1.BrowseDirectoryResponse, error) {
	if host, rest, ok := wstarget.SplitRemote(req.Path); ok && !filepath.IsAbs(req.Path) {
		return s.n.workspaces.browseRemote(host, rest)
	}
	return browse(req.Path)
}

func (s workspaceService) CreateDirectory(ctx context.Context, req *nodev1.CreateDirectoryRequest) (*nodev1.CreateDirectoryResponse, error) {
	create := createDirectory
	if host, rest, ok := wstarget.SplitRemote(req.Parent); ok && !filepath.IsAbs(req.Parent) {
		create = func(_, name string) (*nodev1.DirectoryEntry, error) {
			return s.n.workspaces.createRemoteDirectory(host, rest, name)
		}
	}
	entry, err := create(req.Parent, req.Name)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateDirectoryResponse{Entry: entry}, nil
}

func (s workspaceService) ListScripts(ctx context.Context, req *nodev1.ListScriptsRequest) (*nodev1.ListScriptsResponse, error) {
	scripts, err := s.n.workspaces.listScripts(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	return &nodev1.ListScriptsResponse{Scripts: scripts}, nil
}

func (s workspaceService) ListSSHHosts(context.Context, *nodev1.ListSSHHostsRequest) (*nodev1.ListSSHHostsResponse, error) {
	hosts, err := s.n.targets.SSH.Hosts()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &nodev1.ListSSHHostsResponse{Hosts: hosts}, nil
}
