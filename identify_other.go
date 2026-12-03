//go:build !linux

package main

import "errors"

// Naming monitors needs /sys/class/drm and /dev/i2c-*, so it's Linux only.

func connectors() []connector { return nil }

func usbDevnum(port string) string { return "" }

func ddcRead(bus string, code uint16) (uint16, error) {
	return 0, errors.New("DDC over I2C is only supported on Linux")
}
