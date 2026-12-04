package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
)

const usage = `gbmonctl reads and changes settings on Gigabyte monitors over their USB
control device (Realtek 0bda:1100), the channel OSD Sidekick uses, or on Linux
over the video cable's DDC/CI channel (-via).

Usage:
  gbmonctl [flags] COMMAND [ARGS]

Commands:
  list                      list connected monitors, with their USB port and model
  props                     list the properties gbmonctl knows, for the monitor's model
  get PROP|CODE             print a property's current value, as a number (or text)
  show [PROP|CODE...]       print values with their labels; every readable property if none
  set PROP|CODE VALUE       change a property, then read it back to check
  toggle PROP [A B]         set A, or B if it's already A (default: 0 and 1)
  dump [FILE]               save every restorable property as JSON
  restore FILE              write back the values from a dump
  scan [-prefix e0] [FILE]  read every sub-address of a code, as JSON
  diff A B                  list the sub-addresses whose values differ between two scans
  learn                     find which code a menu setting uses: scan, change it, scan again
  completion bash|fish      print a shell completion script; see the README to install it

PROP is a name from props. CODE is a VCP code in hexadecimal, such as 0x10 or
0xe00e. VALUE is a number, a label from props, x,y for a position, or mm:ss
for a time.

Flags:
`

const legacyUsage = `
The original flags still work: -prop NAME -val N, -propNum CODE -val N, and -get NAME|CODE|all.
`

type globals struct {
	sel      selector
	via      string
	model    string
	force    bool
	noVerify bool
	dryRun   bool
}

func main() {
	log.SetFlags(0)
	var g globals
	var legacy legacyArgs
	defineFlags(flag.CommandLine, &g, &legacy)
	prop, propNum, val, get := &legacy.prop, &legacy.propNum, &legacy.val, &legacy.get
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage)
		flag.PrintDefaults()
		fmt.Fprint(flag.CommandLine.Output(), legacyUsage)
	}
	if len(os.Args) > 1 && os.Args[1] == "__complete" {
		complete(os.Stdout, flag.CommandLine, os.Args[2:])
		return
	}
	flag.Parse()

	args := flag.Args()
	switch {
	case *get != "":
		if *get == "all" {
			args = []string{"show"}
		} else {
			args = []string{"get", *get}
		}
	case *prop != "" || *propNum != 0:
		if *val < 0 {
			fail(errors.New("-val is required"))
		}
		name := *prop
		if *propNum != 0 {
			name = fmt.Sprintf("%#x", *propNum)
		}
		args = []string{"set", name, strconv.Itoa(*val)}
	}
	if len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(g, args[0], args[1:]); err != nil {
		fail(err)
	}
}

// legacyArgs holds the original gbmonctl's flags.
type legacyArgs struct {
	prop    string
	propNum uint
	val     int
	get     string
}

func defineFlags(fs *flag.FlagSet, g *globals, l *legacyArgs) {
	fs.StringVar(&g.sel.Monitor, "monitor", "", "which monitors: video outputs such as DP-1, EDID serials, indexes from list, or all, separated by commas")
	fs.StringVar(&g.sel.Monitor, "mon", "", "short for -monitor")
	fs.StringVar(&g.sel.Port, "port", "", "the monitor whose hub is on this USB port, such as 1-7 (Linux)")
	fs.StringVar(&g.sel.Device, "device", "", "the monitor at this hidapi path, such as /dev/hidraw3, or I2C bus, such as /dev/i2c-4")
	fs.StringVar(&g.via, "via", viaAuto, "how to reach monitors: usb (control devices), i2c (video outputs' DDC buses), or auto (USB where this computer has a monitor's control device, I2C otherwise)")
	fs.StringVar(&g.model, "model", "", "use this model's property notes instead of asking the monitor, such as M34WQ")
	fs.BoolVar(&g.force, "force", false, "write even if a property is hazardous, out of range, or its preconditions aren't met")
	fs.BoolVar(&g.noVerify, "no-verify", false, "don't read a value back after writing it")
	fs.BoolVar(&g.dryRun, "n", false, "dry run: print the message set would send, and send nothing")
	fs.StringVar(&l.prop, "prop", "", "(original) property to set")
	fs.UintVar(&l.propNum, "propNum", 0, "(original) property code to set instead of -prop")
	fs.IntVar(&l.val, "val", -1, "(original) value to set")
	fs.StringVar(&l.get, "get", "", "(original) property to read, or all")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gbmonctl:", err)
	os.Exit(1)
}

// session is the monitors a command acts on, opened, with their models.
type session struct {
	g    globals
	mons []*monitor
}

func (s *session) close() {
	for _, m := range s.mons {
		m.Close()
	}
}

func open(g globals, many bool) (*session, error) {
	devs, err := listDevices(g.sel.needsNames(), g.via)
	if err != nil {
		return nil, err
	}
	chosen, err := g.sel.choose(devs)
	if err != nil {
		return nil, err
	}
	if !many && len(chosen) > 1 {
		return nil, fmt.Errorf("this command reads one monitor; choose one with -monitor: %s", describe(chosen))
	}
	s := &session{g: g}
	for _, d := range chosen {
		m, err := openDevice(d)
		if err != nil {
			s.close()
			return nil, err
		}
		s.mons = append(s.mons, m)
	}
	return s, nil
}

// props returns the property table for a monitor: its model's, from -model or
// from asking the monitor.
func (s *session) props(m *monitor) []Property {
	return propsFor(s.model(m))
}

func (s *session) model(m *monitor) string {
	if s.g.model != "" {
		return s.g.model
	}
	name, err := m.readText(0xe05e)
	if err != nil {
		return ""
	}
	return name
}

// resolve finds a property by name, or for a code given as a number, the
// property with that code that can be read, if read is true, or written, or a
// raw one.
func resolve(props []Property, arg string, read bool) (Property, error) {
	if p, ok := lookup(props, arg); ok {
		return p, nil
	}
	n, err := strconv.ParseUint(arg, 0, 16)
	if err != nil || n == 0 {
		return Property{}, fmt.Errorf("unknown property %q; see gbmonctl props", arg)
	}
	if n == gigabytePrefix {
		return Property{}, errBarePrefix
	}
	return rawProperty(props, uint16(n), read), nil
}

func run(g globals, cmd string, args []string) error {
	switch cmd {
	case "list":
		return cmdList(g)
	case "props":
		return cmdProps(g)
	case "get":
		if len(args) != 1 {
			return errors.New("get takes one property")
		}
		return cmdGet(g, args[0])
	case "show":
		return cmdShow(g, args)
	case "set":
		if len(args) != 2 {
			return errors.New("set takes a property and a value")
		}
		return cmdSet(g, args[0], args[1])
	case "toggle":
		if len(args) != 1 && len(args) != 3 {
			return errors.New("toggle takes a property, and optionally two values")
		}
		return cmdToggle(g, args)
	case "dump":
		return cmdDump(g, args)
	case "restore":
		if len(args) != 1 {
			return errors.New("restore takes a file")
		}
		return cmdRestore(g, args[0])
	case "scan":
		return cmdScan(g, args)
	case "diff":
		if len(args) != 2 {
			return errors.New("diff takes two scan files")
		}
		return cmdDiff(args[0], args[1])
	case "learn":
		return cmdLearn(g, args)
	case "completion":
		if len(args) != 1 {
			return errors.New("completion takes a shell: bash or fish")
		}
		return cmdCompletion(os.Stdout, args[0])
	}
	return fmt.Errorf("unknown command %q; see gbmonctl -h", cmd)
}

func cmdList(g globals) error {
	devs, err := listDevices(true, g.via)
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		_, err := g.sel.choose(devs)
		return err
	}
	for _, d := range devs {
		model := "?"
		if m, err := openDevice(d); err == nil {
			if name, err := m.readText(0xe05e); err == nil {
				model = name
			}
			m.Close()
		}
		fmt.Printf("%s model %s\n", d, model)
	}
	return nil
}

func cmdProps(g globals) error {
	model := g.model
	if model == "" {
		if s, err := open(g, false); err == nil {
			model = s.model(s.mons[0])
			s.close()
		}
	}
	props := propsFor(model)
	if model == "" {
		fmt.Println("Model: unknown, so the status column is empty. Use -model to choose one.")
	} else {
		fmt.Printf("Model: %s\n", model)
	}
	for _, grp := range groups(props) {
		fmt.Printf("\n%s\n", grp)
		for _, p := range props {
			if p.Group != grp {
				continue
			}
			rng := ""
			switch {
			case len(labels(p)) > 0:
				rng = strings.Join(labels(p), "|")
			case p.Format == Pair:
				rng = "x,y"
			case p.Format == Time:
				rng = "mm:ss"
			case p.Format == Text:
				rng = "text"
			case p.Max > 0:
				rng = fmt.Sprintf("%d-%d", p.Min, p.Max)
			}
			status := ""
			if model != "" {
				status = p.Status.String()
			}
			fmt.Printf("  %-20s %-7s %-8s %-34s %-9s %s\n", p.Name, fmt.Sprintf("%#x", p.Code), p.Access, rng, status, p.Source)
			for _, line := range []string{p.Desc, p.Note, p.Hazard} {
				if line != "" {
					fmt.Printf("  %20s %s\n", "", line)
				}
			}
			for _, n := range p.Needs {
				fmt.Printf("  %20s works %s\n", "", n.Why)
			}
		}
	}
	return nil
}

func cmdGet(g globals, arg string) error {
	s, err := open(g, false)
	if err != nil {
		return err
	}
	defer s.close()
	m := s.mons[0]
	p, err := resolve(s.props(m), arg, true)
	if err != nil {
		return err
	}
	if p.Format == Text {
		t, err := m.readText(p.Code)
		if err != nil {
			return err
		}
		fmt.Println(t)
		return nil
	}
	if p.Access == WO || p.Access == Command {
		return fmt.Errorf("%s can't be read", p.Name)
	}
	cur, _, err := readValue(m, p)
	if err != nil {
		return err
	}
	fmt.Println(cur)
	return nil
}

func cmdShow(g globals, args []string) error {
	s, err := open(g, false)
	if err != nil {
		return err
	}
	defer s.close()
	m := s.mons[0]
	props := s.props(m)
	var list []Property
	if len(args) == 0 {
		for _, p := range props {
			if p.Access == RW || p.Access == RO {
				list = append(list, p)
			}
		}
	}
	for _, a := range args {
		p, err := resolve(props, a, true)
		if err != nil {
			return err
		}
		list = append(list, p)
	}
	for _, p := range list {
		if p.Format == Text {
			t, err := m.readText(p.Code)
			printShow(p.Name, t, err)
			continue
		}
		c, mx, err := m.readVCP(p.Code)
		if err != nil {
			printShow(p.Name, "", err)
			continue
		}
		if p.NoMax {
			printShow(p.Name, formatValue(p, int(c)), nil)
			continue
		}
		maxText := formatValue(p, int(mx))
		if p.Max > 0 {
			// The property's own maximum, in the units set takes, wins over
			// the one the monitor reports.
			maxText = formatWritten(p, p.Max)
		}
		printShow(p.Name, fmt.Sprintf("%-20s max %s", formatValue(p, int(c)), maxText), nil)
	}
	return nil
}

func printShow(name, val string, err error) {
	if err != nil {
		fmt.Printf("%-20s (%v)\n", name, err)
		return
	}
	fmt.Printf("%-20s %s\n", name, val)
}

func cmdSet(g globals, arg, val string) error {
	if g.dryRun {
		props := propsFor(g.model)
		p, err := resolve(props, arg, false)
		if err != nil {
			return err
		}
		v, err := parseValue(p, val)
		if err != nil {
			return err
		}
		payload := setVCPPayload(p.Code, encodeValue(p, v))
		fmt.Printf("DDC/CI message: % x\nOver I2C: % x\nReport:\n%s", payload, i2cMessage(payload), hex.Dump(bridgeReport(false, len(payload), payload)[1:]))
		return nil
	}
	s, err := open(g, true)
	if err != nil {
		return err
	}
	defer s.close()
	var errs []error
	for _, m := range s.mons {
		props := s.props(m)
		p, err := resolve(props, arg, false)
		if err != nil {
			return err
		}
		v, err := parseValue(p, val)
		if err != nil {
			return err
		}
		if err := setProperty(m, props, p, v, setOptions{force: g.force, noVerify: g.noVerify}); err != nil {
			if len(s.mons) > 1 {
				err = fmt.Errorf("%s: %w", m.info, err)
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func cmdToggle(g globals, args []string) error {
	s, err := open(g, true)
	if err != nil {
		return err
	}
	defer s.close()
	var errs []error
	for _, m := range s.mons {
		props := s.props(m)
		p, err := resolve(props, args[0], false)
		if err != nil {
			return err
		}
		a, b := 0, 1
		if len(args) == 3 {
			if a, err = parseValue(p, args[1]); err != nil {
				return err
			}
			if b, err = parseValue(p, args[2]); err != nil {
				return err
			}
		}
		cur, _, err := readValue(m, p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		next := a
		if readsAsWritten(p, a, cur) {
			next = b
		}
		if err := setProperty(m, props, p, next, setOptions{force: g.force, noVerify: g.noVerify}); err != nil {
			errs = append(errs, err)
			continue
		}
		fmt.Println(formatWritten(p, next))
	}
	return errors.Join(errs...)
}
