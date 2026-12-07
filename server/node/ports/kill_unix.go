//go:build !windows

package ports

import (
	"errors"
	"syscall"

	"connectrpc.com/connect/v2"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Kill sends SIGTERM to pid.
func Kill(pid uint32) error {
	if pid == 0 {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The process ID can't be empty"))
	}
	if err := syscall.Kill(int(pid), syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Process %d doesn't exist"), pid)
		}
		if errors.Is(err, syscall.EPERM) {
			return connect.Errorf(connect.CodePermissionDenied, l10n.T("No permission to stop process %d"), pid)
		}
		return connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return nil
}
