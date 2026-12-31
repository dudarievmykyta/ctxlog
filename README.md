# <img src="assets/logo.svg" alt="" width="28">&nbsp;ctxlog [![build](https://github.com/dudarievmykyta/ctxlog/actions/workflows/test.yml/badge.svg)](https://github.com/dudarievmykyta/ctxlog/actions/workflows/test.yml) [![Go Report Card](https://goreportcard.com/badge/github.com/dudarievmykyta/ctxlog)](https://goreportcard.com/report/github.com/dudarievmykyta/ctxlog) [![Release](https://img.shields.io/github/v/release/dudarievmykyta/ctxlog)](https://github.com/dudarievmykyta/ctxlog/releases/latest)

Lightweight CLI coordination journal for AI agent sessions. Per-shard JSONL files with BSD `flock` for safe concurrent writes. Zero external dependencies — only Go standard library.

![ctxlog demo: parallel appends from multiple agents, then catching up in a new session](assets/demo.gif)

## Features

- One JSONL journal per task ("shard"), stored in `.ctxlog/` next to your code
- One journal per repository: subdirectories and git worktrees share it
- `list` shows which shards exist, so a new session can find where to pick up
- Safe parallel appends: BSD `flock` + `O_APPEND`, so fan-out subagents can share one journal
- `read` and `search` print real file line numbers, accepted directly by `update`/`delete`
- `-global` flag switches to `~/.ctxlog/` for notes that span projects
- Ships an agent skill: `ctxlog install -type=claude`
- Single static binary, Go standard library only

## What it is (and is not)

ctxlog is the write side of agent context: a progress journal that agents append to as they work — "step 3 done, touched auth.go" — and read back when a new session or a parallel agent picks up the task. Appends are atomic under concurrency (`flock` + `O_APPEND`), so N subagents can safely share one journal during fan-out.

It is not a memory or knowledge base: entries are claims made by past agents, not verified facts. It is also not a transcript search or indexing tool — ctxlog stores only what agents deliberately append.

## Requirements

- macOS or Linux (uses BSD `flock` for cross-process file locking)
- Go 1.26+ (only to build from source)

## Install

### Homebrew

```bash
brew install dudarievmykyta/tools/ctxlog
```

### Go

```bash
go install github.com/dudarievmykyta/ctxlog@latest
```

### From source

```bash
go build -o ctxlog .
```

## Usage

### Append an entry

```bash
ctxlog append -shard="auth" -msg="Fixed DB connection pooling bug" -agent="claude"
```

`-agent` is optional. `-shard` and `-msg` are required.

Status is printed to stderr:

```
ok: appended to .ctxlog/auth.jsonl
```

If the journal is not in the current directory, its full path is shown (see [Journal location](#journal-location)).

### Read recent entries

```bash
ctxlog read -shard="auth" -lines=5
```

`-lines` defaults to 10. Output goes to stdout; each entry is prefixed with its real line number in the shard file, so it can be passed to `update`/`delete` directly:

```
41: {"ts":1773685005,"agent":"claude","msg":"Fixed DB connection pooling bug"}
```

Returns empty output if the shard doesn't exist yet.

### Search entries

```bash
ctxlog search -shard="auth" -term="jwt"
```

Case-insensitive substring match over `msg`. Same output format as `read`, with real line numbers.

### List shards

```bash
ctxlog list
```

One JSON object per shard, most recently updated first:

```
{"shard":"tasks/task_123","updated":1773685005}
{"shard":"auth","updated":1773601200}
```

### Update an entry

```bash
ctxlog update -shard="auth" -line=2 -msg="Updated: connection pool size set to 25"
```

Updates the message and refreshes the timestamp at the given 1-based line number.

### Delete an entry

```bash
ctxlog delete -shard="auth" -line=3
```

Removes the entry at the given line number. Remaining lines are renumbered.

### Clear a shard

```bash
ctxlog clear -shard="auth"
```

Deletes the entire shard file.

### Install agent skill

```bash
ctxlog install -type=claude
```

Installs the skill file for the specified agent. Checks that the agent's config directory exists first (e.g. `~/.claude` for Claude Code).

Supported agents: `claude`. More coming soon.

### Version

```bash
ctxlog version
```

## Flags reference

| Command | Flag | Required | Default | Description |
|---------|------|----------|---------|-------------|
| `append` | `-shard` | yes | — | Shard name (supports `/` for nesting) |
| `append` | `-msg` | yes | — | Message to log |
| `append` | `-agent` | no | `""` | Agent identifier |
| `read` | `-shard` | yes | — | Shard name |
| `read` | `-lines` | no | `10` | Number of recent entries to return |
| `search` | `-shard` | yes | — | Shard name |
| `search` | `-term` | yes | — | Substring to match (case-insensitive) |
| `list` | — | — | — | Lists all shards |
| `update` | `-shard` | yes | — | Shard name |
| `update` | `-line` | yes | — | 1-based line number to update |
| `update` | `-msg` | yes | — | New message text |
| `delete` | `-shard` | yes | — | Shard name |
| `delete` | `-line` | yes | — | 1-based line number to delete |
| `clear` | `-shard` | yes | — | Shard name to remove |
| `install` | `-type` | yes | — | Agent type (`claude`) |

All data commands (`append`, `read`, `search`, `list`, `update`, `delete`, `clear`) accept `-global` to use `~/.ctxlog/` instead of the project's `.ctxlog/`.

## Journal location

Without `-global`, ctxlog picks the first match:

1. The nearest existing `.ctxlog/`, from the current directory up to the root of the current git checkout.
2. `.ctxlog/` at the root of the repository's main worktree, so agents in linked worktrees share one journal.
3. `<cwd>/.ctxlog/` outside a git repository, or if the repository root is your home directory.

A bare repository has no main worktree, so each of its worktrees keeps its own journal. A submodule has its own journal too. The same happens if you commit `.ctxlog/`: every worktree checks out its own copy, and the nearest one wins. To share one journal, add `.ctxlog/` to `.gitignore`.

## File structure on disk

```
<project>/
└── .ctxlog/
    ├── auth.jsonl
    └── tasks/
        └── task_123.jsonl
```

Each `.jsonl` file contains one JSON object per line:

```json
{"ts":1773685005,"agent":"claude","msg":"Fixed DB connection pooling bug"}
```

## Concurrency

Safe for concurrent use across multiple processes:

- BSD `flock` on each shard file — exclusive for writes, shared for reads
- `O_APPEND` mode for kernel-level write atomicity

`update` and `delete` address entries by line number, which shifts when another process deletes a line. `clear` removes the file without taking the lock, so an append running at the same moment can be lost. Treat all three as single-writer maintenance operations; in fan-out (multiple concurrent writers) stick to `append`, `read`, `search`, and `list`.

## FAQ

### Why not just a markdown file?

For a single agent in a single session, a notes file works fine. ctxlog earns its place when sessions multiply:

- **Concurrent writes are safe.** Agents often edit a notes file by reading it and writing the whole file back, so two agents doing that at once can silently drop each other's notes. A short `echo >>` avoids this, but only if every agent sticks to it. `ctxlog append` only ever adds an entry, under a lock, so a fan-out of subagents can share one journal.
- **Every agent finds the same journal.** Subdirectories and git worktrees resolve to one `.ctxlog/` (unless you commit it), while a notes file in the checkout gets a separate copy in each worktree.
- **Entries are addressable.** `read` and `search` print real line numbers that `update`/`delete` accept, so stale entries get cleaned up instead of accumulating.
- **One contract for every agent.** A skill can rely on the same commands and entry format in every project, instead of guessing the layout of someone else's notes file.

### Why JSONL and not a database?

Zero dependencies, readable with plain `cat` and `grep`, and diff-friendly if you choose to commit the journal. File-level locking is all the coordination this workload needs.

### Does it work on Windows?

Not yet — locking uses BSD `flock`, which is macOS/Linux only.

## Project structure

```
├── go.mod
├── main.go               # CLI entry point: subcommands, flags, help, install
├── root.go               # Journal location: git repository root, worktrees
├── memory/
│   └── memory.go         # Store: Append, ReadAll, ReadRecent, Search, List, Update, Delete, Clear
├── skills/
│   └── claude/SKILL.md   # Embedded skill prompt for Claude Code
├── CHANGELOG.md          # Curated, per-release; release notes are also auto-generated by goreleaser
└── README.md
```

## License

[MIT](LICENSE)
