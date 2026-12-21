package game

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func mustParse(t testing.TB, id string) Tile {
	t.Helper()
	tile, err := ParseTile(id)
	if err != nil {
		t.Fatalf("ParseTile(%q) error: %v", id, err)
	}
	return tile
}

func TestParseTileAcceptsThePool(t *testing.T) {
	for _, want := range NewPool() {
		if got := mustParse(t, want.ID()); got != want {
			t.Errorf("ParseTile(%q) = %#v, want %#v", want.ID(), got, want)
		}
	}
}

func TestTileMethods(t *testing.T) {
	tests := []struct {
		id     string
		color  Color
		number int
		joker  bool
		points int
	}{
		{"r07a", ColorRed, 7, false, 7},
		{"b01b", ColorBlue, 1, false, 1},
		{"k13b", ColorBlack, 13, false, 13},
		{"p10a", ColorPurple, 10, false, 10},
		{"j1", ColorJoker, 0, true, 30},
		{"j2", ColorJoker, 0, true, 30},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			tile := mustParse(t, tt.id)
			if tile.ID() != tt.id || tile.String() != tt.id {
				t.Errorf("ID() = %q, String() = %q, want %q", tile.ID(), tile.String(), tt.id)
			}
			if got := tile.Color(); got != tt.color {
				t.Errorf("Color() = %q, want %q", got, tt.color)
			}
			if got := tile.Number(); got != tt.number {
				t.Errorf("Number() = %d, want %d", got, tt.number)
			}
			if got := tile.IsJoker(); got != tt.joker {
				t.Errorf("IsJoker() = %v, want %v", got, tt.joker)
			}
			if got := tile.Points(); got != tt.points {
				t.Errorf("Points() = %d, want %d", got, tt.points)
			}
		})
	}
}

func TestParseTileErrors(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{"wrong letter", "x07a"},
		{"number zero", "r00a"},
		{"number too high", "r14a"},
		{"wrong copy", "r07c"},
		{"joker zero", "j0"},
		{"third joker", "j3"},
		{"empty", ""},
		{"very long", strings.Repeat("r07a", 100_000)},
		{"one digit", "r7a"},
		{"upper case", "R07a"},
		{"sign", "r+7a"},
		{"space", " r07a"},
		{"old id", "RED-5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tile, err := ParseTile(tt.id)
			if err == nil {
				t.Fatal("ParseTile() returned no error")
			}
			if tile != (Tile{}) {
				t.Errorf("ParseTile() = %v with an error, want the zero tile", tile)
			}
			if len(err.Error()) > 100 {
				t.Errorf("the error message has %d bytes, want a short one", len(err.Error()))
			}
		})
	}
}

func FuzzParseTile(f *testing.F) {
	pool := make(map[string]Tile)
	for _, t := range NewPool() {
		pool[t.ID()] = t
	}
	f.Add(strings.Repeat("r07a", 10_000)) // too long for a seed file

	f.Fuzz(func(t *testing.T, id string) {
		tile, err := ParseTile(id)
		want, valid := pool[id]
		if (err == nil) != valid {
			t.Fatalf("ParseTile(%q) error = %v, but the id is in the pool: %v", id, err, valid)
		}
		if tile != want { // the zero tile if it is not in the pool
			t.Errorf("ParseTile(%q) = %#v, want %#v", id, tile, want)
		}
		if valid && tile.ID() != id {
			t.Errorf("ParseTile(%q).ID() = %q", id, tile.ID())
		}
	})
}

func TestTileJSONRoundTrip(t *testing.T) {
	want := NewPool()
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("Marshal() error: %v", err)
	}
	var got []Tile
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal() error: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("round trip = %v, want %v", got, want)
	}
}

func TestTileMarshalJSON(t *testing.T) {
	data, err := json.Marshal(mustParse(t, "r07a"))
	if err != nil {
		t.Fatalf("Marshal() error: %v", err)
	}
	if string(data) != `"r07a"` {
		t.Errorf("Marshal() = %s, want %q", data, "r07a")
	}

	if data, err := json.Marshal(Tile{}); err == nil {
		t.Errorf("Marshal(zero tile) = %s, want an error", data)
	}
}

func TestTileUnmarshalJSONErrors(t *testing.T) {
	for _, data := range []string{`"r14a"`, `""`, `7`, `null`, `{}`} {
		t.Run(data, func(t *testing.T) {
			before := mustParse(t, "k13b")
			got := before
			if err := json.Unmarshal([]byte(data), &got); err == nil {
				t.Errorf("Unmarshal(%s) returned no error", data)
			}
			if got != before {
				t.Errorf("Unmarshal(%s) changed the tile to %v", data, got)
			}
		})
	}
}
