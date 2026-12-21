# Rummi Q performance

What the hot paths cost, and what was done about it. The machine is left out on purpose: compare the columns with each other, not with numbers from elsewhere.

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
Go 1.25.4. **These were taken with the race detector on**, by running the benchmarks from inside a test, not with the command above. So the times are too high, and only good to compare before with after. They are medians of 5 runs, for `BotMove` of 3.

| Benchmark | ns/op before | ns/op after | B/op before | B/op after | allocs/op before | allocs/op after |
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
A bot moves while its lobby is locked, so a move must take less than 50 ms. The slowest of the 19,855 positions in the bots' soak test took 2.3 ms, with the race detector on. So the limit of a search stays at 10,000 steps (`maxNodes` in `internal/domain/bot/search.go`). It counts steps and not time, because the same position must always give the same move.
