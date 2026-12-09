package node

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/node/files"
	"github.com/kheesu/tether/server/node/terminal"

	"github.com/kheesu/tether/server/internal/l10n"
)

// The Connect handlers of TerminalService. They only translate requests; the
// behavior lives in terminal.Manager.

type terminalService struct{ n *Node }

func (s terminalService) ListShells(ctx context.Context, _ *nodev1.ListShellsRequest) (*nodev1.ListShellsResponse, error) {
	return &nodev1.ListShellsResponse{Shells: s.n.terminals.ListShells()}, nil
}

func (s terminalService) ListTerminals(ctx context.Context, _ *nodev1.ListTerminalsRequest) (*nodev1.ListTerminalsResponse, error) {
	return &nodev1.ListTerminalsResponse{Terminals: s.n.terminals.List()}, nil
}

func (s terminalService) CreateTerminal(ctx context.Context, req *nodev1.CreateTerminalRequest) (*nodev1.CreateTerminalResponse, error) {
	tgt, dir, err := s.n.workspaces.Place(req.Workspace)
	if err != nil {
		return nil, err
	}
	spec := terminal.Spec{Workspace: req.Workspace, Dir: dir, Size: req.Size, Command: req.Command, Shell: req.Shell, Docked: req.Docked}
	// A target on another machine opens its shell through a local command.
	if sh, ok := tgt.(interface {
		ShellCommand(dir string) ([]string, error)
	}); ok {
		argv, err := sh.ShellCommand(dir)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		spec.Remote = &terminal.Remote{Title: strings.TrimPrefix(tgt.ID(), "ssh:"), Argv: argv}
	}
	if req.Agent != "" {
		if spec.Agent, spec.Argv, err = s.n.sessions.Interactive(req.Agent); err != nil {
			return nil, err
		}
	}
	if req.Script != "" {
		if spec.Script, err = s.n.workspaces.script(ctx, req.Workspace, req.Script); err != nil {
			return nil, err
		}
		if req.File != "" {
			rel, err := files.Resolve(dir, req.File)
			if err != nil {
				return nil, err
			}
			if rel == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The file path can't be empty"))
			}
			spec.File = rel
		}
		if req.Line < 0 {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("The line number can't be negative: %d"), req.Line)
		}
		spec.Line = req.Line
	}
	t, err := s.n.terminals.Create(spec)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateTerminalResponse{Terminal: t}, nil
}

func (s terminalService) UpdateTerminal(ctx context.Context, req *nodev1.UpdateTerminalRequest) (*nodev1.UpdateTerminalResponse, error) {
	t, err := s.n.terminals.Rename(req.Name, req.Title)
	if err != nil {
		return nil, err
	}
	return &nodev1.UpdateTerminalResponse{Terminal: t}, nil
}

func (s terminalService) KillTerminal(ctx context.Context, req *nodev1.KillTerminalRequest) (*nodev1.KillTerminalResponse, error) {
	return &nodev1.KillTerminalResponse{}, s.n.terminals.Kill(req.Name)
}

func (s terminalService) AttachTerminal(ctx context.Context, stream nodev1connect.TerminalServiceAttachTerminalServerStream) error {
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	start := first.GetStart()
	if start == nil {
		return connect.NewError(connect.CodeInvalidArgument, "the first request must name the terminal")
	}
	t, err := s.n.terminals.Get(start.Name)
	if err != nil {
		return err
	}
	if start.Size != nil {
		t.Resize(start.Size)
	}
	snapshot, out, detach := t.Attach()
	defer detach()
	if err := stream.Send(&nodev1.AttachTerminalResponse{Kind: &nodev1.AttachTerminalResponse_Snapshot{Snapshot: snapshot}}); err != nil {
		return err
	}
	go func() {
		for {
			req, err := stream.Receive()
			if err != nil {
				return
			}
			switch kind := req.Kind.(type) {
			case *nodev1.AttachTerminalRequest_Input:
				t.Write(kind.Input)
			case *nodev1.AttachTerminalRequest_Resize:
				t.Resize(kind.Resize)
			}
		}
	}()
	for {
		select {
		case chunk, ok := <-out:
			if !ok {
				exited, code := t.Exited()
				if !exited {
					return connect.NewError(connect.CodeResourceExhausted, "the client fell behind the terminal's output")
				}
				return stream.Send(&nodev1.AttachTerminalResponse{Kind: &nodev1.AttachTerminalResponse_Exited{Exited: &nodev1.TerminalExited{ExitCode: code}}})
			}
			if err := stream.Send(&nodev1.AttachTerminalResponse{Kind: &nodev1.AttachTerminalResponse_Output{Output: chunk}}); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
