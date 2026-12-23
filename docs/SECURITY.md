# Security

What the Rummi Q server protects against, what it doesn't, and how to report a problem. The tests in `internal/transport/http/security*_test.go` attack a running server and prove most of the first part. [The audit](AUDIT.md) lists what was checked and which test backs it.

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
- Requests, messages, open sockets and open lobbies have limits: see [Limits](../README.md#limits). Looking up lobby codes has a limit of its own, so nobody finds a lobby by trying.
- Slow clients can't hold a connection: reading a request, writing an answer and every WebSocket message have a time limit.
- An abandoned lobby is removed after 10 minutes. A player in Redis who isn't used is removed after 90 days, or earlier when Redis is full. The leaderboard stays.
- A name has no control characters, no characters that reorder text (bidi controls) and no line separators, and at least one letter, number, punctuation mark or symbol.

**Other web pages.** Only the pages in `RQ_ALLOWED_ORIGINS` can use the API from a browser. The WebSocket also accepts a page with the same scheme, host and port as the server. A program that is no browser can leave the origin out.

**Failures.** A panic in a request, a socket or a lobby ends only that one. Errors to clients never have the cause. All answers forbid caching, except the leaderboard.

**Addresses in the log.** The lines about requests and the warnings of the server have no address. Lines from Go's HTTP server can have the address of the connection. Behind the proxy that is the address of nginx, not of the player.

## What it doesn't protect against
- **No accounts.** Whoever has the token is the player. A lost token can't be recovered, and a stolen one can't be revoked.
- **No TLS of its own.** Without a TLS proxy in front, tokens and racks cross the network in plain text. Behind the proxy, set `RQ_TRUST_PROXY=1`, and make the proxy the only way to reach the server: see [Settings](../README.md#settings).
- **Data in memory by default.** Without Redis, players and the leaderboard are lost on restart. Lobbies and running games always are.
- **Limits per process.** Several servers don't share their counts.
- **Open lobbies.** Anyone with the code can take a free seat before the game starts.
- **Players who work together.** They can tell each other their racks outside of the game.
- **Large attacks.** The limits stop a single greedy client, not a flood from many addresses.
- **Wrong proxies.** If the proxy sends a wrong address, players share limits. The server can only warn: see [Before going live](OPERATIONS.md#before-going-live).

## Report a problem
Please don't open a public issue. On GitHub, open the **Security** tab of this repository and choose **Report a vulnerability**. Only the maintainers can read the report. Say what an attacker can do and how to repeat it, and leave out real tokens.
