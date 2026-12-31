<p align="center">
  <a href="https://revlock.app"><img src="cloud/site/card.jpg" alt="Revlock. You name the goal. Revlock watches over the rest." width="100%"></a>
</p>

<p align="center">
  <b>Run many AI coding agents at once, and let in only what is proven to work.</b><br>
  One free, open source program. It runs on your own computer, without an account.
</p>

<p align="center">
  <a href="https://github.com/iwanskyy/revlock/actions/workflows/test.yml"><img src="https://github.com/iwanskyy/revlock/actions/workflows/test.yml/badge.svg?branch=main" alt="Tests"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-ACDEEA" alt="License: AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/runs%20on-macOS%20%7C%20Linux%20%7C%20Windows%20(test)-172431" alt="Runs on macOS and Linux, Windows as a first test">
</p>

<p align="center">
  <a href="#start">Start</a> ·
  <a href="#what-it-does">What it does</a> ·
  <a href="#your-code-stays-with-you">Privacy</a> ·
  <a href="#what-it-does-not-do">Limits</a> ·
  <a href="https://revlock.app/docs">Docs</a> ·
  <a href="https://revlock.app/pl">Polski</a>
</p>

<p align="center">
  <a href="https://github.com/iwanskyy/revlock/blob/main/assets/readme/demo.mp4"><img src="assets/readme/demo.webp" alt="Watch Revlock at work, 43 seconds" width="100%"></a><br>
  <sub>Watch it at work, 43 seconds. The real interface with sample data.</sub>
</p>

![The overview: what waits for you, what is being worked on and what happened](assets/readme/overview.webp)

## Why

AI tools write code faster than you can check it. They step on each other's work, say "done" when it is not, forget what was decided yesterday, and leave holes that nobody notices.

Revlock stands between them and your project. It splits the work, tests every result in a clean container, has a second AI look for mistakes, and asks you before anything goes live.

It works with Claude Code, Codex, Cursor, Gemini CLI, Grok Build, VS Code and OpenCode.

## How it works

![Six steps: you say what you want, you approve the plan, many agents build, every result is tested, a second AI looks, you decide](assets/readme/how.webp)

## Start

```sh
curl -fsSL https://revlock.app/install.sh | sh
```

The script checks the download against its checksum, puts one program into `~/.local/bin` and opens the app. Then, in the folder of your project:

```sh
revlock add .        # bring the project in
revlock connect      # see which AI tools are here, then: revlock connect claude codex
revlock ui           # open the app
```

You need git, and Docker, Colima or Podman for the tests in containers. Goals and repairs also need an AI tool such as Claude Code or Codex, on your own account with it.

<details>
<summary>Windows, or building it yourself</summary>

Windows is a first test version. It needs Git for Windows, and agents need WSL. In PowerShell:

```powershell
irm https://revlock.app/install.ps1 | iex
```

From the source, with Go 1.27 or newer:

```sh
git clone https://github.com/iwanskyy/revlock.git
cd revlock
go build -o bin/revlock ./cmd/revlock
bin/revlock ui
```

</details>

## What it does

### Many agents, no collisions

Each agent works in its own copy of the project. When two of them change the same lines, you see it before it becomes a problem. When one runs out of its limit, another can go on where it stopped.

![The team screen: who works on what, and which two agents changed the same lines](assets/readme/team.webp)

### Finds the holes before somebody else does

Revlock follows what a stranger can send to your app to the place where it does harm, and says how to close it. It also looks for passwords and keys in the whole history, packages with known holes, and risky settings.

![The safety screen: three ways into a small shop, with the file, the line and the repair for each](assets/readme/security.webp)

### Knows your project

What is the core, what builds on it, who is changing it. An AI tool can ask for the part it needs instead of reading everything: **92% less to read** in our test with 518 tasks on 14 public projects. Your numbers depend on your project.

![The brain screen: a map of the features of a shop and how they depend on each other](assets/readme/brain.webp)

### Ships with a way back

Only a commit that passed its tests and is signed can go live. If a version turns out bad, one step brings back the one that worked, without building it again.

![The releases screen: a signed check, and buttons that go back to an earlier version](assets/readme/releases.webp)

<details>
<summary><b>More of what is inside</b></summary>

| | |
|---|---|
| **Plan** | Goals, issues, board, cycles, notes and documents. The app opens on the one thing to do next |
| **Build** | A separate copy and a sandbox for each agent, up to 50 at once, night repairs, routines |
| **Check** | Tests in containers, a second AI, a film of the page, pictures before and after |
| **Protect** | Code, keys, packages, images, settings and cloud. A guard that reads a package before you install it |
| **Ship** | Signed releases, health checks, rollback. Counting crashes needs [a server of your own](docs/self-hosting.md) |
| **Together** | An encrypted copy for your team in your own storage, roles, import from GitHub |
| **For agents** | A built-in MCP server with 43 tools |

</details>

## Your code stays with you

| What | Where it goes |
|---|---|
| Code, tasks, results | Nowhere. They stay on your computer |
| What your AI tool reads | To the maker of that tool, under your own account |
| Names and versions of packages | To public registries, when packages are checked. Never your code |
| A copy for your team, if you want one | Encrypted first, then to your own storage |

We run no server for your data, and Revlock collects no usage data. If you want the app on your phone or chats in the browser, you can run [a server of your own](docs/self-hosting.md).

## What it does not do

- **It is new.** Keep a second copy of anything you cannot lose.
- **It does not find every hole**, and nobody outside has audited it yet.
- **Only agents started from Revlock are in the sandbox.** One you start yourself in a terminal has your rights there.
- **Codex was tested with a stand-in**, not yet with a real account.
- **Your computer has to be on.** While it sleeps, the work waits.

## Take part

Found a bug or have an idea? [Open an issue](https://github.com/iwanskyy/revlock/issues). Want to change something? [CONTRIBUTING.md](CONTRIBUTING.md) shows where things are and how to run the tests. Security holes go [here, in private](SECURITY.md).

If Revlock is useful to you, a star helps others find it.

## License

[AGPL-3.0](LICENSE). You may use, change and share Revlock, also at work. If you give others a changed version, or let them use it over a network, you have to offer them its source under the same license. Your own projects are not affected.

Work of other people that is part of Revlock keeps its own license, see [`internal/notices/notices.txt`](internal/notices/notices.txt). The name Revlock and its logo are not covered by the license, see [TRADEMARK.md](TRADEMARK.md).

<sub>The pictures show the real interface with sample projects.</sub>
