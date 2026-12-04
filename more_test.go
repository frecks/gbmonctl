package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// Replies captured from an M34WQ on 2026-12-02, without the report-ID byte.
var (
	replyModel    = []byte{0x6e, 0x8a, 0x02, 0x00, 0xe0, 0x5e, 0xff, 0x4d, 0x33, 0x34, 0x57, 0x51, 0xbb, 0x00}
	replyFirmware = []byte{0x6e, 0x88, 0x02, 0x00, 0xe0, 0x38, 0xff, 0xff, 0x44, 0x04, 0x2c, 0x00}
	replyFD       = []byte{0x6e, 0x88, 0x02, 0x01, 0xfd, 0x00, 0x00, 0x64, 0x00, 0x5a, 0x76, 0x00}
	replyNull     = []byte{0x6e, 0x80, 0xbe, 0x00}
)

func TestParseTextReply(t *testing.T) {
	if s, err := parseTextReply(replyModel, 0xe05e); err != nil || s != "M34WQ" {
		t.Errorf("got %q, %v; want M34WQ", s, err)
	}
	if _, _, err := parseGetReply(replyModel, 0xe05e); err == nil {
		t.Error("a text reply shouldn't parse as a number")
	}
}

func TestParseReplies(t *testing.T) {
	if cur, max, err := parseGetReply(replyFirmware, 0xe038); err != nil || cur != 0x4404 || max != 0xffff {
		t.Errorf("firmware: got %#x %#x %v", cur, max, err)
	}
	if _, _, err := parseGetReply(replyFD, 0xfd); !errors.Is(err, errUnsupported) {
		t.Errorf("fd: err = %v, want errUnsupported", err)
	}
	if _, _, err := parseGetReply(replyNull, 0xe6); !errors.Is(err, errStale) {
		t.Errorf("null reply: err = %v, want errStale", err)
	}
}

func TestSetVCPPayload(t *testing.T) {
	// OSD Sidekick's capture: brightness 72, with its checksum 8e.
	if got, want := setVCPPayload(0x10, []byte{0, 0x48}), []byte{0x51, 0x84, 0x03, 0x10, 0x00, 0x48, 0x8e}; !bytes.Equal(got, want) {
		t.Errorf("got % x, want % x", got, want)
	}
}

func TestEncodeValue(t *testing.T) {
	dash := Property{Format: Dash}
	if got := encodeValue(dash, 45678); !bytes.Equal(got, []byte{4, 56, 78, 0}) {
		t.Errorf("dash 45678 = % x", got)
	}
	if got := encodeValue(dash, -12); !bytes.Equal(got, []byte{0, 0, 12, 1}) {
		t.Errorf("dash -12 = % x", got)
	}
	if got := encodeValue(Property{}, 0x0102); !bytes.Equal(got, []byte{1, 2}) {
		t.Errorf("number = % x", got)
	}
}

func TestParseValue(t *testing.T) {
	props := propsFor("M34WQ")
	cases := []struct {
		prop, in string
		want     int
	}{
		{"pip-mode", "pbp", 2},
		{"pip-mode", "PIP", 1},
		{"pip-mode", "0", 0},
		{"timer-location", "1,2", 0x0102},
		{"timer-set", "10:30", 0x0a1e},
		{"input-source", "0x11", 0x11},
		{"led", "standby", 2},
	}
	for _, c := range cases {
		p, _ := lookup(props, c.prop)
		if got, err := parseValue(p, c.in); err != nil || got != c.want {
			t.Errorf("%s %q = %d, %v; want %d", c.prop, c.in, got, err, c.want)
		}
	}
	p, _ := lookup(props, "pip-mode")
	if _, err := parseValue(p, "sideways"); err == nil || !strings.Contains(err.Error(), "pbp") {
		t.Errorf("an unknown label should list the labels, got %v", err)
	}
}

func TestFormatValue(t *testing.T) {
	props := propsFor("M34WQ")
	cases := []struct {
		prop string
		v    int
		want string
	}{
		{"pip-mode", 2, "pbp (2)"},
		{"timer-location", 0x0102, "1,2"},
		{"firmware", 0x4404, "0x4404"},
		{"osd-time", 15, "2 (15 s)"},
		{"black-equalizer", 10, "10"},
	}
	for _, c := range cases {
		p, _ := lookup(props, c.prop)
		if got := formatValue(p, c.v); got != c.want {
			t.Errorf("%s %d = %q, want %q", c.prop, c.v, got, c.want)
		}
	}
}

func TestTable(t *testing.T) {
	names := map[string]bool{}
	codes := map[uint16]string{}
	for _, p := range baseProps {
		for _, n := range append([]string{p.Name}, p.Aliases...) {
			if names[n] {
				t.Errorf("name %s is used twice", n)
			}
			names[n] = true
		}
		// One code may have a command and a read-only property, such as
		// kvm-switch and kvm-upstream, as long as the command comes first.
		if other, ok := codes[p.Code]; ok && !(p.Access == RO && rawProperty(baseProps, p.Code, false).Access == Command) {
			t.Errorf("code %#x is used by %s and %s", p.Code, other, p.Name)
		}
		codes[p.Code] = p.Name
		if p.Group == "" || p.Source == "" {
			t.Errorf("%s needs a group and a source", p.Name)
		}
		for _, n := range p.Needs {
			if _, ok := lookup(baseProps, n.Prop); !ok {
				t.Errorf("%s needs unknown property %s", p.Name, n.Prop)
			}
		}
	}
	for model, notes := range modelNotes {
		for name := range notes {
			if _, ok := lookup(baseProps, name); !ok {
				t.Errorf("%s notes unknown property %s", model, name)
			}
		}
	}
	if p, _ := lookup(propsFor("M34WQ"), "timer-location"); p.Access != WO {
		t.Errorf("M34WQ timer-location access = %v, want write", p.Access)
	}
	if p, _ := lookup(propsFor("M34WQ"), "osd-time"); written(p, 30) != 5 || formatWritten(p, 2) != "2 (15 s)" {
		t.Errorf("osd-time scale: written(30) = %d, formatWritten(2) = %q", written(p, 30), formatWritten(p, 2))
	}
	if p, _ := lookup(propsFor("M34WQ"), "colour-mode"); p.Max != 4 {
		t.Errorf("M34WQ colour-mode max = %d, want 4", p.Max)
	}
}

func TestSelector(t *testing.T) {
	devs := []deviceInfo{
		{Index: 0, Path: "/dev/hidraw0", Port: "1-7", Name: "DP-1", Serial: "0x1234"},
		{Index: 1, Path: "/dev/hidraw5", Port: "1-4", Name: "DP-2", Serial: "0xabcd"},
	}
	cases := []struct {
		sel  selector
		want []int
	}{
		{selector{Monitor: "DP-2"}, []int{1}},
		{selector{Monitor: "0"}, []int{0}},
		{selector{Monitor: "all"}, []int{0, 1}},
		{selector{Monitor: "DP-1,DP-2"}, []int{0, 1}},
		{selector{Monitor: "dp-2"}, []int{1}},
		{selector{Monitor: "0xABCD"}, []int{1}},
		{selector{Monitor: "0x1234"}, []int{0}},
		{selector{Port: "1-7"}, []int{0}},
		{selector{Device: "/dev/hidraw5"}, []int{1}},
	}
	for _, c := range cases {
		got, err := c.sel.choose(devs)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%+v: got %v, %v", c.sel, got, err)
			continue
		}
		for i := range got {
			if got[i].Index != c.want[i] {
				t.Errorf("%+v: got %v", c.sel, got)
			}
		}
	}
	if _, err := (selector{}).choose(devs); err == nil {
		t.Error("two monitors and no selection should fail")
	}
	if _, err := (selector{Monitor: "HDMI-A-1"}).choose(devs); err == nil {
		t.Error("an unknown name should fail")
	}
	if got, err := (selector{}).choose(devs[:1]); err != nil || len(got) != 1 {
		t.Errorf("one monitor and no selection: %v, %v", got, err)
	}
}

func TestDiffScans(t *testing.T) {
	a := map[string]reading{"e00e": {2, 0}, "e002": {20, 10}, "e068": {1, 13}}
	b := map[string]reading{"e00e": {2, 2}, "e002": {20, 10}}
	got := diffScans(a, b, propsFor("M34WQ"))
	want := []string{"e00e pip-mode: 0 (max 2) -> 2 (max 2)", "e068: 13 (max 1) -> none"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestInformationFormats(t *testing.T) {
	props := propsFor("M34WQ")
	cases := map[string]struct {
		v    int
		want string
	}{
		"mccs-version":       {514, "2.2"},
		"firmware-level":     {1, "0.1"},
		"vertical-frequency": {10050, "100.50"},
		"controller":         {9, "realtek (9)"},
		"subpixel-layout":    {1, "rgb-vertical (1)"},
		"display-technology": {3, "lcd (3)"},
		"new-control-value":  {2, "saved (2)"},
	}
	for name, c := range cases {
		p, ok := lookup(props, name)
		if !ok || p.Access != RO {
			t.Errorf("%s: missing or not read-only", name)
			continue
		}
		if got := formatValue(p, c.v); got != c.want {
			t.Errorf("%s: formatValue(%d) = %q, want %q", name, c.v, got, c.want)
		}
	}
}

func TestBarePrefix(t *testing.T) {
	if _, err := resolve(propsFor("M34WQ"), "0xe0", false); !errors.Is(err, errBarePrefix) {
		t.Errorf("resolve(0xe0) = %v, want errBarePrefix", err)
	}
	if _, err := resolve(propsFor("M34WQ"), "0xe032", false); err != nil {
		t.Errorf("resolve(0xe032): %v", err)
	}
	for _, c := range prefixCodes(0) {
		if c == 0xe0 {
			t.Error("prefixCodes(0) has 0xe0")
		}
	}
	if n := len(prefixCodes(0xe0)); n != 256 {
		t.Errorf("prefixCodes(0xe0) has %d codes, want 256", n)
	}
	p := Property{Name: "0xe0", Code: 0xe0, Access: RW, Max: 0xffff}
	if err := setProperty(nil, nil, p, 1, setOptions{force: true}); !errors.Is(err, errBarePrefix) {
		t.Errorf("setProperty(0xe0) = %v, want errBarePrefix", err)
	}
	if err := (&monitor{}).writeVCP(0xe0, []byte{0, 1}); !errors.Is(err, errBarePrefix) {
		t.Errorf("writeVCP(0xe0) = %v, want errBarePrefix", err)
	}
	if _, _, err := (&monitor{}).readVCP(0xe0); !errors.Is(err, errBarePrefix) {
		t.Errorf("readVCP(0xe0) = %v, want errBarePrefix", err)
	}
}

func TestRefused(t *testing.T) {
	p := rawProperty(propsFor(""), 0xe0d0, false)
	if err := setProperty(nil, nil, p, 1, setOptions{force: true}); err == nil || !strings.Contains(err.Error(), "firmware") {
		t.Errorf("e0 d0 should be refused, got %v", err)
	}
}

func TestKnownCodes(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if got := loadKnownCodes("M34WQ"); got != nil {
		t.Errorf("no list yet: got %v", got)
	}
	addKnownCodes("M34WQ", map[string]reading{"e00e": {}, "e002": {}, "0010": {}})
	addKnownCodes("M34WQ", map[string]reading{"e031": {}})
	got := loadKnownCodes("M34WQ")
	want := []uint16{0xe002, 0xe00e, 0xe031}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v: a second search adds, standard codes are left out", got, want)
		}
	}
	if loadKnownCodes("M28U") != nil {
		t.Error("lists are per model")
	}
	if p := knownCodesPath("A/B"); !strings.HasSuffix(p, "/codes-A_B.json") {
		t.Errorf("unsafe model name gave path %q", p)
	}
}

func TestLearnedProps(t *testing.T) {
	props := propsFor("M34WQ")
	want := map[string]uint16{
		"kvm": 0xe06a, "display-mode": 0x86,
		"red-saturation": 0xe073, "red-hue": 0xe074,
		"green-saturation": 0xe075, "magenta-hue": 0xe07c,
		"yellow-saturation": 0xe07d, "yellow-hue": 0xe07e,
	}
	for name, code := range want {
		p, ok := lookup(props, name)
		if !ok || p.Code != code || p.Access != RW {
			t.Errorf("%s: got %+v, want a writable %#x", name, p, code)
		}
	}
	p, _ := lookup(props, "red-saturation")
	if written(p, 104) != 52 || formatValue(p, 104) != "52 (reads 104)" {
		t.Errorf("saturation scale: written(104) = %d, formatValue(104) = %q", written(p, 104), formatValue(p, 104))
	}
	p, _ = lookup(props, "display-scaling")
	if got := formatValue(p, 5); got != "max-vertical-stretched (5)" {
		t.Errorf("display-scaling: formatValue(5) = %q", got)
	}
}

func TestI2CMessage(t *testing.T) {
	// Sent to an M34WQ's DDC bus on 2026-12-03, and answered.
	got := i2cMessage(getVCPPayload(0xe002))
	want := []byte{0x51, 0x83, 0x01, 0xe0, 0x02, 0x5f}
	if !bytes.Equal(got, want) {
		t.Errorf("get e0 02 over I2C: % x, want % x", got, want)
	}
	got = i2cMessage(setVCPPayload(0xe002, []byte{0, 0x0b}))
	want = []byte{0x51, 0x85, 0x03, 0xe0, 0x02, 0x00, 0x0b}
	cs := byte(0x6e)
	for _, b := range want {
		cs ^= b
	}
	if !bytes.Equal(got, append(want, cs)) {
		t.Errorf("set e0 02 over I2C: % x", got)
	}
}

func TestResolveReadOrWrite(t *testing.T) {
	props := propsFor("M34WQ")
	cases := []struct {
		arg  string
		read bool
		name string
	}{
		{"0xe069", true, "kvm-upstream"},
		{"0xe069", false, "kvm-switch"},
		{"0x60", true, "0x60"},
		{"0x60", false, "input-source"},
		{"0x86", true, "display-scaling"},
		{"kvm-switch", true, "kvm-switch"}, // a name is taken as given
	}
	for _, c := range cases {
		p, err := resolve(props, c.arg, c.read)
		if err != nil || p.Name != c.name {
			t.Errorf("resolve(%s, read %v) = %q, %v; want %q", c.arg, c.read, p.Name, err, c.name)
		}
	}
	if p, _ := resolve(props, "0x60", true); p.Access != RO {
		t.Errorf("a raw read of 0x60 should be read-only, got %v", p.Access)
	}
}

func TestWithI2C(t *testing.T) {
	conns := []connector{
		{Name: "DP-1", Bus: "/dev/i2c-4", Serial: "0x17a4"},
		{Name: "DP-2", Bus: "/dev/i2c-5", Serial: "0x1a7f"},
		{Name: "HDMI-A-1", Bus: "/dev/i2c-6", Serial: "0x1"},
	}
	usb := []deviceInfo{
		{Path: "/dev/hidraw9", Name: "DP-2", Serial: "0x1a7f"},
		{Path: "/dev/hidraw10", Unsure: []string{"HDMI-A-1"}},
	}
	got := withI2C(usb, conns)
	if len(got) != 3 || !got[2].I2C || got[2].Name != "DP-1" || got[2].Path != "/dev/i2c-4" {
		t.Errorf("only DP-1 should be added over I2C: %+v", got)
	}
	only := withI2C(nil, conns)
	if len(only) != 3 {
		t.Errorf("with no control devices, every output: %+v", only)
	}
	if !strings.Contains(only[0].String(), "/dev/i2c-4 over I2C (DP-1, serial 0x17a4)") {
		t.Errorf("String: %s", only[0])
	}
}

// scripted is a channel that answers each Get VCP request with the next of
// its replies, and records writes.
type scripted struct {
	replies [][]byte
	writes  int
}

func (s *scripted) request(code uint16) ([]byte, error) {
	if len(s.replies) == 0 {
		return make([]byte, 12), nil
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}
func (s *scripted) write(code uint16, value []byte) error { s.writes++; return nil }
func (s *scripted) Close() error                          { return nil }

func inputReply(v byte) []byte {
	return []byte{0x6e, 0x88, 0x02, 0x00, 0xe0, 0x2d, 0x00, 0x03, 0x00, v, 0x00}
}

func TestSetWaitsOutAnInputSwitch(t *testing.T) {
	retryPause, settlePoll = time.Millisecond, time.Millisecond
	defer func() { retryPause, settlePoll = 300*time.Millisecond, time.Second }()
	props := propsFor("M34WQ")
	p, _ := lookup(props, "input")
	empty := make([]byte, 12)
	// As over DDC/CI on 2026-12-03, with the old input first: a read for the
	// range check, the old input once more, empty replies while the monitor
	// switches, then the new input.
	ch := &scripted{replies: [][]byte{inputReply(2), inputReply(2), empty, empty, empty, empty, empty, inputReply(0)}}
	m := &monitor{ch: ch, info: deviceInfo{I2C: true}}
	if err := setProperty(m, props, p, 0, setOptions{}); err != nil {
		t.Fatalf("set input hdmi1: %v", err)
	}
	if ch.writes != 1 {
		t.Errorf("wrote %d times; the old value and the empty replies shouldn't cause a second write", ch.writes)
	}
}

func TestSetSettleTimesOut(t *testing.T) {
	retryPause, settlePoll = time.Millisecond, time.Millisecond
	defer func() { retryPause, settlePoll = 300*time.Millisecond, time.Second }()
	props := propsFor("M34WQ")
	p, _ := lookup(props, "input")
	p.Settle = 20 * time.Millisecond
	m := &monitor{ch: &scripted{}, info: deviceInfo{}}
	err := setProperty(m, props, p, 0, setOptions{force: true})
	if err == nil || !strings.Contains(err.Error(), "-via i2c") {
		t.Errorf("no answer through USB should suggest -via i2c, got %v", err)
	}
}

func powerReply(v byte) []byte {
	return []byte{0x6e, 0x88, 0x02, 0x00, 0xd6, 0x00, 0x00, 0x05, 0x00, v, 0x00}
}

func TestPowerModeReadsAs(t *testing.T) {
	retryPause, settlePoll = time.Millisecond, time.Millisecond
	defer func() { retryPause, settlePoll = 300*time.Millisecond, time.Second }()
	props := propsFor("M34WQ")
	p, _ := lookup(props, "power-mode")
	empty := make([]byte, 12)
	cases := []struct {
		name    string
		v       int
		replies [][]byte
	}{
		// As on DP-2 on 2026-12-03: a range read, then the value it reports.
		{"standby reads 2", 4, [][]byte{powerReply(1), powerReply(2)}},
		{"off reads 4", 5, [][]byte{powerReply(1), powerReply(4)}},
		// Waking: the old value, no answer while it starts, then on.
		{"on after off", 1, [][]byte{powerReply(4), powerReply(4), empty, empty, empty, powerReply(1)}},
	}
	for _, c := range cases {
		ch := &scripted{replies: c.replies}
		m := &monitor{ch: ch, info: deviceInfo{I2C: true}}
		if err := setProperty(m, props, p, c.v, setOptions{force: true}); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if ch.writes != 1 {
			t.Errorf("%s: wrote %d times", c.name, ch.writes)
		}
	}
	if got := formatValue(p, 2); got != "standby (2)" {
		t.Errorf("formatValue(2) = %q", got)
	}
}

func TestPowerModeNames(t *testing.T) {
	p, _ := lookup(propsFor("M34WQ"), "power-mode")
	for name, want := range map[string]int{"on": 1, "standby": 4, "off": 5} {
		if got, err := parseValue(p, name); err != nil || got != want {
			t.Errorf("parseValue(%s) = %d, %v; want %d", name, got, err, want)
		}
	}
	for v, want := range map[int]string{1: "on (1)", 2: "standby (2)", 4: "off (4)"} {
		if got := formatValue(p, v); got != want {
			t.Errorf("as read, %d shows as %q, want %q", v, got, want)
		}
	}
	if got := formatWritten(p, 4); got != "standby (4)" {
		t.Errorf("written, 4 shows as %q", got)
	}
	if !readsAsWritten(p, 4, 2) || readsAsWritten(p, 4, 4) {
		t.Error("standby (4) should read as 2, and off's 4 isn't standby")
	}
	// Other models keep MCCS's names.
	q, _ := lookup(propsFor(""), "power-mode")
	if got, _ := parseValue(q, "power-off"); got != 5 {
		t.Errorf("MCCS power-off = %d", got)
	}
}
