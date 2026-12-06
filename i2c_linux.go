package main

// The I2C bus of the video output that a monitor is on: the DDC/CI channel
// that ddcutil uses. Gigabyte's settings answer there too, as sub-addresses of
// 0xE0, with the same messages and replies as through the control device.
// This reaches a monitor whose USB the KVM gives to another computer, and
// tells monitors apart by output, but it needs the monitor to show this
// computer's picture.

import (
	"fmt"
	"log"
	"os"
	"syscall"
	"time"
)

const (
	i2cSlave = 0x0703 // the ioctl that sets the I2C address
	ddcAddr  = 0x37   // DDC/CI's address, 0x6e as an 8-bit write address

	// i2cGap is the shortest time between two messages, and the wait
	// between a request and reading its reply. The DDC/CI standard asks for
	// 40 to 200 ms, depending on the operation, as ddcutil's documentation
	// describes (https://www.ddcutil.com/performance_options/). 50 ms
	// worked for reads and writes on two M34WQs.
	i2cGap = 50 * time.Millisecond
	// i2cReplyLen is more than the longest reply, 32 bytes of payload and 3
	// of framing.
	i2cReplyLen = 40
)

type i2cChannel struct {
	f    *os.File
	last time.Time
}

func openI2C(bus string) (channel, error) {
	f, err := os.OpenFile(bus, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", bus, err)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), i2cSlave, ddcAddr); e != 0 {
		f.Close()
		return nil, fmt.Errorf("%s: setting the DDC/CI address: %w", bus, e)
	}
	return &i2cChannel{f: f}, nil
}

func (c *i2cChannel) Close() error { return c.f.Close() }

func (c *i2cChannel) send(msg []byte) error {
	if d := i2cGap - time.Since(c.last); d > 0 {
		time.Sleep(d)
	}
	_, err := c.f.Write(msg)
	c.last = time.Now()
	return err
}

func (c *i2cChannel) request(code uint16) ([]byte, error) {
	if err := c.send(i2cMessage(getVCPPayload(code))); err != nil {
		return nil, err
	}
	time.Sleep(i2cGap)
	in := make([]byte, i2cReplyLen)
	n, err := c.f.Read(in)
	c.last = time.Now()
	if err != nil {
		return nil, err
	}
	if debug {
		log.Printf("code %#x reply over I2C: % x", code, in[:n])
	}
	return in[:n], nil
}

func (c *i2cChannel) write(code uint16, value []byte) error {
	msg := i2cMessage(setVCPPayload(code, value))
	if debug {
		log.Printf("set %#x over I2C: % x", code, msg)
	}
	return c.send(msg)
}
