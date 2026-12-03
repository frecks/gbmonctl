package main

import (
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Shell completion. The scripts that completion prints call
// "gbmonctl __complete WORD..." with the words after "gbmonctl", the last
// being the word under the cursor, possibly empty. It prints one candidate
// per line, as "word" or "word<TAB>description", or the single line
// completeFiles when the shell should complete file names. It never opens a
// monitor, so pressing Tab can't touch USB.

const completeFiles = "__FILES__"

// commands, in the order of the usage text.
var commands = [][2]string{
	{"list", "list connected monitors"},
	{"props", "list the properties gbmonctl knows"},
	{"get", "print a property's value"},
	{"show", "print values with their labels"},
	{"set", "change a property"},
	{"toggle", "set A, or B if it's already A"},
	{"dump", "save every restorable property as JSON"},
	{"restore", "write back the values from a dump"},
	{"scan", "read every sub-address of a code"},
	{"diff", "compare two scans"},
	{"learn", "find which code a menu setting uses"},
	{"completion", "print a bash or fish completion script"},
}

// legacyFlags aren't offered, though they still work.
var legacyFlags = map[string]bool{"prop": true, "propNum": true, "val": true, "get": true}

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

func flagNamed(fs *flag.FlagSet, name string) *flag.Flag {
	name, _, _ = strings.Cut(strings.TrimLeft(name, "-"), "=")
	return fs.Lookup(name)
}

// complete writes the candidates for words to w.
func complete(w io.Writer, fs *flag.FlagSet, words []string) {
	if len(words) == 0 {
		words = []string{""}
	}
	cur := words[len(words)-1]
	model := ""
	var pos []string // positional words before cur
	for i := 0; i < len(words)-1; i++ {
		word := words[i]
		if len(pos) > 0 && pos[0] == "scan" && word == "-prefix" {
			if i++; i == len(words)-1 {
				fmt.Fprintln(w, "e0\tGigabyte's settings")
				return
			}
			continue
		}
		if !strings.HasPrefix(word, "-") {
			pos = append(pos, word)
			continue
		}
		f := flagNamed(fs, word)
		if f == nil || isBoolFlag(f) || strings.Contains(word, "=") {
			continue
		}
		i++ // the flag's value
		if i < len(words)-1 {
			if f.Name == "model" {
				model = words[i]
			}
			continue
		}
		flagValues(w, f.Name) // cur is this flag's value
		return
	}
	props := propsFor(model)

	if strings.HasPrefix(cur, "-") {
		if len(pos) > 0 && pos[0] == "scan" {
			fmt.Fprintln(w, "-prefix\tthe code whose sub-addresses to read, such as e0")
		}
		if len(pos) == 0 {
			fs.VisitAll(func(f *flag.Flag) {
				if !legacyFlags[f.Name] && f.Name != "mon" {
					fmt.Fprintf(w, "-%s\t%s\n", f.Name, short(f.Usage))
				}
			})
		}
		return
	}
	if len(pos) == 0 {
		for _, c := range commands {
			fmt.Fprintf(w, "%s\t%s\n", c[0], c[1])
		}
		return
	}
	n := len(pos) // the index of cur among the command's arguments, plus 1
	switch pos[0] {
	case "get", "show":
		if pos[0] == "get" && n > 1 {
			return
		}
		propNames(w, props, func(p Property) bool { return p.Access == RW || p.Access == RO })
	case "set", "toggle":
		writable := func(p Property) bool { return p.Access != RO }
		switch {
		case n == 1:
			propNames(w, props, writable)
		case pos[0] == "set" && n == 2, pos[0] == "toggle" && (n == 2 || n == 3):
			if p, ok := lookup(props, pos[1]); ok {
				for _, l := range namedValues(p) {
					fmt.Fprintf(w, "%s\t%d\n", l.name, l.value)
				}
			}
		}
	case "dump", "restore", "scan":
		if n == 1 {
			fmt.Fprintln(w, completeFiles)
		}
	case "diff":
		if n <= 2 {
			fmt.Fprintln(w, completeFiles)
		}
	case "completion":
		if n == 1 {
			fmt.Fprintln(w, "bash\tbash completion script")
			fmt.Fprintln(w, "fish\tfish completion script")
		}
	}
}

// flagValues writes the candidates for a flag's value.
func flagValues(w io.Writer, name string) {
	names := readNames(configPath()) // port -> monitor name
	switch name {
	case "monitor", "mon":
		seen := map[string]bool{}
		var ns []string
		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				ns = append(ns, n)
			}
		}
		sort.Strings(ns)
		for _, n := range ns {
			fmt.Fprintf(w, "%s\tmonitor named in %s\n", n, configPath())
		}
		fmt.Fprintln(w, "all\tevery connected monitor")
	case "port":
		var ports []string
		for p := range names {
			ports = append(ports, p)
		}
		sort.Strings(ports)
		for _, p := range ports {
			fmt.Fprintf(w, "%s\t%s\n", p, names[p])
		}
	case "model":
		var ms []string
		for m := range modelNotes {
			ms = append(ms, m)
		}
		sort.Strings(ms)
		for _, m := range ms {
			fmt.Fprintln(w, m)
		}
	case "device":
		fmt.Fprintln(w, completeFiles)
	}
}

func propNames(w io.Writer, props []Property, keep func(Property) bool) {
	for _, p := range props {
		if keep(p) {
			desc := short(p.Desc)
			if desc == "" {
				desc = p.Group
			}
			fmt.Fprintf(w, "%s\t%s\n", p.Name, desc)
		}
	}
}

type label struct {
	name  string
	value int
}

// namedValues lists a property's named values, skipping unnamed ones.
func namedValues(p Property) []label {
	var out []label
	for i, v := range p.Values {
		if v != "" {
			out = append(out, label{v, i})
		}
	}
	return out
}

// short cuts a description to its first sentence, and at most 60 bytes, for
// a completion menu.
func short(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) > 60 {
		s = strings.TrimSpace(s[:57]) + "..."
	}
	return s
}

const bashCompletion = `# bash completion for gbmonctl. Install with:
#   gbmonctl completion bash > ~/.local/share/bash-completion/completions/gbmonctl
_gbmonctl() {
	local cur=${COMP_WORDS[COMP_CWORD]} out IFS=$'\n'
	out=$(command gbmonctl __complete "${COMP_WORDS[@]:1:COMP_CWORD}" 2>/dev/null) || return
	if [[ $out == __FILES__ ]]; then
		compopt -o filenames 2>/dev/null
		COMPREPLY=($(compgen -f -- "$cur"))
		return
	fi
	COMPREPLY=($(compgen -W "$(printf '%s\n' "$out" | cut -f1)" -- "$cur"))
}
complete -F _gbmonctl gbmonctl
`

const fishCompletion = `# fish completion for gbmonctl. Install with:
#   gbmonctl completion fish > ~/.config/fish/completions/gbmonctl.fish
function __gbmonctl_complete
    set -l words (commandline -xpc)[2..-1] (commandline -ct)
    set -l out (command gbmonctl __complete $words 2>/dev/null)
    if test "$out" = __FILES__
        __fish_complete_path (commandline -ct)
        return
    end
    printf '%s\n' $out
end
complete -c gbmonctl -f -a '(__gbmonctl_complete)'
`

func cmdCompletion(w io.Writer, shell string) error {
	switch shell {
	case "bash":
		io.WriteString(w, bashCompletion)
	case "fish":
		io.WriteString(w, fishCompletion)
	default:
		return fmt.Errorf("no completion for %q; use bash or fish", shell)
	}
	return nil
}
