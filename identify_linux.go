package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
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
