package main

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// connectors lists the connected outputs that show a Gigabyte monitor, from
// /sys/class/drm. It doesn't talk to any monitor.
func connectors() []connector {
	dirs, _ := filepath.Glob("/sys/class/drm/card*-*")
	var out []connector
	for _, dir := range dirs {
		if st, err := os.ReadFile(filepath.Join(dir, "status")); err != nil || strings.TrimSpace(string(st)) != "connected" {
			continue
		}
		edid, err := os.ReadFile(filepath.Join(dir, "edid"))
		if err != nil {
			continue
		}
		mfg, model, serial, ok := parseEDID(edid)
		if !ok || mfg != "GBT" {
			continue
		}
		c := connector{Serial: serial, Model: model}
		_, c.Name, _ = strings.Cut(filepath.Base(dir), "-")
		if ddc, err := filepath.EvalSymlinks(filepath.Join(dir, "ddc")); err == nil {
			c.Bus = "/dev/" + filepath.Base(ddc)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// usbDevnum returns the USB device number of the hub at port. It changes
// whenever the hub reconnects.
func usbDevnum(port string) string {
	if port == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join("/sys/bus/usb/devices", port, "devnum"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

const i2cSlave = 0x0703 // the ioctl that sets the I2C address

// ddcRead reads a one-byte VCP code over an output's DDC bus, as ddcutil does.
func ddcRead(bus string, code uint16) (uint16, error) {
	if bus == "" || code > 0xff {
		return 0, errors.New("no DDC bus")
	}
	f, err := os.OpenFile(bus, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), i2cSlave, 0x37); e != 0 {
		return 0, e
	}
	msg := []byte{0x51, 0x82, 0x01, byte(code)}
	cs := byte(0x6e)
	for _, b := range msg {
		cs ^= b
	}
	msg = append(msg, cs)
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if _, err = f.Write(msg); err != nil {
			continue
		}
		time.Sleep(50 * time.Millisecond) // DDC/CI asks for 40 ms before the reply
		reply := make([]byte, 12)
		var n int
		if n, err = f.Read(reply); err != nil {
			continue
		}
		var cur uint16
		if cur, _, err = parseGetReply(reply[:n], code); err == nil {
			return cur, nil
		}
	}
	return 0, err
}
