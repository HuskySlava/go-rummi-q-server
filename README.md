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

The server reads `config.yaml` (port 3000) and needs a running Redis. Set it with `REDIS_ADDR` (default `localhost:6379`), `REDIS_PASSWORD` and `REDIS_DB`.
