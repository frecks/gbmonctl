package main

// Finding and choosing monitors.
//
// Every monitor's control device has the same USB ID (0bda:1100), and none
// reports a serial number, so the only thing that tells two monitors apart is
// where they're plugged in. On Linux, gbmonctl reads the USB port of the
// monitor's hub from sysfs, such as 1-7, and a config file can give each port
// a name, such as the output's name in the compositor:
//
//	# ~/.config/gbmonctl/monitors: NAME PORT [PORT...]
//	DP-1  1-7 1-2
//	DP-2  1-4
//
// A monitor with a KVM switch has two USB upstreams, and its hub appears on
// whichever one the KVM gives USB to, so list both ports.

import (
	"bufio"
	"fmt"
	"os"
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
	Name  string // from the config file; empty if none
}

func (d deviceInfo) String() string {
	s := fmt.Sprintf("[%d] %s", d.Index, d.Path)
	if d.Port != "" {
		s += " port " + d.Port
	}
	if d.Name != "" {
		s += " (" + d.Name + ")"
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

// configPath is the monitors file: $XDG_CONFIG_HOME/gbmonctl/monitors.
func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gbmonctl", "monitors")
}

// readNames reads the monitors file into a map from USB port to name.
func readNames(path string) map[string]string {
	names := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return names
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		for _, port := range fields[min(1, len(fields)):] {
			names[port] = fields[0]
		}
	}
	return names
}

// listDevices returns every control device, sorted by path.
func listDevices() ([]deviceInfo, error) {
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
	names := readNames(configPath())
	for i := range devs {
		devs[i].Index = i
		devs[i].Name = names[devs[i].Port]
	}
	return devs, nil
}

// selector says which monitors a command acts on. With none of its fields
// set, there has to be exactly one monitor.
type selector struct {
	Device  string // a hidapi path
	Port    string // a USB port
	Monitor string // names from the config file, indexes, or "all", separated by commas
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
				if n, err := strconv.Atoi(want); (err == nil && d.Index == n) || d.Name == want {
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
