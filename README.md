# Rummi Q server

[![CI](../../actions/workflows/ci.yml/badge.svg)](../../actions/workflows/ci.yml)

Rummi Q is an original tile rummy game for 2 to 4 players. This is its Go server. It is not affiliated with any other product.

## Docs
- [Rules](docs/RULES.md): how the game is played.
- [Protocol](docs/PROTOCOL.md): the HTTP and WebSocket contract with the client.
- [Security](docs/SECURITY.md): what the server protects against, what it doesn't, and how to report a problem.
- [Performance](docs/PERFORMANCE.md): what the hot paths cost, and how to measure them.

## What works today
The server is at an early stage.
- `POST /api/players`: create a player and get their secret token.
- `GET /api/players/me`: read the player that owns the token.
- `POST /api/lobbies`: open a lobby and get its code. Needs the token.
- `GET /api/lobbies/{code}`: read a lobby's status and how many seats are taken.
- `GET /api/lobbies/{code}/ws`: the WebSocket to join a lobby and play. The token goes in the first message.
- `GET /api/leaderboard`: read the 50 best players of all finished games.
- `GET /api/health`: check that the server is up.

The [protocol](docs/PROTOCOL.md) has the details.

Bots play on their own, so one person can have a full game.

The server keeps the time: when a turn runs out it draws a tile for the player, before a game it frees the seat of a player who is gone for 30 seconds, and it removes a lobby without connected players after 10 minutes.

## Build and test
Needs Go 1.25.4 or later. Tests don't need Redis.

```sh
go vet ./...
go build ./...
go test -race ./...
```

The tests also run the seeds of the fuzz tests. To look for new inputs, run one fuzz test at a time:

```sh
go test -run '^$' -fuzz '^FuzzPlay$' -fuzztime 60s ./internal/domain/game
```

The others are `FuzzParseTile` and `FuzzClassify` in the same package, and `FuzzClientMessage` in `./internal/transport/http`.

`make vet`, `make build` and `make test` do the same, and `make build` puts the binary in `bin/`.

CI checks formatting, vet, build, race tests, the Docker image and the compose file on every pull request and push to `main`, and also runs each fuzz test for 20 seconds on pushes to `main`.

## Run with Docker
Needs Docker with BuildKit and Compose v2. From the repo root:

```sh
docker compose up --build
```

This starts the server and Redis. Check it at <http://localhost:3000/api/health>.

Press Ctrl+C to stop. `docker compose down` removes the containers and keeps the data; `docker compose down -v` also deletes the data. `make up` and `make down` do the same as the commands without `-v`, and `make up` also sets the version from git.

`make docker` builds only the image, as `rummi-q`. To build it for two platforms:

```sh
docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=1.0.0 -t rummi-q .
```

If the build says that the Go version is too old, get a newer base image with `docker build --pull -t rummi-q .`.

## Run without Docker
From the repo root:

```sh
go run ./cmd
```

Or `make run`, which builds `bin/rummi-q` with its version and starts it. Redis is optional.

The binary has two flags:
- `-version` prints the version and exits.
- `-healthcheck` calls `GET /api/health` on the configured port and exits with 0 if the server is up, or else with 1. It reads the same settings as the server, and it doesn't check Redis.

## Settings
The config file is optional. The server reads `config.yaml` next to the binary, or else in the working directory. The Docker image has no config file. Environment variables win over the file:

| Variable | Meaning | Default |
|---|---|---|
| `RQ_LISTEN_HOST` | Host to listen on | empty (all interfaces) |
| `RQ_LISTEN_PORT` | Port to listen on | `3000` |
| `RQ_ALLOWED_ORIGINS` | Web pages that may use the API and the WebSocket, separated by commas, such as `https://play.example.com`. No wildcards | `http://localhost:4200` |
| `RQ_TRUST_PROXY` | `1` if the server runs behind a proxy: see below | `0` |
| `RQ_REDIS_ADDR` | Redis address, such as `localhost:6379` | empty (data in memory, lost on restart) |
| `RQ_REDIS_PASSWORD` | Redis password | empty |
| `RQ_REDIS_DB` | Redis database number | `0` |
| `RQ_TEST_REDIS_ADDR` | Tests only: address of a real Redis for the storage tests. The server ignores it | empty (those tests are skipped) |

**Set `RQ_TRUST_PROXY=1` only behind a proxy that sets `X-Forwarded-For` and `X-Forwarded-Proto` itself**, and that is the only way to reach the server. Without such a proxy, clients can fake their address and get around the limits. Behind a proxy without the setting, all clients count as one and share the limits.

The log goes to stderr, one JSON object per line. On SIGINT or SIGTERM the server closes all WebSockets, waits up to 10 seconds and exits. A second signal ends it at once.

If `RQ_REDIS_ADDR` is set and Redis can't be reached, the server doesn't start.

To run the storage tests against a real Redis too:

```sh
RQ_TEST_REDIS_ADDR=localhost:6379 go test -race -count=1 ./internal/store/...
```

## Limits
Over a limit, the server answers `429` with the code `rate_limited`. The rate limits are per client address (for IPv6 per /64 network), and their answers say in `Retry-After` how many seconds to wait.

| What | Limit |
|---|---|
| `POST /api/players` | 10 per minute |
| `POST /api/lobbies` | 20 per minute |
| Opening a WebSocket | 30 per minute |
| All other requests together | 300 per minute |
| Messages on one WebSocket | 20 per second, then it is closed |
| Open lobbies | 5 per player who created them, 5,000 in total |
