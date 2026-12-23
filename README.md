# Rummi Q server

[![CI](../../actions/workflows/ci.yml/badge.svg)](../../actions/workflows/ci.yml)

Rummi Q is an original tile rummy game for 2 to 4 players. This is its Go server: it keeps the players, the lobbies and the running games, and decides every move. The client is an Angular app in a repo of its own, `ng-rummi-q-client`. Rummi Q is not affiliated with any other product.

## Quick start
With Docker (BuildKit and Compose v2), from the repo root. This starts the server and Redis:

```sh
docker compose up --build
```

With plain Go, 1.25.14 or later. Redis is not needed, but without it players and the leaderboard are lost on restart:

```sh
go run ./cmd
```

Then check that it is up:

```sh
curl http://localhost:3000/api/health
```

The answer is `{"ok":true}`. [The API guide](docs/API.md) goes on from here with a whole game.

## Features
- **Whole games over a WebSocket.** The server deals, checks every play against the [rules](docs/RULES.md) and scores the game. After every change, each player gets the new state with their own rack only.
- **Lobbies** with a code of 6 characters, 4 seats, a host, and a rematch with the same seats.
- **Live moves.** The others watch the table while a player arranges it, before the turn ends. Bots place their melds one at a time.
- **Bots** for the free seats, so one person can have a full game.
- **Turn times** of 30, 60 or 120 seconds, or none. When the time is over, the server draws for the player.
- **Hints** can be switched off for a whole lobby when it is created. The client works them out, the server only passes the choice on.
- **Tile counts** can be hidden for a whole lobby when it is created. During a game, the server then tells nobody how many tiles the others hold.
- **Reconnects.** A player who comes back gets their seat and rack back.
- **Players without accounts.** A name is enough, and a secret token proves who they are.
- **A leaderboard** of the 50 best players of all finished games.
- **Storage** in Redis, or in memory without any setup.
- **Protection** with rate limits, size limits, an origin check and security headers.
- **Operation** with JSON logs, a health check, a clean shutdown and a small Docker image that doesn't run as root.

## Documents
For players and client developers:
- [Rules](docs/RULES.md): how the game is played.
- [Protocol](docs/PROTOCOL.md): the HTTP and WebSocket contract with the client.
- [API guide](docs/API.md): a whole game in real requests and messages, and every error with its cause.

For operators:
- [Operations](docs/OPERATIONS.md): run it in production, read the logs, find out what is wrong.
- [Security](docs/SECURITY.md): what the server protects against, what it doesn't, and how to report a problem.
- [Audit](docs/AUDIT.md): what was checked before going live, what was fixed and what is left open.

For developers:
- [Architecture](docs/ARCHITECTURE.md): the packages, the path of a move, and where to add things.
- [Testing](docs/TESTING.md): the kinds of tests, how to run them and how to add a case.
- [Performance](docs/PERFORMANCE.md): what the hot paths cost, and how to measure them.
- [Contributing](CONTRIBUTING.md): setup, checks and commit style.
- [Changelog](CHANGELOG.md): what each version does.

## Settings
Everything has a default. The server starts with the defaults, then reads `config.yaml`, and then the environment, which wins. A variable that is set but empty counts as not set.

| Variable | Meaning | Default |
|---|---|---|
| `RQ_LISTEN_HOST` | Host to listen on | empty (all interfaces) |
| `RQ_LISTEN_PORT` | Port to listen on, 1 to 65535 | `3000` |
| `RQ_ALLOWED_ORIGINS` | Web pages that may use the API and the WebSocket, separated by commas, such as `https://play.example.com`. No wildcards | `http://localhost:4200` |
| `RQ_TRUST_PROXY` | `1` if the server runs behind a proxy, else `0`: see below | `0` |
| `RQ_BOT_STEP_PAUSE_MS` | Pause after each meld that a bot places, in milliseconds, 0 to 2500. With `0` it plays all of them at once. All pauses of a turn together are at most 2.5 seconds | `400` |
| `RQ_REDIS_ADDR` | Redis address, such as `localhost:6379` | empty (data in memory, lost on restart) |
| `RQ_REDIS_PASSWORD` | Redis password | empty |
| `RQ_REDIS_DB` | Redis database number | `0` |

**Set `RQ_TRUST_PROXY=1` only behind a proxy that sets `X-Forwarded-For` and `X-Forwarded-Proto` itself**, and that is the only way to reach the server. Without such a proxy, clients can fake their address and get around the limits. Behind a proxy without the setting, all clients count as one and share the limits.

The config file is optional. The server takes the one next to the binary, or else the one in the working directory. The Docker image has none. It can hold these four settings, all others come from the environment only:

```yaml
http_config:
  listen_host: ""
  listen_port: 3000
  allowed_origins: ["http://localhost:4200"]
bot_config:
  step_pause_ms: 400
```

If a value is not valid, or `RQ_REDIS_ADDR` is set and Redis can't be reached, the server doesn't start.

The binary has two flags:
- `-version` prints the version and exits.
- `-healthcheck` calls `GET /api/health` on the configured port and exits with 0 if the server is up, or else with 1. It reads the same settings as the server, and it doesn't check Redis.

## Limits
Over a limit, the server answers `429` with the code `rate_limited`. The rate limits are per client address (for IPv6 per /64 network), and their answers say in `Retry-After` how many seconds to wait.

| What | Limit |
|---|---|
| `POST /api/players` | 10 per minute |
| `POST /api/lobbies` | 20 per minute |
| Opening a WebSocket | 30 per minute |
| `GET /api/lobbies/{code}` | 60 per minute |
| All other requests together | 300 per minute |
| Open WebSockets | 50 per address and 5 per player. Without `Retry-After` |
| Messages on one WebSocket | 20 per second, then it is closed |
| Tables passed on while a player arranges | 5 per second and player. No error: the extra ones are dropped, and the newest one is sent when there is room |
| Open lobbies | 5 per player who created them, 5,000 in total |

[Operations](docs/OPERATIONS.md#limits) has the sizes and timeouts too, and how to change them.

## Build
| Command | What it does |
|---|---|
| `make build` | Builds `bin/rummi-q` with its version from git |
| `make run` | Builds it and starts it |
| `make test`, `make vet` | Run `go test -race ./...` and `go vet ./...` |
| `make docker` | Builds only the image, as `rummi-q` |
| `make up` | Same as `docker compose up --build`, and sets the version from git |
| `make down` | Same as `docker compose down`: removes the containers and keeps the Redis data. `docker compose down -v` deletes the data too |

To build the image for two platforms:

```sh
docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=1.0.0 -t rummi-q .
```

The Go version is in `go.mod` and in the `Dockerfile`. Always change both: a test compares them.
