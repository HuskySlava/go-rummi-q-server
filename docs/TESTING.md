# Rummi Q testing

```sh
go test -race ./...
```

This runs everything but the search for new fuzz inputs, the benchmarks and the tests against a real Redis. It needs no network, no Redis and no setup. The three checks for a pull request are in [Contributing](../CONTRIBUTING.md#checks).

## The kinds of tests

| Kind | What it does | Where |
|---|---|---|
| Table | One line per case, for rules, settings and requests | Everywhere, such as `TestClassify` and `TestPlayRefused` in `internal/domain/game` |
| Random games | Plays 300 random games with legal and illegal moves, and checks all tiles after each move | `TestRandomGames` in `internal/domain/game` |
| Model check | Makes every possible move in a tiny game, up to 6 moves deep, and compares the outcome with a second, independent version of the rules | `TestModel` in `internal/domain/game` |
| Fuzz | Feeds in any bytes and checks what must always be true | The four targets below |
| Soak | Lets bots play 200 games, and runs 50 lobbies at the same time to find deadlocks and leaks | `TestSoak` in `internal/domain/bot` and in `internal/domain/lobbies` |
| Security | Attacks a real server over real connections: cheats, leaks, false identities, abuse. After every test it checks that no token got out | `security_*_test.go` in `internal/transport/http` |
| Protocol | Compares what the server sends with the examples in [the protocol](PROTOCOL.md) | `internal/transport/http`, with the helpers in `internal/protocoltest` |
| Storage | One suite that every store must pass | `internal/store/storetest` |
| Configuration | Checks the workflow, the Dockerfile and the compose file as text. It starts no container | `internal/ci` |
| Documents | Checks links, environment variables, doc comments and the JSON in the protocol | `internal/docs` |
| Examples | Code for the Go doc that is also run | `example_test.go` in `internal/domain/game` |

To run one kind, name the test and its package. `-v` shows what it counted:

```sh
go test -race -v -run '^TestModel$' ./internal/domain/game
go test -race -v -run '^TestSoak$' ./internal/domain/bot ./internal/domain/lobbies
go test -race -run '^Test(Cheat|Leak|Identity|Abuse)' ./internal/transport/http
```

### Fuzz tests
A normal test run tries only the known inputs: those in the code, and the files in `testdata/fuzz`. To look for new ones, run one target at a time:

```sh
go test -run='^$' -fuzz='^FuzzClassify$' -fuzztime=20s ./internal/domain/game
```

| Target | Package |
|---|---|
| `FuzzParseTile`, `FuzzClassify`, `FuzzPlay` | `./internal/domain/game` |
| `FuzzClientMessage` | `./internal/transport/http` |

When Go finds an input that fails, it writes it to `testdata/fuzz` in the package. Commit that file together with the fix, and it is tested from then on. CI runs each target for 20 seconds after every push to `main`.

### With a real Redis
The storage suite always runs against the memory store. To run it against Redis too:

```sh
RQ_TEST_REDIS_ADDR=localhost:6379 go test -race -count=1 ./internal/store/...
```

The tests use keys with a prefix of their own and delete them at the end. Still, don't use the Redis of a real server. The server itself ignores this variable.

### Benchmarks
See [Performance](PERFORMANCE.md#measure).

## Add a rules case
Tiles are written as ids with spaces in between. The helpers check them, so a typo fails the test.

**About one meld:** add a line to `TestClassify` in `internal/domain/game/meld_test.go`, with a name, the tiles, the kind and the value:

```go
{"run, joker in the middle", "r07a j1 r09a", Run, 24},
```

**About a refused play:** add a line to `TestPlayRefused` in `internal/domain/game/game_test.go`. The group `r07a b07a k07a` is on the table, and the racks are at the top of the test. The line has a name, the seat that plays, whether seat 0 has melded, the whole new table, and the code to expect:

```go
{"tile from the pool", 0, true, []string{group + " p07b"}, CodeTilesNotOwned},
```

The test also checks that the refused play has changed nothing.

**About any other situation:** describe it with `position`, and build a game from it. All tiles that you don't name are in the pool, so the game always has all 106:

```go
g := position{
	racks:  []string{"r06a b10a b11a k01a", "k02b"},
	table:  []string{"r05a j1 r07a"},
	melded: []bool{true, false},
}.build(t)
mustPlay(t, g, 0, "r05a r06a r07a", "b10a b11a j1")
checkLast(t, g, 0, ActionPlay, "r06a b10a b11a")
```

`turn` picks who moves, as an index and not as a seat number. `seats` gives other seat numbers than 0, 1 and so on. `emptyPool` leaves nothing to draw: it puts the unused tiles on the table as one list, which is no valid meld. `checkRefused` expects a refusal.

If the rule changes what is allowed, change the model in `model_test.go` too. It has its own version of the rules on purpose, and must not call `Classify`.

## The fake clock
No test sleeps. Code that waits takes a `clock.Clock`, and tests give it the one from `internal/clock/clocktest`, which stands still until the test moves it:

```go
c := clocktest.New(start)
m := NewManager(c, random, ThinkTime{}, 0, results, logger)
// ... start a game with a turn time of 60 seconds ...
c.Advance(60 * time.Second) // the turn times out in here
```

- `Advance` runs all timers that are due by then, one after the other, on the goroutine of the test. When it returns, everything has happened. `Advance(0)` runs what is due now.
- `Pending` says how many timers are waiting. A lobby must never have more than one.
- `WaitPending` waits until another goroutine has started a timer, for tests with real sockets.

In `internal/domain/lobbies/timer_test.go`, `newTimed` and `startTimed` return a lobby with its clock, and helpers such as `advance` and `wantTimeout`.

Chance is fixed too: tests pass a seeded random source, so the same seed gives the same racks. `ThinkTime{}` makes the bots move without waiting, and the `0` after it makes them play without steps.

The deadlines of sockets are the exception: they use the real time. `TestWSIdle` therefore sets an `IdleTimeout` of 50 milliseconds, and the timeouts in the helpers only end a test that would hang.
