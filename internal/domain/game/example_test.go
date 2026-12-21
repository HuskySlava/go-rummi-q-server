package game_test

import (
	"fmt"
	"log"
	"math/rand/v2"
	"strings"

	"go-rummi-q-server/internal/domain/game"
)

// tiles returns the tiles with the ids, which are separated by spaces.
func tiles(ids string) []game.Tile {
	var list []game.Tile
	for _, id := range strings.Fields(ids) {
		t, err := game.ParseTile(id)
		if err != nil {
			log.Fatalf("%s: %v", id, err)
		}
		list = append(list, t)
	}
	return list
}

func ExampleParseTile() {
	t, err := game.ParseTile("r07a")
	fmt.Println(t, t.Color(), t.Number(), err)

	_, err = game.ParseTile("r14a")
	fmt.Println(err)
	// Output:
	// r07a RED 7 <nil>
	// unknown tile id
}

func ExampleClassify() {
	names := map[game.Kind]string{game.Invalid: "invalid", game.Run: "run", game.Group: "group"}
	for _, ids := range []string{
		"r07a j1 r09b",   // the joker stands for the red 8
		"r07a b07a k07b", // three colours
		"r12a r13a r01a", // 1 is always low
	} {
		kind, value := game.Classify(tiles(ids))
		fmt.Println(names[kind], value)
	}
	// Output:
	// run 24
	// group 21
	// invalid 0
}

// Two seats make their initial melds. The seed decides the racks and who starts,
// so the game is the same every time.
func ExampleGame() {
	g, err := game.New([]int{0, 1}, rand.New(rand.NewPCG(59, 0)))
	if err != nil {
		log.Fatal(err)
	}

	for _, meld := range []string{"b12b k12a p12b", "b10a b11a b12a"} {
		seat := g.TurnSeat()
		// A play is the whole new table, not only the new meld.
		if err := g.Play(seat, append(g.Table(), tiles(meld))); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("seat %d has %d tiles left, table %v\n", seat, g.TileCount(seat), g.Table())
	}
	fmt.Printf("next is seat %d, %d tiles in the pool\n", g.TurnSeat(), g.PoolSize())
	// Output:
	// seat 0 has 11 tiles left, table [[b12b k12a p12b]]
	// seat 1 has 11 tiles left, table [[b12b k12a p12b] [b10a b11a b12a]]
	// next is seat 0, 78 tiles in the pool
}
