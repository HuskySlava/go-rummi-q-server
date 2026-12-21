# Rummi Q server

Rummi Q is an original tile rummy game for 2 to 4 players. This is its Go server. It is not affiliated with any other product.

## Docs
- [Rules](docs/RULES.md): how the game is played.
- [Protocol](docs/PROTOCOL.md): the HTTP and WebSocket contract with the client.

## What works today
The server is at an early stage.
- Create a player (`POST /player`) and list players (`GET /players`, debug only).
- Create a lobby (`POST /lobbies`) and join it (`POST /lobbies/{id}/join`).
- A game is shuffled and dealt in memory when a second player joins.

There are no turns over the network, no WebSocket and no `/api` routes yet. The protocol describes the target, not the current routes.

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
| `RQ_REDIS_ADDR` | Redis address, such as `localhost:6379` | empty (data in memory, lost on restart) |
| `RQ_REDIS_PASSWORD` | Redis password | empty |
| `RQ_REDIS_DB` | Redis database number | `0` |

If `RQ_REDIS_ADDR` is set and Redis can't be reached, the server doesn't start. The current routes don't use the store yet, so players and lobbies are lost on restart even with Redis.

To run the storage tests against a real Redis too:

```sh
RQ_TEST_REDIS_ADDR=localhost:6379 go test -race -count=1 ./internal/store/...
```
