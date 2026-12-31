# Revlock

Local checks, signed releases, crash-triggered rollbacks and an approval gate for AI agents. One Go program that runs on your computer. `cloud/` holds a server you can run yourself, if you want one.

Free and open source. Live: https://revlock.app (docs at `/docs`)

```sh
curl -fsSL https://revlock.app/install.sh | sh
```

## Layout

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

## Work on it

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

## Your own server

Revlock runs on one computer and needs no server. One of your own adds crash reports, the app on a phone and chats in the browser. It runs in your account at Cloudflare:

```sh
python3 cloud/site/build.py YOUR_HOST
cd cloud
wrangler d1 create revlock          # put the database_id it prints into wrangler.jsonc
wrangler r2 bucket create revlock
wrangler d1 execute revlock --remote --file schema.sql
wrangler deploy
REVLOCK_CLOUD=YOUR_HOST revlock ui
```

`REVLOCK_CLOUD` has to be set whenever Revlock starts. To build it in, add `-X main.cloudHost=YOUR_HOST` to the `-ldflags` of `go build`. Limits are in `cloud/src/index.ts`: 250 MB per project, 9 GB in total, 5,000 projects.

## License

[AGPL-3.0](LICENSE). You may use, change and share Revlock, also at work. If you give others a changed version, or let them use it over a network, you have to offer them its source under the same license. Your own projects are not affected.

Work of other people that is part of Revlock keeps its own license, see [`internal/notices/notices.txt`](internal/notices/notices.txt). The name Revlock and its logo are not covered by the license, see [TRADEMARK.md](TRADEMARK.md).

Changes: [CONTRIBUTING.md](CONTRIBUTING.md). Security holes: [SECURITY.md](SECURITY.md).
