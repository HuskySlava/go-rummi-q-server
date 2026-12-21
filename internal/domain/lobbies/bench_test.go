package lobbies

import (
	"testing"
	"time"
)

func BenchmarkView(b *testing.B) {
	l := midGame(b)
	b.ReportAllocs()
	for b.Loop() {
		l.View(0)
	}
}

// midGame returns a lobby with 4 seats and about 60 tiles on the table.
func midGame(b *testing.B) *Lobby {
	b.Helper()
	const think = time.Second
	m, c := newThinkingManager(ThinkTime{Min: think, Max: think})
	l := startBots(b, m, 0)
	for l.View(0).Lobby.Status == StatusPlaying {
		tiles := 0
		for _, meld := range l.View(0).Game.Table {
			tiles += len(meld)
		}
		if tiles >= 60 {
			return l
		}
		c.Advance(think) // one move
	}
	b.Fatal("the game ended with less than 60 tiles on the table")
	return nil
}
