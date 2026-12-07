package main

import (
	_ "embed"
	"fmt"
	"log"
	"runtime"

	"github.com/egoist/mygo"
)

//go:embed tray_icon.png
var trayIconPNG []byte

func (s *shell) initTray() {
	s.statusItem = &mygo.MenuItem{
		ID:       "status",
		Label:    "状态：空闲",
		Disabled: true,
	}
	s.webItem = &mygo.MenuItem{
		ID:       "open_web",
		Label:    "本地 Web 端（未启动）",
		Disabled: true,
		Click:    func(*mygo.MenuItem, *mygo.Window) { s.openTrayWebURL() },
	}
	s.updateItem = &mygo.MenuItem{
		ID:    "check_updates",
		Label: "检查更新…",
		Click: func(*mygo.MenuItem, *mygo.Window) { s.updater.handleMenuClick() },
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "show", Label: "打开 Tether", Click: func(*mygo.MenuItem, *mygo.Window) { s.focusWindow() }},
		s.statusItem,
		s.webItem,
		mygo.Separator(),
		s.updateItem,
		{ID: "reload", Label: "重新加载界面", Click: func(*mygo.MenuItem, *mygo.Window) {
			if w := s.win.Load(); w != nil {
				w.Page().Reload()
			}
		}},
		mygo.Separator(),
		{ID: "quit", Label: "退出 Tether", Click: func(*mygo.MenuItem, *mygo.Window) {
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
		label = "状态：空闲"
	case running == 0:
		label = fmt.Sprintf("待确认：%d", waiting)
	case waiting == 0:
		label = fmt.Sprintf("运行中：%d", running)
	default:
		label = fmt.Sprintf("待确认：%d · 运行中：%d", waiting, running)
	}
	s.statusItem.SetLabel(label)

	var tip string
	switch {
	case waiting > 0:
		tip = fmt.Sprintf("Tether（%d 个待确认）", waiting)
	case running > 0:
		tip = fmt.Sprintf("Tether（%d 个运行中）", running)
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
		s.webItem.SetLabel(fmt.Sprintf("打开本地 Web 端 (%s)", webURL))
		s.webItem.SetEnabled(true)
	} else {
		s.webItem.SetLabel("本地 Web 端（未启动）")
		s.webItem.SetEnabled(false)
	}
}
