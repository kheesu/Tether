//go:build windows

package ports

import (
	"os"

	"connectrpc.com/connect/v2"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Kill terminates pid on Windows.
func Kill(pid uint32) error {
	if pid == 0 {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The process ID can't be empty"))
	}
	p, err := os.FindProcess(int(pid))
	if err != nil {
		return connect.Errorf(connect.CodeNotFound, l10n.T("Process %d doesn't exist"), pid)
	}
	if err := p.Kill(); err != nil {
		return connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return nil
}
