package main

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// testEDID builds an EDID base block with a manufacturer ID, a monitor name
// descriptor, and a serial number.
func testEDID(mfg, model string, serial uint32) []byte {
	b := make([]byte, 128)
	copy(b, "\x00\xff\xff\xff\xff\xff\xff\x00")
	id := uint16(mfg[0]-'@')<<10 | uint16(mfg[1]-'@')<<5 | uint16(mfg[2]-'@')
	binary.BigEndian.PutUint16(b[8:], id)
	binary.LittleEndian.PutUint32(b[12:], serial)
	d := b[72:90] // second descriptor; the first is a timing
	d[3] = 0xfc
	copy(d[5:], model+"\n")
	return b
}

func TestParseEDID(t *testing.T) {
	mfg, model, serial, ok := parseEDID(testEDID("GBT", "M34WQ", 0x1234))
	if !ok || mfg != "GBT" || model != "M34WQ" || serial != "0x1234" {
		t.Errorf("got %q %q %q %v", mfg, model, serial, ok)
	}
	if _, _, _, ok := parseEDID(make([]byte, 128)); ok {
		t.Error("a block without the EDID header should be refused")
	}
}

// fixed returns a reader of the given values by code; codes not listed fail.
func fixed(vals map[uint16]uint16) vcpReader {
	return func(code uint16) (uint16, error) {
		if v, ok := vals[code]; ok {
			return v, nil
		}
		return 0, errors.New("no reply")
	}
}

var (
	monA = map[uint16]uint16{0x16: 125, 0x18: 120, 0x1a: 128, 0x10: 90, 0x12: 50}
	monB = map[uint16]uint16{0x16: 128, 0x18: 123, 0x1a: 125, 0x10: 90, 0x12: 50}
)

func TestMatch(t *testing.T) {
	cases := []struct {
		name   string
		usb    map[string]vcpReader
		ddc    map[string]vcpReader
		paired map[string]string
		unsure map[string][]string
	}{
		{"gains differ",
			map[string]vcpReader{"hid0": fixed(monB), "hid9": fixed(monA)},
			map[string]vcpReader{"DP-1": fixed(monA), "DP-2": fixed(monB)},
			map[string]string{"hid0": "DP-2", "hid9": "DP-1"}, map[string][]string{}},
		{"same settings",
			map[string]vcpReader{"hid0": fixed(monA), "hid9": fixed(monA)},
			map[string]vcpReader{"DP-1": fixed(monA), "DP-2": fixed(monA)},
			map[string]string{}, map[string][]string{"hid0": {"DP-1", "DP-2"}, "hid9": {"DP-1", "DP-2"}}},
		{"one monitor, its output not connected",
			map[string]vcpReader{"hid0": fixed(monB)},
			map[string]vcpReader{"DP-1": fixed(monA)},
			map[string]string{}, map[string][]string{"hid0": nil}},
		{"one monitor, two outputs",
			map[string]vcpReader{"hid0": fixed(monB)},
			map[string]vcpReader{"DP-1": fixed(monA), "DP-2": fixed(monB)},
			map[string]string{"hid0": "DP-2"}, map[string][]string{}},
		{"an output's bus can't be read, so the other device is paired by elimination",
			map[string]vcpReader{"hid0": fixed(monB), "hid9": fixed(monA)},
			map[string]vcpReader{"DP-1": fixed(nil), "DP-2": fixed(monB)},
			map[string]string{"hid0": "DP-2", "hid9": "DP-1"}, map[string][]string{}},
	}
	for _, c := range cases {
		paired, unsure := match(c.usb, c.ddc)
		if !reflect.DeepEqual(paired, c.paired) || !reflect.DeepEqual(unsure, c.unsure) {
			t.Errorf("%s: got %v %v, want %v %v", c.name, paired, unsure, c.paired, c.unsure)
		}
	}
}

func TestCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gbmonctl", "identity.json")
	saveCache(path, []identity{{Port: "1-7", Devnum: "108", Connector: "DP-1", Serial: "0x1234"}})
	ids := loadCache(path)
	conns := []connector{{Name: "DP-1", Serial: "0x1234"}}
	devnum := func(n string) func(string) string { return func(string) string { return n } }

	devs := []deviceInfo{{Path: "/dev/hidraw9", Port: "1-7"}}
	if !fromCache(devs, ids, devnum("108"), conns) || devs[0].Name != "DP-1" || devs[0].Serial != "0x1234" {
		t.Errorf("an unchanged hub and output should use the cache: %+v", devs[0])
	}
	if fromCache([]deviceInfo{{Port: "1-7"}}, ids, devnum("110"), conns) {
		t.Error("a hub that reconnected should not use the cache")
	}
	if fromCache([]deviceInfo{{Port: "1-7"}}, ids, devnum("108"), []connector{{Name: "DP-1", Serial: "0x5678"}}) {
		t.Error("an output that shows another monitor should not use the cache")
	}
	if fromCache([]deviceInfo{{Port: "1-7"}, {Port: "1-2"}}, ids, devnum("108"), conns) {
		t.Error("a device missing from the cache should not use it")
	}
}
