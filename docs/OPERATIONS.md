# Rummi Q operations

How to run the server in production. All settings and their defaults are in [the README](../README.md#settings).

In short:
1. Put a TLS proxy in front, and make it the only way to reach the server.
2. Set `RQ_TRUST_PROXY=1`, and `RQ_ALLOWED_ORIGINS` to the address of the client.
3. Set `RQ_REDIS_ADDR`, or players and the leaderboard are lost on restart.
4. Run one instance only.

`compose.yaml` is for development: it publishes port 3000 on all interfaces, and sets neither of the two variables in step 2.

## Behind a TLS proxy
The server speaks plain HTTP. Tokens and racks must not cross the internet that way, so a proxy has to do TLS. The proxy must:
- **Forward the WebSocket upgrade** for `/api/lobbies/{code}/ws`. Many proxies need a setting for this.
- **Keep idle WebSockets open** for longer than 20 seconds, better for more than 60. The client sends a ping every 20 seconds, and the server closes a silent socket after 60.
- **Set `X-Forwarded-For` and `X-Forwarded-Proto`.** The server uses only the last entry of each, so the proxy may add to a list that the client has sent. With several proxies in a row, the last entry is the address of another proxy, and all clients behind that one share the limits.

Then set `RQ_TRUST_PROXY=1`. It does two things:
- The rate limits use the address in `X-Forwarded-For`. Without the setting, they use the address of the connection. That is the proxy, so all clients share the limits of one.
- When `X-Forwarded-Proto` is `https`, answers have a `Strict-Transport-Security` header for two years, **including subdomains**. If other names below the host are not ready for HTTPS, have the proxy remove or replace it.

Don't set it without a proxy, or while clients can still get past the proxy: they could send any address they like.

## Allowed origins
`RQ_ALLOWED_ORIGINS` lists the web pages that may use the server, such as `https://play.example.com,https://test.example.com`:
- Scheme, host and port must match exactly, but not upper and lower case. There are no wildcards. An entry with a path stops the server from starting.
- The list replaces the default, so `http://localhost:4200` is not allowed any more unless you add it.
- For the WebSocket, a page from the same host and port as the server is always allowed. For this the proxy must pass on the `Host` header.
- A request without an `Origin` header is allowed. Programs other than browsers send none. The list protects the users of browsers. It doesn't keep other programs out.

## Storage and restarts

| Data | Without Redis | With Redis | After a restart |
|---|---|---|---|
| Players and their tokens | Memory | Redis | Lost without Redis |
| Leaderboard | Memory | Redis | Lost without Redis |
| Lobbies and running games | Memory | Memory | **Always lost** |
| Counters of the rate limits | Memory | Memory | Always start again |

So **run one instance only**. Two of them would not know each other's lobbies, not even with the same Redis.

In Redis, all keys begin with `rq:`. None of them expires:

| Key | Type | Content |
|---|---|---|
| `rq:player:<id>` | Hash | Id, name, hash of the token, time of creation |
| `rq:token:<hash>` | String | The id of the player with this token |
| `rq:standing:<id>` | Hash | Name, games, wins and score of a player |
| `rq:leaderboard` | Sorted set | Player ids by score, then wins |

Raw tokens are not in there, only their SHA-256 hash. What survives a crash of Redis depends on its own persistence settings. `compose.yaml` keeps its data in a volume, and doesn't change those settings.

The server connects to Redis without TLS and without a user name, so keep the two in a private network.

If Redis fails while the server runs, running games go on, because they don't need it. Creating players, everything that needs a token, `hello` and the leaderboard fail with `internal` until Redis is back. The result of a game that ends in that time is lost, and the log says so.

## Limits
The [rate limits](../README.md#limits) are in the README. All limits are constants in the code: **to change one, edit it and build again.** The ones marked with * are also in [the protocol](PROTOCOL.md), so the client must agree. Some tests check the values too.

| Limit | Value | Where |
|---|---|---|
| Requests per minute and client | 10, 20, 30 and 300 | `playersPerMinute` and the others in `internal/transport/http/limit.go` |
| Messages per second and socket | 20 | `messagesPerSecond` in `internal/transport/http/ws_conn.go` |
| Tables passed on per second while a player arranges * | 5 | `arrangesPerWindow` in `internal/transport/http/ws_arrange.go` |
| All steps of a bot in one turn | 2.5 seconds | `maxBotSteps` in `internal/domain/lobbies/timer.go`. The pause between them is a [setting](../README.md#settings) |
| Open lobbies, in total and per creator | 5,000 and 5 | `maxLobbies`, `maxLobbiesPerPlayer` in `internal/domain/lobbies/manager.go` |
| Request body | 4 KB | `maxBodyBytes` in `internal/transport/http/helpers.go` |
| Request headers | 16 KB | `newServer` in `internal/transport/http/server.go` |
| WebSocket message * | 16 KB | `maxMessageBytes` in `internal/transport/http/ws.go` |
| Time until `hello` * | 5 seconds | `helloTimeout` in `internal/transport/http/ws.go` |
| Silent socket * | 60 seconds | `defaultIdleTimeout` in `internal/transport/http/ws.go` |
| Messages waiting for a slow client | 16 | `sendBuffer` in `internal/transport/http/ws_conn.go` |
| Writing one message | 10 seconds | `writeTimeout` in `internal/transport/http/ws_conn.go` |
| Reading the headers, and the whole request | 5 and 15 seconds | `newServer` in `internal/transport/http/server.go` |
| Idle HTTP connection | 60 seconds | `newServer` in `internal/transport/http/server.go` |
| Seat of a disconnected player before the game * | 30 seconds | `seatRelease` in `internal/domain/lobbies/timer.go` |
| Turn of a disconnected player without a turn time * | 60 seconds | `disconnectedTurn` in `internal/domain/lobbies/timer.go` |
| Lobby without a connected human * | 10 minutes | `idleLimit` in `internal/domain/lobbies/timer.go` |
| Storing the results of a game | 5 seconds | `reportTimeout` in `internal/domain/lobbies/results.go` |
| Connecting to Redis at the start | 5 seconds | `redisPingTimeout` in `cmd/main.go` |
| Shutdown | 10 seconds | `shutdownGrace` in `cmd/main.go` |

## Logs
The log goes to stderr, one JSON object per line. Every line has:

| Field | Meaning |
|---|---|
| `time` | When it was written |
| `level` | `INFO` for normal events, `WARN` for something to look at, `ERROR` for a failure |
| `msg` | What happened: one of the texts below |

There is no setting for the level or the format. The log has no tokens and no racks, and requests are logged without the client's address. The Redis library writes lines of its own: they are plain text and begin with `redis:`.

Normal events:

| `msg` | Other fields |
|---|---|
| `Server started` | `version` of the build, `address` it listens on |
| `request` | One HTTP request, written when it ends. `method`, `path` without the query, `status`, and `duration_ms`. For a WebSocket the status is 101, and the line comes when the socket closes, with the time it was open |
| `WebSocket connected`, `WebSocket disconnected` | `lobby` is the code and `seat` the number from 0 to 3. Connected means after a valid `hello` |
| `Shutting down`, `Server stopped` | None |

Warnings:

| `msg` | Meaning |
|---|---|
| `RQ_REDIS_ADDR is not set: data is kept in memory and lost on restart` | Fine for development only |
| `Shutdown took too long, closing what is left` | `error` is the reason. Some connections were cut |
| Any other text | From Go's HTTP server, mostly about a single connection. It can have the address of the client |

Errors. In all of them `error` is the cause, and it is never sent to a client:

| `msg` | Meaning and other fields |
|---|---|
| `Can't load the config` | A setting is not valid. The server doesn't start |
| `Server failed` | It could not start, or stopped by itself |
| `Failed to ...` | An HTTP request got a 500. The rest says what it wanted, such as `create player`, `authenticate player` or `read leaderboard`. Mostly Redis is the reason. `open a WebSocket` is normal during a shutdown |
| `Failed to handle a WebSocket message` | The same for a WebSocket |
| `Failed to add the result of a player` | A game is missing in the leaderboard. `lobby`, and `player` is the player's id |

Errors that are bugs. Please report them (without the lobby code while the game is running):

| `msg` | Fields |
|---|---|
| `Panic in a handler` | `method`, `path`, `panic` is the message, `stack` where it happened. Only this request failed |
| `Panic in a WebSocket` | `panic`, `stack`. Only this socket was closed |
| `Panic in the timer of a lobby` | `lobby`, `panic`, `stack`. If it happened while the timer changed the lobby, the lobby was removed |
| `Refused the move of a bot` | `lobby`, `move` is `play`, `draw` or `arrange`, `code` and `detail` say why. The game goes on: after a refused `play` the bot has drawn instead, and after a refused `arrange` it has skipped its steps and gone straight to the play |

## Health checks
`GET /api/health` answers `200` and `{"ok":true}` as long as the process answers requests. **It doesn't check Redis**, so watch the log for errors too.

- The Docker image has a health check built in. It runs `/rummi-q -healthcheck` every 10 seconds, which needs no shell and no `curl`.
- The endpoint counts for the limit of 300 requests per minute, like all others.

## Shutdown and updates
On SIGINT or SIGTERM the server:
1. accepts no new connections;
2. closes all WebSockets with the code 1001;
3. waits for running requests and sockets, 10 seconds at most, and then cuts what is left;
4. exits with 0.

A second signal ends it at once. Give it more than 10 seconds before you kill it. `docker stop` waits only 10 by default, so use `docker stop -t 15`.

**All lobbies and running games are lost**, so update when few people play. Nothing stops new games before that.

## When something is wrong

| What you see | Likely cause and what to do |
|---|---|
| The server exits at once with `Server failed` and `connect to redis` | Redis is not reachable at `RQ_REDIS_ADDR`, or the password is wrong. The server gives up after 5 seconds at most |
| It exits with `address already in use` | Another program has the port. Change `RQ_LISTEN_PORT` |
| It exits with `Can't load the config` | The `error` names the setting. `RQ_TRUST_PROXY` takes only `0` or `1`, not `true` |
| The browser reports a CORS error, or `/ws` answers 400 with "This origin is not allowed." | The address of the client is not in `RQ_ALLOWED_ORIGINS`, exactly as the browser shows it: scheme, host and port |
| `/ws` answers 400 with "This address needs a WebSocket request." | The proxy doesn't forward the upgrade |
| Sockets drop every minute or sooner | The proxy closes idle connections too early, or the client sends no pings |
| Many players get 429 at the same time | `RQ_TRUST_PROXY` is not set behind a proxy, so all share one limit. Or they really share an address, such as a school |
| Players get 401 after a restart | Without Redis their tokens are gone. They need to create a new player |
| Players get 404 for a lobby that was there | The server was restarted, all humans left, or nobody was connected for 10 minutes |
| Some requests fail with 500, but the health check is fine | Look for `Failed to` in the log. Mostly Redis is gone |
| A game is missing in the leaderboard | It was not finished, or the log has `Failed to add the result of a player` |
