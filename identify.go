package main

// Naming monitors without a config file.
//
// A control device has no serial number, but the monitor it belongs to has
// one, in the EDID that the computer reads over the video cable. On Linux,
// /sys/class/drm lists each connected output, such as DP-1, with its EDID and
// the I2C bus of its DDC channel. gbmonctl reads a few standard settings, such
// as the colour gains, through each control device and over each output's
// DDC bus, and pairs each control device with the output whose values match.
// The pairing is cached, and the cache is used for as long as each hub's USB
// device number, which changes whenever the hub reconnects, and each output's
// EDID serial stay the same.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// connector is a video output with a Gigabyte monitor on it.
type connector struct {
	Name   string // the output, such as DP-1, as the compositor names it
	Bus    string // the I2C bus of its DDC channel, such as /dev/i2c-4
	Serial string // the EDID serial number, such as 0x1a7f
	Model  string // the EDID's monitor name, such as M34WQ
}

// listConnectors is a variable so that tests can replace it.
var listConnectors = connectors

// ddcRead reads a standard VCP code over an output's DDC bus.
func ddcRead(bus string, code uint16) (uint16, error) {
	if bus == "" {
		return 0, errors.New("no DDC bus")
	}
	ch, err := openI2C(bus)
	if err != nil {
		return 0, err
	}
	m := &monitor{ch: ch}
	defer m.Close()
	cur, _, err := m.readVCP(code)
	return cur, err
}

// parseEDID returns the manufacturer ID, monitor name, and serial number from
// an EDID's base block.
func parseEDID(b []byte) (mfg, model, serial string, ok bool) {
	if len(b) < 128 || string(b[:8]) != "\x00\xff\xff\xff\xff\xff\xff\x00" {
		return "", "", "", false
	}
	id := binary.BigEndian.Uint16(b[8:10])
	mfg = string([]byte{byte(id>>10&0x1f) + '@', byte(id>>5&0x1f) + '@', byte(id&0x1f) + '@'})
	serial = fmt.Sprintf("%#x", binary.LittleEndian.Uint32(b[12:16]))
	for i := 54; i+18 <= 126; i += 18 {
		if b[i] == 0 && b[i+1] == 0 && b[i+3] == 0xfc {
			model = strings.TrimSpace(strings.SplitN(string(b[i+5:i+18]), "\n", 2)[0])
		}
	}
	return mfg, model, serial, true
}

// fingerprintCodes are standard VCP codes that both a control device and a
// DDC bus can read, most telling first. The colour gains differ from monitor
// to monitor even at the same settings.
var fingerprintCodes = []uint16{0x16, 0x18, 0x1a, 0x10, 0x12, 0x87, 0x14}

// minFingerprint is how many codes are always compared, even when there is
// only one candidate, so that a control device is never paired with an output
// that shows a different monitor.
const minFingerprint = 3

type vcpReader func(code uint16) (uint16, error)

// match pairs control devices with outputs by comparing the values that each
// reads. It returns the pairs, and for each device left unpaired, the outputs
// it could still be.
func match(usb, ddc map[string]vcpReader) (paired map[string]string, unsure map[string][]string) {
	var outputs []string
	for c := range ddc {
		outputs = append(outputs, c)
	}
	sort.Strings(outputs)
	cands := map[string][]string{}
	for d := range usb {
		cands[d] = append([]string(nil), outputs...)
	}
	ddcVals := map[string]map[uint16]*uint16{}
	ddcVal := func(c string, code uint16) *uint16 {
		if ddcVals[c] == nil {
			ddcVals[c] = map[uint16]*uint16{}
		}
		if v, ok := ddcVals[c][code]; ok {
			return v
		}
		var p *uint16
		if v, err := ddc[c](code); err == nil {
			p = &v
		}
		ddcVals[c][code] = p
		return p
	}
	for i, code := range fingerprintCodes {
		if i >= minFingerprint && settled(cands) {
			break
		}
		for d, cs := range cands {
			if i >= minFingerprint && len(cs) == 1 && !shared(cands, d) {
				continue
			}
			v, err := usb[d](code)
			if err != nil {
				continue
			}
			var keep []string
			for _, c := range cs {
				if dv := ddcVal(c, code); dv == nil || *dv == v {
					keep = append(keep, c)
				}
			}
			cands[d] = keep
		}
		eliminate(cands)
	}
	paired, unsure = map[string]string{}, map[string][]string{}
	for d, cs := range cands {
		if len(cs) == 1 && !shared(cands, d) {
			paired[d] = cs[0]
		} else {
			unsure[d] = cs
		}
	}
	return paired, unsure
}

// shared reports whether another device has the same single candidate as d.
func shared(cands map[string][]string, d string) bool {
	if len(cands[d]) != 1 {
		return false
	}
	for o, cs := range cands {
		if o != d && len(cs) == 1 && cs[0] == cands[d][0] {
			return true
		}
	}
	return false
}

func settled(cands map[string][]string) bool {
	for d, cs := range cands {
		if len(cs) > 1 || len(cs) == 1 && shared(cands, d) {
			return false
		}
	}
	return true
}

// eliminate removes an output that one device is sure of from the others'
// candidates.
func eliminate(cands map[string][]string) {
	for changed := true; changed; {
		changed = false
		for d, cs := range cands {
			if len(cs) != 1 || shared(cands, d) {
				continue
			}
			for o, ocs := range cands {
				if o == d || len(ocs) < 2 {
					continue
				}
				var keep []string
				for _, c := range ocs {
					if c != cs[0] {
						keep = append(keep, c)
					}
				}
				if len(keep) != len(ocs) {
					cands[o], changed = keep, true
				}
			}
		}
	}
}

// identity is one cached pairing.
type identity struct {
	Port      string `json:"port"`   // the hub's USB port
	Devnum    string `json:"devnum"` // the hub's USB device number when paired
	Connector string `json:"connector"`
	Serial    string `json:"serial"`
}

func cachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gbmonctl", "identity.json")
}

func loadCache(path string) []identity {
	var ids []identity
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &ids)
	}
	return ids
}

func saveCache(path string, ids []identity) {
	if path == "" {
		return
	}
	b, _ := json.MarshalIndent(ids, "", "  ")
	if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, append(b, '\n'), 0o644)
	}
}

// fromCache names devs from the cache if it's still true for every one of
// them: each hub hasn't reconnected, and its output still shows the same
// monitor.
func fromCache(devs []deviceInfo, ids []identity, devnum func(port string) string, conns []connector) bool {
	serials := map[string]string{}
	for _, c := range conns {
		serials[c.Name] = c.Serial
	}
	found := make([]identity, len(devs))
	for i, d := range devs {
		ok := false
		for _, id := range ids {
			if id.Port == d.Port && id.Devnum != "" && id.Devnum == devnum(d.Port) && serials[id.Connector] == id.Serial {
				found[i], ok = id, true
			}
		}
		if !ok {
			return false
		}
	}
	for i := range devs {
		devs[i].Name, devs[i].Serial = found[i].Connector, found[i].Serial
	}
	return true
}

// identify names each device after the output its monitor is on. A device
// that can't be paired keeps an empty name, with the reason in Unsure.
func identify(devs []deviceInfo) {
	conns := listConnectors()
	if len(devs) == 0 || len(conns) == 0 {
		return
	}
	path := cachePath()
	if fromCache(devs, loadCache(path), usbDevnum, conns) {
		return
	}
	usb := map[string]vcpReader{}
	var opened []*monitor
	defer func() {
		for _, m := range opened {
			m.Close()
		}
	}()
	for _, d := range devs {
		m, err := openDevice(d)
		if err != nil {
			continue
		}
		opened = append(opened, m)
		usb[d.Path] = func(code uint16) (uint16, error) {
			cur, _, err := m.readVCP(code)
			return cur, err
		}
	}
	ddc := map[string]vcpReader{}
	byName := map[string]connector{}
	for _, c := range conns {
		bus := c.Bus
		ddc[c.Name] = func(code uint16) (uint16, error) { return ddcRead(bus, code) }
		byName[c.Name] = c
	}
	paired, unsure := match(usb, ddc)
	var ids []identity
	for i, d := range devs {
		if c, ok := paired[d.Path]; ok {
			devs[i].Name, devs[i].Serial = c, byName[c].Serial
			ids = append(ids, identity{Port: d.Port, Devnum: usbDevnum(d.Port), Connector: c, Serial: byName[c].Serial})
		} else if cs, ok := unsure[d.Path]; ok {
			devs[i].Unsure = cs
		}
	}
	saveCache(path, ids)
}
