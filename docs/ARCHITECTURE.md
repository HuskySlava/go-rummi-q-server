# Rummi Q architecture

How the server is built, for someone who wants to change it. The game itself is in [the rules](RULES.md), and what the client sees is in [the protocol](PROTOCOL.md).

The server is one process. Lobbies and running games are in its memory. Only players and the leaderboard go to the store, which can be Redis.

## Packages

| Package | What it owns |
|---|---|
| `cmd` | The binary: flags, signals, and putting everything together. Also the client of `-healthcheck` |
| `internal/config` | Settings: defaults, the YAML file, the environment |
| `internal/domain/game` | Tiles, melds and one game with all its rules. No I/O, no clock, no locks |
| `internal/domain/bot` | What a bot does in its turn. Pure too: a bot gets only what a human in its seat would see |
| `internal/domain/lobbies` | Lobbies: seats, host, the game in progress, the timer, the bots' turns, and each seat's view. The `Manager` finds lobbies by code |
| `internal/players` | Creates players and checks tokens |
| `internal/store` | Players and leaderboard results behind the interface `Store`, in memory or in Redis |
| `internal/ratelimit` | Token buckets, for one client or per key |
| `internal/clock` | The time and timers behind an interface |
| `internal/transport/http` | HTTP routes and their middleware, WebSockets, JSON. The package name is `transport` |

Only tests use these:

| Package | What it owns |
|---|---|
| `internal/clock/clocktest` | A clock that tests move by hand |
| `internal/gametest` | A simple player for tests that play whole games |
| `internal/protocoltest` | Compares JSON with the examples in the protocol |
| `internal/store/storetest` | The test suite that every store must pass |
| `internal/docs` | Tests of the documents and doc comments |
| `internal/ci` | Tests of the GitHub workflow files, the Dockerfile and the compose file |

The imports point one way: `transport` uses `lobbies`, `lobbies` uses `game` and `bot`, `bot` uses `game`, and `game` uses none of the others.

## The path of a move

```mermaid
sequenceDiagram
    participant C as Client
    participant S as Socket (wsHandler, wsConn)
    participant R as room
    participant L as Lobby
    participant G as Game
    participant O as All connected clients

    C->>S: play with the whole new table
    S->>S: serve reads it, decodeClientMessage checks its form
    S->>R: handleMessage calls act
    Note over R: locks room.mu
    R->>L: Play(seat, table)
    Note over L: locks Lobby.mu
    L->>L: is it this seat's turn? parse the tile ids
    L->>G: Play(seat, melds)
    alt refused
        G-->>L: PlayError, nothing has changed
        L-->>S: Error with a code and a detail
        S-->>C: error, to the sender only
    else accepted
        G-->>L: table, rack and turn are new
        L->>L: raise the version, restart the timer
        L-->>R: ok
        loop every connected seat
            R->>L: View(seat)
            L-->>R: state with only this seat's rack
            R->>S: enqueue on the socket of the seat
        end
        Note over R: unlocks room.mu
        S-->>O: writeLoop of each socket sends its state
        S->>L: ReportResults, if the game is over
    end
```

Two kinds of moves don't come from a socket: the timeout of a turn, and the move of a bot. The lobby's timer makes them in `internal/domain/lobbies/timer.go`. A bot's play goes through the same checks as a human's. Afterwards the lobby tells the `Manager`, which calls `hub.changed`, and that sends the new states in the same way.

### While a player arranges
An `arrange` takes a shorter path, because it is no move:
1. `handleMessage` calls `room.arrange` and not `act`, so no `state` follows.
2. `Lobby.Arrange` checks the turn and the tiles, and keeps the table in memory until the turn ends. It doesn't call `changed`: the version, the timer and the game stay as they are.
3. The room sends it to all other clients, 5 times a second at most for each seat (`internal/transport/http/ws_arrange.go`). Over the limit it starts a timer, which sends the newest table when there is room again.

A client that connects in the middle of a turn gets the last table right after its `state`.

**No `arranging` follows the `state` that ends its turn.** Every one is sent with `room.mu` held, and read from the lobby at that moment. When the turn ends, the lobby forgets the table before the new state is sent, so a late timer finds nothing.

A bot decides on its play once, and `bot.Steps` splits it into one table per meld. The lobby's timer shows them one by one through the same check as a human's `arrange`, and then makes the play. A step doesn't raise the version. The `Manager` reports it to `hub.arranged`. If something else changes the lobby in between, the steps go on at the planned times.

## The rules that keep it correct

**The server decides everything.** A play names only the table that the player wants. The game works out which tiles are new and whether they come from the player's rack. The seat comes from the token and not from the message.

**The game is pure.** `Game` is a plain state machine. It takes its random source as an argument and doesn't keep it. A refused move changes nothing.

**One lock per lobby.** `Lobby.mu` guards the lobby and its game, so there is only one move at a time. The other locks:
- `room.mu` belongs to the connections of one lobby. It is taken before `Lobby.mu` and covers a whole step: the change, and queueing the new state for every client. So every client gets its states in order.
- The lock of the `hub` guards the list of rooms. It is never held together with either of the two above.
- The lock of the `Manager` guards the list of lobbies. It is never held together with `Lobby.mu`.
- The store is never called with `Lobby.mu` or `room.mu` held, so a slow Redis doesn't stop a game.

**One timer per lobby.** Every change goes through `Lobby.changed`, which raises the version and starts the timer again for whatever is due next. A timer that fires for an older version does nothing. That decides who wins when a move and the timeout come at the same time.

**Slow clients don't hold up others.** Sending only puts a message in the socket's queue. A client whose queue of 16 messages is full is disconnected.

**Every way in has a limit.** `limitRate` counts requests per address and route, `sockets` counts open WebSockets per address and per player, and each `wsConn` counts its messages. All of them take the address from `clientIP`, which is the only place that reads `X-Forwarded-For`. The `warner` logs what is wrong with an address and which limit refuses, at most once a minute each.

**A panic stays where it happens.** Requests, sockets and timers each recover their own. Code that runs on a goroutine of its own needs a recover too, or a panic there ends the server.

**A rack has one way out.** Only `Lobby.View` puts a rack in a message, and only that of the seat it is for. The one exception is on purpose: `Lobby.Arranging` has the rack tiles that the player on turn has put on the table for now, and no others. Errors never name a tile, and logs never have tiles or tokens.

**Time and chance come from outside.** `lobbies.NewManager` takes the clock and the random source, and `transport.Deps` has the clock for the `hello` timeout, the limit for `arrange`, the rate limits and the durations in the log. There are two exceptions:
- `players.NewService` always uses `crypto/rand` and the real time. Its own tests replace them inside the package.
- The deadlines for reading from and writing to a socket use the real time, because the network connection itself enforces them.

## How a lobby lives and dies

1. **Created** with `POST /api/lobbies`. Nobody has a seat yet, not even the player who created it.
2. **Waiting.** The first player who says `hello` becomes the host. Players join, get ready, and the host may add bots. When a human leaves, or is disconnected for 30 seconds, the seat is free again. If that was the host, the human in the lowest seat is the new one. If the last human's seat is freed after a disconnect, the bots go too and the empty lobby waits for a new host.
3. **Playing** after the host's `start`. Nobody new can join. The seats stay, also those of players who leave or lose their connection, and both can come back with `hello`:
   - A player who left has their turns timed out at once.
   - A disconnected player has the normal turn time, or 60 seconds in a lobby without one.
4. **Finished** when a rack is empty, or the pool is empty and everyone has passed in a row. The results of the humans go to the leaderboard. The host can start a **rematch**, and then the lobby is playing again. The host doesn't change any more once a game has started.
5. **Removed**, in every status, when:
   - the last human sends `leave`;
   - no human has been connected for 10 minutes, counted from the creation for a lobby that nobody joins;
   - its timer panics, because nothing would go on without it.

   Its code is unknown from then on. A game that wasn't finished counts for nobody.

A restart of the server removes all lobbies.

## Where to add things

**A new rule of the game**
1. Write it down in [the rules](RULES.md). The client mirrors the rules, so agree on the change with it.
2. A rule about a single meld goes in `Classify` in `internal/domain/game/meld.go`. A rule about a turn goes in `internal/domain/game/game.go`.
3. If a play can be refused for a new reason, add a code in `errors.go` with a message. The client sees it as the `detail` of `invalid_play`, so this changes the protocol: see the next list.
4. Add a case to `TestClassify` or `TestPlayRefused`: see [Testing](TESTING.md#add-a-rules-case). The bots look for their moves in `internal/domain/bot` and may need the rule too.

**A new message from the client**
1. Agree on it with the client, and change [the protocol](PROTOCOL.md) in both repos: see [Contributing](../CONTRIBUTING.md#the-protocol-is-shared).
2. Add the type and its fields in `internal/transport/http/ws_message.go`. `decodeClientMessage` refuses a message that lacks a field.
3. Write a method of `Lobby` that takes the lock, checks the status and the seat, makes the change and calls `changed`. Return an `*Error` if it is refused.
4. Map the type to that method in `handleMessage` in `ws.go`.
5. Test the method in `internal/domain/lobbies`, and the message in `ws_test.go`.

**A new field in the state** goes in `internal/domain/lobbies/state.go`, and is a change of the protocol too. Every client gets it, so ask first who may know it.
