# Changelog

## Unreleased

**Game**
- The others can watch a move while it is made. The player on turn sends the table with `arrange`, and the server passes it on as `arranging`, at most 5 times a second. It changes nothing in the game.
- Bots place their melds one at a time. `RQ_BOT_STEP_PAUSE_MS` sets the pause in between: 400 by default, and 0 switches the steps off.

**Lobbies**
- The player who creates a lobby can switch hints off for everyone in it, with `hints` in `POST /api/lobbies`. The default is on. Every `state` message has the choice in `lobby.hints`.
- The player who creates a lobby can hide how many tiles the others hold, with `tile_counts` in `POST /api/lobbies`. The default is to show them. When they are hidden, `seats[].tiles` of the others is `null` during a game. Every `state` message has the choice in `lobby.tile_counts`.

## 1.0.0
The first version.

**Game**
- Whole games for 2 to 4 players by [the rules](docs/RULES.md): runs, groups, jokers, the initial meld of 30, rearranging the table, scores.
- Every play is checked on the server. A refused one changes nothing and gets a reason.
- Bots that play by the same rules and see no more than a human.

**Lobbies**
- Lobbies with a code, 4 seats and a host, who adds bots, starts the game and starts a rematch.
- Turn times of 30, 60 or 120 seconds, or none. The server draws for a player who runs out of time.
- Players can reconnect and get their seat and rack back.
- Seats of players who are gone are freed before the game, and abandoned lobbies are removed.

**API**
- Players with a name and a secret token, without accounts.
- HTTP for players, lobbies, the leaderboard and the health check.
- A WebSocket for the game. Every player gets their own view after every change.

**Storage**
- Players and the leaderboard in Redis, or in memory.

**Security**
- Limits for requests, messages, sizes and open lobbies.
- A check of the origin, CORS and security headers.
- Only the hash of a token is stored. Tokens and racks are never logged.

**Operations**
- Settings from the environment and an optional file.
- JSON logs, a health check, and a shutdown that closes all sockets properly.
- A Docker image without a shell that doesn't run as root, and a compose file with Redis for development.
