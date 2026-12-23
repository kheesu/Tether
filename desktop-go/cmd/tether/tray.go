package main

import (
	_ "embed"
	"fmt"
	"log"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

//go:embed tray_icon.png
var trayIconPNG []byte

func (s *shell) initTray() {
	s.statusItem = &mygo.MenuItem{
		ID:       "status",
		Label:    l10n.T("Status: idle"),
		Disabled: true,
	}
	s.webItem = &mygo.MenuItem{
		ID:       "open_web",
		Label:    l10n.T("Local web app (not running)"),
		Disabled: true,
		Click:    func(*mygo.MenuItem, *mygo.Window) { s.openTrayWebURL() },
	}
	s.updateItem = &mygo.MenuItem{
		ID:    "check_updates",
		Label: l10n.T("Check for Updates…"),
		Click: func(*mygo.MenuItem, *mygo.Window) { s.updater.handleMenuClick() },
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "show", Label: l10n.T("Open Tether"), Click: func(*mygo.MenuItem, *mygo.Window) { s.focusWindow() }},
		s.statusItem,
		s.webItem,
		mygo.Separator(),
		s.updateItem,
		{ID: "reload", Label: l10n.T("Reload"), Click: func(*mygo.MenuItem, *mygo.Window) {
			if w := s.win.Load(); w != nil {
				w.Page().Reload()
			}
		}},
		mygo.Separator(),
		{ID: "quit", Label: l10n.T("Quit Tether"), Click: func(*mygo.MenuItem, *mygo.Window) {
			s.explicitQuit.Store(true)
			mygo.App.Quit()
		}},
	})

	opts := mygo.TrayOptions{
		ID:      "main-tray",
		Icon:    trayIconPNG,
		ToolTip: appName,
	}
	if runtime.GOOS != "darwin" {
		opts.Menu = menu
	}

	tray, err := mygo.NewTray(opts)
	if err != nil {
		log.Printf("tray unavailable: %v", err)
		return
	}
	s.tray = tray

	switch runtime.GOOS {
	case "darwin":
		tray.OnClick(s.focusWindow)
		tray.OnRightClick(func() {
			tray.SetMenu(menu)
			tray.PopUpMenu()
			tray.SetMenu(nil)
		})
	case "windows":
		tray.OnClick(s.focusWindow)
	}
}

func (s *shell) openTrayWebURL() {
	s.mu.Lock()
	u := s.webURL
	s.mu.Unlock()
	if u != "" {
		_ = mygo.Shell.OpenExternal(u)
	}
}

func (s *shell) updateTrayStatus(waiting, running uint32) {
	if s.tray == nil {
		return
	}
	var label string
	switch {
	case waiting == 0 && running == 0:
		label = l10n.T("Status: idle")
	case running == 0:
		label = fmt.Sprintf(l10n.T("Needs approval: %d"), waiting)
	case waiting == 0:
		label = fmt.Sprintf(l10n.T("Running: %d"), running)
	default:
		label = fmt.Sprintf(l10n.T("Needs approval: %d · Running: %d"), waiting, running)
	}
	s.statusItem.SetLabel(label)

	var tip string
	switch {
	case waiting > 0:
		tip = fmt.Sprintf(l10n.T("Tether (%d need approval)"), waiting)
	case running > 0:
		tip = fmt.Sprintf(l10n.T("Tether (%d running)"), running)
	default:
		tip = appName
	}
	s.tray.SetToolTip(tip)
}

func (s *shell) setTrayWebURL(webURL string) {
	s.mu.Lock()
	s.webURL = webURL
	s.mu.Unlock()
	if s.tray == nil {
		return
	}
	if webURL != "" {
		s.webItem.SetLabel(fmt.Sprintf(l10n.T("Open local web app (%s)"), webURL))
		s.webItem.SetEnabled(true)
	} else {
		s.webItem.SetLabel(l10n.T("Local web app (not running)"))
		s.webItem.SetEnabled(false)
	}
}
