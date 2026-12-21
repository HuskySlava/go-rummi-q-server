package game

// Player is one player in a game, with the tiles in their hand.
type Player struct {
	ID         string
	Name       string
	Ready      bool
	WinAmount  int
	LoseAmount int
	WinRate    float32
	Hand       []Tile
}
