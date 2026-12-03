package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// reading is one code's values in a scan.
type reading struct {
	Max     int `json:"max"`
	Current int `json:"current"`
}

// scanFile is what scan writes and diff reads: codes as hex strings, such as
// "e00e", to readings.
type scanFile struct {
	Model string             `json:"model,omitempty"`
	Time  string             `json:"time"`
	Codes map[string]reading `json:"codes"`
}

func codeKey(code uint16) string { return fmt.Sprintf("%04x", code) }

// searchTries is how many times a search through every code tries each one.
// A code that doesn't answer costs every try, and with two, an existing code
// is missed about once in 600 reads. The known-codes list makes up for that,
// because every search adds to it.
const searchTries = 2

// searchCodes reads every code in a search, with fewer tries per code.
func searchCodes(m *monitor, codes []uint16) map[string]reading {
	saved := m.tries
	m.tries = searchTries
	defer func() { m.tries = saved }()
	return scanCodes(m, codes, true)
}

// scanCodes reads each code once, and keeps the ones that answer.
func scanCodes(m *monitor, codes []uint16, progress bool) map[string]reading {
	res := map[string]reading{}
	for i, code := range codes {
		if progress && i%32 == 0 {
			fmt.Fprintf(os.Stderr, "\rscanning %d/%d", i, len(codes))
		}
		cur, max, err := m.readVCP(code)
		if err == nil {
			res[codeKey(code)] = reading{Max: int(max), Current: int(cur)}
		}
	}
	if progress {
		fmt.Fprintf(os.Stderr, "\r%d of %d codes answered\n", len(res), len(codes))
	}
	return res
}

// prefixCodes lists the 256 codes under prefix, or the standard codes for
// prefix 0, without the bare Gigabyte prefix, 0xE0.
func prefixCodes(prefix uint16) []uint16 {
	var codes []uint16
	for i := 0; i < 256; i++ {
		if c := prefix<<8 | uint16(i); c != gigabytePrefix {
			codes = append(codes, c)
		}
	}
	return codes
}

func cmdScan(g globals, args []string) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	prefix := fs.String("prefix", "e0", "the code whose sub-addresses to scan, in hexadecimal")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pre, err := strconv.ParseUint(*prefix, 16, 8)
	if err != nil {
		return fmt.Errorf("-prefix: %w", err)
	}
	s, err := open(g, false)
	if err != nil {
		return err
	}
	defer s.close()
	m := s.mons[0]
	out := scanFile{Model: s.model(m), Time: time.Now().Format(time.RFC3339)}
	out.Codes = searchCodes(m, prefixCodes(uint16(pre)))
	if pre == gigabytePrefix {
		addKnownCodes(out.Model, out.Codes)
	}
	return writeJSON(fs.Arg(0), out)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if path == "" || path == "-" {
		_, err = os.Stdout.Write(b)
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func readScan(path string) (scanFile, error) {
	var f scanFile
	b, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(b, &f)
}

// diffScans returns a line for each code whose values differ, with its name
// if it has one.
func diffScans(a, b map[string]reading, props []Property) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var out []string
	for _, k := range sorted {
		x, okx := a[k]
		y, oky := b[k]
		if okx && oky && x == y {
			continue
		}
		name := ""
		if n, err := strconv.ParseUint(k, 16, 16); err == nil {
			if p := rawProperty(props, uint16(n), true); !strings.HasPrefix(p.Name, "0x") {
				name = " " + p.Name
			}
		}
		show := func(r reading, ok bool) string {
			if !ok {
				return "none"
			}
			return fmt.Sprintf("%d (max %d)", r.Current, r.Max)
		}
		out = append(out, fmt.Sprintf("%s%s: %s -> %s", k, name, show(x, okx), show(y, oky)))
	}
	return out
}

func cmdDiff(a, b string) error {
	x, err := readScan(a)
	if err != nil {
		return err
	}
	y, err := readScan(b)
	if err != nil {
		return err
	}
	for _, line := range diffScans(x.Codes, y.Codes, propsFor(y.Model)) {
		fmt.Println(line)
	}
	return nil
}

// cmdLearn finds the code behind a menu setting: it scans, waits for the
// setting to be changed on the monitor, scans again, and shows the difference.
func cmdLearn(g globals, args []string) error {
	fs := flag.NewFlagSet("learn", flag.ContinueOnError)
	rescan := fs.Bool("rescan", false, "search all 256 sub-addresses of e0 again, instead of using the codes that answered before")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := open(g, false)
	if err != nil {
		return err
	}
	defer s.close()
	m := s.mons[0]
	props := s.props(m)

	// Later rounds read only the e0 codes that answer, and the standard ones.
	model := s.model(m)
	codes := loadKnownCodes(model)
	if len(codes) == 0 || *rescan {
		fmt.Println("Finding the codes that answer (about 3 minutes)...")
		found := searchCodes(m, prefixCodes(gigabytePrefix))
		addKnownCodes(model, found)
		codes = loadKnownCodes(model)
	} else {
		fmt.Printf("Using the %d e0 codes that answered before, from %s; -rescan searches again.\n", len(codes), knownCodesPath(model))
	}
	for _, p := range props {
		if p.Code <= 0xff && (p.Access == RW || p.Access == RO) {
			codes = append(codes, p.Code)
		}
	}
	sort.Slice(codes, func(i, j int) bool { return codes[i] < codes[j] })
	fmt.Println("Reading the current values...")
	base := scanCodes(m, codes, false)

	fmt.Println("Reading again, to find values that change on their own...")
	noisy := map[string]bool{}
	for _, line := range diffScans(base, scanCodes(m, codes, false), props) {
		noisy[strings.SplitN(line, ":", 2)[0]] = true
		fmt.Println("  changes on its own:", line)
	}

	in := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("\nChange one setting in the monitor's menu, close the menu, and press Enter (q to stop): ")
		if !in.Scan() || strings.TrimSpace(in.Text()) == "q" {
			return nil
		}
		now := scanCodes(m, codes, false)
		changed := 0
		for _, line := range diffScans(base, now, props) {
			if noisy[strings.SplitN(line, ":", 2)[0]] {
				continue
			}
			fmt.Println("  " + line)
			changed++
		}
		if changed == 0 {
			fmt.Println("  Nothing changed: the setting isn't readable, or it's write-only.")
		}
		base = now
	}
}

// dumpFile is what dump writes and restore reads.
type dumpFile struct {
	Model  string         `json:"model"`
	Port   string         `json:"port,omitempty"`
	Time   string         `json:"time"`
	Values map[string]int `json:"values"`
}

func cmdDump(g globals, args []string) error {
	s, err := open(g, false)
	if err != nil {
		return err
	}
	defer s.close()
	m := s.mons[0]
	model := s.model(m)
	out := dumpFile{Model: model, Port: m.info.Port, Time: time.Now().Format(time.RFC3339), Values: map[string]int{}}
	for _, p := range propsFor(model) {
		if !p.Restorable() {
			continue
		}
		if cur, _, err := readValue(m, p); err == nil {
			out.Values[p.Name] = cur
		}
	}
	path := ""
	if len(args) > 0 {
		path = args[0]
	}
	return writeJSON(path, out)
}

// cmdRestore writes the values in a dump that differ from the monitor's, in
// the table's order. A write that fails, such as one whose precondition isn't
// met yet, is tried again after the others.
func cmdRestore(g globals, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var d dumpFile
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	s, err := open(g, true)
	if err != nil {
		return err
	}
	defer s.close()
	var errs []error
	for _, m := range s.mons {
		props := s.props(m)
		if model := s.model(m); model != d.Model {
			return fmt.Errorf("%s is a %s, but the dump is from a %s", m.info, model, d.Model)
		}
		var todo []Property
		for _, p := range props {
			if _, ok := d.Values[p.Name]; ok && p.Restorable() {
				todo = append(todo, p)
			}
		}
		for pass := 0; pass < 2 && len(todo) > 0; pass++ {
			var failed []Property
			var last []error
			for _, p := range todo {
				want := d.Values[p.Name]
				if cur, _, err := readValue(m, p); err == nil && cur == want {
					continue
				}
				if err := setProperty(m, props, p, want, setOptions{noVerify: g.noVerify}); err != nil {
					failed = append(failed, p)
					last = append(last, err)
					continue
				}
				fmt.Printf("%s = %s\n", p.Name, formatWritten(p, want))
			}
			todo = failed
			if pass == 1 {
				errs = append(errs, last...)
			}
		}
	}
	return errors.Join(errs...)
}
