package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/store"
)

type shellUpdater struct {
	shell *shell
	hubs  *store.HubStore

	mu                sync.Mutex
	installed         bool
	installedVersion  string
	relaunchConfirmed bool
	prompting         bool
	waitCancel        context.CancelFunc
	waitTasks         int
	offChange         func()
	offInstalled      func()
}

var _ desktop.Updater = (*shellUpdater)(nil)

func newShellUpdater(s *shell, hubs *store.HubStore) *shellUpdater {
	u := &shellUpdater{shell: s, hubs: hubs}
	u.offChange = updater.OnChange(u.syncMenus)
	u.offInstalled = updater.OnInstalled(u.onInstalled)
	return u
}

func (u *shellUpdater) close() {
	u.cancelPendingRestart()
	u.offChange()
	u.offInstalled()
}

func (u *shellUpdater) onInstalled() {
	u.mu.Lock()
	u.installed = true
	u.installedVersion = updater.AvailableVersion()
	u.mu.Unlock()
	u.syncMenus()
}

func (u *shellUpdater) State() desktop.UpdateState {
	u.mu.Lock()
	installed := u.installed
	installedVer := u.installedVersion
	pending := u.waitCancel != nil
	u.mu.Unlock()

	st := desktop.UpdateState{
		CurrentVersion:     appVersion(),
		AutomaticChecks:    updater.AutomaticChecks(),
		AutomaticDownloads: updater.AutomaticDownloads(),
		PendingRestart:     pending,
	}
	if last := updater.LastCheck(); !last.IsZero() {
		st.LastCheck = last.UTC().Format(time.RFC3339)
	}
	if !mygo.Updater.Enabled() {
		st.Status = desktop.UpdateStatusUnsupported
		return st
	}
	if installed {
		st.Status = desktop.UpdateStatusReady
		st.AvailableVersion = installedVer
		return st
	}
	if avail := updater.AvailableVersion(); avail != "" {
		st.Status = desktop.UpdateStatusAvailable
		st.AvailableVersion = avail
		return st
	}
	st.Status = desktop.UpdateStatusIdle
	return st
}

func (u *shellUpdater) Check() {
	updater.CheckForUpdates()
}

func (u *shellUpdater) SetSettings(s desktop.UpdateSettings) {
	if s.AutomaticChecks != nil {
		updater.SetAutomaticChecks(*s.AutomaticChecks)
	}
	if s.AutomaticDownloads != nil {
		updater.SetAutomaticDownloads(*s.AutomaticDownloads)
	}
}

func (u *shellUpdater) Relaunch(action desktop.RelaunchAction) error {
	switch action {
	case desktop.RelaunchCancel:
		u.cancelPendingRestart()
		return nil
	case desktop.RelaunchNow:
		u.mu.Lock()
		installed := u.installed
		u.mu.Unlock()
		if !installed {
			return errors.New("当前没有已下载完成的更新")
		}
		u.forceRelaunch()
		return nil
	case desktop.RelaunchWait:
		u.mu.Lock()
		installed := u.installed
		u.mu.Unlock()
		if !installed {
			return errors.New("当前没有已下载完成的更新")
		}
		if u.hubs.Mode() != store.ModeStandalone {
			u.forceRelaunch()
			return nil
		}
		n := u.standaloneRunningTurns()
		if n == 0 {
			u.forceRelaunch()
			return nil
		}
		u.startWaitRestart(n)
		return nil
	default:
		return errors.New("无效的重启操作")
	}
}

func (u *shellUpdater) handleMenuClick() {
	u.mu.Lock()
	pending := u.waitCancel != nil
	installed := u.installed
	u.mu.Unlock()

	if pending {
		u.cancelPendingRestart()
		return
	}
	if installed {
		go u.requestRelaunchWithPrompt()
		return
	}
	updater.CheckForUpdates()
}

func (u *shellUpdater) requestRelaunchWithPrompt() {
	if u.hubs.Mode() == store.ModeStandalone {
		if n := u.standaloneRunningTurns(); n > 0 {
			u.showRelaunchDialog(n)
			return
		}
	}
	u.forceRelaunch()
}

// interceptQuit guards against relaunching from MyGo's native update window
// while standalone local node sessions are still running.
func (u *shellUpdater) interceptQuit(e *mygo.QuitEvent) bool {
	if e.SessionEnding || u.shell.explicitQuit.Load() {
		return false
	}
	u.mu.Lock()
	if !u.installed || u.relaunchConfirmed || u.hubs.Mode() != store.ModeStandalone {
		u.mu.Unlock()
		return false
	}
	if u.prompting {
		u.mu.Unlock()
		e.PreventDefault()
		return true
	}
	u.mu.Unlock()

	n := u.standaloneRunningTurns()
	if n == 0 {
		return false
	}
	e.PreventDefault()
	go u.showRelaunchDialog(n)
	return true
}

func (u *shellUpdater) showRelaunchDialog(n int) {
	u.mu.Lock()
	if u.prompting {
		u.mu.Unlock()
		return
	}
	u.prompting = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.prompting = false
		u.mu.Unlock()
	}()

	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        u.shell.win.Load(),
		Type:          mygo.MessageWarning,
		Title:         "重新启动以完成更新",
		Message:       fmt.Sprintf("本机还有 %d 个任务在运行，它们会在后台继续，界面会短暂重连", n),
		Buttons:       []string{"仍要重启", "等任务结束后重启", "取消"},
		DefaultButton: 1,
		CancelButton:  2,
	})
	if err != nil {
		return
	}
	switch res.Button {
	case 0:
		u.forceRelaunch()
	case 1:
		u.startWaitRestart(n)
	}
}

func (u *shellUpdater) forceRelaunch() {
	u.cancelPendingRestart()
	u.mu.Lock()
	u.relaunchConfirmed = true
	u.mu.Unlock()
	mygo.App.Relaunch()
}

func (u *shellUpdater) startWaitRestart(initial int) {
	u.mu.Lock()
	if u.waitCancel != nil {
		u.waitCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.waitCancel = cancel
	u.waitTasks = initial
	u.mu.Unlock()
	u.syncMenus()

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			n := u.standaloneRunningTurns()
			if n == 0 {
				u.forceRelaunch()
				return
			}
			u.mu.Lock()
			changed := u.waitTasks != n
			u.waitTasks = n
			u.mu.Unlock()
			if changed {
				u.syncMenus()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (u *shellUpdater) cancelPendingRestart() {
	u.mu.Lock()
	cancel := u.waitCancel
	u.waitCancel = nil
	u.waitTasks = 0
	u.mu.Unlock()
	if cancel != nil {
		cancel()
		u.syncMenus()
	}
}

func (u *shellUpdater) standaloneRunningTurns() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return u.shell.standalone.RunningTurns(ctx)
}

func (u *shellUpdater) syncMenus() {
	u.mu.Lock()
	installed := u.installed
	installedVer := u.installedVersion
	pending := u.waitCancel != nil
	waitTasks := u.waitTasks
	u.mu.Unlock()

	enabled := mygo.Updater.Enabled()
	pkgManaged := !enabled && !mygo.IsDev()
	avail := updater.AvailableVersion()

	trayLabel := "检查更新…"
	appLabel := "检查更新…"
	switch {
	case pending:
		trayLabel = fmt.Sprintf("等待 %d 个任务完成后重启（点击取消）", waitTasks)
		appLabel = trayLabel
	case installed:
		trayLabel = fmt.Sprintf("重启并更新到 %s", installedVer)
		appLabel = trayLabel
	case avail != "":
		trayLabel = fmt.Sprintf("有新版本 %s 可用…", avail)
		appLabel = fmt.Sprintf("检查更新…（%s 可用）", avail)
	}

	mygo.RunOnMain(func() {
		if u.shell.updateItem != nil {
			u.shell.updateItem.SetLabel(trayLabel)
			u.shell.updateItem.SetEnabled(!pkgManaged)
		}
		if u.shell.appUpdateItem != nil {
			u.shell.appUpdateItem.SetLabel(appLabel)
			u.shell.appUpdateItem.SetEnabled(!pkgManaged)
		}
	})
}
