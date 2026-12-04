//go:build !linux

package main

import "errors"

func openI2C(bus string) (channel, error) {
	return nil, errors.New("DDC/CI over I2C is only supported on Linux")
}
