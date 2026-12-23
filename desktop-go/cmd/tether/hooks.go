package main

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

type nativeHooks struct {
	shell *shell
}

var _ desktop.NativeHooks = (*nativeHooks)(nil)

func (h *nativeHooks) OpenExternal(url string) error {
	if err := mygo.Shell.OpenExternal(url); err != nil {
		return fmt.Errorf(l10n.T("Couldn't open the link: %w"), err)
	}
	return nil
}

func (h *nativeHooks) SetBadge(waiting, running uint32) {
	mygo.App.SetBadgeCount(int(waiting))
	h.shell.updateTrayStatus(waiting, running)
}

func (h *nativeHooks) Notify(title, body, tag string) error {
	if !mygo.NotificationsSupported() {
		return errors.New(l10n.T("System notifications aren't available here"))
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    tag,
		Title: title,
		Body:  body,
	})
	if err := n.Show(); err != nil {
		if errors.Is(err, mygo.ErrNotificationsDenied) {
			return errors.New(l10n.T("Notifications are turned off for Tether. Allow them in the system settings"))
		}
		return fmt.Errorf(l10n.T("Couldn't send the notification: %w"), err)
	}
	return nil
}

func (h *nativeHooks) NotificationPermission() (desktop.NotificationPermission, error) {
	return queryNotificationPermission()
}

func (h *nativeHooks) RequestNotificationPermission() (desktop.NotificationPermission, error) {
	return requestNotificationPermission()
}

func (h *nativeHooks) FocusWindow() {
	h.shell.focusWindow()
}

func (h *nativeHooks) SetWindowButtonsTheme(theme string) {
	win := h.shell.win.Load()
	if win == nil {
		return
	}
	var src mygo.ThemeSource
	switch theme {
	case "dark":
		src = mygo.ThemeDark
	case "light":
		src = mygo.ThemeLight
	default:
		src = mygo.ThemeSystem
	}
	win.SetWindowButtonsTheme(src)
}

func (h *nativeHooks) SyncTrayWebURL(webURL string) {
	h.shell.setTrayWebURL(webURL)
}
