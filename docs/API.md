# Rummi Q API guide

A whole game by hand, and then every error with its cause. [The protocol](PROTOCOL.md) is the contract: if the two ever differ, that one is right.

You need a running server (see [the quick start](../README.md#quick-start)), `curl`, and [`websocat`](https://github.com/vi/websocat) for the WebSocket. The answers below are from a real game. Only the player ids, tokens and times are changed.

## 1. Create two players

```sh
curl -X POST http://localhost:3000/api/players -H 'Content-Type: application/json' -d '{"name": "Ada"}'
```

```json
{"player_id":"p_AdaAda01","name":"Ada","token":"tok_00000000000000000000000000000001"}
```

Do the same for `Linus`. The token is a secret and is never shown again, so keep both:

```sh
ADA=tok_00000000000000000000000000000001
LINUS=tok_00000000000000000000000000000002
```

To see whose token it is:

```sh
curl http://localhost:3000/api/players/me -H "Authorization: Bearer $ADA"
```

```json
{"player_id":"p_AdaAda01","name":"Ada"}
```

## 2. Create a lobby

```sh
curl -X POST http://localhost:3000/api/lobbies -H "Authorization: Bearer $ADA" \
  -H 'Content-Type: application/json' -d '{"turn_seconds": 0}'
```

```json
{"code":"RE5TSM"}
```

With `0`, nobody runs out of time while typing. `30`, `60` and `120` are the other choices, and `{}` means 60. `"hints": false` switches hints off for everyone in the lobby; the default is `true`. `"tile_counts": false` hides during a game how many tiles the others hold; the default is `true` here too. Nobody has a seat yet:

```sh
curl http://localhost:3000/api/lobbies/RE5TSM
```

```json
{"code":"RE5TSM","status":"waiting","seats_taken":0,"seats_total":4}
```

## 3. Open the sockets
Each player needs a terminal of their own:

```sh
websocat ws://localhost:3000/api/lobbies/RE5TSM/ws
```

Every line you type is one message. Mind the time:
- **`hello` is due within 5 seconds.** Have it ready to paste, with the real token: `websocat` doesn't replace `$ADA`.
- **A socket that sends no message for 60 seconds is closed.** Send `{"type": "ping"}` now and then, and the server answers `{"type":"pong"}`. The pings of the WebSocket protocol itself don't count for this.
- If the socket closes, open it again and say `hello`. You get your seat back. Before the game you have 30 seconds for that.

Ada first, because the first player is the host:

```json
{"type": "hello", "token": "tok_00000000000000000000000000000001"}
```

The answer is the state of the lobby, as Ada sees it:

```json
{"type":"state","version":2,"lobby":{"code":"RE5TSM","status":"waiting","host_seat":0,"turn_seconds":0,"hints":true,"tile_counts":true},"you":{"seat":0,"rack":[],"melded":false},"seats":[{"seat":0,"name":"Ada","bot":false,"ready":false,"connected":true,"tiles":0,"melded":false}],"game":null,"result":null}
```

Then Linus says `hello` with the other token and gets seat 1. From now on, both sockets get a new `state` after every change.

To play alone, Ada can send `{"type": "add_bot"}` instead. `{"type": "remove_bot", "seat": 1}` takes the bot out again.

## 4. Start
Both players send:

```json
{"type": "ready", "ready": true}
```

Then Ada, the host:

```json
{"type": "start"}
```

Each player gets 14 tiles, and sees only their own. This is what Linus gets:

```json
{"type":"state","version":6,"lobby":{"code":"RE5TSM","status":"playing","host_seat":0,"turn_seconds":0,"hints":true,"tile_counts":true},"you":{"seat":1,"rack":["b12a","p10b","p05a","r11b","k12a","r07a","b01a","r08b","k13b","r11a","p01a","b02a","b02b","p09b"],"melded":false},"seats":[{"seat":0,"name":"Ada","bot":false,"ready":true,"connected":true,"tiles":14,"melded":false},{"seat":1,"name":"Linus","bot":false,"ready":true,"connected":true,"tiles":14,"melded":false}],"game":{"table":[],"pool":78,"turn_seat":1,"turn_ends_at":null,"last":null},"result":null}
```

`turn_seat` says who is next. A random seat starts. With a turn time, `turn_ends_at` is when the turn ends by itself, such as `"2030-01-01T12:01:00Z"`.

In a lobby with `"tile_counts": false`, Linus would get `"tiles":null` for Ada's seat, and the number only for their own. When the game is finished, every seat has its number again.

## 5. Take turns
**The tiles are random, so the ids below won't work in your game.** Take them from the `rack` in your own last `state`.

Linus has no melds worth 30 and has to draw:

```json
{"type": "draw"}
```

Both players see the draw (`"last":{"seat":1,"action":"draw","tiles":[]}`), but only Linus sees the tile, at the end of the rack.

Ada has three 7s and three 8s. That is 45, enough for the initial meld. While Ada is still moving tiles, Linus can watch. This is optional and changes nothing in the game:

```json
{"type": "arrange", "table": [["b07a", "k07a"]]}
```

Linus gets the table as it is right now. Ada gets no answer:

```json
{"type":"arranging","seat":0,"table":[["b07a","k07a"]]}
```

The melds may be unfinished, but every tile that is on the table must be there. Linus shows this table until the next `state`. The server passes on 5 of these per second at most, and always the newest one in the end. Bots show their moves in the same way.

Then Ada ends the turn with the play itself:

```json
{"type": "play", "table": [["b07a", "k07a", "p07b"], ["b08a", "k08b", "p08a"]]}
```

Ada's new state, without the parts `type`, `lobby`, `seats` and `result`:

```json
{"version":8,"you":{"seat":0,"rack":["k09a","b10b","k10a","b13b","p06a","k01a","b12b","b07b"],"melded":true},"game":{"table":[["b07a","k07a","p07b"],["b08a","k08b","p08a"]],"pool":77,"turn_seat":1,"turn_ends_at":null,"last":{"seat":0,"action":"play","tiles":["b07a","k07a","p07b","b08a","k08b","p08a"]}}}
```

A play is always **the whole table as it should be after the turn**, not only the new melds. To add `r07a` to the first meld later, Linus would send both melds again, one of them with 4 tiles. But that is only allowed after an initial meld by Linus.

## 6. Finish
The game ends when a rack is empty, or when the pool is empty and everyone has passed in a row (`draw` with an empty pool). The last state has the status `finished` and a result:

```json
{"result":{"winner_seat":0,"reason":"pool_empty","scores":[{"seat":0,"score":216},{"seat":1,"score":-216}]}}
```

The scores of the humans are added to the leaderboard:

```sh
curl http://localhost:3000/api/leaderboard
```

```json
{"entries":[{"name":"Ada","games":1,"wins":1,"score":216},{"name":"Linus","games":1,"wins":0,"score":-216}]}
```

## 7. Rematch or leave
Ada, still the host, can start a new game with the same seats:

```json
{"type": "rematch"}
```

Or a player leaves. The server then closes the socket:

```json
{"type": "leave"}
```

When the last human has left, the lobby is gone, and `GET /api/lobbies/RE5TSM` answers `404`.

## Errors
All errors have the shape `{"error":{"code":"...","message":"..."}}`. On a WebSocket there is also `"type":"error"`. Use the `code`: the message is for humans and may change.

### HTTP

| Status and code | Cause |
|---|---|
| 400 `bad_request` | The `Content-Type` is not `application/json` |
| | The body is over 4 KB, not UTF-8, or not JSON with the right types. An empty body is no JSON: send `{}` |
| | The name is empty, over 20 characters, has control characters, characters that reorder text or line separators, or has nothing that can be seen |
| | `turn_seconds` is not 0, 30, 60 or 120 |
| | `hints` or `tile_counts` is not `true` or `false` |
| | `/ws` was called without a WebSocket upgrade |
| | `/ws` was called from a web page whose origin is not allowed: see [Operations](OPERATIONS.md#allowed-origins) |
| 401 `unauthorized` | The token is missing, malformed or unknown. The answer doesn't say which |
| 404 `not_found` | There is no lobby with this code, or not any more |
| | There is nothing at this path, or not for this method. There is no 405 |
| 429 `rate_limited` | Too many requests from this address. `Retry-After` says how many seconds to wait |
| | Too many open lobbies, 5 by this player or 5,000 in total. Without `Retry-After`: the server can't know when one ends |
| | `/ws`, and 50 sockets from this address are open already. Without `Retry-After` too |
| 500 `internal` | The server failed, for example because it can't reach Redis. The cause is in its log |

The protocol gives `lobby_full` and `game_in_progress` the status 409. No HTTP request can cause them at the moment. They only come over the WebSocket.

### WebSocket
A refused message changes nothing, and the socket stays open unless the table says otherwise.

| Code | Cause |
|---|---|
| `unauthorized`, then closed | The first message was not a `hello` with a valid token, or didn't come within 5 seconds |
| `lobby_full`, then closed | `hello` by a new player, and all 4 seats are taken |
| `lobby_full` | `add_bot`, and all 4 seats are taken |
| `game_in_progress`, then closed | `hello` by a player without a seat, after the first game has started |
| `game_in_progress` | `ready`, `add_bot`, `remove_bot` or `start` after the first game has started, also when it is finished |
| | `rematch` before the game is over |
| `not_host` | `add_bot`, `remove_bot`, `start` or `rematch` by another player than the host |
| `not_ready` | `start` with fewer than 2 seats taken, or with a player who is not ready |
| `not_your_turn` | `play`, `draw` or `arrange` when it is another seat's turn, before the first game, or after the end |
| `invalid_play` | A play against the rules: see below |
| `bad_request` | The message is not UTF-8, not JSON, has a field of the wrong type, or came in a binary frame |
| | The `type` is unknown or missing, or a field that the type needs is missing |
| | A second `hello` |
| | `arrange` with a table that lacks one of its tiles, has a tile twice, has a tile that is not in your rack, or has an empty meld. The answer doesn't say which |
| | `remove_bot` for a seat without a bot |
| | `rematch` before the first game |
| `not_found` | The lobby was removed in this moment. After a `hello`, the socket is closed |
| `rate_limited`, then closed | More than 20 messages per second. Ping and pong frames count too |
| | `hello` by a player who has 5 sockets open already, in all lobbies together |
| `internal` | The server failed. If that was during `hello`, the socket is closed |

### `invalid_play`
The `detail` says why. The server checks in this order, and the first fault counts:

| Detail | Cause |
|---|---|
| `tiles_not_owned` | A tile id that doesn't exist, such as `r14a` |
| `duplicate_tile` | The same tile id is there twice |
| `table_tiles_missing` | A tile that was on the table is not there any more |
| `no_tile_played` | There is no new tile on the table |
| `tiles_not_owned` | A new tile is not in your rack. The answer doesn't say where it is |
| `meld_invalid` | A meld is neither a run nor a group. Tiles count in the order you send them, so `r09a r08a r07a` is no run |
| `initial_meld_touches_table` | You haven't melded yet, and a meld that was on the table is different, if only in the order of its tiles |
| `initial_meld_too_low` | You haven't melded yet, and your new melds are worth less than 30 together |

### Why a socket closes

| Close code | Cause |
|---|---|
| 1000 | You left, the lobby was removed, or you opened another socket for the same seat: only the newest one counts |
| 1001 | The server is shutting down |
| 1008 | After an `error` that says "then closed" in the table above |
| 1009 | A message over 16 KB. The code can get lost, and then it looks like 1006 |
| 1011 | The server failed |
| none, or 1006 | No message for 60 seconds, a client that reads too slowly, or a lost connection |
