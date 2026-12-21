package game

import (
	"strings"
	"testing"
)

func TestGeneratePlayerID(t *testing.T) {
	id1, err := GeneratePlayerID()
	if err != nil {
		t.Fatalf("GeneratePlayerID() error: %v", err)
	}

	if len(id1) != 8 {
		t.Errorf("len(id) = %d, want 8", len(id1))
	}
	for i, b := range id1 {
		if strings.IndexByte(playerIDCharset, b) < 0 {
			t.Errorf("id[%d] = %q, not in the player ID charset", i, b)
		}
	}

	id2, err := GeneratePlayerID()
	if err != nil {
		t.Fatalf("second GeneratePlayerID() error: %v", err)
	}
	if id1 == id2 {
		t.Errorf("two calls returned the same id %q", id1[:])
	}
}

func TestConvertRawPlayerID(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		id, err := GeneratePlayerID()
		if err != nil {
			t.Fatalf("GeneratePlayerID() error: %v", err)
		}

		got, err := ConvertRawPlayerID(string(id[:]))
		if err != nil {
			t.Fatalf("ConvertRawPlayerID(%q) error: %v", id[:], err)
		}
		if got != id {
			t.Errorf("ConvertRawPlayerID(%q) = %q", id[:], got[:])
		}
	})

	invalid := []struct {
		name string
		raw  string
	}{
		{"too short", "ABC"},
		{"too long", "ABCDEFGHI"},
		{"wrong character", "ABCD-FGH"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ConvertRawPlayerID(tt.raw); err == nil {
				t.Errorf("ConvertRawPlayerID(%q) returned no error", tt.raw)
			}
		})
	}
}
