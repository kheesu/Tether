package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	"github.com/1molchuan/trizano/server/internal/cliui"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

func runBootstrap(defaultData string, args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ExitOnError)
	dataDir := fs.String("data", defaultData, "hub state directory")
	listenFlag := fs.String("listen", "", "local hub listen address (for fallback localhost link)")
	fs.Parse(args)

	listen := *listenFlag
	if listen == "" {
		if cfg, ok := loadSetupConfig(*dataDir); ok && cfg.Listen != "" {
			listen = cfg.Listen
		} else {
			listen = "127.0.0.1:47900"
		}
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf(l10n.T("Invalid --listen address %q: %w"), listen, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	devices, _ := adminClients(*dataDir)
	return bootstrapFirstDevice(ctx, devices, port, cliui.Interactive())
}

func bootstrapFirstDevice(ctx context.Context, devices hubv1connect.DeviceServiceClient, port string, interactive bool) error {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	boot, err := devices.CreateBootstrap(callCtx, &hubv1.CreateBootstrapRequest{})
	cancel()
	if err != nil {
		return err
	}

	pairURL := boot.Url
	if pairURL == "" {
		pairURL = fmt.Sprintf("http://localhost:%s/#bootstrap=%s", port, boot.Token)
	}
	expireAt := boot.ExpireTime.AsTime()

	cliui.Step(l10n.T("First device pairing ") + cliui.Dim(l10n.T("(0 devices paired; valid for 10 minutes, single use)")))
	cliui.Info("%s", l10n.T("Scan with a phone, or open the link below in a browser to register a passkey / device key:"))
	cliui.Blank()

	if interactive {
		if qrStr, err := cliui.QR(pairURL); err == nil {
			for _, line := range strings.Split(qrStr, "\n") {
				cliui.Info("  %s", line)
			}
			cliui.Blank()
		}
	}
	cliui.Info(l10n.T("Plain link: %s"), cliui.URL(pairURL))

	if !interactive {
		cliui.Blank()
		return nil
	}

	spin := cliui.StartSpinner(l10n.T("Waiting for the first device… ") + cliui.Dim(l10n.T("(Ctrl+C to quit; the service keeps running in the background)")))
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		rem := time.Until(expireAt).Round(time.Second)
		if rem <= 0 {
			spin.Stop("")
			cliui.Warn("%s", l10n.T("The bootstrap link expired; run trizano-carbon bootstrap to make a new one"))
			cliui.Blank()
			return nil
		}
		spin.Update(fmt.Sprintf(l10n.T("Waiting for the first device… %s"), cliui.Dim(fmt.Sprintf(l10n.T("(%02d:%02d left · Ctrl+C to quit; the service keeps running in the background)"), int(rem.Minutes()), int(rem.Seconds())%60))))

		select {
		case <-ctx.Done():
			spin.Stop("")
			cliui.Info(l10n.T("Stopped waiting; the service keeps running in the background. Run %s later to pair"), cliui.Bold("trizano-carbon bootstrap"))
			cliui.Blank()
			return nil
		case <-ticker.C:
			pollCtx, pollCancel := context.WithTimeout(ctx, 3*time.Second)
			list, err := devices.ListDevices(pollCtx, &hubv1.ListDevicesRequest{})
			pollCancel()
			if err != nil {
				continue
			}
			if len(list.Devices) > 0 {
				d := list.Devices[0]
				spin.Stop("")
				cliui.Done(l10n.T("Connected \"%s\" %s"), d.Title, cliui.Dim("("+deviceKindLabel(d.Kind)+l10n.T(" · bootstrap token used up)")))
				cliui.Blank()
				return nil
			}
		}
	}
}

func deviceKindLabel(k hubv1.DeviceKind) string {
	switch k {
	case hubv1.DeviceKind_DEVICE_KIND_PASSKEY:
		return "Passkey"
	case hubv1.DeviceKind_DEVICE_KIND_DEVICE_KEY:
		return l10n.T("device key")
	default:
		return l10n.T("device")
	}
}
