package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/internal/cliui"
	"github.com/1molchuan/trizano/server/internal/service"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

type statusReport struct {
	Version        string        `json:"version"`
	DataDir        string        `json:"data_dir"`
	Role           string        `json:"role,omitempty"`
	Service        serviceReport `json:"service"`
	Origin         string        `json:"origin,omitempty"`
	Listen         string        `json:"listen,omitempty"`
	HTTPSReachable *probeReport  `json:"https_reachable,omitempty"`
	PairedDevices  int           `json:"paired_devices"`
	DeviceTitles   []string      `json:"device_titles,omitempty"`
	Nodes          []nodeReport  `json:"nodes"`
	Warnings       []warningItem `json:"warnings,omitempty"`
	RecentErrors   []errorItem   `json:"recent_errors,omitempty"`
}

type serviceReport struct {
	Installed     bool   `json:"installed"`
	Active        bool   `json:"active"`
	Path          string `json:"path,omitempty"`
	PID           int    `json:"pid,omitempty"`
	LingerEnabled bool   `json:"linger_enabled"`
	Error         string `json:"error,omitempty"`
}

type probeReport struct {
	OK         bool   `json:"ok"`
	LatencyMS  int64  `json:"latency_ms,omitempty"`
	TLSExpires string `json:"tls_expires,omitempty"`
	Error      string `json:"error,omitempty"`
}

type nodeReport struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	OS      string `json:"os,omitempty"`
	Arch    string `json:"arch,omitempty"`
	Version string `json:"version,omitempty"`
	Online  bool   `json:"online"`
	SeenAgo int64  `json:"seen_ago,omitempty"`
	Error   string `json:"error,omitempty"`
}

type warningItem struct {
	Code   string `json:"code"`
	Action string `json:"action,omitempty"`
}

type errorItem struct {
	Node string `json:"node,omitempty"`
	Msg  string `json:"msg"`
}

func runStatus(defaultData string, args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "hub state directory")
	asJSON := fs.Bool("json", false, "output JSON")
	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg, _ := loadSetupConfig(*dataDir)
	rep := statusReport{
		Version: version.Version,
		DataDir: *dataDir,
		Role:    cfg.Role,
		Origin:  cfg.Origin,
		Listen:  cfg.Listen,
		Nodes:   []nodeReport{},
	}
	if rep.Listen == "" {
		rep.Listen = "127.0.0.1:47900"
	}

	if b, err := os.ReadFile(filepath.Join(*dataDir, "hub.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			rep.Service.PID = pid
		}
	}

	if svcSt, err := service.Query("trizano-carbon"); err == nil {
		rep.Service.Installed = svcSt.Installed
		rep.Service.Active = svcSt.Running
		rep.Service.Path = svcSt.Path
		rep.Service.LingerEnabled = svcSt.Linger
		if runtime.GOOS == "linux" && !svcSt.Linger {
			rep.Warnings = append(rep.Warnings, warningItem{
				Code:   "LINGER_DISABLED",
				Action: "sudo loginctl enable-linger " + currentUsername(),
			})
		}
	} else {
		rep.Service.Error = err.Error()
	}

	devices, nodesClient := adminClients(*dataDir)
	var latestSeen time.Time
	if devRes, err := devices.ListDevices(ctx, &hubv1.ListDevicesRequest{}); err == nil {
		rep.Service.Active = true
		rep.PairedDevices = len(devRes.Devices)
		for _, d := range devRes.Devices {
			rep.DeviceTitles = append(rep.DeviceTitles, d.Title)
			if d.LastSeenTime != nil {
				if t := d.LastSeenTime.AsTime(); t.After(latestSeen) {
					latestSeen = t
				}
			}
		}
		if rep.Origin == "" {
			if entriesRes, err := devices.ListEntries(ctx, &hubv1.ListEntriesRequest{}); err == nil && len(entriesRes.Entries) > 0 {
				rep.Origin = entriesRes.Entries[0].Origin
			}
		}
		if nodeRes, err := nodesClient.ListNodes(ctx, &hubv1.ListNodesRequest{}); err == nil {
			for _, n := range nodeRes.Nodes {
				nr := nodeReport{
					Name:   n.Name,
					Title:  n.Title,
					Kind:   nodeKindString(n),
					Online: n.State == hubv1.NodeState_NODE_STATE_ONLINE,
					Error:  n.Error,
				}
				if n.Info != nil {
					nr.OS = n.Info.Os
					nr.Arch = n.Info.Arch
					nr.Version = n.Info.Version
				}
				if !nr.Online && n.LastSeenTime != nil {
					nr.SeenAgo = int64(time.Since(n.LastSeenTime.AsTime()).Seconds())
				}
				rep.Nodes = append(rep.Nodes, nr)
				if n.Error != "" {
					rep.RecentErrors = append(rep.RecentErrors, errorItem{Node: n.Title, Msg: n.Error})
				}
			}
		}
	} else {
		rep.RecentErrors = append(rep.RecentErrors, errorItem{Msg: l10n.T("Can't connect to the hub's admin.sock: ") + err.Error()})
	}

	probeTarget := rep.Origin
	if probeTarget == "" && rep.Service.Active {
		probeTarget = "http://" + rep.Listen
	}
	if probeTarget != "" {
		lat, exp, err := probeHub(ctx, probeTarget)
		pr := &probeReport{OK: err == nil, LatencyMS: lat.Milliseconds()}
		if err != nil {
			pr.Error = err.Error()
		}
		if !exp.IsZero() {
			pr.TLSExpires = exp.Format("2006-01-02")
		}
		rep.HTTPSReachable = pr
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	printStatusHuman(rep, latestSeen)
	return nil
}

func printStatusHuman(rep statusReport, latestSeen time.Time) {
	fmt.Printf("\n%s  %s\n", cliui.Bold("Trizano Hub "+rep.Version), cliui.Dim(l10n.T("Data directory ")+rep.DataDir))
	fmt.Println(cliui.Dim(strings.Repeat("─", 72)))

	svcLine := cliui.Red(l10n.T("○ not running"))
	if rep.Service.Active {
		svcLine = cliui.Green(l10n.T("● running"))
	}
	var svcMeta []string
	if rep.Service.PID > 0 && rep.Service.Active {
		svcMeta = append(svcMeta, fmt.Sprintf("pid %d", rep.Service.PID))
	}
	if rep.Service.Path != "" {
		svcMeta = append(svcMeta, rep.Service.Path)
	}
	if rep.Service.LingerEnabled && runtime.GOOS == "linux" {
		svcMeta = append(svcMeta, l10n.T("linger on"))
	}
	if rep.Service.Error != "" && !rep.Service.Active {
		svcMeta = append(svcMeta, rep.Service.Error)
	}
	fmt.Printf("  %-10s %s  %s\n", l10n.T("Service"), svcLine, cliui.Dim(strings.Join(svcMeta, " · ")))
	for _, w := range rep.Warnings {
		fmt.Printf("  %-10s %s\n", "", cliui.Yellow(fmt.Sprintf(l10n.T("▲ [%s] may stop after leaving SSH → %s"), w.Code, w.Action)))
	}

	if rep.Origin != "" {
		fmt.Printf("  %-10s %s  %s\n", l10n.T("Entry"), cliui.URL(rep.Origin), cliui.Dim("→ "+rep.Listen))
	} else {
		fmt.Printf("  %-10s http://%s  %s\n", l10n.T("Entry"), rep.Listen, cliui.Dim(l10n.T("(this machine only)")))
	}

	if rep.HTTPSReachable != nil {
		if rep.HTTPSReachable.OK {
			extra := fmt.Sprintf("%d ms", rep.HTTPSReachable.LatencyMS)
			if rep.HTTPSReachable.TLSExpires != "" {
				extra += l10n.T(" · TLS certificate valid until ") + rep.HTTPSReachable.TLSExpires
			}
			fmt.Printf("  %-10s %s  %s\n", l10n.T("Reachable"), cliui.Green("✓ 200 OK"), cliui.Dim(extra))
		} else {
			fmt.Printf("  %-10s %s\n", l10n.T("Reachable"), cliui.Red("✗ "+rep.HTTPSReachable.Error))
		}
	}

	devExtra := ""
	if len(rep.DeviceTitles) > 0 {
		parts := strings.Join(rep.DeviceTitles, " · ")
		if !latestSeen.IsZero() {
			parts += l10n.T(" · last active ") + formatAgo(time.Since(latestSeen))
		}
		devExtra = cliui.Dim("(" + parts + ")")
	}
	fmt.Printf("  %-10s %s  %s\n", l10n.T("Paired devices"), cliui.Bold(fmt.Sprintf(l10n.T("%d"), rep.PairedDevices)), devExtra)

	online := 0
	for _, n := range rep.Nodes {
		if n.Online {
			online++
		}
	}
	fmt.Printf("\n%s %s\n", cliui.Bold(l10n.T("Machine nodes")), cliui.Dim(fmt.Sprintf(l10n.T("(%d/%d online)"), online, len(rep.Nodes))))
	if len(rep.Nodes) == 0 {
		fmt.Printf("  %s\n", cliui.Dim(l10n.T("No nodes")))
	} else {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, l10n.T("  Node\tKind\tPlatform\tVersion\tStatus"))
		for _, n := range rep.Nodes {
			dot := cliui.Dim("○")
			st := cliui.Red(l10n.T("offline"))
			if n.Online {
				dot = cliui.Green("●")
				st = cliui.Green(l10n.T("online"))
			} else if n.SeenAgo > 0 {
				st = cliui.Red(l10n.T("offline (") + formatAgo(time.Duration(n.SeenAgo)*time.Second) + ")")
			}
			plat := "—"
			if n.OS != "" {
				plat = n.OS + "/" + n.Arch
			}
			ver := n.Version
			if ver == "" {
				ver = "—"
			}
			fmt.Fprintf(tw, "  %s %s\t%s\t%s\t%s\t%s\n", dot, n.Title, nodeKindZH(n.Kind), plat, ver, st)
		}
		_ = tw.Flush()
	}

	fmt.Printf("\n%s\n", cliui.Bold(l10n.T("Recent errors")))
	if len(rep.RecentErrors) == 0 {
		fmt.Printf("  %s\n", cliui.Green(l10n.T("No errors")))
	} else {
		for _, e := range rep.RecentErrors {
			if e.Node != "" {
				fmt.Printf("  %s  %s\n", cliui.Red("[node/"+e.Node+"]"), e.Msg)
			} else {
				fmt.Printf("  %s\n", cliui.Red(e.Msg))
			}
		}
	}
	fmt.Printf("\n%s\n", cliui.Dim(l10n.T("Tip: live logs with trizano-carbon logs · add --json for JSON output")))
}

func nodeKindString(n *hubv1.Node) string {
	switch n.Kind {
	case hubv1.NodeKind_NODE_KIND_LOCAL:
		return "local"
	case hubv1.NodeKind_NODE_KIND_REVERSE:
		return "reverse"
	case hubv1.NodeKind_NODE_KIND_SSH:
		return "ssh"
	default:
		if n.EntryHost {
			return "local"
		}
		return "ssh"
	}
}

func nodeKindZH(k string) string {
	switch k {
	case "local":
		return l10n.T("local node")
	case "reverse":
		return l10n.T("reverse node")
	default:
		return l10n.T("SSH node")
	}
}

func formatAgo(d time.Duration) string {
	if d < time.Minute {
		return l10n.T("just now")
	}
	if d < time.Hour {
		return fmt.Sprintf(l10n.T("%d min ago"), int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf(l10n.T("%d h ago"), int(d.Hours()))
	}
	return fmt.Sprintf(l10n.T("%d d ago"), int(d.Hours()/24))
}
