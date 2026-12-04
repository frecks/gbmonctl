//go:build !linux

package main

// Naming monitors needs /sys/class/drm and /dev/i2c-*, so it's Linux only.

func connectors() []connector { return nil }

func usbDevnum(port string) string { return "" }
