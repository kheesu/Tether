package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	"github.com/1molchuan/trizano/server/internal/cliui"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/service"
	"github.com/1molchuan/trizano/server/internal/version"
	"github.com/1molchuan/trizano/server/node"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

func runSetup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	rootFlag := fs.String("root", "", "state directory (default ~/.trizano/node)")
	hubFlag := fs.String("hub", "", "hub origin URL (e.g. https://code.example.com)")
	titleFlag := fs.String("title", "", "display name for this node (default hostname)")
	yes := fs.Bool("yes", false, "non-interactive mode using flags and defaults")
	allowInsecureHTTP := fs.Bool("allow-insecure-http", false, "allow plain http:// URLs outside loopback")
	fs.Parse(args)

	interactive := !*yes && cliui.Interactive()

	defLayout, err := node.DefaultLayout()
	if err != nil {
		return err
	}
	layout := defLayout
	if *rootFlag != "" {
		if layout.Root, err = filepath.Abs(*rootFlag); err != nil {
			return err
		}
	}

	cliui.Intro(l10n.T("Trizano reverse node setup"), version.Version)

	existing, err := node.ReadEntries(layout)
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't read the existing entry configuration: %w"), err)
	}

	// Handle already-bound node.
	if existing.Bootstrap.Origin != "" {
		fp := nodeauth.KeyFingerprint(existing.Bootstrap.PublicKey)
		cliui.Step(l10n.T("This node is already bound"))
		cliui.Info(l10n.T("Pinned hub: %s %s"), existing.Bootstrap.Origin, cliui.Dim("("+fp+")"))
		cliui.Info(l10n.T("Node ID:    %s %s"), existing.Bootstrap.NodeID, cliui.Dim("("+layout.Entries()+")"))
		cliui.Blank()

		if interactive {
			choice, err := cliui.Select(l10n.T("This machine is bound to a hub. Choose:"), []cliui.Option{
				{Label: l10n.T("Keep the binding; just repair and restart the service (default)")},
				{Label: l10n.T("Switch hubs (drop the old binding and connect again)")},
				{Label: l10n.T("Quit")},
			}, 0)
			if err != nil {
				return err
			}
			switch choice {
			case 0:
				return installAndWaitNode(ctx, layout, defLayout.Root)
			case 1:
				ok, err := cliui.Confirm(l10n.T("Delete ")+layout.Entries()+l10n.T(" and connect to another hub?"), false)
				if err != nil {
					return err
				}
				if !ok {
					cliui.Outro(l10n.T("Exited"))
					return nil
				}
				if err := os.Remove(layout.Entries()); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			case 2:
				cliui.Outro(l10n.T("Exited"))
				return nil
			}
		} else {
			if *hubFlag == "" {
				return installAndWaitNode(ctx, layout, defLayout.Root)
			}
			wantOrigin, err := node.ValidateHubURL(*hubFlag, *allowInsecureHTTP)
			if err != nil {
				return err
			}
			if wantOrigin == existing.Bootstrap.Origin {
				return installAndWaitNode(ctx, layout, defLayout.Root)
			}
			return fmt.Errorf(l10n.T("This machine is bound to hub %s (%s); to switch hubs, delete %s first"), existing.Bootstrap.Origin, fp, layout.Entries())
		}
	}

	// Step 1: Resolve and probe Hub URL.
	origin, err := resolveAndProbeHub(ctx, *hubFlag, *allowInsecureHTTP, interactive)
	if err != nil {
		return err
	}

	// Step 2: Node title.
	hostname, err := os.Hostname()
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't get the host name: %w"), err)
	}
	title := strings.TrimSpace(*titleFlag)
	if title == "" {
		if interactive {
			title, err = cliui.Input(l10n.T("Node display name"), hostname, hostname, nil)
			if err != nil {
				return err
			}
		} else {
			title = hostname
		}
	}

	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}

	// Step 3: Enroll with Hub (retrying on Enter if expired or denied).
	for {
		cliui.Step(l10n.T("Waiting for the hub to approve this node…"))
		var spin *cliui.Spinner
		joinOut := io.Writer(os.Stdout)
		var onCode func(code, hubFP string)
		if interactive {
			joinOut = io.Discard
			onCode = func(code, hubFP string) {
				cliui.Info("Hub:      %s", origin)
				cliui.Info(l10n.T("Hub fingerprint: %s"), cliui.Yellow(hubFP))
				cliui.Info(l10n.T("Node name: %s"), title)
				cliui.Info(l10n.T("System:    %s/%s (%s@%s)"), runtime.GOOS, runtime.GOARCH, username, hostname)
				cliui.Info(l10n.T("Code:      %s"), cliui.Code(code))
				cliui.Blank()
				cliui.Info("%s", l10n.T("Enter this 6-digit code in the web or Android app to approve it, or run on the hub's machine:"))
				cliui.Info("  %s", cliui.Bold("trizano-carbon approve "+code))
				cliui.Blank()
				spin = cliui.StartSpinner(l10n.T("Waiting for the hub to approve this node…"))
			}
		}

		entries, err := node.Join(ctx, layout, node.JoinOptions{
			HubURL:            origin,
			Title:             title,
			AllowInsecureHTTP: *allowInsecureHTTP,
			Out:               joinOut,
			OnCode:            onCode,
		})
		if spin != nil {
			spin.Stop("")
		}
		if err != nil {
			if interactive && (errors.Is(err, node.ErrEnrollmentExpired) || errors.Is(err, node.ErrEnrollmentDenied)) {
				cliui.Fail("%s", err.Error())
				cliui.Blank()
				retry, werr := cliui.WaitEnterOrEsc(l10n.T("Press Enter for a new 6-digit code, or Esc to quit"))
				if werr != nil {
					return werr
				}
				if retry {
					cliui.Blank()
					continue
				}
				cliui.Outro(l10n.T("Exited"))
				return nil
			}
			return err
		}

		if interactive {
			cliui.Done(l10n.T("Registered! Node ID: %s"), entries.Bootstrap.NodeID)
			cliui.Done(l10n.T("Configuration written to: %s"), layout.Entries())
		}
		cliui.Blank()
		break
	}

	return installAndWaitNode(ctx, layout, defLayout.Root)
}

func resolveAndProbeHub(ctx context.Context, flagURL string, allowInsecureHTTP, interactive bool) (string, error) {
	cliui.Step(l10n.T("Hub address"))
	raw := strings.TrimSpace(flagURL)
	for {
		if raw == "" {
			if !interactive {
				return "", errors.New(l10n.T("When not interactive, give the hub address with --hub"))
			}
			var err error
			raw, err = cliui.Input(l10n.T("Enter the hub address"), "", "https://code.example.com", func(s string) error {
				_, err := node.ValidateHubURL(s, allowInsecureHTTP)
				return err
			})
			if err != nil {
				return "", err
			}
		}
		origin, err := node.ValidateHubURL(raw, allowInsecureHTTP)
		if err != nil {
			if !interactive {
				return "", err
			}
			cliui.Fail("%s", err.Error())
			cliui.Blank()
			raw = ""
			continue
		}

		lat, err := probeHubHello(ctx, origin)
		if err != nil {
			if !interactive {
				return "", fmt.Errorf(l10n.T("Can't connect to hub %s: %w"), origin, err)
			}
			cliui.Fail(l10n.T("Can't connect to hub %s: %v"), origin, err)
			cliui.Blank()
			raw = ""
			continue
		}
		cliui.Info("%s", origin)
		cliui.Done(l10n.T("Hub reachable %s"), cliui.Dim(fmt.Sprintf("(%d ms)", lat.Milliseconds())))
		cliui.Blank()
		return origin, nil
	}
}

func probeHubHello(ctx context.Context, origin string) (time.Duration, error) {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := hubv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Timeout: 10 * time.Second}, origin)))
	nonce := nodeauth.RandomBytes(16)
	start := time.Now()
	res, err := client.Hello(callCtx, &hubv1.HelloRequest{Nonce: nonce})
	if err != nil {
		return 0, err
	}
	pub, err := nodeauth.ParseP256PublicKey(res.PublicKey)
	if err != nil {
		return 0, err
	}
	if !nodeauth.Verify(pub, nodeauth.HelloMessage(nonce, res.Timestamp), res.Signature) {
		return 0, errors.New(l10n.T("The hub's identity signature didn't verify"))
	}
	return time.Since(start), nil
}

func installAndWaitNode(ctx context.Context, layout node.Layout, defaultRoot string) error {
	cliui.Step(l10n.T("Registering the background service and checking it connects back"))
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	svcArgs := []string{"serve"}
	if layout.Root != defaultRoot {
		svcArgs = append(svcArgs, "--root", layout.Root)
	}
	if err := service.Install(service.Unit{Name: "trizano-h3", Exe: exe, Args: svcArgs}); err != nil {
		return err
	}
	cliui.Done("%s", l10n.T("Background service registered and started"))

	spin := cliui.StartSpinner(l10n.T("Waiting for the first connection back to the hub…"))
	st, err := node.WaitConnected(ctx, layout, 30*time.Second)
	spin.Stop("")
	if err != nil {
		return fmt.Errorf(l10n.T("The first connection back to the hub failed: %w (run trizano-h3 logs to investigate)"), err)
	}
	cliui.Done(l10n.T("Connected back to the hub %s"), cliui.Dim("("+st.Origin+l10n.T(" · node ")+st.NodeID+")"))
	cliui.Blank()

	cliui.Outro(cliui.Green(l10n.T("Node ready!")))
	fmt.Printf(l10n.T("     Logs %s · uninstall %s\n"), cliui.Bold("trizano-h3 logs"), cliui.Bold("trizano-h3 service uninstall"))
	return nil
}
