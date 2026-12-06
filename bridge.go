package main

// The monitor's USB control device.
//
// Gigabyte monitors with a Realtek HID device (0bda:1100) in their USB hub
// carry DDC/CI messages over it. It is the channel Gigabyte's OSD Sidekick app
// uses. Every message is a 192-byte output report:
//
//	0-1   command: 40 c6 = I2C write, 40 d6 = I2C read
//	2     0x51 (host address) for reads
//	6     length of the I2C transfer
//	8-10  6e <00 = write, 01 = read> 80
//	0x40  DDC/CI message (writes only)
//
// A read is three steps:
//
//  1. An I2C write (40 c6) carrying a DDC/CI Get VCP Feature request.
//  2. An I2C read (40 d6) asking the bridge to fetch the reply.
//  3. A GET_REPORT for input report 0, which returns the reply. The bridge
//     never sends input reports on its own, so a plain Read() times out.
//
// For a code that doesn't answer, the bridge hands back whatever reply it
// holds, which can be the answer to an earlier request. A reply only counts
// when it echoes the code that was asked for.
//
// Gigabyte's own settings are sub-addresses of VCP code 0xE0, sent as two
// bytes, such as e0 0e for the PIP/PbP mode.
//
// Protocol details from rimexe0/megabyte (re/PROTOCOL.md), kelvie's capture of
// OSD Sidekick, and tests on an M34WQ.

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/sstallion/go-hid"
)

const (
	vendorID  = 0x0bda
	productID = 0x1100

	// ddcReplyLen is how many bytes we ask the bridge to read back.
	ddcReplyLen = 36

	// minGap is the shortest time between two transfers. The bridge drops
	// messages that come too close together.
	minGap = 120 * time.Millisecond
)

var debug = os.Getenv("GBMONCTL_DEBUG") != ""

// bridgeReport builds an output report: report ID 0 followed by the 192-byte
// report.
func bridgeReport(read bool, length int, payload []byte) []byte {
	buf := make([]byte, 193)
	r := buf[1:]
	r[0] = 0x40
	r[1] = 0xc6
	if read {
		r[1] = 0xd6
		r[2] = 0x51
		r[9] = 0x01
	}
	r[6] = byte(length)
	r[8] = 0x6e
	r[10] = 0x80
	copy(r[0x40:], payload)
	return buf
}

// gigabytePrefix is the VCP code whose sub-addresses are Gigabyte's settings.
// No setting has been found at 0xE0 alone: in the reads tried, the monitor
// took whatever byte followed it as the sub-address, so a plain 0xE0 read,
// "51 82 01 e0 32", read e0 32, because 0x32 is the checksum. gbmonctl never
// sends it without one.
const gigabytePrefix = 0xe0

var errBarePrefix = errors.New("0xe0 needs a sub-address: it's the prefix of Gigabyte's settings, such as 0xe00e. " +
	"Without one, the monitor took the checksum as the sub-address in the reads tried, so it would read or write an unknown setting")

// codeBytes is a VCP code as sent: one byte, or two for Gigabyte's 0xE0xx.
func codeBytes(code uint16) []byte {
	if code > 0xff {
		return binary.BigEndian.AppendUint16(nil, code)
	}
	return []byte{byte(code)}
}

// ddcChecksum is OSD Sidekick's checksum: the XOR of every byte of the
// message, starting with 0x51.
func ddcChecksum(msg []byte) byte {
	var cs byte
	for _, b := range msg {
		cs ^= b
	}
	return cs
}

// getVCPPayload builds a DDC/CI Get VCP Feature request (opcode 0x01).
func getVCPPayload(code uint16) []byte {
	msg := append([]byte{0x51, 0, 0x01}, codeBytes(code)...)
	msg[1] = byte(0x80 + len(msg) - 2)
	return append(msg, ddcChecksum(msg))
}

// setVCPPayload builds a DDC/CI Set VCP Feature message (opcode 0x03), with
// OSD Sidekick's checksum. value is usually two bytes, big-endian.
//
// The monitor needs the checksum byte to be there. gbmonctl used to send no
// checksum, but asked the bridge for a 32-byte transfer, so a padding byte
// took its place. With the transfer as long as the message, a write without
// the checksum is ignored (seen on an M34WQ).
func setVCPPayload(code uint16, value []byte) []byte {
	body := append(codeBytes(code), value...)
	msg := append([]byte{0x51, byte(0x81 + len(body)), 0x03}, body...)
	return append(msg, ddcChecksum(msg))
}

// errStale means the bridge handed back an earlier reply, which is what
// happens for codes that don't answer a read, and for lost requests.
var errStale = errors.New("no answer for this code (it doesn't answer a read, or the request was lost)")

// errUnsupported means the monitor answered, and said it doesn't have the code.
var errUnsupported = errors.New("the monitor reports that it doesn't support this code")

// findReply finds the DDC/CI reply to a Get VCP request for code in an input
// report, and returns its payload: "02 <result> <code...> ...", without the
// checksum.
func findReply(b []byte, code uint16) ([]byte, error) {
	cb := codeBytes(code)
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0x6e || b[i+1]&0x80 == 0 || b[i+2] != 0x02 {
			continue
		}
		plen := int(b[i+1] & 0x7f)
		p := b[i+2:]
		if plen < 2+len(cb) || len(p) < plen {
			continue
		}
		p = p[:plen]
		if string(p[2:2+len(cb)]) != string(cb) {
			return nil, fmt.Errorf("code %#x: %w", code, errStale)
		}
		if p[1] != 0 {
			return nil, fmt.Errorf("code %#x: %w", code, errUnsupported)
		}
		return p, nil
	}
	return nil, fmt.Errorf("code %#x: %w", code, errStale)
}

// parseGetReply returns the current and maximum values from a reply.
//
// The reply is "6e 8N 02 <result> <code...> [type] <maxH maxL> <curH curL> <chk>".
// The values are always the last four bytes of the N-byte payload. For
// two-byte Gigabyte codes the monitor drops the type byte so the payload stays
// at 8 bytes, which is why the offsets are taken from the end.
func parseGetReply(b []byte, code uint16) (cur, max uint16, err error) {
	p, err := findReply(b, code)
	if err != nil {
		return 0, 0, err
	}
	if len(p) != 8 {
		return 0, 0, fmt.Errorf("code %#x: reply has %d bytes, not a number (try it as text)", code, len(p))
	}
	return binary.BigEndian.Uint16(p[len(p)-2:]), binary.BigEndian.Uint16(p[len(p)-4:]), nil
}

// parseTextReply returns a text value, such as the model name in e0 5e:
// "02 00 e0 5e ff M 3 4 W Q".
func parseTextReply(b []byte, code uint16) (string, error) {
	p, err := findReply(b, code)
	if err != nil {
		return "", err
	}
	t := p[2+len(codeBytes(code)):]
	if len(t) > 0 && t[0] == 0xff {
		t = t[1:]
	}
	return strings.TrimRight(string(t), "\x00 "), nil
}

// defaultTries is how many times a read is tried. A code that doesn't answer
// gets the bridge's previous reply back, and no way has been found to tell
// that from a dropped request, so it uses every try.
const defaultTries = 3

// retryPause is the wait between tries of a read or a write. A variable, so
// that tests can shorten it.
var retryPause = 300 * time.Millisecond

// channel carries DDC/CI messages to one monitor: through its USB control
// device, or over the I2C bus of the video output it's on.
type channel interface {
	// request sends one Get VCP request, and returns the bytes that hold the
	// reply, which may be stale.
	request(code uint16) ([]byte, error)
	// write sends one Set VCP message. Monitors don't acknowledge writes.
	write(code uint16, value []byte) error
	Close() error
}

type monitor struct {
	ch    channel
	info  deviceInfo
	tries int // how many times to try a read; 0 means defaultTries
}

func (m *monitor) Close() { m.ch.Close() }

// hidChannel is a monitor's USB control device.
type hidChannel struct {
	dev  *hid.Device
	last time.Time
}

func (h *hidChannel) Close() error { return h.dev.Close() }

// send writes one output report, keeping at least minGap after the previous
// transfer.
func (h *hidChannel) send(buf []byte) error {
	if d := minGap - time.Since(h.last); d > 0 {
		time.Sleep(d)
	}
	_, err := h.dev.Write(buf)
	h.last = time.Now()
	return err
}

// request runs the three steps of a read once, and returns the input report.
func (h *hidChannel) request(code uint16) ([]byte, error) {
	payload := getVCPPayload(code)
	if err := h.send(bridgeReport(false, len(payload), payload)); err != nil {
		return nil, err
	}
	time.Sleep(30 * time.Millisecond) // on top of minGap: DDC/CI asks for 40 ms before a reply is read
	if err := h.send(bridgeReport(true, ddcReplyLen, nil)); err != nil {
		return nil, err
	}
	time.Sleep(100 * time.Millisecond)
	in := make([]byte, 193)
	n, err := h.dev.GetInputReport(in)
	h.last = time.Now()
	if err != nil {
		return nil, err
	}
	if debug {
		log.Printf("code %#x reply:\n%s", code, hex.Dump(in[:min(n, 32)]))
	}
	return in[:n], nil
}

func (h *hidChannel) write(code uint16, value []byte) error {
	payload := setVCPPayload(code, value)
	if debug {
		log.Printf("set %#x: % x", code, payload)
	}
	return h.send(bridgeReport(false, len(payload), payload))
}

// i2cMessage turns a message built for the control device into one for an
// I2C bus, with the checksum that DDC/CI defines: the XOR of the display's
// address, 0x6e, and every byte of the message. Over USB, the monitor doesn't
// seem to check the checksum; over I2C, both forms were answered in tests on
// an M34WQ, and the standard one is used.
func i2cMessage(payload []byte) []byte {
	msg := append([]byte(nil), payload[:len(payload)-1]...)
	return append(msg, ddcChecksum(msg)^0x6e)
}

// readRaw reads one code, retrying, and passes each reply to parse until it
// succeeds. A stale reply can also mean that the request was dropped, so it
// is retried like any other failure. An unsupported code isn't retried.
func (m *monitor) readRaw(code uint16, parse func([]byte) error) error {
	if code == gigabytePrefix {
		return errBarePrefix
	}
	tries := m.tries
	if tries <= 0 {
		tries = defaultTries
	}
	var err error
	for attempt := 0; attempt < tries; attempt++ {
		if attempt > 0 {
			time.Sleep(retryPause)
		}
		var in []byte
		if in, err = m.ch.request(code); err != nil {
			continue
		}
		if err = parse(in); err == nil || errors.Is(err, errUnsupported) {
			return err
		}
	}
	return err
}

// readVCP reads one VCP code's current and maximum values.
func (m *monitor) readVCP(code uint16) (cur, max uint16, err error) {
	err = m.readRaw(code, func(in []byte) (e error) {
		cur, max, e = parseGetReply(in, code)
		return
	})
	return
}

// readText reads a code whose value is text.
func (m *monitor) readText(code uint16) (s string, err error) {
	err = m.readRaw(code, func(in []byte) (e error) {
		s, e = parseTextReply(in, code)
		return
	})
	return
}

// writeVCP sends a Set VCP Feature message. The monitor doesn't acknowledge
// writes: read the value back to check one.
func (m *monitor) writeVCP(code uint16, value []byte) error {
	if code == gigabytePrefix {
		return errBarePrefix
	}
	// The bridge sometimes refuses a transfer with EPIPE; then nothing was sent.
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(retryPause)
		}
		if err = m.ch.write(code, value); err == nil {
			return nil
		}
	}
	return err
}
