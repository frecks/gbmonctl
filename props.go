package main

// The properties gbmonctl knows, grouped like the monitor's on-screen menu.
//
// Sources:
//   - gbmonctl: kelvie/gbmonctl, written for the M32U, and its contributors.
//   - megabyte: rimexe0/megabyte (MIT), from OSD Sidekick, tested on an M28U.
//   - MCCS: the standard VCP codes, listed in the monitor's capabilities.
//   - M34WQ: found by scanning an M34WQ while changing its menu.
//
// What a given model was seen to do is in modelNotes, at the end.

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Access says how a property can be used.
type Access int

const (
	RW      Access = iota // read and write
	RO                    // read only
	WO                    // write only: the monitor stores it but doesn't report it
	Command               // write only, and an action rather than a stored value
)

func (a Access) String() string {
	return [...]string{"rw", "read", "write", "command"}[a]
}

// Format says how a value is written and shown.
type Format int

const (
	Number     Format = iota
	Pair              // two bytes, written "hi,lo"
	Time              // two bytes, minutes and seconds, written "mm:ss"
	Hex               // a number best read in hexadecimal, such as a firmware version
	Text              // a string, read only
	Dash              // a signed number sent as 4 bytes, for the Dashboard
	Hundredths        // a number in hundredths, shown as 100.50
	Version           // two bytes, major and minor, shown as 2.2
)

// Status says how much is known about a property on one model.
type Status int

const (
	Untested Status = iota // named by a source, not checked on this model
	Answers                // the model answers to the code, with a plausible range
	Tested                 // written on this model, and the effect seen or read back
)

func (s Status) String() string {
	return [...]string{"untested", "answers", "tested"}[s]
}

// Need is a precondition: another property must (or must not) have one of
// some values for this one to work.
type Need struct {
	Prop   string
	Values []int
	Not    bool
	Why    string
}

type Property struct {
	Name    string
	Aliases []string
	Code    uint16
	Group   string
	Desc    string
	Access  Access
	Format  Format
	Min     int
	Max     int      // 0 means use the maximum the monitor reports
	Values  []string // labels for 0, 1, 2 ...; "" for a value without a label
	Scale   int      // the monitor reports (the written value + Offset) times Scale
	Offset  int
	// ReadUnit labels the value as read, shown after the written one, such
	// as " s". Without one, a scaled value is shown as "50 (reads 100)".
	ReadUnit string
	Settle   time.Duration // after a write, the monitor doesn't answer for up to this long
	// ReadsAs maps a value written to the different value the monitor then
	// reports, such as an M34WQ reading 2 after power-mode 4. From the model's
	// notes.
	ReadsAs map[int]int
	// ReadValues labels values as the monitor reports them, when they
	// differ from the values written, as with ReadsAs. Nil means Values.
	ReadValues []string
	Needs      []Need
	Hazard     string // why a write needs -force; empty if it doesn't
	Source     string
	// NoMax says that the maximum the monitor reports means nothing, so show
	// leaves it out.
	NoMax bool
	// Status and Note come from modelNotes for the detected model.
	Status Status
	Note   string
}

// Restorable says whether dump saves the property and restore writes it.
func (p Property) Restorable() bool {
	return p.Access == RW && p.Hazard == "" && p.Format != Text
}

var onOff = []string{"off", "on"}
var inputs = []string{"hdmi1", "hdmi2", "dp", "type-c"}

var pipOn = Need{Prop: "pip-mode", Values: []int{0}, Not: true, Why: "only while PIP or PbP is on"}
var pipOnly = Need{Prop: "pip-mode", Values: []int{1}, Why: "only in PIP mode"}

// e0 40 to 48 are the Dashboard's items, according to megabyte, which reads
// them as 0 or 1. On an M34WQ, each reads a different power of 2, from 256 for
// 40 to 128 for 48, and 41 took a write of 0 and then 1. Until that's
// understood they're left out, but can be used by number.
//
// Codes on M34WQ with no known meaning yet: e0 68, 6e, 70, 71, and 72. e0 68
// may be a bit mask of connected cables, with 8 for the Type-C upstream: on two
// monitors, it read 13 whenever the Type-C cable was connected, and 5 without.
// learn on 2026-12-03 found none of them following a menu setting: Input
// Auto Switch, Auto Power Off, Standby Charge, Resolution Notice, Type-C
// Compatibility, Mute, RGB Range, Overscan, DCR, and Display Alignment changed
// none of the codes that answer. No way to read them has been found yet.

var baseProps = []Property{
	// KVM
	{Name: "kvm-switch", Code: 0xe069, Group: "KVM", Access: Command, Min: 1, Max: 1, Values: []string{"", "switch"},
		Desc: "Writing 1 presses the KVM button: the monitor switches to the input that the KVM Wizard pairs with the other upstream, and USB follows. 0 does nothing. If that input has no signal, the monitor goes back by itself", Source: "gbmonctl"},
	{Name: "kvm-upstream", Code: 0xe069, Group: "KVM", Access: RO, Values: []string{"usb-b", "type-c"},
		Desc: "The upstream that the monitor's KVM gives USB to. It can disagree with the cable that has USB after a KVM Wizard change, until the next switch. Same code as kvm-switch", Source: "M34WQ"},
	{Name: "kvm", Code: 0xe06a, Group: "KVM", Access: RW, Values: onOff,
		Desc: "The KVM button function, on or off, as in the menu", Source: "gbmonctl"},
	{Name: "kvm-usb-b-input", Code: 0xe06b, Group: "KVM", Access: RW, Values: inputs,
		Desc: "KVM Wizard: the video input paired with the USB-B upstream", Source: "megabyte"},
	{Name: "kvm-type-c-input", Code: 0xe06c, Group: "KVM", Access: RW, Values: inputs,
		Desc: "KVM Wizard: the video input paired with the Type-C upstream", Source: "megabyte"},

	// Game Assist
	{Name: "timer", Code: 0xe023, Group: "Game Assist", Access: RW, Values: []string{"off", "up", "down"},
		Desc: "Gaming timer: off, count up, or count down", Source: "gbmonctl"},
	{Name: "timer-set", Code: 0xe026, Group: "Game Assist", Access: WO, Format: Time, Max: 0x633c,
		Desc: "The countdown's starting time, mm:ss", Source: "gbmonctl"},
	{Name: "timer-pause", Code: 0xe027, Group: "Game Assist", Access: RW, Values: []string{"paused", "running"},
		Desc: "Pauses or resumes the timer", Source: "gbmonctl"},
	{Name: "timer-value", Code: 0xe025, Group: "Game Assist", Access: RO,
		Desc: "The timer's current value", Source: "megabyte"},
	{Name: "counter", Code: 0xe028, Group: "Game Assist", Access: RW, Values: onOff,
		Desc: "Shows the gaming counter", Source: "gbmonctl"},
	{Name: "count", Code: 0xe02a, Group: "Game Assist", Access: WO, Max: 99,
		Desc: "Sets the counter. Read it with counter-value", Source: "gbmonctl"},
	{Name: "counter-value", Code: 0xe029, Group: "Game Assist", Access: RO,
		Desc: "The counter's current value", Source: "megabyte"},
	{Name: "refresh", Aliases: []string{"refresh-rate"}, Code: 0xe022, Group: "Game Assist", Access: RW, Values: onOff,
		Desc: "Shows the refresh rate on screen", Source: "gbmonctl"},
	{Name: "timer-location", Aliases: []string{"info-location"}, Code: 0xe02b, Group: "Game Assist", Access: RW, Format: Pair,
		Desc: "Where the timer, counter, and refresh rate appear: x,y with x 0 left or 1 right and y 0 top, 1 centre, or 2 bottom", Source: "gbmonctl"},
	{Name: "crosshair", Code: 0xe037, Group: "Game Assist", Access: RW, Max: 4,
		Desc: "0 is off, 1 to 4 choose a crosshair", Source: "gbmonctl"},

	// Dashboard
	{Name: "dashboard", Code: 0xe018, Group: "Dashboard", Access: RW, Values: onOff,
		Desc: "Shows the Dashboard, which displays values that the computer sends", Source: "megabyte"},
	{Name: "dashboard-location", Code: 0xe019, Group: "Dashboard", Access: RW, Max: 1,
		Desc: "Where the Dashboard appears", Source: "megabyte"},
	{Name: "dash-cpu-temp", Code: 0xe01a, Group: "Dashboard", Access: WO, Format: Dash, Desc: "CPU temperature to show", Source: "megabyte"},
	{Name: "dash-cpu-freq", Code: 0xe01b, Group: "Dashboard", Access: WO, Format: Dash, Desc: "CPU frequency to show", Source: "megabyte"},
	{Name: "dash-cpu-fan", Code: 0xe01c, Group: "Dashboard", Access: WO, Format: Dash, Desc: "CPU fan speed to show", Source: "megabyte"},
	{Name: "dash-cpu-usage", Code: 0xe01d, Group: "Dashboard", Access: WO, Format: Dash, Desc: "CPU use to show", Source: "megabyte"},
	{Name: "dash-gpu-temp", Code: 0xe01e, Group: "Dashboard", Access: WO, Format: Dash, Desc: "GPU temperature to show", Source: "megabyte"},
	{Name: "dash-gpu-freq", Code: 0xe01f, Group: "Dashboard", Access: WO, Format: Dash, Desc: "GPU frequency to show", Source: "megabyte"},
	{Name: "dash-gpu-fan", Code: 0xe020, Group: "Dashboard", Access: WO, Format: Dash, Desc: "GPU fan speed to show", Source: "megabyte"},
	{Name: "dash-gpu-usage", Code: 0xe021, Group: "Dashboard", Access: WO, Format: Dash, Desc: "GPU use to show", Source: "megabyte"},
	{Name: "dash-mouse-dpi", Code: 0xe04a, Group: "Dashboard", Access: WO, Max: 0xffff, Desc: "Mouse DPI to show", Source: "megabyte"},

	// Gaming
	{Name: "aim-stabilizer", Code: 0xe00a, Group: "Gaming", Access: RW, Values: onOff,
		Needs: []Need{{Prop: "freesync", Values: []int{0}, Why: "only while FreeSync is off"}},
		Desc:  "Aim Stabilizer Sync: reduces motion blur", Source: "megabyte"},
	{Name: "black-equalizer", Code: 0xe002, Group: "Gaming", Access: RW, Max: 20,
		Desc: "Brightens dark areas", Source: "megabyte"},
	{Name: "super-resolution", Code: 0xe00d, Group: "Gaming", Access: RW,
		Desc: "Sharpens low-resolution images. 0 is off", Source: "megabyte"},
	{Name: "overdrive", Code: 0xe009, Group: "Gaming", Access: RW,
		Desc: "Response time. 0 is off; the other levels depend on the model", Source: "megabyte"},
	{Name: "freesync", Code: 0xe00c, Group: "Gaming", Access: RW, Values: onOff,
		Desc: "AMD FreeSync. Turning it on turns Aim Stabilizer off", Source: "megabyte"},

	// Picture
	{Name: "picture-mode", Code: 0xe02c, Group: "Picture", Access: RW,
		Desc: "Picture mode, such as Standard, FPS, or Custom 1. The numbering depends on the model", Source: "megabyte"},
	{Name: "brightness", Code: 0x10, Group: "Picture", Access: RW, Max: 100, Source: "MCCS"},
	{Name: "contrast", Code: 0x12, Group: "Picture", Access: RW, Max: 100, Source: "MCCS"},
	{Name: "sharpness", Code: 0x87, Group: "Picture", Access: RW, Max: 10, Source: "MCCS"},
	{Name: "gamma", Code: 0xe007, Group: "Picture", Access: RW, Values: []string{"off"},
		Desc: "Gamma: off, or 1 to 5", Source: "megabyte"},
	{Name: "colour-mode", Aliases: []string{"color-temperature", "colour-temperature"}, Code: 0xe003, Group: "Picture", Access: RW,
		Values: []string{"cool", "normal", "warm", "user"},
		Desc:   "Colour temperature. user uses rgb-red, rgb-green, and rgb-blue", Source: "gbmonctl"},
	{Name: "rgb-red", Code: 0xe004, Group: "Picture", Access: RW, Max: 100,
		Needs: []Need{{Prop: "colour-mode", Values: []int{3}, Why: "only while colour-mode is user"}}, Source: "gbmonctl"},
	{Name: "rgb-green", Code: 0xe005, Group: "Picture", Access: RW, Max: 100,
		Needs: []Need{{Prop: "colour-mode", Values: []int{3}, Why: "only while colour-mode is user"}}, Source: "gbmonctl"},
	{Name: "rgb-blue", Code: 0xe006, Group: "Picture", Access: RW, Max: 100,
		Needs: []Need{{Prop: "colour-mode", Values: []int{3}, Why: "only while colour-mode is user"}}, Source: "gbmonctl"},
	{Name: "colour-vibrance", Aliases: []string{"color-vibrance"}, Code: 0xe008, Group: "Picture", Access: RW, Max: 20, Source: "megabyte"},
	{Name: "red-saturation", Code: 0xe073, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: R-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "red-hue", Code: 0xe074, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: R-Hue", Source: "gbmonctl"},
	{Name: "green-saturation", Code: 0xe075, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: G-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "green-hue", Code: 0xe076, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: G-Hue", Source: "gbmonctl"},
	{Name: "blue-saturation", Code: 0xe077, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: B-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "blue-hue", Code: 0xe078, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: B-Hue", Source: "gbmonctl"},
	{Name: "cyan-saturation", Code: 0xe079, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: C-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "cyan-hue", Code: 0xe07a, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: C-Hue", Source: "gbmonctl"},
	{Name: "magenta-saturation", Code: 0xe07b, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: M-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "magenta-hue", Code: 0xe07c, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: M-Hue", Source: "gbmonctl"},
	{Name: "yellow-saturation", Code: 0xe07d, Group: "Picture", Access: RW, Max: 100, Scale: 2,
		Desc: "6 axis Color: Y-Saturation, 0 to 100 as in the menu. Reads back doubled", Source: "gbmonctl"},
	{Name: "yellow-hue", Code: 0xe07e, Group: "Picture", Access: RW, Max: 100,
		Desc: "6 axis Color: Y-Hue", Source: "gbmonctl"},
	{Name: "low-blue-light", Code: 0xe00b, Group: "Picture", Access: RW, Max: 10,
		Desc: "Blue light reduction. 0 means no reduction", Source: "gbmonctl"},
	{Name: "reset-picture", Code: 0xe04c, Group: "Picture", Access: Command, Min: 1, Max: 1,
		Hazard: "it resets every setting of the current picture mode", Desc: "Resets the current picture mode", Source: "megabyte"},
	{Name: "hdr", Code: 0xe053, Group: "Picture", Access: RO, Desc: "HDR state", Source: "megabyte"},

	// Display
	{Name: "input", Code: 0xe02d, Group: "Display", Access: RW, Values: inputs, Settle: 8 * time.Second,
		Desc: "The video input in the main picture. Unlike input-source, it can be read", Source: "megabyte"},
	{Name: "input-source", Code: 0x60, Group: "Display", Access: Command, Max: 0xff,
		Desc: "Standard input select: 0x0f DisplayPort, 0x11 HDMI 1, 0x12 HDMI 2, 0x1b Type-C. USB follows the KVM Wizard pairing. Doesn't read back reliably", Source: "MCCS"},

	// PIP/PBP
	{Name: "pip-mode", Code: 0xe00e, Group: "PIP/PBP", Access: RW, Values: []string{"off", "pip", "pbp"}, Settle: 8 * time.Second, Source: "megabyte"},
	{Name: "pip-source", Code: 0xe00f, Group: "PIP/PBP", Access: RW, Values: inputs, Needs: []Need{pipOn},
		Desc: "The input in the PIP window or the right PbP half", Source: "megabyte"},
	{Name: "pip-size", Code: 0xe014, Group: "PIP/PBP", Access: RW, Needs: []Need{pipOnly}, Source: "megabyte"},
	{Name: "pip-location", Code: 0xe015, Group: "PIP/PBP", Access: RW, Needs: []Need{pipOnly}, Source: "megabyte"},
	{Name: "display-switch", Code: 0xe010, Group: "PIP/PBP", Access: Command, Min: 1, Max: 1, Needs: []Need{pipOn},
		Desc: "Swaps the two pictures", Source: "megabyte"},
	{Name: "audio-switch", Code: 0xe013, Group: "PIP/PBP", Access: Command, Min: 1, Max: 1, Needs: []Need{pipOn},
		Desc: "Swaps which picture's sound plays", Source: "megabyte"},
	{Name: "audio-source", Code: 0xe02e, Group: "PIP/PBP", Access: RW, Values: []string{"main", "pip", "auto"},
		Desc: "Which picture's sound plays", Source: "megabyte"},

	// System
	{Name: "volume", Code: 0x62, Group: "System", Access: RW, Max: 100, Source: "gbmonctl"},
	{Name: "osd-transparency", Code: 0xe02f, Group: "System", Access: RW, Source: "megabyte"},
	{Name: "osd-time", Code: 0xe030, Group: "System", Access: RW, Scale: 5, Offset: 1, ReadUnit: " s",
		Desc: "How long the menu stays: 0 to 5 for 5 to 30 seconds. Reads back in seconds", Source: "megabyte"},
	{Name: "osd-language", Code: 0xcc, Group: "System", Access: RW, Format: Hex,
		Desc: "MCCS language code: 0x01 Chinese (traditional), 0x02 English, 0x03 French, 0x04 German, 0x06 Japanese, 0x0a Spanish, 0x0d Chinese (simplified)", Source: "MCCS"},
	{Name: "led", Code: 0xe031, Group: "System", Access: RW, Values: []string{"on", "off", "standby"},
		Desc: "Power LED: always on, always off, or on only in standby", Source: "megabyte"},
	{Name: "quick-switch-up", Code: 0xe032, Group: "System", Access: RW, Values: quickSwitch, Source: "megabyte"},
	{Name: "quick-switch-down", Code: 0xe033, Group: "System", Access: RW, Values: quickSwitch, Source: "megabyte"},
	{Name: "quick-switch-right", Code: 0xe034, Group: "System", Access: RW, Values: quickSwitch, Source: "megabyte"},
	{Name: "quick-switch-left", Code: 0xe035, Group: "System", Access: RW, Values: quickSwitch, Source: "megabyte"},
	{Name: "osd-lock", Code: 0xca, Group: "System", Access: RW, Hazard: "it can lock the monitor's buttons",
		Desc: "MCCS OSD and button control", Source: "MCCS"},
	{Name: "power-mode", Code: 0xd6, Group: "System", Access: RW, Hazard: "it can turn the monitor off",
		Values: []string{"", "on", "standby", "suspend", "off", "power-off"}, Settle: 20 * time.Second,
		Desc: "MCCS power mode: on, standby, suspend, off (sleep), or power-off (as the power button). Models can name them differently", Source: "MCCS"},
	{Name: "factory-reset", Code: 0x04, Group: "System", Access: Command, Min: 1, Max: 1,
		Hazard: "it resets every setting, including the KVM pairing", Source: "MCCS"},
	{Name: "reset-colour", Code: 0x08, Group: "System", Access: Command, Min: 1, Max: 1,
		Hazard: "it resets the colour settings", Source: "MCCS"},

	// Standard colour controls, as the monitor's capabilities list them.
	{Name: "colour-preset", Code: 0x14, Group: "Colour (MCCS)", Access: RW, Format: Hex,
		Desc: "MCCS colour preset: 0x01 sRGB, 0x02 native, 0x04 5000 K, 0x05 6500 K, 0x06 7500 K, 0x08 9300 K, 0x0b user 1", Source: "MCCS"},
	{Name: "gain-red", Code: 0x16, Group: "Colour (MCCS)", Access: RW, Source: "MCCS"},
	{Name: "gain-green", Code: 0x18, Group: "Colour (MCCS)", Access: RW, Source: "MCCS"},
	{Name: "gain-blue", Code: 0x1a, Group: "Colour (MCCS)", Access: RW, Source: "MCCS"},

	// Joystick
	{Name: "press-center", Code: 0xe05f, Group: "Joystick", Access: Command, Min: 1, Max: 1,
		Hazard: "it presses the joystick; centre then down is power off", Source: "megabyte"},
	{Name: "press-up", Code: 0xe060, Group: "Joystick", Access: Command, Min: 1, Max: 1, Hazard: "it presses the joystick", Source: "megabyte"},
	{Name: "press-down", Code: 0xe061, Group: "Joystick", Access: Command, Min: 1, Max: 1, Hazard: "it presses the joystick; centre then down is power off", Source: "megabyte"},
	{Name: "press-right", Code: 0xe062, Group: "Joystick", Access: Command, Min: 1, Max: 1, Hazard: "it presses the joystick", Source: "megabyte"},
	{Name: "press-left", Code: 0xe063, Group: "Joystick", Access: Command, Min: 1, Max: 1, Hazard: "it presses the joystick", Source: "megabyte"},

	// Information
	{Name: "model", Code: 0xe05e, Group: "Information", Access: RO, Format: Text, Source: "megabyte"},
	{Name: "firmware", Code: 0xe038, Group: "Information", Access: RO, Format: Hex, Source: "megabyte"},

	// Information (MCCS): standard codes that report on the monitor.
	{Name: "new-control-value", Code: 0x02, Group: "Information (MCCS)", Access: RO, NoMax: true, Values: []string{"", "none", "saved"},
		Desc: "Whether a setting was changed on the monitor since a computer cleared the flag", Source: "MCCS"},
	{Name: "colour-temp-step", Code: 0x0b, Group: "Information (MCCS)", Access: RO, NoMax: true,
		Desc: "The step of the colour temperature setting, 0x0c, in kelvins", Source: "MCCS"},
	{Name: "active-control", Code: 0x52, Group: "Information (MCCS)", Access: RO, NoMax: true, Format: Hex,
		Desc: "The code of the last setting changed on the monitor, or 0", Source: "MCCS"},
	{Name: "display-scaling", Aliases: []string{"display-mode"}, Code: 0x86, Group: "Gaming", Access: RW, NoMax: true,
		Values: []string{"", "none", "max", "max-vertical", "max-horizontal", "max-vertical-stretched", "max-horizontal-stretched", "linear-horizontal", "linear", "squeeze", "non-linear"},
		Desc:   "How the picture is scaled to the panel", Source: "MCCS"},
	{Name: "horizontal-frequency", Code: 0xac, Group: "Information (MCCS)", Access: RO,
		Desc: "The line rate of the input signal. MCCS packs it into three bytes", Source: "MCCS"},
	{Name: "vertical-frequency", Code: 0xae, Group: "Information (MCCS)", Access: RO, NoMax: true, Format: Hundredths,
		Desc: "The refresh rate of the input signal, in Hz", Source: "MCCS"},
	{Name: "subpixel-layout", Code: 0xb2, Group: "Information (MCCS)", Access: RO, NoMax: true,
		Values: []string{"undefined", "rgb-vertical", "rgb-horizontal", "bgr-vertical", "bgr-horizontal", "quad-red-top-left", "quad-red-bottom-left", "delta", "mosaic"},
		Source: "MCCS"},
	{Name: "display-technology", Code: 0xb6, Group: "Information (MCCS)", Access: RO, NoMax: true,
		Values: []string{"", "crt-shadow-mask", "crt-aperture-grill", "lcd", "lcos", "plasma", "oled", "el", "mems"},
		Source: "MCCS"},
	{Name: "controller", Code: 0xc8, Group: "Information (MCCS)", Access: RO, NoMax: true,
		Values: []string{"", "", "", "", "", "", "", "", "", "realtek"},
		Desc:   "The maker of the display controller, by its MCCS number", Source: "MCCS"},
	{Name: "firmware-level", Code: 0xc9, Group: "Information (MCCS)", Access: RO, NoMax: true, Format: Version, Source: "MCCS"},
	{Name: "mccs-version", Code: 0xdf, Group: "Information (MCCS)", Access: RO, NoMax: true, Format: Version,
		Desc: "The version of the MCCS standard the monitor follows", Source: "MCCS"},
}

// quickSwitch is the order of the functions in the Quick Switch menu.
var quickSwitch = []string{"aim-stabilizer", "black-equalizer", "low-blue-light", "volume", "input", "contrast", "brightness", "picture-mode"}

// refused are codes gbmonctl never writes, even by number.
var refused = map[uint16]string{
	0xe0d0: "firmware flashing",
}

// modelNote records what a property was seen to do on one model.
type modelNote struct {
	Status     Status
	Max        int         // overrides Max, when the model's range differs
	Values     []string    // overrides Values
	NoReadBack bool        // the model takes writes, but always reports the same value
	ReadsAs    map[int]int // see Property.ReadsAs
	ReadValues []string    // see Property.ReadValues
	Note       string
}

// modelNotes are per model, keyed by the model name the monitor reports in
// e0 5e. An M34WQ was scanned on 2026-12-02: 68 sub-addresses of e0 answer.
var modelNotes = map[string]map[string]modelNote{
	"M34WQ": {
		"kvm-switch":         {Status: Tested, Note: "with live pictures on both paired inputs, 1 switched the picture and USB both ways, four times, with USB on the other cable within 2 s, and 0 did nothing. With both upstreams paired with one input, 1 did nothing. With no signal on the new input, the monitor went back after about 8 s"},
		"kvm-upstream":       {Status: Tested, Note: "matched the cable in every steady state, and can lag an input switch by a second. With no signal on one input, after KVM Wizard changes, it read Type-C for over a minute while USB stayed on USB-B"},
		"kvm":                {Status: Tested, Note: "turning KVM off in the menu read 0; writing 1 read back 1. With KVM off, USB stayed on the USB-B cable"},
		"kvm-usb-b-input":    {Status: Tested, Note: "written dp and back to hdmi1"},
		"kvm-type-c-input":   {Status: Answers, Note: "matched the KVM Wizard setting"},
		"timer":              {Status: Answers},
		"timer-pause":        {Status: Answers},
		"timer-value":        {Status: Answers, Note: "reports a maximum of 9960, perhaps minutes*100+seconds"},
		"counter":            {Status: Answers},
		"counter-value":      {Status: Answers, Note: "maximum 100"},
		"refresh":            {Status: Tested},
		"timer-location":     {Status: Answers, NoReadBack: true, Note: "always reads 0,1 with a maximum of 0,18, even after writes and with the overlay on; whether writes move it isn't known"},
		"crosshair":          {Status: Answers},
		"dashboard":          {Status: Answers},
		"dashboard-location": {Status: Answers},
		"aim-stabilizer":     {Status: Answers},
		"black-equalizer":    {Status: Tested, Note: "matches the menu; menu 10 to 11 read 11, and writing 10 read back 10"},
		"super-resolution":   {Status: Answers, Note: "0 to 4"},
		"overdrive":          {Status: Answers, Note: "0 to 4"},
		"freesync":           {Status: Answers},
		"picture-mode":       {Status: Answers, Note: "0 to 9; the menu has Standard, FPS, RTS/RPG, Movie, Reader, sRGB, and Custom 1 to 3"},
		"brightness":         {Status: Answers},
		"contrast":           {Status: Answers},
		"sharpness":          {Status: Answers},
		"gamma":              {Status: Answers, Note: "matches the menu"},
		"colour-mode":        {Status: Answers, Max: 4, Values: []string{"cool", "normal", "warm", "user", ""}, Note: "has a fifth value, 4, not yet named"},
		"rgb-red":            {Status: Answers},
		"rgb-green":          {Status: Answers},
		"rgb-blue":           {Status: Answers},
		"colour-vibrance":    {Status: Answers},
		"low-blue-light":     {Status: Answers},
		"hdr":                {Status: Answers, Note: "maximum 4"},
		"input":              {Status: Tested, Note: "writing hdmi1 and dp switched the input, and USB followed the KVM Wizard pairing. It follows input-source switches and display-switch swaps"},
		"input-source":       {Status: Tested, Note: "0x0f and 0x11 switch the input, and USB follows the KVM Wizard pairing within 4 s. Reads 0x0f whatever the input; read input instead"},
		"pip-mode":           {Status: Tested, Note: "the output reconnects, and the monitor doesn't answer for a few seconds"},
		"pip-source":         {Status: Answers, Note: "reports a maximum of 2, but uses megabyte's numbering: it read dp (2) when display-switch put DisplayPort in the second picture. Writing it wasn't tested"},
		"pip-size":           {Status: Tested, Note: "0 to 2"},
		"pip-location":       {Status: Tested, Note: "0 to 3"},
		"display-switch":     {Status: Tested, Note: "swapped DisplayPort and HDMI 1 in PbP; input and pip-source follow"},
		"audio-source":       {Status: Answers},
		"osd-transparency":   {Status: Tested, Note: "0 to 5"},
		"osd-time":           {Status: Tested},
		"led":                {Status: Tested},
		"volume":             {Status: Answers},
		"osd-language":       {Status: Answers},
		"osd-lock":           {Status: Answers, Note: "reads 1 or 2, and flipped between them after most System-menu changes (Input Auto Switch, Auto Power Off, Standby Charge, LED Indicator, Mute, Type-C Compatibility), not after Resolution Notice or changes in other menus. What it holds is unclear"},
		"power-mode": {Status: Tested,
			Values:     []string{"", "on", "", "", "standby", "off"},
			ReadsAs:    map[int]int{4: 2, 5: 4},
			ReadValues: []string{"", "on", "standby", "", "off"},
			Note:       "lists 1, 4, and 5 (MCCS on, off, and power-off), named here for what they do. On DP-2 over I2C on 2026-12-03: standby (4) slept, read 2, and woke quickly with on; off (5) turned the monitor off like its power button, read 4, and took longer to start with on. The monitor answered over I2C in both. 2 and 3 changed nothing and read on"},
		"colour-preset":        {Status: Answers, Note: "read 0x6, 7500 K, while colour-mode was normal"},
		"gain-red":             {Status: Answers, Note: "reads 120 to 128 with a maximum of 100, so the range is unclear"},
		"gain-green":           {Status: Answers, Note: "reads 120 to 128 with a maximum of 100, so the range is unclear"},
		"gain-blue":            {Status: Answers, Note: "reads 120 to 128 with a maximum of 100, so the range is unclear"},
		"quick-switch-up":      {Status: Answers, Note: "matched the default, black-equalizer"},
		"quick-switch-down":    {Status: Answers, Note: "matched the default, picture-mode"},
		"quick-switch-right":   {Status: Answers},
		"quick-switch-left":    {Status: Answers, Note: "matched the default, volume"},
		"model":                {Status: Tested},
		"new-control-value":    {Status: Tested, Note: "read 1 and 2, as ddcutil does over DisplayPort"},
		"colour-temp-step":     {Status: Tested, Note: "100 K, as ddcutil reads it"},
		"active-control":       {Status: Answers, Note: "read 0 in a scan and 0x64 later through USB, and 2 over DisplayPort; what it reports on the M34WQ isn't clear"},
		"display-scaling":      {Status: Tested, Note: "Gaming > Display Mode: Full reads max (2), Aspect reads max-vertical-stretched (5); writing 2 set Full. ddcutil agrees. The maximum reads 0"},
		"red-saturation":       {Status: Tested, Note: "menu 50 to 52 read 100 to 104; writing 50 read back 100"},
		"red-hue":              {Status: Tested, Note: "menu 50 to 52 read 50 to 52; writing 50 read back 50"},
		"green-saturation":     {Status: Answers, Note: "reads 100 (menu 50); codes follow the menu's order R, G, B, C, M, Y"},
		"green-hue":            {Status: Answers, Note: "reads 50"},
		"blue-saturation":      {Status: Answers, Note: "reads 100 (menu 50)"},
		"blue-hue":             {Status: Answers, Note: "reads 50"},
		"cyan-saturation":      {Status: Answers, Note: "reads 100 (menu 50)"},
		"cyan-hue":             {Status: Answers, Note: "reads 50"},
		"magenta-saturation":   {Status: Answers, Note: "reads 100 (menu 50)"},
		"magenta-hue":          {Status: Answers, Note: "reads 50"},
		"yellow-saturation":    {Status: Answers, Note: "reads 100 (menu 50)"},
		"yellow-hue":           {Status: Tested, Note: "menu 50 to 52 read 50 to 52; writing 50 read back 50"},
		"horizontal-frequency": {Status: Answers, Note: "reads 2 with a maximum of 34464, at a 151 kHz line rate. As one 24-bit number, 2<<16|34464, that's 165.5 kHz, so how to read it isn't known; ddcutil shows 2 Hz"},
		"vertical-frequency":   {Status: Tested, Note: "read 100.50 in a 99.98 Hz mode, as ddcutil does"},
		"subpixel-layout":      {Status: Tested, Note: "rgb-vertical"},
		"display-technology":   {Status: Tested, Note: "lcd"},
		"controller":           {Status: Tested, Note: "realtek, as ddcutil reads it"},
		"firmware-level":       {Status: Tested, Note: "0.1, as ddcutil reads it"},
		"mccs-version":         {Status: Tested, Note: "2.2, as in the capabilities string over DisplayPort"},
		"firmware":             {Status: Answers},
	},
}

// propsFor returns the property table, with the notes for model applied.
func propsFor(model string) []Property {
	notes := modelNotes[model]
	out := make([]Property, len(baseProps))
	for i, p := range baseProps {
		if n, ok := notes[p.Name]; ok {
			p.Status = n.Status
			p.Note = n.Note
			if n.Max != 0 {
				p.Max = n.Max
			}
			if n.Values != nil {
				p.Values = n.Values
			}
			if n.ReadsAs != nil {
				p.ReadsAs = n.ReadsAs
			}
			if n.ReadValues != nil {
				p.ReadValues = n.ReadValues
			}
			if n.NoReadBack && p.Access == RW {
				p.Access = WO
			}
		}
		out[i] = p
	}
	return out
}

// lookup finds a property by name or alias.
func lookup(props []Property, name string) (Property, bool) {
	name = strings.ToLower(name)
	for _, p := range props {
		if p.Name == name {
			return p, true
		}
		for _, a := range p.Aliases {
			if a == name {
				return p, true
			}
		}
	}
	return Property{}, false
}

// rawProperty is a property for a code given by number, such as 0xe068.
// rawProperty returns the property with code that can be read, if read is
// true, or written, or else the first with code. A code shared by a command
// and a reading, such as 0xe069, is read by its reading. A code with no
// property is used raw, and so is a code read whose properties can't be read,
// such as 0x60.
func rawProperty(props []Property, code uint16, read bool) Property {
	var first *Property
	for i, p := range props {
		if p.Code != code {
			continue
		}
		if read && (p.Access == RO || p.Access == RW) || !read && p.Access != RO {
			return p
		}
		if first == nil {
			first = &props[i]
		}
	}
	raw := Property{Name: fmt.Sprintf("%#x", code), Code: code, Access: RW, Max: 0xffff}
	if read {
		raw.Access = RO
		return raw
	}
	if first != nil {
		return *first
	}
	return raw
}

// groups returns the groups in table order.
func groups(props []Property) []string {
	seen := map[string]int{}
	for i, p := range props {
		if _, ok := seen[p.Group]; !ok {
			seen[p.Group] = i
		}
	}
	gs := make([]string, 0, len(seen))
	for g := range seen {
		gs = append(gs, g)
	}
	sort.Slice(gs, func(i, j int) bool { return seen[gs[i]] < seen[gs[j]] })
	return gs
}
