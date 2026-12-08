// Command tether-hub is the Tether hub: it serves the web UI and API
// and drives the nodes. Its subcommands let the owner, on the hub's machine,
// approve devices and sign them out.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
)

const usage = `usage:
  tether-hub [flags]                           run the hub
  tether-hub pairings                          list devices and nodes waiting for approval
  tether-hub approve CODE                      let the device or node showing CODE in
  tether-hub deny CODE                         turn the device or node showing CODE away
  tether-hub devices                           list the devices that may sign in
  tether-hub revoke DEVICE                     sign DEVICE out everywhere and remove it
  tether-hub backup [--data DIR] --out FILE    create an encrypted backup of the hub state
  tether-hub restore [--data DIR] --in FILE    restore the hub state from an encrypted backup
  tether-hub entry join URL [--origin ORIGIN]  join the roster of the entry at URL as another entry
  tether-hub roster reset [--drop NAME ...]    start a new roster epoch without the named members
                                             (devices/ID, nodes/ID, entries/ID); the hub must be
                                             stopped and this entry must hold the roster's root
  tether-hub service install|uninstall|status  manage the background user service
  tether-hub logs [-n N] [-f]                  show logs of the background user service
  tether-hub setup [flags]                     interactive setup wizard for the hub
  tether-hub bootstrap                         create a one-time first-device pairing link and QR code
  tether-hub status [--json]                   show hub, service, devices, and nodes status
  tether-hub upgrade [--version X.Y.Z]         install a release over this one and restart, keeping
                                             the hub's state (see tether-hub upgrade --help)

Every command takes --data to name the hub's state directory.
`

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fail(err)
	}
	defaultData := filepath.Join(home, ".tether", "hub")
	if len(os.Args) > 1 && os.Args[1][0] != '-' {
		switch os.Args[1] {
		case "backup":
			if err := runBackup(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "restore":
			if err := runRestore(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "entry":
			if err := runEntry(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "roster":
			if err := runRoster(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "service":
			if err := runService(os.Args[2:]); err != nil {
				fail(err)
			}
		case "logs":
			if err := runLogs(os.Args[2:]); err != nil {
				fail(err)
			}
		case "setup":
			if err := runSetup(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "bootstrap":
			if err := runBootstrap(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "upgrade":
			if err := runUpgrade(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		case "status":
			if err := runStatus(defaultData, os.Args[2:]); err != nil {
				fail(err)
			}
		default:
			if err := admin(defaultData, os.Args[1], os.Args[2:]); err != nil {
				fail(err)
			}
		}
		return
	}

	exe, err := os.Executable()
	if err != nil {
		fail(err)
	}
	exeDir := filepath.Dir(exe)
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage, "\nflags:\n")
		flag.PrintDefaults()
	}
	listen := flag.String("listen", "127.0.0.1:47900", "address of the web UI and API")
	var origins []string
	flag.Func("origin", "a web origin browsers reach the hub at, like https://code.example.com; repeatable (http://localhost:<port> of --listen is always allowed)",
		func(s string) error { origins = append(origins, s); return nil })
	dataDir := flag.String("data", defaultData, "the hub's state directory")
	nodeBin := flag.String("node-bin", filepath.Join(exeDir, "tether-node"), "node program for this machine")
	nodeRoot := flag.String("node-root", "", "state directory of this machine's node (default ~/.tether/node)")
	noLocalNode := flag.Bool("no-local-node", false, "do not start or register a local node on this machine")
	dist := flag.String("node-dist", filepath.Join(exeDir, "dist"), "directory of tether-node_<os>_<arch> programs for ssh and WSL nodes")
	remoteDir := flag.String("remote-dir", ".tether", "where ssh and WSL nodes keep the node program and state, relative to the remote home")
	sshConfig := flag.String("ssh-config", "", "ssh config file (default ~/.ssh/config)")
	flag.Parse()

	_, port, err := net.SplitHostPort(*listen)
	if err != nil {
		fail(err)
	}
	err = run(*listen, hub.Config{
		DataDir:     *dataDir,
		Origins:     append([]string{"http://localhost:" + port}, origins...),
		Origin:      cmp.Or(origins...),
		Local:       nodes.LocalDialer{Bin: *nodeBin, Root: *nodeRoot},
		NoLocalNode: *noLocalNode,
		Dist:        nodes.Dist{Dir: *dist},
		RemoteDir:   *remoteDir,
		SSHConfig:   *sshConfig,
	})
	if err != nil {
		fail(err)
	}
}

func run(listen string, cfg hub.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	h, err := hub.New(ctx, cfg)
	if err != nil {
		return err
	}
	defer h.Close()
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	adminLn, err := h.ListenAdmin()
	if err != nil {
		return err
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: h.Handler(), Protocols: protocols, ReadHeaderTimeout: 10 * time.Second}
	adminSrv := &http.Server{Handler: h.AdminHandler(), ReadHeaderTimeout: 10 * time.Second}
	go adminSrv.Serve(adminLn)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		adminSrv.Shutdown(shutdown)
		srv.Shutdown(shutdown)
	}()
	slog.Info("hub listening", "addr", "http://"+ln.Addr().String(), "origins", cfg.Origins)
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "tether-hub:", err)
	os.Exit(1)
}
