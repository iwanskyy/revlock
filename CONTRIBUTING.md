# Changes

1. For anything bigger than a small fix, open an issue first.
2. Make a branch, add a test for what you change, and run:

```sh
go vet ./... && go test ./...
cd cloud && npm install --no-save --package-lock=false typescript@5 wrangler@4 && npm run check && npm test
```

On Linux the sandbox tests need `bubblewrap` and `netcat-openbsd`, and a normal user, not root.

3. Sign off each commit with `git commit -s`. With it you say that the work is yours to give, as in the [Developer Certificate of Origin](https://developercertificate.org/), and that it comes under the license of this repository.

Never put real keys, tokens or data of other people in code, tests or issues.

## Where things are

| Path | What |
|---|---|
| `cmd/revlock` | Command line, `init`, talking to the background process |
| `internal/engine` | Checks, signatures, issues and changes in git refs, sync, releases, crashes. `lanes.go`: parallel work and the merge queue. `brain.go`, `parse.go`: links between files, notes. `tree.go`: features and their importance. `import.go`, `github.go`, `discover.go`: bringing projects in. `chat.go`: what browser chats may do |
| `internal/engine/relay.go`, `review.go`, `contract.go`, `scores.go` | Handing work over, questions to a person, the second look with its proofs, changed function signatures, results of each tool |
| `internal/engine/goal.go`, `memory.go`, `structure.go`, `internal/daemon/foreman.go` | Goals and their tasks, what a tool gets back after its conversation was shortened, rules and repeated code, and the loop that gives out tasks and keeps the limit |
| `internal/agents` | Adds Revlock to the settings of AI tools |
| `internal/runner` | Containers |
| `internal/remote` | Encryption, hosted store, R2 and S3 |
| `internal/daemon` | Background process, approval gate, UI (`ui/`: `app.js` lists and details, `add.js` adding projects and AI tools, `choose.js` the list of folders to tick, `screens.js` Overview, Brain, Team, `visual.js` drawings), crash stream. `add.go` import, `link.go` the line to browser chats and the app on the web, `web.go` its encrypted sessions |
| `internal/mcp` | MCP server and its 43 tools |
| `cloud/src` | Worker: encrypted store, Sentry-compatible ingest, crash guard. `chat.ts`: OAuth and the MCP server for browser chats, and the relay between the app and a computer |
| `cloud/site` | Website source. `build.py` writes it to `cloud/public`. `app/` is the app as a server of your own shows it, made from `internal/daemon/ui`; `SITE=1` leaves it out. `DEMO=1` adds a copy with sample data for work on the interface, it is never released |

## Run it from the source

```sh
go test ./...
go build -o bin/revlock ./cmd/revlock
cd cloud && wrangler d1 execute revlock --local --file schema.sql && wrangler dev --port 8787 --var LOCAL:1
REVLOCK_CLOUD=127.0.0.1:8787 REVLOCK_HOME=/tmp/rl bin/revlock cloud   # in a test repository
```

Run `python3 cloud/site/build.py HOST` before `wrangler dev`, it creates `cloud/public`.

## Release

```sh
scripts/release.sh v0.1.1   # builds for every system and publishes on GitHub Releases, needs `gh auth login`
scripts/site.sh             # publishes the site, files only
```

The macOS program is signed on a Mac with the certificate in `~/.config/revlock`. `BUILD_ONLY=folder scripts/release.sh v0.1.1` builds without publishing.
