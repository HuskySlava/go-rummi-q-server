# Rummi Q server

Rummi Q is an original tile rummy game for 2 to 4 players. This is its Go server. It is not affiliated with any other product.

## Docs
- [Rules](docs/RULES.md): how the game is played.
- [Protocol](docs/PROTOCOL.md): the HTTP and WebSocket contract with the client.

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

## Run
From the repo root:

```sh
go run ./cmd
```

Redis and the config file are both optional. The server reads `config.yaml` next to the binary, or else in the working directory. Without a file it listens on port 3000. Environment variables win over the file:

| Variable | Meaning | Default |
|---|---|---|
| `RQ_LISTEN_HOST` | Host to listen on | empty (all interfaces) |
| `RQ_LISTEN_PORT` | Port to listen on | `3000` |
| `RQ_ALLOWED_ORIGINS` | Web pages that may open the WebSocket, separated by commas | `http://localhost:4200` |
| `RQ_REDIS_ADDR` | Redis address, such as `localhost:6379` | empty (data in memory, lost on restart) |
| `RQ_REDIS_PASSWORD` | Redis password | empty |
| `RQ_REDIS_DB` | Redis database number | `0` |

If `RQ_REDIS_ADDR` is set and Redis can't be reached, the server doesn't start.
To run the storage tests against a real Redis too:

```sh
RQ_TEST_REDIS_ADDR=localhost:6379 go test -race -count=1 ./internal/store/...
```
