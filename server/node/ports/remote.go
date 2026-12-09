package ports

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/internal/l10n"
	"github.com/kheesu/tether/server/node/target"
)

// remoteScript lists the TCP ports the user's processes listen on, one per
// line: port, pid, working directory, process name and command line, split
// by tabs. ss and /proc serve Linux; lsof and ps serve macOS.
const remoteScript = `
info() { printf '%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" "$5"; }
if command -v ss >/dev/null 2>&1 && [ -d /proc/self ]; then
	ss -Hltnp 2>/dev/null | while read -r _ _ _ addr _ users; do
		pid=$(printf '%s' "$users" | sed -n 's/.*pid=\([0-9]*\).*/\1/p')
		[ -n "$pid" ] || continue
		info "${addr##*:}" "$pid" "$(readlink "/proc/$pid/cwd" 2>/dev/null)" \
			"$(cat "/proc/$pid/comm" 2>/dev/null)" "$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null)"
	done
elif command -v lsof >/dev/null 2>&1; then
	lsof -nP -a -u "$(id -u)" -iTCP -sTCP:LISTEN -Fpcn 2>/dev/null | while read -r line; do
		case $line in
		p*) pid=${line#p} ;;
		c*) comm=${line#c} ;;
		n*) info "${line##*:}" "$pid" "$(lsof -a -p "$pid" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p')" \
			"$comm" "$(ps -o command= -p "$pid" 2>/dev/null)" ;;
		esac
	done
fi
`

// ScanTarget discovers the servers that processes on t listen on from
// workspaces there, the ones on t. Their pids and directories are t's; the
// HTML of a page is not probed, as the port is not reachable from here.
func ScanTarget(ctx context.Context, t target.Target, workspaces []*nodev1.Workspace) ([]*nodev1.ListeningPort, error) {
	res, err := target.Run(ctx, t, target.ExecSpec{Argv: []string{"sh", "-c", remoteScript}})
	if err != nil {
		return nil, connect.Errorf(connect.CodeUnavailable, l10n.T("Couldn't scan listening ports: %v"), err)
	}
	host := strings.TrimPrefix(t.ID(), "ssh:")
	seen := map[portPIDKey]bool{}
	var out []*nodev1.ListeningPort
	sc := bufio.NewScanner(bytes.NewReader(res.Stdout))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 5)
		if len(f) != 5 {
			continue
		}
		port, err1 := strconv.ParseUint(f[0], 10, 16)
		pid, err2 := strconv.ParseUint(f[1], 10, 32)
		if err1 != nil || err2 != nil || port == 0 {
			continue
		}
		k := portPIDKey{port: uint32(port), pid: uint32(pid)}
		if seen[k] {
			continue
		}
		seen[k] = true
		cwd := sanitizeUTF8(strings.TrimRight(f[2], "/"))
		proc := sanitizeUTF8(f[3])
		cmdline := sanitizeUTF8(strings.TrimSpace(f[4]))
		ws := matchWorkspace(workspaces, cwd, cmdline)
		if ws == nil {
			continue
		}
		out = append(out, &nodev1.ListeningPort{
			RemotePort: k.port,
			Pid:        k.pid,
			Process:    proc,
			Cmdline:    cmdline,
			Cwd:        cwd,
			Workspace:  ws.Name,
			Host:       host,
			Name:       sanitizeUTF8(resolveName(k.port, "", proc, cmdline, cwd, ws.Title)),
		})
	}
	slices.SortFunc(out, func(a, b *nodev1.ListeningPort) int {
		return cmp.Or(cmp.Compare(a.RemotePort, b.RemotePort), cmp.Compare(a.Pid, b.Pid))
	})
	return out, nil
}

// KillTarget asks process pid on t to stop.
func KillTarget(ctx context.Context, t target.Target, pid uint32) error {
	res, err := target.Run(ctx, t, target.ExecSpec{Argv: []string{"kill", "-TERM", strconv.FormatUint(uint64(pid), 10)}})
	if err != nil {
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	}
	if res.Code != 0 {
		return connect.Errorf(connect.CodeFailedPrecondition, "kill %d: %s", pid, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}
