package main

// The known-codes list: for each model, the e0 sub-addresses that have
// answered a search. A search through all 256 takes minutes, mostly on the
// ones that don't answer, so learn searches only when there's no list yet.
// Each search adds to the list and never removes from it, so a code that a
// search misses once isn't lost.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type knownCodes struct {
	Model   string   `json:"model"`
	Updated string   `json:"updated"`
	Codes   []string `json:"codes"` // as in scan files, such as e00e
}

func knownCodesPath(model string) string {
	dir, err := os.UserCacheDir()
	if err != nil || model == "" {
		return ""
	}
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '_'
	}, model)
	return filepath.Join(dir, "gbmonctl", "codes-"+safe+".json")
}

// loadKnownCodes returns the model's known e0 codes, sorted, or nil.
func loadKnownCodes(model string) []uint16 {
	path := knownCodesPath(model)
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var k knownCodes
	if json.Unmarshal(b, &k) != nil {
		return nil
	}
	var out []uint16
	for _, c := range k.Codes {
		if n, err := strconv.ParseUint(c, 16, 16); err == nil && n>>8 == gigabytePrefix {
			out = append(out, uint16(n))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// addKnownCodes adds the e0 codes that answered a search to the model's list.
func addKnownCodes(model string, found map[string]reading) {
	path := knownCodesPath(model)
	if path == "" {
		return
	}
	set := map[uint16]bool{}
	for _, c := range loadKnownCodes(model) {
		set[c] = true
	}
	for k := range found {
		if n, err := strconv.ParseUint(k, 16, 16); err == nil && n>>8 == gigabytePrefix {
			set[uint16(n)] = true
		}
	}
	k := knownCodes{Model: model, Updated: time.Now().Format(time.RFC3339)}
	for c := range set {
		k.Codes = append(k.Codes, codeKey(c))
	}
	sort.Strings(k.Codes)
	b, _ := json.MarshalIndent(k, "", " ")
	if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, append(b, '\n'), 0o644)
	}
}
