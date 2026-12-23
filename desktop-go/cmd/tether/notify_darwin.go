//go:build darwin

package main

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

const (
	unAuthStatusNotDetermined = 0
	unAuthStatusDenied        = 1
	unAuthStatusAuthorized    = 2
	unAuthStatusProvisional   = 3
	unAuthStatusEphemeral     = 4

	// UNAuthorizationOptionBadge | UNAuthorizationOptionSound | UNAuthorizationOptionAlert.
	unAuthOptions = uintptr(1<<0 | 1<<1 | 1<<2)
)

var (
	unOnce                       sync.Once
	poolPushFn                   uintptr
	poolPopFn                    uintptr
	selCurrentNotificationCenter objc.SEL
	selGetNotificationSettings   objc.SEL
	selAuthorizationStatus       objc.SEL
	selRequestAuthorization      objc.SEL
	selLocalizedDescription      objc.SEL
	selUTF8String                objc.SEL
)

func initUserNotifications() {
	unOnce.Do(func() {
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			panic(fmt.Errorf("load libobjc: %w", err))
		}
		poolPushFn, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPush")
		if err != nil {
			panic(err)
		}
		poolPopFn, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPop")
		if err != nil {
			panic(err)
		}
		_, _ = purego.Dlopen("/System/Library/Frameworks/UserNotifications.framework/UserNotifications", purego.RTLD_GLOBAL|purego.RTLD_NOW)

		selCurrentNotificationCenter = objc.RegisterName("currentNotificationCenter")
		selGetNotificationSettings = objc.RegisterName("getNotificationSettingsWithCompletionHandler:")
		selAuthorizationStatus = objc.RegisterName("authorizationStatus")
		selRequestAuthorization = objc.RegisterName("requestAuthorizationWithOptions:completionHandler:")
		selLocalizedDescription = objc.RegisterName("localizedDescription")
		selUTF8String = objc.RegisterName("UTF8String")
	})
}

func withAutoreleasePool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool, _, _ := purego.SyscallN(poolPushFn)
	defer purego.SyscallN(poolPopFn, pool)
	fn()
}

func mapAuthorizationStatus(status int) desktop.NotificationPermission {
	switch status {
	case unAuthStatusAuthorized, unAuthStatusProvisional, unAuthStatusEphemeral:
		return desktop.PermissionGranted
	case unAuthStatusDenied:
		return desktop.PermissionDenied
	default:
		return desktop.PermissionDefault
	}
}

func nsErrorMessage(nsErr objc.ID) string {
	desc := nsErr.Send(selLocalizedDescription)
	if desc == 0 {
		return ""
	}
	return objc.Send[string](desc, selUTF8String)
}

func queryNotificationPermission() (desktop.NotificationPermission, error) {
	if !mygo.NotificationsSupported() {
		return desktop.PermissionDenied, nil
	}
	initUserNotifications()
	ch := make(chan desktop.NotificationPermission, 1)
	withAutoreleasePool(func() {
		center := objc.ID(objc.GetClass("UNUserNotificationCenter")).Send(selCurrentNotificationCenter)
		blk := objc.NewBlock(func(_ objc.Block, settings objc.ID) {
			ch <- mapAuthorizationStatus(int(settings.Send(selAuthorizationStatus)))
		})
		center.Send(selGetNotificationSettings, blk)
		blk.Release()
	})
	return <-ch, nil
}

func requestNotificationPermission() (desktop.NotificationPermission, error) {
	if !mygo.NotificationsSupported() {
		return desktop.PermissionDenied, nil
	}
	initUserNotifications()
	type result struct {
		perm desktop.NotificationPermission
		err  error
	}
	ch := make(chan result, 1)
	withAutoreleasePool(func() {
		center := objc.ID(objc.GetClass("UNUserNotificationCenter")).Send(selCurrentNotificationCenter)
		blk := objc.NewBlock(func(_ objc.Block, granted bool, nsErr objc.ID) {
			if nsErr != 0 {
				var msg string
				withAutoreleasePool(func() { msg = nsErrorMessage(nsErr) })
				ch <- result{err: fmt.Errorf(l10n.T("Couldn't ask for notification permission: %s"), msg)}
				return
			}
			if granted {
				ch <- result{perm: desktop.PermissionGranted}
			} else {
				ch <- result{perm: desktop.PermissionDenied}
			}
		})
		center.Send(selRequestAuthorization, unAuthOptions, blk)
		blk.Release()
	})
	r := <-ch
	return r.perm, r.err
}
