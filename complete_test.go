package main

import (
	"flag"
	"strings"
	"testing"
)

// completions returns the words __complete offers for words, without
// descriptions.
func completions(words ...string) []string {
	var b strings.Builder
	fs := flag.NewFlagSet("gbmonctl", flag.ContinueOnError)
	defineFlags(fs, &globals{}, &legacyArgs{})
	complete(&b, fs, words)
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line != "" {
			out = append(out, strings.SplitN(line, "\t", 2)[0])
		}
	}
	return out
}

func has(list []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, l := range list {
			found = found || l == w
		}
		if !found {
			return false
		}
	}
	return true
}

func TestComplete(t *testing.T) {
	saved := listConnectors
	defer func() { listConnectors = saved }()
	listConnectors = func() []connector { return nil }
	cases := []struct {
		words []string
		want  []string
		not   []string
	}{
		{[]string{""}, []string{"list", "get", "set", "completion"}, nil},
		{[]string{"-"}, []string{"-monitor", "-force", "-n"}, []string{"-prop", "-val", "-get", "-mon"}},
		{[]string{"set", ""}, []string{"pip-mode", "kvm-switch"}, []string{"kvm-upstream"}},
		{[]string{"get", ""}, []string{"pip-mode", "kvm-upstream"}, []string{"kvm-switch"}},
		{[]string{"get", "pip-mode", ""}, nil, []string{"pip-mode", "off"}},
		{[]string{"set", "pip-mode", ""}, []string{"off", "pip", "pbp"}, nil},
		{[]string{"set", "kvm-switch", ""}, []string{"switch"}, []string{""}},
		{[]string{"-model", "M34WQ", "set", "colour-mode", ""}, []string{"user"}, nil},
		{[]string{"toggle", "pip-mode", "off", ""}, []string{"pbp"}, nil},
		{[]string{"-monitor", ""}, []string{"all"}, nil},
		{[]string{"-model", ""}, []string{"M34WQ"}, nil},
		{[]string{"-force", "set", ""}, []string{"pip-mode"}, nil},
		{[]string{"restore", ""}, []string{completeFiles}, nil},
		{[]string{"diff", "a.json", ""}, []string{completeFiles}, nil},
		{[]string{"scan", "-prefix", ""}, []string{"e0"}, nil},
		{[]string{"scan", "-prefix", "e0", ""}, []string{completeFiles}, nil},
		{[]string{"completion", ""}, []string{"bash", "fish"}, nil},
	}
	for _, c := range cases {
		got := completions(c.words...)
		if !has(got, c.want...) {
			t.Errorf("%q: got %q, want %q", c.words, got, c.want)
		}
		for _, n := range c.not {
			if has(got, n) {
				t.Errorf("%q: got %q, which shouldn't have %q", c.words, got, n)
			}
		}
	}
}

func TestCompleteMonitorNames(t *testing.T) {
	saved := listConnectors
	defer func() { listConnectors = saved }()
	listConnectors = func() []connector {
		return []connector{{Name: "DP-1", Serial: "0x1234", Model: "M34WQ"}, {Name: "HDMI-A-1", Serial: "0x5678", Model: "M28U"}}
	}
	if got := completions("-monitor", ""); !has(got, "DP-1", "HDMI-A-1", "all") || len(got) != 3 {
		t.Errorf("monitor names: got %q", got)
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "fish"} {
		var b strings.Builder
		if err := cmdCompletion(&b, sh); err != nil || !strings.Contains(b.String(), "__complete") {
			t.Errorf("%s: %v", sh, err)
		}
	}
	if err := cmdCompletion(&strings.Builder{}, "zsh"); err == nil {
		t.Error("zsh should be refused")
	}
}
