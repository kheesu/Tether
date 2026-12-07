package main

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
)

type nativeHooks struct {
	shell *shell
}

var _ desktop.NativeHooks = (*nativeHooks)(nil)

func (h *nativeHooks) OpenExternal(url string) error {
	if err := mygo.Shell.OpenExternal(url); err != nil {
		return fmt.Errorf("无法打开外部链接：%w", err)
	}
	return nil
}

func (h *nativeHooks) SetBadge(waiting, running uint32) {
	mygo.App.SetBadgeCount(int(waiting))
	h.shell.updateTrayStatus(waiting, running)
}

func (h *nativeHooks) Notify(title, body, tag string) error {
	if !mygo.NotificationsSupported() {
		return errors.New("当前运行环境不支持系统通知")
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    tag,
		Title: title,
		Body:  body,
	})
	if err := n.Show(); err != nil {
		if errors.Is(err, mygo.ErrNotificationsDenied) {
			return errors.New("系统已关闭 Tether 的通知权限，请在系统设置中允许通知")
		}
		return fmt.Errorf("发送系统通知失败：%w", err)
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
