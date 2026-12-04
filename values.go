package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseValue turns a value as typed into the number to write: a label, such
// as "pbp", "x,y" for a Pair, "mm:ss" for a Time, or a number in decimal or
// 0x-prefixed hexadecimal.
func parseValue(p Property, s string) (int, error) {
	ls := strings.ToLower(s)
	for i, label := range p.Values {
		if label != "" && label == ls {
			return i, nil
		}
	}
	sep := map[Format]string{Pair: ",", Time: ":"}[p.Format]
	if sep != "" && strings.Contains(s, sep) {
		parts := strings.SplitN(s, sep, 2)
		hi, err1 := strconv.ParseUint(strings.TrimSpace(parts[0]), 0, 8)
		lo, err2 := strconv.ParseUint(strings.TrimSpace(parts[1]), 0, 8)
		if err1 != nil || err2 != nil {
			return 0, fmt.Errorf("%s: %q isn't two numbers from 0 to 255 separated by %q", p.Name, s, sep)
		}
		return int(hi<<8 | lo), nil
	}
	n, err := strconv.ParseInt(s, 0, 32)
	if err != nil {
		if len(p.Values) > 0 {
			return 0, fmt.Errorf("%s: %q isn't a number or one of: %s", p.Name, s, strings.Join(labels(p), ", "))
		}
		return 0, fmt.Errorf("%s: %q isn't a number", p.Name, s)
	}
	return int(n), nil
}

func labels(p Property) []string {
	var out []string
	for _, l := range p.Values {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// encodeValue is the value's bytes in a Set VCP message.
func encodeValue(p Property, v int) []byte {
	if p.Format == Dash {
		// Four bytes: v/10000, v%10000/100, v%100, and 1 if v is negative.
		neg := byte(0)
		if v < 0 {
			neg, v = 1, -v
		}
		return []byte{byte(v / 10000), byte(v % 10000 / 100), byte(v % 100), neg}
	}
	return binary.BigEndian.AppendUint16(nil, uint16(v))
}

// formatValue shows a value as read.
func formatValue(p Property, v int) string {
	labels := p.Values
	if p.ReadValues != nil {
		labels = p.ReadValues
	}
	return formatLabelled(p, v, labels)
}

// formatLabelled shows a value with labels.
func formatLabelled(p Property, v int, labels []string) string {
	switch p.Format {
	case Pair:
		return fmt.Sprintf("%d,%d", v>>8, v&0xff)
	case Time:
		return fmt.Sprintf("%d:%02d", v>>8, v&0xff)
	case Hex:
		return fmt.Sprintf("%#x", v)
	case Hundredths:
		return fmt.Sprintf("%d.%02d", v/100, v%100)
	case Version:
		return fmt.Sprintf("%d.%d", v>>8, v&0xff)
	}
	if p.Scale > 0 {
		if p.ReadUnit == "" {
			return fmt.Sprintf("%d (reads %d)", v/p.Scale-p.Offset, v)
		}
		return fmt.Sprintf("%d (%d%s)", v/p.Scale-p.Offset, v, p.ReadUnit)
	}
	if v >= 0 && v < len(labels) && labels[v] != "" {
		return fmt.Sprintf("%s (%d)", labels[v], v)
	}
	return strconv.Itoa(v)
}

// formatWritten shows a value in the units that set takes.
func formatWritten(p Property, v int) string {
	if p.Scale > 0 {
		return formatValue(p, (v+p.Offset)*p.Scale)
	}
	return formatLabelled(p, v, p.Values)
}

// formatCurrent shows a value that was read, in the units that set takes,
// as readValue returns it.
func formatCurrent(p Property, v int) string {
	if p.Scale > 0 {
		return formatWritten(p, v)
	}
	return formatValue(p, v)
}

// written converts a value as read into the value that would be written.
func written(p Property, read int) int {
	if p.Scale > 0 {
		return read/p.Scale - p.Offset
	}
	return read
}

// readValue reads a property's current value and maximum, in the units that
// set takes.
func readValue(m *monitor, p Property) (cur, max int, err error) {
	c, mx, err := m.readVCP(p.Code)
	if err != nil {
		return 0, 0, err
	}
	return written(p, int(c)), written(p, int(mx)), nil
}

// checkNeeds returns an error for the first precondition that isn't met.
func checkNeeds(m *monitor, props []Property, p Property) error {
	for _, n := range p.Needs {
		dep, ok := lookup(props, n.Prop)
		if !ok {
			continue
		}
		cur, _, err := readValue(m, dep)
		if err != nil {
			return fmt.Errorf("%s works %s, and %s couldn't be read: %w", p.Name, n.Why, dep.Name, err)
		}
		match := false
		for _, v := range n.Values {
			match = match || cur == v
		}
		if match == n.Not {
			return fmt.Errorf("%s works %s; %s is %s", p.Name, n.Why, dep.Name, formatCurrent(dep, cur))
		}
	}
	return nil
}

type setOptions struct {
	force    bool // allow hazards, unmet preconditions, and values out of range
	noVerify bool
}

// setProperty checks, writes, and reads back one property on one monitor.
func setProperty(m *monitor, props []Property, p Property, v int, o setOptions) error {
	if why, ok := refused[p.Code]; ok {
		return fmt.Errorf("%s: gbmonctl doesn't write %#x (%s)", p.Name, p.Code, why)
	}
	if p.Code == gigabytePrefix {
		return errBarePrefix
	}
	if p.Access == RO {
		return fmt.Errorf("%s can only be read", p.Name)
	}
	if p.Hazard != "" && !o.force {
		return fmt.Errorf("%s needs -force, because %s", p.Name, p.Hazard)
	}
	if !o.force {
		if err := checkNeeds(m, props, p); err != nil {
			return fmt.Errorf("%w (-force to write anyway)", err)
		}
		lo, hi := p.Min, p.Max
		if p.Access == RW && p.Format != Pair && p.Format != Time {
			// The monitor's own maximum wins over the table's.
			if _, mx, err := readValue(m, p); err == nil && mx > 0 {
				hi = mx
			}
		}
		if hi > 0 && (v < lo || v > hi) {
			return fmt.Errorf("%s: %d is out of range, %d to %d (-force to write anyway)", p.Name, v, lo, hi)
		}
	}

	if err := m.writeVCP(p.Code, encodeValue(p, v)); err != nil {
		return err
	}
	if p.Access != RW || o.noVerify {
		return nil
	}
	// The monitor doesn't acknowledge writes, and sometimes drops one, so read
	// the value back and write it once more if it didn't take. Some writes,
	// such as the PIP mode or the input, make the monitor resync: it can
	// answer with the old value at first, and then not at all until it's
	// done, so readSettled waits for the new value.
	for attempt := 0; ; attempt++ {
		time.Sleep(retryPause)
		cur, err := readSettled(m, p, v)
		if err != nil {
			if p.Code == 0xe02d && !m.info.I2C {
				return fmt.Errorf("%s: written, but it couldn't be read back: %w. "+
					"If USB followed the input to the other upstream, the control device is gone; "+
					"-via i2c reads the monitor over the video cable", p.Name, err)
			}
			return fmt.Errorf("%s: written, but it couldn't be read back: %w", p.Name, err)
		}
		if readsAsWritten(p, v, cur) {
			return nil
		}
		if attempt == 1 {
			return fmt.Errorf("%s: wrote %s, but the monitor reads %s", p.Name, formatWritten(p, v), formatCurrent(p, cur))
		}
		if err := m.writeVCP(p.Code, encodeValue(p, v)); err != nil {
			return err
		}
	}
}

// readsAsWritten reports whether cur is what the monitor reads after a write
// of v: v itself, or the value the model's notes say it reads instead.
func readsAsWritten(p Property, v, cur int) bool {
	// When the model reads v as something else, v itself means another
	// value as read: an M34WQ written standby (4) reads 2, and reads 4 when
	// it's off.
	if r, ok := p.ReadsAs[v]; ok {
		return cur == r
	}
	return cur == v
}

// settlePoll is the wait between reads while a write settles. A variable,
// so that tests can shorten it.
var settlePoll = time.Second

// readSettled reads a value back after a write of want. For a property with
// a Settle time, it keeps reading until the value is want, or the time is up,
// and returns the last value read, or the last error if no read answered.
// After an input switch over DDC/CI, an M34WQ gave no answer for about 4
// seconds.
func readSettled(m *monitor, p Property, want int) (int, error) {
	deadline := time.Now().Add(p.Settle)
	var last int
	var answered bool
	for {
		cur, _, err := readValue(m, p)
		if err == nil {
			last, answered = cur, true
			if readsAsWritten(p, want, cur) || p.Settle == 0 {
				return cur, nil
			}
		}
		if time.Now().After(deadline) {
			if answered {
				return last, nil
			}
			return cur, err
		}
		time.Sleep(settlePoll)
	}
}

// readAny reads a property and formats it, whatever its format.
func readAny(m *monitor, p Property) (string, int, error) {
	if p.Access == WO || p.Access == Command {
		return "", 0, errors.New("can't be read")
	}
	if p.Format == Text {
		s, err := m.readText(p.Code)
		return s, 0, err
	}
	cur, _, err := m.readVCP(p.Code)
	if err != nil {
		return "", 0, err
	}
	return formatValue(p, int(cur)), int(cur), nil
}
