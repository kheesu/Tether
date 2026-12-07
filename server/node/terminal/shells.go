package terminal

import (
	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// shellSpec describes a probed interactive shell on the node.
type shellSpec struct {
	ID        string
	Title     string
	IsDefault bool
	Argv      []string
	Env       []string
}

func (s shellSpec) proto() *nodev1.Shell {
	return &nodev1.Shell{
		Id:        s.ID,
		Title:     s.Title,
		IsDefault: s.IsDefault,
	}
}

// ListShells probes and returns the interactive shells available on this node.
func (m *Manager) ListShells() []*nodev1.Shell {
	probed := probeShells()
	out := make([]*nodev1.Shell, len(probed))
	for i, s := range probed {
		out[i] = s.proto()
	}
	return out
}

// resolveShell finds the shell matching id, or the default shell when id is empty.
func resolveShell(shells []shellSpec, id string) (shellSpec, error) {
	if id == "" {
		for _, s := range shells {
			if s.IsDefault {
				return s, nil
			}
		}
		return shellSpec{}, connect.NewError(connect.CodeFailedPrecondition, l10n.T("No usable shell found"))
	}
	for _, s := range shells {
		if s.ID == id {
			return s, nil
		}
	}
	return shellSpec{}, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Unknown shell %q"), id)
}
