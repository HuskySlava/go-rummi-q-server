package game

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Color is the colour of a tile.
type Color string

// The four tile colours, and the one that marks a joker.
const (
	ColorRed    Color = "RED"
	ColorBlue   Color = "BLUE"
	ColorBlack  Color = "BLACK"
	ColorPurple Color = "PURPLE"
	ColorJoker  Color = "JOKER"
)

// jokerPoints is what a joker left in a rack costs.
const jokerPoints = 30

var errUnknownTile = errors.New("unknown tile id")

// tilesByID holds every valid tile. It is never written after start-up.
var tilesByID = indexTiles(NewPool())

// Tile is one of the 106 tiles. Tiles are comparable; the zero Tile is not a
// valid tile.
type Tile struct {
	id     string
	color  Color
	number uint8
	index  uint8 // place in NewPool plus 1, so an array can replace a map
}

// ParseTile returns the tile with the given id. It is the only way to get a
// tile from outside input, and refuses anything but the 106 ids.
func ParseTile(id string) (Tile, error) {
	t, ok := tilesByID[id]
	if !ok {
		// The id is left out: it is untrusted and may be very long.
		return Tile{}, errUnknownTile
	}
	return t, nil
}

// ID returns the tile id, such as "r07a" or "j1".
func (t Tile) ID() string { return t.id }

// String returns the tile id.
func (t Tile) String() string { return t.id }

// Color returns the tile's colour, ColorJoker for a joker.
func (t Tile) Color() Color { return t.color }

// Number returns the tile's number, 0 for a joker.
func (t Tile) Number() int { return int(t.number) }

// IsJoker reports whether the tile is a joker.
func (t Tile) IsJoker() bool { return t.color == ColorJoker }

// Points returns what the tile counts in a rack: its number, 30 for a joker.
func (t Tile) Points() int {
	if t.IsJoker() {
		return jokerPoints
	}
	return t.Number()
}

// MarshalJSON encodes the tile as its id.
func (t Tile) MarshalJSON() ([]byte, error) {
	if t.id == "" {
		return nil, errors.New("cannot encode the zero tile")
	}
	return json.Marshal(t.id)
}

// UnmarshalJSON decodes a tile id, with the same checks as ParseTile.
func (t *Tile) UnmarshalJSON(data []byte) error {
	// A JSON null leaves id empty, which ParseTile refuses.
	var id string
	if err := json.Unmarshal(data, &id); err != nil {
		return fmt.Errorf("decode tile: %w", err)
	}
	parsed, err := ParseTile(id)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

func indexTiles(tiles []Tile) map[string]Tile {
	index := make(map[string]Tile, len(tiles))
	for _, t := range tiles {
		index[t.id] = t
	}
	return index
}
