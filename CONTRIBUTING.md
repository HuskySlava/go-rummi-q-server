# Contributing

## Setup
You need Go 1.25.14 or later. Docker and Redis are optional. Clone the repo, and from its root:

```sh
go run ./cmd
```

Read [the rules](docs/RULES.md), [the protocol](docs/PROTOCOL.md) and [the architecture](docs/ARCHITECTURE.md) before you change the code. The conventions for code are in [CLAUDE.md](CLAUDE.md), and they are for humans too.

## Checks
`gofmt -l .` must list nothing, and the other three must pass:

```sh
gofmt -l .
go vet ./...
go build ./...
go test -race ./...
```

CI runs the same on every pull request, and also builds the Docker image and checks the compose file. On every push and once a week it looks for known vulnerabilities with `govulncheck`. Fix a finding with a newer version, and don't silence the job.

- Every bug fix gets a test, and every rule a case in a table: see [Testing](docs/TESTING.md).
- Every exported name needs a comment that starts with the name. A test checks that.
- If you change what the server does, change the documents too. Tests check the links, and that the README lists every environment variable. Nothing checks the rest of the text.
- Don't add a module without asking first.

## Commits
One commit per task: the task, a short title, and what was done.

```text
RQ-11 - WebSocket - Added WebSocket play for lobbies
RQ-14 - Leaderboard - Added leaderboard for finished games
```

## The protocol is shared
[The protocol](docs/PROTOCOL.md) is the contract with the client. The client's repo, `ng-rummi-q-client`, has an identical copy, and tests in both repos read the examples in it. So don't change a message, a field or an error code on your own. Agree on it with the client first, and then change both copies in the same way.

## This repo is public
No passwords, real tokens, personal paths or email addresses in code, tests or the text of pull requests.

Found a security problem? Please don't open an issue: [Security](docs/SECURITY.md#report-a-problem) says how to report it.
