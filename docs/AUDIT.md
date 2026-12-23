# Security audit

**Date:** 2026-12-23. **Scope:** this server, its image, its compose file and its CI, before it goes on the internet behind Cloudflare and our nginx. The code was read point by point. "Backed by" names the test or the file that proves a point from now on. Tests without a path are in `internal/transport/http`.

## What was checked

| Point | Result | Backed by |
|---|---|---|
| 1. Who is the client | Fixed | `TestClientKey`, `TestAddressWarnings`, `TestLimitWarnings`, `TestRateLimitBehindAProxy` |
| 2. Limits | Fixed | `TestRateLimits`, `TestSocketCounts`, `TestWSLimitPerAddress`, `TestWSLimitPerPlayer`, `TestWSMessageLimit`, `TestWSMessageSize`, `TestCreatePlayerBody`, `TestWSNoHelloInTime`, `TestServerLimits`, `TestWriteTimeoutSparesSockets`, `TestIdleLobbyLeavesNothingBehind`; `TestRedisPlayersExpire` and `TestRedisStandingsStay` in `internal/store` |
| 3. Guessing | Fixed | `TestRateLimits`, `TestIdentityGuessCodes`, `TestLeakToken`, `TestLogsOfAFullCycle`; `TestNewServiceUsesSecureRandom` in `internal/players`, `TestSecureRandom` in `cmd`. That tokens are compared in constant time was only read in the code |
| 4. What a player may know | Holds | `TestLeakRackDuringGame`, `TestLeakArranging`, `TestLeakAfterReconnect`, `TestLeakRefusedPlayer`, `TestLeakTileCounts`, `TestLeakLobbyInfo`, and the comparison of every message with the protocol |
| 5. What a player may do | Fixed (names) | `TestPermissions`, `TestCheatTiles`, `TestCheatTurn`, `TestCheatArrange`, `TestCheatHost`, `TestCheatBeforeHello`, `TestCheatInitialMeld`; `TestCreateName` in `internal/players` |
| 6. Origins | Fixed | `TestCORS`, `TestCORSWithTwoOrigins`, `TestWSOrigin`, `TestWSSameHostBehindTLS` |
| 7. Failing safely | Fixed | `TestHandlerPanics`, `TestPanicClosesOnlyItsSocket`, `TestPanicInTheArrangingTimer`, `TestStoreFails`, `TestLoggedRequestIsShort` |
| 8. Redis and the container | Fixed | `TestCompose` and `TestDockerfile` in `internal/ci` read the files; `TestSafeDefaults` in `internal/config` |
| 9. Known holes in dependencies | Added | The job `vulnerabilities` in `.github/workflows/ci.yml`, and `TestVulnerabilityJob` in `internal/ci` |
| 10. Headers of the API | Fixed | `TestCacheControl`, `TestSecurityHeaders`, `TestStrictTransportSecurity` |

## What was found and fixed
- **A wrong proxy setup went unnoticed.** A missing, wrong or doubtful client address now gives a warning, and so does every limit per address that refuses someone. Each comes at most once a minute, without the address.
- **Open WebSockets had no limit.** Now 50 per address and 5 per player.
- **A client that didn't read its answer could hold a connection.** Writing an answer now has a time limit.
- **Pong frames were free.** They count as messages now.
- **Players stayed in Redis forever.** Unused ones now expire after 90 days. In `compose.yaml`, Redis has a memory limit with the policy `volatile-lru`: when it is full, the longest unused players go first and the leaderboard stays.
- **Long paths and methods were logged in full.** The log now has 200 bytes of each at most.
- **Looking up lobby codes had only the general limit.** It now has one of its own, 60 per minute.
- **Names could reorder the text around them or be invisible.** Bidi controls, line separators and names without any letter, number, punctuation mark or symbol are refused.
- **The WebSocket trusted its own host with any scheme.** The scheme must match now, and a request with two `Origin` headers is refused. CORS refuses two as well.
- **A panic in the timer for live moves would have ended the server.** It is caught and logged, and the lobby goes on.
- **The compose file opened port 3000 to the network.** It is bound to `127.0.0.1`, and Redis is in an internal network.
- **Images had loose versions.** The Go and Redis images are pinned, and the final image has nothing but the binary.
- **Go was not the newest patch.** Go 1.25.4 became 1.25.14.
- **Answers didn't forbid caching.** All have `no-store` now, except the leaderboard.

## What is left open
- **Floods from many addresses.** The limits are per address. A large flood can also push unused players out of Redis sooner. Cloudflare has to stop those.
- **The store in memory has no expiry.** It is for development. Use Redis in production.
- **`govulncheck` has not run yet.** Its first result must be read, and fixed if it finds something. Also check whether there is a newer version than the one in the workflow.
- **The Go version line gets old.** Plan the move to a line that still gets security fixes.
- **nginx is not checked here.** The audit of the client covers it.
- **Nothing here has started the containers.** The image was not built, the compose stack was not started, and the tests against a real Redis were not run. CI builds the image and checks the syntax of the compose file, but doesn't start it.

## What the person who deploys must do
1. Do every step of [Before going live](OPERATIONS.md#before-going-live).
2. Start the whole stack once on a test machine, play a game, and look for warnings in the log.
3. Read the first result of the job `vulnerabilities`.
4. Run the store tests once against a real Redis: see [Testing](TESTING.md#with-a-real-redis).
