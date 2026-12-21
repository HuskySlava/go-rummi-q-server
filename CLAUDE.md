# go-rummi-q-server

Go server for Rummi Q, an original tile rummy game for 2 to 4 players. The Angular client is in the repo `ng-rummi-q-client`.

## Read first
- `docs/RULES.md`: the rules of the game.
- `docs/PROTOCOL.md`: the HTTP and WebSocket contract with the client. It is fixed: the client is built from the same text. Don't change message shapes or add fields.

## Layout
- `cmd/`: the binary.
- `internal/config`: configuration.
- `internal/domain/game`: tiles, melds and the game. Pure: no I/O, no clock, no globals.
- `internal/domain/lobbies`: lobbies and seats.
- `internal/store`: storage behind an interface (memory, Redis).
- `internal/transport/http`: HTTP and WebSocket handlers.

## Commands
- `go vet ./...`, `go build ./...`, `go test -race ./...`. All three must pass.

## Rules
- Standard library first. Don't add a module unless the task names it.
- No package-level state. Build things in `main` and pass them in.
- Inject the clock and the random source, so tests are exact. Never `time.Sleep` in a test.
- Tests need no network, no Redis and no real time. Use `httptest`.
- The server decides everything. Never trust a tile id, a seat or a turn that the client sends.
- A player sees only their own rack. No other player's tiles, and no token, in any response or log.
- Table tests for rules. Every bug fix gets a test.
- Every package has a `doc.go` or a package comment, and every exported name a doc comment.
- Run `gofmt`. Short comments that say why.
- This repo is public: no secrets, personal paths or emails in code, tests or PR text.
