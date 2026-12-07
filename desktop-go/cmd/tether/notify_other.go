//go:build !darwin

package main

import "github.com/kheesu/tether/desktop-go/internal/desktop"

func queryNotificationPermission() (desktop.NotificationPermission, error) {
	return desktop.PermissionGranted, nil
}

func requestNotificationPermission() (desktop.NotificationPermission, error) {
	return desktop.PermissionGranted, nil
}
