# Rummi Q protocol

The contract between the server (`go-rummi-q-server`) and the client (`ng-rummi-q-client`). Both repos hold an identical copy of this file. **It is fixed:** don't rename, add or remove fields or messages. Tests in both repos read the JSON examples from this file (the fenced `json` blocks with a `<!-- example: name -->` comment above them), so a mismatch fails a test.

Rules of the game: `docs/RULES.md`.

## General
- All HTTP paths start with `/api`. Bodies are JSON, UTF-8.
- Field names are `snake_case`. Unknown fields in requests are ignored.
- A player proves who they are with a secret token: header `Authorization: Bearer <token>`.
- Errors, HTTP and WebSocket alike, use one shape. `detail` is optional.

<!-- example: error -->
```json
{"error": {"code": "invalid_play", "message": "A meld on the table is not valid.", "detail": "meld_invalid"}}
```

Error codes: `bad_request` (400), `unauthorized` (401), `not_found` (404), `lobby_full` (409), `game_in_progress` (409), `rate_limited` (429), `internal` (500). WebSocket only: `not_host`, `not_your_turn`, `not_ready`, `invalid_play`.

`detail` for `invalid_play`: `meld_invalid`, `tiles_not_owned`, `table_tiles_missing`, `no_tile_played`, `initial_meld_too_low`, `initial_meld_touches_table`, `duplicate_tile`.

## HTTP

### `POST /api/players`
Creates a player. `name`: 1 to 20 characters after trimming, no control characters. 201:

<!-- example: player_created -->
```json
{"player_id": "p_8Qz4mB2x", "name": "Ada", "token": "tok_4f9c1f0e2d7a4c6b8a3e5d1c9b7f2a60"}
```

### `GET /api/players/me`
Needs the token. 200: `{"player_id": "...", "name": "..."}`. The token is never returned again.

### `POST /api/lobbies`
Needs the token. Body: `{"turn_seconds": 60, "hints": true, "tile_counts": true}`; `turn_seconds` allowed 0 (no timer), 30, 60, 120; default 60; `hints` is true or false; default true; `tile_counts` is true or false; default true. 201:

<!-- example: lobby_created -->
```json
{"code": "K7QM2P"}
```

A lobby code has 6 characters from `ABCDEFGHJKMNPQRSTUVWXYZ23456789`. The client shows it and uses it in the address `/lobby/K7QM2P`. The server accepts lower case too.

### `GET /api/lobbies/{code}`
No token. For the join screen. 200:

<!-- example: lobby_info -->
```json
{"code": "K7QM2P", "status": "waiting", "seats_taken": 2, "seats_total": 4}
```

### `GET /api/leaderboard`
No token. Top 50 by score, then wins. Bots are never listed. 200:

<!-- example: leaderboard -->
```json
{"entries": [{"name": "Ada", "games": 12, "wins": 7, "score": 310}]}
```

### `GET /api/health`
200: `{"ok": true}`.

## WebSocket
`GET /api/lobbies/{code}/ws` upgrades to a WebSocket. Every message is one JSON object with a `type`.

The client's first message must be `hello`, within 5 seconds:

<!-- example: c_hello -->
```json
{"type": "hello", "token": "tok_4f9c1f0e2d7a4c6b8a3e5d1c9b7f2a60"}
```

- If the player already has a seat in this lobby, this is a reconnect: they get their seat back.
- Else, if the lobby is `waiting` and has a free seat, they take the lowest free seat. The first player is the host.
- Else the server sends an `error` (`lobby_full` or `game_in_progress`) and closes.

After `hello`, and after every change, the server sends each connected player a `state` message with their own view. There are no partial updates of the state. The only other message about a game is `arranging`, below.

### Client messages

<!-- example: c_ready -->
```json
{"type": "ready", "ready": true}
```

<!-- example: c_add_bot -->
```json
{"type": "add_bot"}
```

<!-- example: c_remove_bot -->
```json
{"type": "remove_bot", "seat": 2}
```

<!-- example: c_start -->
```json
{"type": "start"}
```

<!-- example: c_play -->
```json
{"type": "play", "table": [["r07a", "r08a", "r09b"], ["b11a", "k11a", "j1"]]}
```

<!-- example: c_draw -->
```json
{"type": "draw"}
```

<!-- example: c_arrange -->
```json
{"type": "arrange", "table": [["r07a", "r08a", "r09b", "r10a"], ["b11a", "k11a", "j1"]]}
```

<!-- example: c_rematch -->
```json
{"type": "rematch"}
```

<!-- example: c_leave -->
```json
{"type": "leave"}
```

<!-- example: c_ping -->
```json
{"type": "ping"}
```

- `ready`, `add_bot`, `remove_bot`, `start`: only while `waiting`. `add_bot`, `remove_bot` and `start` are for the host only (`not_host`).
- `start` needs 2 to 4 seats and every human ready (`not_ready`). Bots are always ready.
- `play` carries the whole table as the player wants it after their turn: a list of melds, each a list of tile ids in order. The server works out which tiles came from the rack. Rules: `docs/RULES.md`.
- `arrange` shows the other players the table as the player has it right now, before the turn ends. Only the player on turn may send it (`not_your_turn`). `table` has the shape of the one in `play`, but its melds need not be valid, and a meld may have 1 tile. It must hold every tile of the table exactly once, and may also hold tiles of the sender's rack (`bad_request` otherwise). It changes nothing in the game: no version, no timer, no rack. The server passes on at most 5 a second for each player and drops the rest without an error.
- `draw` takes a tile, or passes when the pool is empty.
- `rematch`: only while `finished`, host only. Same seats, new game, status `playing`.
- `leave` frees the seat while `waiting`. During a game the seat stays, and the server plays it like a timed-out player.

### Server messages

<!-- example: s_state_waiting -->
```json
{
  "type": "state",
  "version": 3,
  "lobby": {"code": "K7QM2P", "status": "waiting", "host_seat": 0, "turn_seconds": 60, "hints": true, "tile_counts": true},
  "you": {"seat": 1, "rack": [], "melded": false},
  "seats": [
    {"seat": 0, "name": "Ada", "bot": false, "ready": true, "connected": true, "tiles": 0, "melded": false},
    {"seat": 1, "name": "Linus", "bot": false, "ready": false, "connected": true, "tiles": 0, "melded": false},
    {"seat": 2, "name": "Bot Juno", "bot": true, "ready": true, "connected": true, "tiles": 0, "melded": false}
  ],
  "game": null,
  "result": null
}
```

<!-- example: s_state_playing -->
```json
{
  "type": "state",
  "version": 41,
  "lobby": {"code": "K7QM2P", "status": "playing", "host_seat": 0, "turn_seconds": 60, "hints": true, "tile_counts": true},
  "you": {"seat": 1, "rack": ["r01a", "r02b", "b05a", "k13a", "p09b", "j2"], "melded": true},
  "seats": [
    {"seat": 0, "name": "Ada", "bot": false, "ready": true, "connected": true, "tiles": 9, "melded": true},
    {"seat": 1, "name": "Linus", "bot": false, "ready": true, "connected": true, "tiles": 6, "melded": true},
    {"seat": 2, "name": "Bot Juno", "bot": true, "ready": true, "connected": true, "tiles": 15, "melded": false}
  ],
  "game": {
    "table": [["r07a", "r08a", "r09b"], ["b11a", "k11a", "j1"]],
    "pool": 62,
    "turn_seat": 1,
    "turn_ends_at": "2030-01-01T12:00:45Z",
    "last": {"seat": 0, "action": "play", "tiles": ["r09b"]}
  },
  "result": null
}
```

<!-- example: s_state_finished -->
```json
{
  "type": "state",
  "version": 97,
  "lobby": {"code": "K7QM2P", "status": "finished", "host_seat": 0, "turn_seconds": 60, "hints": true, "tile_counts": true},
  "you": {"seat": 1, "rack": [], "melded": true},
  "seats": [
    {"seat": 0, "name": "Ada", "bot": false, "ready": true, "connected": true, "tiles": 3, "melded": true},
    {"seat": 1, "name": "Linus", "bot": false, "ready": true, "connected": true, "tiles": 0, "melded": true},
    {"seat": 2, "name": "Bot Juno", "bot": true, "ready": true, "connected": true, "tiles": 5, "melded": true}
  ],
  "game": {
    "table": [["r07a", "r08a", "r09b", "r10a"]],
    "pool": 0,
    "turn_seat": 1,
    "turn_ends_at": null,
    "last": {"seat": 1, "action": "play", "tiles": ["r10a"]}
  },
  "result": {
    "winner_seat": 1,
    "reason": "rack_empty",
    "scores": [{"seat": 0, "score": -21}, {"seat": 1, "score": 58}, {"seat": 2, "score": -37}]
  }
}
```

<!-- example: s_error -->
```json
{"type": "error", "error": {"code": "not_your_turn", "message": "It is not your turn."}}
```

<!-- example: s_pong -->
```json
{"type": "pong"}
```

<!-- example: s_arranging -->
```json
{"type": "arranging", "seat": 1, "table": [["r07a", "r08a", "r09b", "r10a"], ["b11a", "k11a", "j1"]]}
```

Notes on `state`:
- `version` goes up by at least one with every change of the lobby. A client ignores a `state` with a lower version than the one it has.
- `you.rack` is the only place a rack is sent, and only to its owner. `seats[].tiles` is the count.
- `seats` lists taken seats only, ordered by `seat`.
- `game` is `null` while `waiting`. `turn_ends_at` is RFC 3339 in UTC, or `null` without a timer or after the end.
- `last` is the previous move, for animation: `action` is `play`, `draw`, `pass` or `timeout`. `tiles` are the tiles the player put on the table (empty unless `play`). It is `null` before the first move.
- `result` is `null` until `finished`. `reason` is `rack_empty` or `pool_empty`.
- After an `error` the server sends no `state` unless something changed. A refused `play` changes nothing.

Notes on `arranging`: it goes to every connected player but the one who is arranging, each time that player sends a valid `arrange`, and while a bot places its tiles. It is no `state` and has no version. A client shows this table instead of `game.table` until the next `state` comes; every `state` ends it. A player who connects in the middle of a turn gets the last `arranging` of that turn right after their `state`.

### Connection
- The server closes a socket that sends nothing for 60 seconds. The client sends `ping` every 20 seconds and gets `pong`.
- A message over 16 KB closes the socket.
- A disconnected player keeps their seat. While `waiting`, the seat is freed after 30 seconds. During a game their turns time out: with `turn_seconds` 0, a disconnected player gets 60 seconds.
- `hints` is set when the lobby is created and never changes. It tells the client whether to offer hints to the players of this game. The server doesn't use it otherwise, and bots play the same either way.
- `tile_counts` is set when the lobby is created and never changes. When it is false, the players don't learn how many tiles the others hold: while the status is `playing`, `tiles` of every seat but the receiver's own is `null`. The receiver's own seat always has the number. While `waiting` and `finished` every seat has the number.
- A lobby with no connected human for 10 minutes is removed.
