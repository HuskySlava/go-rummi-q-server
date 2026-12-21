# Rummi Q performance

What the hot paths cost, and what was done about it. The machine is left out on purpose: don't compare the numbers with others from elsewhere.

## Measure
On an idle machine, without the race detector:

```sh
go test -run '^$' -bench . -benchmem -count=10 ./internal/domain/...
```

| Benchmark | What it does |
|---|---|
| `BenchmarkClassify` | Finds the kind and value of one meld |
| `BenchmarkPlay` | One play on a table of 60 tiles in 14 melds: `melded` adds a tile to a run, `initial` lays a first meld |
| `BenchmarkView` | The state message for one of 4 seats, with 60 tiles on the table |
| `BenchmarkBotMove` | The positions of 20 whole games between bots, one after the other. `slowest-ns` is the slowest of them |

## Numbers
**These are provisional: the command above has not been run yet.** The environment where this was written only allowed `go vet ./...`, `go build ./...` and `go test -race ./...`, and refused `go test -bench`. So a temporary test, which is not in the repo, called the same benchmarks with `testing.Benchmark` under `go test -race ./...`, while the tests of other packages ran too. The command above can't reproduce the table. Replace it with the medians of a real run.

Until then:
- **The allocations are the evidence for the changes below.** The race detector adds none of its own to them that we know of, but a run without it has not confirmed that.
- **The times are not evidence**, not even as a ratio. The race detector slows down every memory access, and some code much more than other code.

Go 1.25.4, medians of 5 runs, for `BotMove` of 3. "Before" is the code without the changes below, but with the options for a tiny game and the tile's number in the pool already there.

| Benchmark | ns/op before (race) | ns/op after (race) | B/op before | B/op after | allocs/op before | allocs/op after |
|---|---:|---:|---:|---:|---:|---:|
| `Classify/run` | 224 | 230 | 0 | 0 | 0 | 0 |
| `Classify/group` | 453 | 322 | 0 | 0 | 0 | 0 |
| `Classify/jokers` | 343 | 304 | 0 | 0 | 0 | 0 |
| `Classify/invalid` | 424 | 291 | 0 | 0 | 0 | 0 |
| `Play/melded` | 64,306 | 11,669 | 28,032 | 3,136 | 35 | 4 |
| `Play/initial` | 81,411 | 18,797 | 30,728 | 3,248 | 41 | 4 |
| `View` | 9,586 | 6,012 | 4,872 | 1,832 | 42 | 9 |
| `BotMove` | 546,726 | 488,459 | 257,721 | 257,230 | 2,807 | 2,803 |

## What changed
- Every tile knows its place in the pool, a small number. `Play` looks tiles up in arrays by that number, not in maps.
- A copy of the table is one array that the melds share, not one array per meld.
- `View` turns the table and the rack into ids directly. Before, it copied both first.
- A group is checked by comparing its tiles, at most 4, without a map.

## Bots
A bot moves while its lobby is locked, so a move must take less than 50 ms. Neither of these times was taken without the race detector, for the reason above:

| Positions | Slowest move (race) |
|---|---:|
| The 20 games of `BenchmarkBotMove`, its `slowest-ns` | 1.6 ms |
| All 200 games of the bots' soak test, 19,855 positions | 2.3 ms |

The second one also came from the temporary test: the benchmark covers only the 20 games. The race detector only adds work, so a move without it should be faster, and 2.3 ms is already far below 50 ms. So the limit of a search stays at 10,000 steps (`maxNodes` in `internal/domain/bot/search.go`). It counts steps and not time, because the same position must always give the same move.
