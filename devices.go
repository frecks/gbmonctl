package main

// Finding and choosing monitors.
//
// Every monitor's control device has the same USB ID (0bda:1100), and none
// reports a serial number. On Linux, gbmonctl reads the USB port of the
// monitor's hub from sysfs, such as 1-7, and names the monitor after the video
// output it's on, such as DP-1, as described in identify.go.

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sstallion/go-hid"
)

type deviceInfo struct {
	Index int    // position in the sorted list, for -mon
	Path  string // hidapi path, such as /dev/hidraw3
	Port  string // USB port of the monitor's hub, such as 1-7; empty if unknown
	Name  string // the video output the monitor is on, such as DP-1; empty if unknown
	// Serial is the monitor's EDID serial number, such as 0x1a7f.
	Serial string
	// Unsure lists the outputs an unnamed monitor could be on, when the
	// settings that gbmonctl compares don't tell them apart.
	Unsure []string
}

func (d deviceInfo) String() string {
	s := fmt.Sprintf("[%d] %s", d.Index, d.Path)
	if d.Port != "" {
		s += " port " + d.Port
	}
	switch {
	case d.Name != "":
		s += " (" + d.Name + ", serial " + d.Serial + ")"
	case len(d.Unsure) > 1:
		s += " (" + strings.Join(d.Unsure, " or ") + ": their settings match)"
	}
	return s
}

var usbPortRe = regexp.MustCompile(`^\d+-\d+(\.\d+)*$`)

// hubPort returns the USB port of the hub that a hidraw node's control device
// is in, such as 1-7 for a control device at 1-7.6. Linux only.
func hubPort(path string) string {
	if !strings.HasPrefix(path, "/dev/hidraw") {
		return ""
	}
	real, err := filepath.EvalSymlinks(filepath.Join("/sys/class/hidraw", filepath.Base(path), "device"))
	if err != nil {
		return ""
	}
	port := ""
	for _, c := range strings.Split(real, "/") {
		if usbPortRe.MatchString(c) {
			port = c
		}
	}
	if i := strings.LastIndex(port, "."); i > 0 {
		return port[:i]
	}
	return port
}

// listDevices returns every control device, sorted by path, and with names,
// if name is true.
func listDevices(name bool) ([]deviceInfo, error) {
	if err := hid.Init(); err != nil {
		return nil, err
	}
	var devs []deviceInfo
	err := hid.Enumerate(vendorID, productID, func(info *hid.DeviceInfo) error {
		devs = append(devs, deviceInfo{Path: info.Path, Port: hubPort(info.Path)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].Path < devs[j].Path })
	for i := range devs {
		devs[i].Index = i
	}
	if name {
		identify(devs)
	}
	return devs, nil
}

// selector says which monitors a command acts on. With none of its fields
// set, there has to be exactly one monitor.
type selector struct {
	Device  string // a hidapi path
	Port    string // a USB port
	Monitor string // outputs, EDID serials, indexes, or "all", separated by commas
}

// needsNames reports whether choosing needs the monitors' names.
func (s selector) needsNames() bool {
	if s.Device != "" || s.Port != "" || s.Monitor == "" || s.Monitor == "all" {
		return false
	}
	for _, want := range strings.Split(s.Monitor, ",") {
		if _, err := strconv.Atoi(want); err != nil {
			return true
		}
	}
	return false
}

// is reports whether d is the monitor that want names: its index, its output,
// or its EDID serial, such as 0x1a7f. A plain number is always an index.
func (d deviceInfo) is(want string) bool {
	if n, err := strconv.Atoi(want); err == nil {
		return d.Index == n
	}
	if d.Name != "" && strings.EqualFold(d.Name, want) {
		return true
	}
	hex := func(s string) string { return strings.TrimPrefix(strings.ToLower(s), "0x") }
	return d.Serial != "" && hex(d.Serial) == hex(want)
}

func (s selector) choose(devs []deviceInfo) ([]deviceInfo, error) {
	if len(devs) == 0 {
		return nil, fmt.Errorf("no Gigabyte control device (%04x:%04x) found. Is the monitor's KVM giving USB to a cable to this computer?", vendorID, productID)
	}
	var out []deviceInfo
	switch {
	case s.Device != "":
		for _, d := range devs {
			if d.Path == s.Device {
				out = append(out, d)
			}
		}
	case s.Port != "":
		for _, d := range devs {
			if d.Port == s.Port {
				out = append(out, d)
			}
		}
	case s.Monitor == "all":
		out = devs
	case s.Monitor != "":
		for _, want := range strings.Split(s.Monitor, ",") {
			found := false
			for _, d := range devs {
				if d.is(want) {
					out = append(out, d)
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("no monitor %q connected. Connected: %s", want, describe(devs))
			}
		}
	default:
		if len(devs) > 1 {
			return nil, fmt.Errorf("%d monitors are connected; choose one with -monitor: %s", len(devs), describe(devs))
		}
		out = devs
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no monitor matches. Connected: %s", describe(devs))
	}
	return out, nil
}

func describe(devs []deviceInfo) string {
	s := make([]string, len(devs))
	for i, d := range devs {
		s[i] = d.String()
	}
	return strings.Join(s, ", ")
}

func openDevice(d deviceInfo) (*monitor, error) {
	dev, err := hid.OpenPath(d.Path)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", d.Path, err)
	}
	return &monitor{dev: dev, info: d}, nil
}
