// Command tether runs the MyGo desktop shell for Tether.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/forward"
	"github.com/kheesu/tether/desktop-go/internal/proxy"
	"github.com/kheesu/tether/desktop-go/internal/standalone"
	"github.com/kheesu/tether/desktop-go/internal/store"
)

const appName = "Tether"

// buildVersion is the fallback version when running unpackaged (outside mygo build).
var buildVersion = "0.0.0-dev"

type shell struct {
	standalone desktop.Standalone
	forwards   desktop.Forwards
	proxy      desktop.ProxyServer
	updater    *shellUpdater
	win        atomic.Pointer[mygo.Window]

	tray          *mygo.Tray
	statusItem    *mygo.MenuItem
	webItem       *mygo.MenuItem
	updateItem    *mygo.MenuItem
	appUpdateItem *mygo.MenuItem

	mu     sync.Mutex
	webURL string

	explicitQuit atomic.Bool
	// quitting is read/written on the main thread only (OnBeforeQuit -> OnClose).
	quitting     bool
	shutdownOnce sync.Once
}

func main() {
	mygo.App.SetName(appName)

	dataDir, err := store.DataDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法解析应用数据目录：%v\n", err)
		os.Exit(1)
	}
	mygo.App.SetPath(mygo.PathUserData, dataDir)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	mygo.Use(updater.New(updater.Options{
		Language: "zh-Hans",
	}))

	s := &shell{}
	exitCode := 0

	mygo.App.OnSecondInstance(func([]string, string) { s.focusWindow() })
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			s.focusWindow()
		}
	})
	mygo.App.OnNotificationClick(func(string) { s.focusWindow() })
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if s.updater != nil && s.updater.interceptQuit(e) {
			return
		}
		s.quitting = true
	})
	mygo.App.OnQuit(s.shutdown)

	mygo.App.WhenReady(func() {
		if err := s.start(dataDir); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			mygo.Dialog.Error("无法启动 Tether", err.Error())
			exitCode = 1
			mygo.App.Quit()
		}
	})

	if err := mygo.App.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "启动 Tether 失败：%v\n", err)
		s.shutdown()
		os.Exit(1)
	}
	s.shutdown()
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func (s *shell) start(dataDir string) error {
	if !mygo.WebViewAvailable() {
		return errors.New(missingWebViewMessage())
	}

	deviceKey, err := store.LoadOrCreateDeviceKey(filepath.Join(dataDir, "device_key.pem"))
	if err != nil {
		return fmt.Errorf("初始化设备密钥失败：%w", err)
	}
	hubs, err := store.LoadHubStore(filepath.Join(dataDir, "hubs.json"))
	if err != nil {
		return fmt.Errorf("加载 Hub 配置失败：%w", err)
	}

	resourceDir, _ := mygo.App.Path(mygo.PathResources)
	s.standalone = standalone.New(dataDir, resourceDir)
	s.forwards = forward.New()
	s.updater = newShellUpdater(s, hubs)

	if runtime.GOOS == "darwin" {
		s.appUpdateItem = updater.MenuItem()
		s.appUpdateItem.Click = func(*mygo.MenuItem, *mygo.Window) { s.updater.handleMenuClick() }
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Label: appName, Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				s.appUpdateItem,
				mygo.Separator(),
				{Role: mygo.RoleServices},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			}},
			{Role: mygo.RoleEditMenu},
			{Role: mygo.RoleWindowMenu},
		}))
	}

	host, deviceTitle := detectDeviceNames()
	secret := generateSecret()

	s.initTray()
	s.updater.syncMenus()
	hooks := &nativeHooks{shell: s}

	srv, err := proxy.Start(desktop.Runtime{
		Hubs:        hubs,
		DeviceKey:   deviceKey,
		Standalone:  s.standalone,
		Forwards:    s.forwards,
		Hostname:    host,
		DeviceTitle: deviceTitle,
		Secret:      secret,
		Native:      hooks,
		Updater:     s.updater,
	})
	if err != nil {
		return fmt.Errorf("启动本地代理服务失败：%w", err)
	}
	s.proxy = srv

	if hubs.Mode() == store.ModeStandalone {
		cfg := hubs.StandaloneConfig()
		go func() {
			actualPort, err := s.standalone.Start(context.Background(), cfg.Port, cfg.ListenAll)
			if err != nil {
				log.Printf("auto-start standalone hub: %v", err)
				return
			}
			if err := hubs.UpdateStandaloneSettings(actualPort, cfg.ListenAll); err != nil {
				log.Printf("save standalone port: %v", err)
			}
			hooks.SyncTrayWebURL(fmt.Sprintf("http://localhost:%d", actualPort))
		}()
	}

	preload := buildPreloadScript(desktop.DesktopInfo{
		Platform:       desktopPlatform(),
		Version:        appVersion(),
		Hostname:       host,
		DeviceTitle:    deviceTitle,
		Secret:         secret,
		CustomTitleBar: true,
	})

	origin := srv.Origin()
	opts := mygo.WindowOptions{
		Title:     appName,
		URL:       origin + "/",
		Width:     1340,
		Height:    860,
		MinWidth:  900,
		MinHeight: 620,
		StateKey:  "main",
		Page: mygo.PageOptions{
			PreloadScript:        preload,
			TrustedOrigins:       []string{origin},
			BackgroundThrottling: mygo.ThrottlingOff,
		},
	}
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
	} else {
		opts.TitleBarStyle = mygo.TitleBarHidden
		opts.TitleBarHeight = 36
	}

	win := mygo.NewWindow(opts)
	s.win.Store(win)
	win.OnClose(func(e *mygo.CloseEvent) {
		if !s.quitting && s.tray != nil {
			e.PreventDefault()
			win.Hide()
		}
	})
	return nil
}

func (s *shell) focusWindow() {
	win := s.win.Load()
	if win == nil {
		return
	}
	mygo.RunOnMain(func() {
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
		mygo.App.Focus()
	})
}

func (s *shell) shutdown() {
	s.shutdownOnce.Do(func() {
		if s.updater != nil {
			s.updater.close()
		}
		if s.forwards != nil {
			s.forwards.StopAll()
		}
		if s.standalone != nil {
			s.standalone.Stop()
		}
		if s.proxy != nil {
			_ = s.proxy.Close()
		}
	})
}

func buildPreloadScript(info desktop.DesktopInfo) string {
	raw, err := json.Marshal(info)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`window.__TETHER_DESKTOP_INFO__ = %s;
(() => {
  const css = '[data-drag-region]:not([data-drag-region="false"]) { --app-region: drag; }\n' +
    '[data-drag-region="false"], [role="button"], [role="menuitem"], [role="tab"] { --app-region: no-drag; }';
  const attach = () => {
    if (document.adoptedStyleSheets) {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(css);
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
      return;
    }
    const style = document.createElement('style');
    style.textContent = css;
    (document.head || document.documentElement).append(style);
  };
  if (document.head || document.documentElement) attach();
  else document.addEventListener('DOMContentLoaded', attach, { once: true });
})();`, raw)
}

func appVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return buildVersion
}

func generateSecret() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func rawHostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "Desktop"
	}
	h = strings.TrimSpace(strings.TrimSuffix(h, ".local"))
	if h == "" {
		return "Desktop"
	}
	return h
}

func missingWebViewMessage() string {
	switch runtime.GOOS {
	case "linux":
		return "未检测到系统 WebView 运行时（WebKitGTK），无法打开 Tether 界面。请安装系统包后重试（Debian/Ubuntu：libwebkit2gtk-4.1-0；Fedora：webkit2gtk4.1）。"
	case "windows":
		return "未检测到 Microsoft Edge WebView2 运行时，无法打开 Tether 界面。请安装 WebView2 Runtime 后重试。"
	default:
		return "当前系统缺少可用的 WebView 运行时，无法打开 Tether 界面。"
	}
}
