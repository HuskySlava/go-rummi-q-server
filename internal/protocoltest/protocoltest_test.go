package protocoltest

import (
	"encoding/json"
	"testing"
)

func TestDiff(t *testing.T) {
	tests := []struct {
		name      string
		want, got string
		shape     int // differences for SameShape
		keys      int // differences for SameKeys
	}{
		{"other values", `{"a": 1, "b": ["x"]}`, `{"b": ["y", "z"], "a": 2}`, 0, 0},
		{"missing key", `{"a": 1, "b": 2}`, `{"a": 1}`, 1, 1},
		{"extra key", `{"a": 1}`, `{"a": 1, "b": 2}`, 1, 1},
		{"extra null key", `{"a": 1}`, `{"a": 1, "b": null}`, 1, 1},
		{"other kind", `{"a": 1}`, `{"a": "1"}`, 1, 1},
		{"null for an object", `{"a": {}}`, `{"a": null}`, 1, 0},
		{"object for null", `{"a": null}`, `{"a": {}}`, 1, 0},
		{"null for an array", `{"a": []}`, `{"a": null}`, 1, 0},
		{"empty array wanted", `[]`, `[1, "a"]`, 0, 0},
		{"empty array got", `[1]`, `[]`, 0, 0},
		{"every element is checked", `[{"a": 1}]`, `[{"a": 1}, {}, {"b": 1}]`, 3, 3},
		{"null deep down", `[{"a": 1}]`, `[{"a": null}]`, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want, got any
			if err := json.Unmarshal([]byte(tt.want), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.got), &got); err != nil {
				t.Fatal(err)
			}
			if diffs := diff("$", want, got, false); len(diffs) != tt.shape {
				t.Errorf("shape: got %d differences, want %d: %v", len(diffs), tt.shape, diffs)
			}
			if diffs := diff("$", want, got, true); len(diffs) != tt.keys {
				t.Errorf("keys: got %d differences, want %d: %v", len(diffs), tt.keys, diffs)
			}
		})
	}
}
