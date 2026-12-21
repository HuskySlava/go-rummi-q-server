package bot

import (
	"testing"
	"time"
)

// benchmarkGames is how many of the soak games BenchmarkBotMove takes its
// positions from.
const benchmarkGames = 20

// BenchmarkBotMove goes through the positions of whole games. It also reports
// the slowest one: that is how long a lobby can be locked.
func BenchmarkBotMove(b *testing.B) {
	positions := recordPositions(b, benchmarkGames)
	slowest := slowestMove(positions)

	b.ReportAllocs()
	r := newRand(1)
	next := 0
	for b.Loop() {
		Move(positions[next], r)
		next = (next + 1) % len(positions)
	}
	b.ReportMetric(float64(slowest.Nanoseconds()), "slowest-ns")
}

// recordPositions returns every position that a bot sees in the first soak games.
func recordPositions(b *testing.B, games uint64) []View {
	b.Helper()
	var positions []View
	for seed := range games {
		playGame(b, seed, 2+int(seed%3), func(v View) { positions = append(positions, v) })
	}
	return positions
}

// slowestMove returns the time of the slowest position.
func slowestMove(positions []View) time.Duration {
	measure := func(v View) time.Duration {
		r := newRand(1)
		start := time.Now()
		Move(v, r)
		return time.Since(start)
	}

	var slowest time.Duration
	for _, v := range positions {
		if took := measure(v); took > slowest {
			// Again, in case something else held up the first try.
			slowest = max(slowest, min(took, measure(v), measure(v)))
		}
	}
	return slowest
}
