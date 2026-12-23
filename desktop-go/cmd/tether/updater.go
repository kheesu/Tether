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
	"github.com/kheesu/tether/desktop-go/internal/l10n"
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
			return errors.New(l10n.T("No update has been downloaded"))
		}
		u.forceRelaunch()
		return nil
	case desktop.RelaunchWait:
		u.mu.Lock()
		installed := u.installed
		u.mu.Unlock()
		if !installed {
			return errors.New(l10n.T("No update has been downloaded"))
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
		return errors.New(l10n.T("Invalid restart action"))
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
		Title:         l10n.T("Restart to finish updating"),
		Message:       fmt.Sprintf(l10n.T("Tasks still running on this machine: %d. They continue in the background while the window briefly reconnects."), n),
		Buttons:       []string{l10n.T("Restart Anyway"), l10n.T("Restart When Tasks Finish"), l10n.T("Cancel")},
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

	trayLabel := l10n.T("Check for Updates…")
	appLabel := l10n.T("Check for Updates…")
	switch {
	case pending:
		trayLabel = fmt.Sprintf(l10n.T("Restarting when tasks finish: %d left (click to cancel)"), waitTasks)
		appLabel = trayLabel
	case installed:
		trayLabel = fmt.Sprintf(l10n.T("Restart to Update to %s"), installedVer)
		appLabel = trayLabel
	case avail != "":
		trayLabel = fmt.Sprintf(l10n.T("Version %s Is Available…"), avail)
		appLabel = fmt.Sprintf(l10n.T("Check for Updates… (%s available)"), avail)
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
