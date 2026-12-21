// Package protocoltest helps tests compare JSON with the examples in
// docs/PROTOCOL.md.
package protocoltest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// Example returns the named JSON example from the protocol file at path.
func Example(t testing.TB, path, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read protocol: %v", err)
	}
	_, rest, ok := strings.Cut(string(data), "<!-- example: "+name+" -->\n```json\n")
	if !ok {
		t.Fatalf("example %q not found", name)
	}
	block, _, ok := strings.Cut(rest, "\n```")
	if !ok {
		t.Fatalf("example %q is not closed", name)
	}
	return []byte(block)
}

// SameShape fails the test unless both JSON texts have the same kinds of values
// and the same object keys, all the way down. Every element of an array in got
// must look like the first one in want; an empty array matches any array. A
// null matches only null.
func SameShape(t testing.TB, want, got []byte) {
	t.Helper()
	compare(t, want, got, false)
}

// SameKeys is like SameShape, but a null on either side matches anything. It is
// for messages with fields that may be null, such as the state's last move.
func SameKeys(t testing.TB, want, got []byte) {
	t.Helper()
	compare(t, want, got, true)
}

func compare(t testing.TB, want, got []byte, nullMatchesAll bool) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not valid JSON: %v", err)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not valid JSON: %v", err)
	}
	for _, d := range diff("$", w, g, nullMatchesAll) {
		t.Error(d)
	}
}

// diff describes every difference in shape, with the path to it.
func diff(path string, want, got any, nullMatchesAll bool) []string {
	if nullMatchesAll && (want == nil || got == nil) {
		return nil
	}
	if kind(want) != kind(got) {
		return []string{fmt.Sprintf("%s: got %s, want %s", path, kind(got), kind(want))}
	}

	var diffs []string
	switch want := want.(type) {
	case map[string]any:
		got := got.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(want)) {
			value, ok := got[key]
			if !ok {
				diffs = append(diffs, fmt.Sprintf("%s: key %q is missing", path, key))
				continue
			}
			diffs = append(diffs, diff(path+"."+key, want[key], value, nullMatchesAll)...)
		}
		for _, key := range slices.Sorted(maps.Keys(got)) {
			if _, ok := want[key]; !ok {
				diffs = append(diffs, fmt.Sprintf("%s: key %q is not in the protocol", path, key))
			}
		}
	case []any:
		if len(want) == 0 {
			return nil
		}
		for i, value := range got.([]any) {
			diffs = append(diffs, diff(fmt.Sprintf("%s[%d]", path, i), want[0], value, nullMatchesAll)...)
		}
	}
	return diffs
}

// kind names the JSON type of a decoded value.
func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	default:
		return "object"
	}
}
