package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	"github.com/1molchuan/trizano/server/hub"
	"github.com/1molchuan/trizano/server/internal/cliui"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/service"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

type setupConfig struct {
	Role   string `json:"role"`
	Listen string `json:"listen"`
	Origin string `json:"origin,omitempty"`
}

func setupConfigPath(dataDir string) string {
	return filepath.Join(dataDir, "setup.json")
}

func loadSetupConfig(dataDir string) (setupConfig, bool) {
	data, err := os.ReadFile(setupConfigPath(dataDir))
	if err != nil {
		return setupConfig{}, false
	}
	var cfg setupConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return setupConfig{}, false
	}
	return cfg, true
}

func saveSetupConfig(dataDir string, cfg setupConfig) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return nodeauth.WriteFileAtomic(setupConfigPath(dataDir), data, 0o600)
}

func runSetup(defaultData string, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	roleFlag := fs.String("role", "", "role: hub, entry, or join")
	originFlag := fs.String("origin", "", "public https origin (e.g. https://code.example.com)")
	joinURLFlag := fs.String("join-url", "", "existing hub URL when --role=join")
	listenFlag := fs.String("listen", "127.0.0.1:47900", "local listen address")
	dataDir := fs.String("data", defaultData, "hub state directory")
	yes := fs.Bool("yes", false, "non-interactive mode using flags and defaults")
	fs.Parse(args)

	interactive := !*yes && cliui.Interactive()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if _, _, err := net.SplitHostPort(*listenFlag); err != nil {
		return fmt.Errorf(l10n.T("Invalid --listen address %q: %w"), *listenFlag, err)
	}

	cliui.Intro(l10n.T("Trizano Hub setup"), version.Version)

	// 1. Environment detection.
	cliui.Step(l10n.T("Checking the environment"))
	hostname, _ := os.Hostname()
	cliui.Info(l10n.T("System:   %s (%s/%s) · host %s"), osPrettyName(), runtime.GOOS, runtime.GOARCH, hostname)

	svcSt, svcErr := service.Query("trizano-carbon")
	if svcErr == nil {
		stateText := l10n.T("not installed")
		if svcSt.Running {
			stateText = cliui.Green(l10n.T("running"))
		} else if svcSt.Installed {
			stateText = l10n.T("installed (not running)")
		}
		cliui.Info(l10n.T("Service manager: %s"), stateText)
		if runtime.GOOS == "linux" && !svcSt.Linger {
			cliui.Warn("%s", l10n.T("loginctl linger is off: the background service may stop when you leave SSH"))
			cliui.Warn(l10n.T("  After installing, run: sudo loginctl enable-linger %s"), currentUsername())
		}
	} else {
		cliui.Warn(l10n.T("Service manager unavailable: %v"), svcErr)
	}

	tsDNS := detectTailscaleDNS(ctx)
	if tsDNS != "" {
		cliui.Info("Tailscale: %s %s", cliui.Green(l10n.T("signed in")), cliui.Dim("("+tsDNS+")"))
	} else {
		cliui.Info("Tailscale: %s", cliui.Dim(l10n.T("not signed in or not installed")))
	}

	prevCfg, hasPrevCfg := loadSetupConfig(*dataDir)
	hasDB := fileExists(filepath.Join(*dataDir, "hub.db"))
	existing := hasPrevCfg || hasDB || (svcErr == nil && svcSt.Installed)
	if existing {
		cliui.Info(l10n.T("Existing install: %s"), *dataDir)
	} else {
		cliui.Info(l10n.T("Existing install: %s"), cliui.Dim(l10n.T("Not found: ")+*dataDir))
	}
	cliui.Blank()

	if existing && interactive {
		choice, err := cliui.Select(l10n.T("An existing install was found. What should happen to it?"), []cliui.Option{
			{Label: l10n.T("Update and keep the configuration (default)"), Hint: l10n.T("Upgrade the program and restart the service without changing the domain, devices or nodes")},
			{Label: l10n.T("Reconfigure"), Hint: l10n.T("Choose the role and HTTPS entry again")},
			{Label: l10n.T("Quit")},
		}, 0)
		if err != nil {
			return err
		}
		switch choice {
		case 0:
			cfg := prevCfg
			if cfg.Role == "" {
				cfg.Role = "hub"
			}
			if cfg.Listen == "" {
				cfg.Listen = *listenFlag
			}
			return installAndVerifyHub(ctx, defaultData, *dataDir, cfg, interactive)
		case 2:
			cliui.Outro(l10n.T("Exited"))
			return nil
		}
	}

	// 2. Role selection.
	roleVal := strings.TrimSpace(*roleFlag)
	if roleVal == "" {
		if interactive {
			idx, err := cliui.Select(l10n.T("What role does this machine play?"), []cliui.Option{
				{Label: l10n.T("Hub + local node (recommended)"), Hint: l10n.T("Manages the web app and all machines; this machine is a node too")},
				{Label: l10n.T("Entry only"), Hint: l10n.T("Runs only the management entry, without a local node")},
				{Label: l10n.T("Join an existing hub as a backup entry"), Hint: l10n.T("Multiple entries for high availability, joining the existing roster")},
			}, 0)
			if err != nil {
				return err
			}
			roleVal = []string{"hub", "entry", "join"}[idx]
		} else {
			roleVal = "hub"
		}
	}
	if roleVal != "hub" && roleVal != "entry" && roleVal != "join" {
		return fmt.Errorf(l10n.T("Invalid role %q (choose hub, entry or join)"), roleVal)
	}

	// 3. HTTPS / origin configuration.
	_, port, _ := net.SplitHostPort(*listenFlag)
	originVal, err := resolveOrigin(ctx, *originFlag, port, tsDNS, interactive)
	if err != nil {
		return err
	}

	// 4. Join existing hub when role=join.
	if roleVal == "join" {
		joinURL := strings.TrimSpace(*joinURLFlag)
		if joinURL == "" {
			if !interactive {
				return errors.New(l10n.T("--role join needs --join-url"))
			}
			joinURL, err = cliui.Input(l10n.T("Enter the existing hub's address"), "", "https://hub.example.com", func(s string) error {
				_, err := nodeauth.NormalizeOrigin(s, false)
				return err
			})
			if err != nil {
				return err
			}
		}
		cliui.Step(l10n.T("Joining the existing hub's roster"))
		if err := hub.JoinEntry(ctx, *dataDir, joinURL, originVal, os.Stdout); err != nil {
			return err
		}
		cliui.Blank()
	}

	cfg := setupConfig{Role: roleVal, Listen: *listenFlag, Origin: originVal}
	return installAndVerifyHub(ctx, defaultData, *dataDir, cfg, interactive)
}

func resolveOrigin(ctx context.Context, flagOrigin, port, tsDNS string, interactive bool) (string, error) {
	cliui.Step(l10n.T("HTTPS entry"))
	if strings.TrimSpace(flagOrigin) != "" {
		norm, err := nodeauth.NormalizeOrigin(flagOrigin, false)
		if err != nil {
			return "", err
		}
		cliui.Info(l10n.T("Entry address: %s"), cliui.URL(norm))
		cliui.Blank()
		return norm, nil
	}
	if !interactive {
		cliui.Info(l10n.T("Entry address: http://localhost:%s %s"), port, cliui.Dim(l10n.T("(no --origin given; this machine only)")))
		cliui.Blank()
		return "", nil
	}

	for {
		var opts []cliui.Option
		if tsDNS != "" {
			opts = append(opts, cliui.Option{Label: l10n.T("Set up Tailscale Serve automatically (recommended)"), Hint: "https://" + tsDNS})
		}
		opts = append(opts,
			cliui.Option{Label: l10n.T("Enter an existing HTTPS domain")},
			cliui.Option{Label: fmt.Sprintf(l10n.T("Later (this machine only, http://localhost:%s)"), port)},
		)
		idx, err := cliui.Select(l10n.T("Choose how to set up HTTPS"), opts, 0)
		if err != nil {
			return "", err
		}
		if tsDNS != "" && idx == 0 {
			cmd := exec.CommandContext(ctx, "tailscale", "serve", "--bg", "http://127.0.0.1:"+port)
			out, err := cmd.CombinedOutput()
			if err != nil {
				cliui.Fail(l10n.T("tailscale serve --bg http://127.0.0.1:%s failed"), port)
				if msg := strings.TrimSpace(string(out)); msg != "" {
					cliui.Info("%s", cliui.Dim(msg))
				}
				cliui.Warn(l10n.T("Authorize in another terminal and try again: sudo tailscale set --operator=%s"), currentUsername())
				cliui.Info(l10n.T("If the tailnet hasn't enabled Serve: %s"), cliui.URL("https://login.tailscale.com/f/serve"))
				cliui.Blank()
				continue
			}
			origin := "https://" + tsDNS
			cliui.Done(l10n.T("Ran %s"), cliui.Dim("tailscale serve --bg http://127.0.0.1:"+port))
			cliui.Info(l10n.T("Entry address: %s"), cliui.URL(origin))
			cliui.Blank()
			return origin, nil
		}
		manualIdx := 0
		if tsDNS != "" {
			manualIdx = 1
		}
		if idx == manualIdx {
			raw, err := cliui.Input(l10n.T("Enter the public HTTPS address"), "", "https://code.example.com", validateHTTPSOrigin)
			if err != nil {
				return "", err
			}
			norm, _ := nodeauth.NormalizeOrigin(raw, false)
			cliui.Info(l10n.T("Entry address: %s"), cliui.URL(norm))
			cliui.Blank()
			return norm, nil
		}
		cliui.Info(l10n.T("Entry address: http://localhost:%s %s"), port, cliui.Dim(l10n.T("(this machine only)")))
		cliui.Blank()
		return "", nil
	}
}

func validateHTTPSOrigin(raw string) error {
	norm, err := nodeauth.NormalizeOrigin(raw, false)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(norm, "https://") {
		return errors.New(l10n.T("Must be an origin starting with https:// (no path; plain http isn't supported)"))
	}
	return nil
}

func installAndVerifyHub(ctx context.Context, defaultData, dataDir string, cfg setupConfig, interactive bool) error {
	cliui.Step(l10n.T("Registering the background service"))
	if err := saveSetupConfig(dataDir, cfg); err != nil {
		return fmt.Errorf(l10n.T("Couldn't write the configuration: %w"), err)
	}
	cliui.Done(l10n.T("Configuration written to %s"), setupConfigPath(dataDir))

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	svcArgs := []string{"--listen", cfg.Listen}
	if dataDir != defaultData {
		svcArgs = append(svcArgs, "--data", dataDir)
	}
	if cfg.Origin != "" {
		svcArgs = append(svcArgs, "--origin", cfg.Origin)
	}
	if cfg.Role == "entry" || cfg.Role == "join" {
		svcArgs = append(svcArgs, "--no-local-node")
	}
	if err := service.Install(service.Unit{Name: "trizano-carbon", Exe: exe, Args: svcArgs}); err != nil {
		return err
	}
	cliui.Done("%s", l10n.T("Background service registered and started"))
	cliui.Blank()

	// Health checks.
	cliui.Step(l10n.T("Health check"))
	localURL := "http://" + cfg.Listen
	lat, _, err := waitProbeHub(ctx, localURL, 10*time.Second)
	if err != nil {
		return fmt.Errorf(l10n.T("Health check on local port %s failed: %w"), localURL, err)
	}
	cliui.Done(l10n.T("Local      %s  %s %s"), localURL, cliui.Green("200 OK"), cliui.Dim(fmt.Sprintf("(%d ms)", lat.Milliseconds())))

	_, port, _ := net.SplitHostPort(cfg.Listen)
	if cfg.Origin != "" && cfg.Origin != localURL && cfg.Origin != "http://localhost:"+port {
		lat, _, err := probeHub(ctx, cfg.Origin)
		if err != nil {
			cliui.Warn(l10n.T("Public entry %s isn't reachable yet: %v"), cfg.Origin, err)
		} else {
			cliui.Done(l10n.T("Public     %s  %s %s"), cfg.Origin, cliui.Green("200 OK"), cliui.Dim(fmt.Sprintf("(%d ms)", lat.Milliseconds())))
		}
	}
	cliui.Blank()

	// First-device bootstrap pairing when the hub has 0 paired devices.
	devices, _ := adminClients(dataDir)
	list, err := waitListDevices(ctx, devices, 5*time.Second)
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't read the device list: %w"), err)
	}
	if len(list.Devices) == 0 {
		if err := bootstrapFirstDevice(ctx, devices, port, interactive); err != nil {
			return err
		}
	}

	cliui.Outro(cliui.Green(l10n.T("Hub installed!")) + l10n.T("Useful commands:"))
	fmt.Printf(l10n.T("     Check     %s\n"), cliui.Bold("trizano-carbon status"))
	fmt.Printf(l10n.T("     Logs      %s\n"), cliui.Bold("trizano-carbon logs"))
	fmt.Printf(l10n.T("     Uninstall %s %s\n"), cliui.Bold("trizano-carbon service uninstall"), cliui.Dim(l10n.T("(keeps ")+dataDir+l10n.T(" data)")))
	fmt.Printf("     %s\n", cliui.Dim(l10n.T("Tip: later, new devices can also be paired by approving a 6-digit code.")))
	return nil
}

func adminClients(dataDir string) (hubv1connect.DeviceServiceClient, hubv1connect.NodeServiceClient) {
	socket := hub.AdminSocket(dataDir)
	httpClient := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	c := connect.NewClient(connecthttp.NewTransport(httpClient, "http://hub"))
	return hubv1connect.NewDeviceServiceClient(c), hubv1connect.NewNodeServiceClient(c)
}

func waitListDevices(ctx context.Context, devices hubv1connect.DeviceServiceClient, timeout time.Duration) (*hubv1.ListDevicesResponse, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		res, err := devices.ListDevices(callCtx, &hubv1.ListDevicesRequest{})
		cancel()
		if err == nil {
			return res, nil
		}
		lastErr = err
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, lastErr
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func waitProbeHub(ctx context.Context, baseURL string, timeout time.Duration) (time.Duration, time.Time, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		lat, exp, err := probeHub(ctx, baseURL)
		if err == nil {
			return lat, exp, nil
		}
		lastErr = err
		if time.Now().After(deadline) || ctx.Err() != nil {
			return 0, time.Time{}, lastErr
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// probeHub calls public AuthService.Hello to verify reachability, latency, and
// TLS certificate expiry.
func probeHub(ctx context.Context, baseURL string) (time.Duration, time.Time, error) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(baseURL, "/") + hubv1connect.AuthServiceHelloProcedure
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, strings.NewReader("{}"))
	if err != nil {
		return 0, time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
	lat := time.Since(start)
	if resp.StatusCode != http.StatusOK {
		return lat, time.Time{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var expiry time.Time
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		expiry = resp.TLS.PeerCertificates[0].NotAfter
	}
	return lat, expiry, nil
}

func detectTailscaleDNS(ctx context.Context) string {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "tailscale", "status", "--json").Output()
	if err != nil {
		return ""
	}
	var st struct {
		BackendState string `json:"BackendState"`
		Self         struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(out, &st); err != nil || st.BackendState != "Running" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
}

func osPrettyName() string {
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if val, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
					return strings.Trim(val, `"`)
				}
			}
		}
	}
	return runtime.GOOS
}

func currentUsername() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "$USER"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
