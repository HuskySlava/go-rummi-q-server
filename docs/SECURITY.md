# Security

What the Rummi Q server protects against, what it doesn't, and how to report a problem. The tests in `internal/transport/http/security*_test.go` attack a running server and prove the first part.

## What it protects against

**Cheating.** The server decides everything. It refuses these and changes nothing:
- playing a tile that is in another rack, in the pool or doesn't exist (the answer is the same for all three, so it doesn't tell where a tile is);
- playing a tile twice, taking a tile from the table, or swapping one for its twin;
- moving out of turn or after the end of the game;
- a first play that is worth less than 30 or touches the table;
- showing the others a table (`arrange`) out of turn, with a tile missing or twice, or with a tile that is not in the player's own rack (again with the same answer for all of these tiles);
- starting a game, adding or removing bots, or a rematch by anyone but the host;
- any message before a valid `hello`.

**Leaks.**
- A rack is sent only to its owner. Others see how many tiles it has, unless the lobby was created with `"tile_counts": false`: then the server doesn't send them the number until the game is finished. They can still count what everyone sees: the tiles put on the table, the draws and the size of the pool.
- While a player arranges the table, the others see which tiles that player puts on it and takes back. That is meant: it is what they would see at a real table. Nothing else of a rack is ever sent.
- The token is sent once, in the answer to `POST /api/players`. The server stores only its SHA-256 hash, and neither of them is in another answer or in the log.
- `GET /api/lobbies/{code}` shows no names and no player ids.

**False identity.**
- Only the exact token works. A player id is not a secret and opens nothing.
- Every wrong token gets the same answer, and so does every wrong lobby code.

**Abuse.**
- A WebSocket message over 16 KB closes the socket. Request bodies may have 4 KB.
- Malformed input gets an error and changes nothing: deep nesting, wrong types, `null`, invalid UTF-8 or a binary frame.
- A socket that doesn't say `hello` within 5 seconds is closed and never takes a seat.
- When one player uses two sockets, only the newer one can act. A play counts once.
- At most 5 arranged tables a second are passed on for each player, also over several sockets. The rest is dropped, so nobody can flood the others.
- Requests, messages and open lobbies have limits: see [Limits](../README.md#limits).

## What it doesn't protect against
- **No accounts.** Whoever has the token is the player. A lost token can't be recovered, and a stolen one can't be revoked.
- **No TLS of its own.** Without a TLS proxy in front, tokens and racks cross the network in plain text. Behind the proxy, set `RQ_TRUST_PROXY=1`, and make the proxy the only way to reach the server: see [Settings](../README.md#settings).
- **Data in memory by default.** Without Redis, players and the leaderboard are lost on restart. Lobbies and running games always are.
- **Limits per process.** Several servers don't share their counts.
- **Open lobbies.** Anyone with the code can take a free seat before the game starts.
- **Players who work together.** They can tell each other their racks outside of the game.
- **Large attacks.** The limits stop a single greedy client, not a flood from many addresses.

## Report a problem
Please don't open a public issue. On GitHub, open the **Security** tab of this repository and choose **Report a vulnerability**. Only the maintainers can read the report. Say what an attacker can do and how to repeat it, and leave out real tokens.
