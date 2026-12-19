# SHIP

SHIP makes a coding agent prove its work. You give it a request with `/ship`. SHIP records what you asked for and runs the checks itself. It ties every result to the exact code that was tested. It says **done** only when that proof is still current.

It is a small Go engine with an MCP server and a `/ship` skill for [Antigravity](https://antigravity.google). The engine is agent-neutral: a CLI fallback offers the same rules to agents without MCP.

> Status: personal project, in daily use. Engine `0.3.4` (milestone M3.4). Linux and WSL2 only for now. Expect breaking changes before 1.0.

## Why

Agents claim success too easily. A test passed before the last edit, a check was skipped, or a review covered different code. Switching sessions also loses the original requirement, the rejected approaches and the reason a test is failing. SHIP keeps all of that in an event log per work item. It refuses to finish while the proof is stale.

## What it does

| Mode | Use it for | Ends with |
|---|---|---|
| **Answer** | A question. No edits. | ANSWERED |
| **Build** | Agreed new behaviour. One acceptance criterion per behaviour, each with its own check. | VERIFIED, READY FOR REVIEW or NOT DONE |
| **Debug** | Something is broken. First a failing check (RED), then the fix (GREEN). | VERIFIED, READY FOR REVIEW or NOT DONE |
| **Design** | The approach isn't agreed yet. A design doc is reviewed and approved, then the item becomes Build. | DESIGN APPROVED |
| **Review** | Review existing changes against a branch or commit, without editing. | REVIEWED |

Each item also has a **risk**: routine, standard or sensitive. The agent can raise it, and the engine raises it when a change touches paths your charter marks as sensitive. Only you can lower it.

- **Recorded proof.** SHIP runs the checks (`ship_run`) and records each result against a snapshot of the working tree. A later edit makes that result stale.
- **RED before GREEN.** Debug and Build criteria need a failing run before the fix, unless the criterion says why it can't fail first.
- **Parallel Builders.** A Build with independent parts can be split into tasks that separate Builder subagents build at the same time, each in its own git worktree with its own files and checks. SHIP merges them, reruns the checks on the merged code, and applies the result to your working tree only if nothing you changed collides.
- **Independent review.** Standard and sensitive work goes to a separate Reviewer subagent. It sees only a frozen packet: the goal, criteria, proof, diff and callers. Findings must quote the exact lines they cite, and SHIP checks every quote.
- **Resume anywhere.** `ship_start` resumes an open item with a short briefing: the goal, decisions, proof and next action.
- **Guard (optional).** Workspace hooks stop an agent from editing around SHIP or running checks in its own terminal.
- **Your decisions stay yours.** Only you can accept a review, waive a check, lower risk or extend a budget (`ship decide`).

## Requirements

- Linux or WSL2, with `git`
- Go 1.27.5 or newer only if you build from source. Releases are static binaries.
- Antigravity for the `/ship` skill and MCP integration. The CLI works on its own.

## Install

On Linux or WSL2, with Antigravity installed:

```sh
curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh
```

The script downloads the latest release for your CPU and checks its checksum. It then runs `ship connect antigravity`, which:

- copies the binary to `~/.local/share/ship/bin` and links `~/.local/bin/ship` to it;
- adds the `ship` MCP server and the `/ship` skill to Antigravity;
- backs up every file it changes.

Add `--dry-run` after `sh` (`… | sh -s -- --dry-run`) to see the changes first. Start a new Antigravity conversation afterwards so it loads SHIP.

Other ways to install:

- **With Go 1.27.5 or newer:** `go install github.com/iD024/ship/cmd/ship@latest && "$(go env GOPATH)/bin/ship" connect antigravity`
- **From source:** `git clone` this repository, run `go build -o bin/ship ./cmd/ship`, then run `./bin/ship connect antigravity`.

**PATH:** the MCP server keeps the PATH of the terminal you install from, and `ship_run` uses it. Make sure your project toolchains (Go, Node, Python and so on) are on PATH first. To change it later, install again.

### Update

Run the install command again, then start a new Antigravity conversation. `ship version` shows what you have.

- The new binary is pinned next to the old one, so items keep working.
- Repositories you opted in (below) are switched to the new binary, except ones with open items. Finish or cancel those items, then run `ship connect antigravity --project DIR` again.
- To install a specific release, use `SHIP_VERSION=v0.2.5`, for example `curl -fsSL … | SHIP_VERSION=v0.2.5 sh`.

### Uninstall

`ship connect antigravity --undo` restores your Antigravity config from its backup. Your item history stays in `~/.local/share/ship` until you delete it.

### Turn on the Reviewer, Builders and guard for a repository

```sh
ship connect antigravity --project path/to/repo --dry-run
ship connect antigravity --project path/to/repo
```

This writes `.agents/hooks.json` (the guard), `.agents/agents/ship-reviewer.md` (the isolated Reviewer) and `.agents/agents/ship-builder.md` (the Builder) into the repository. `--undo` removes them again. The first Build, Debug or Design item also creates `.ship/project.json` and `.ship/charter.json`, which hold the done checks, sensitive paths, scratch paths and budgets. Commit those files. Keep your own notes under `notes/` or `scratch/`, or name them `*.notes.md`: while untracked, they never void proof or a review.

## Use

Type a request and add `/ship`, or name a mode:

```text
How does the handoff note get written? /ship
/ship debug the date label shows yesterday for UTC+5:30 users
/ship build add a --json flag to ship status
/ship review the changes on this branch against main
```

The agent shows the mode and risk it chose, agrees the criteria with you, records a RED, fixes, records GREEN and finishes. For small questions and quick edits, a plain prompt is cheaper than `/ship`.

### CLI

```sh
ship status                 # open items in this repository
ship status ITEM            # one item's briefing
ship stats                  # the newest item's calls, runs, review rounds and time
ship stats --all            # one line per item
ship stats ITEM             # one item
ship log ITEM               # the raw event log
ship decide ITEM review-accept --reason "read the diff"
ship stats ITEM --compare OTHER   # a crew run beside a solo run
ship clean ITEM             # remove an item's crew worktrees and branches
ship doctor                 # environment checks
```

`ship` with no arguments prints the full usage, including the CLI fallback for agents without MCP (`ship start`, `ship run`, `ship finish`).

Item data lives outside your repositories, in `~/.local/share/ship`.

### Build a spec (0.3.6)

`/ship build docs/spec.md` plans the spec once (design, plan, a spec health line, a preset floor of checks, a short list of questions) and waits for your one yes. After that the Lead only pumps `ship_next`: the engine runs setup and pre commands, hands out one Builder invocation per task (several at once when a part splits cleanly), integrates, runs the checks, gives a failing check one fix step, commits each part to `ship/<spec>` (your checkout and HEAD are not touched) and ends with a report and the `git merge --ff-only` line. Builders write the code, each in a fresh context.

```sh
ship conduct docs/spec.md [--runner agy] [--detach]   # the same loop with no Lead: the engine starts headless agents
ship doctor --runner agy                              # check agy, its probe call and the Builder role files
ship workflow docs/spec.md                            # experimental: writes .ship/workflows/<spec>.py for Antigravity /run-workflow
ship meter quota 82                                   # record the quota percentage the App shows; ship stats --spec prints quota per part
```

New charter keys (all optional; a missing key keeps its default):

| Key | Values | Default |
|---|---|---|
| `team.parallel` | `auto`, `on`, `off` | `auto` (parallel only for a clean split; `on` always) |
| `team.builder_model` | `auto`, `inherit`, `flash` | `auto` (small tasks go to the lite Builder first) |
| `spec.commit` | `branch`, `off` | `branch` |
| `spec.runner` | `pump`, `lead` | `pump` (`lead` = the Lead builds, `ship_next` checks) |
| `spec.pause_between_parts` | bool | `false` |
| `conduct.fix_attempts` | 0 to 2 | 1 |
| `conduct.max_parallel` | 1 to `team.max_builders` | 1 |
| `preset` | `auto`, a name, `none` | `auto` |
| `integrity` | `normal`, `strict` | `normal` |

Raising `conduct.fix_attempts` or `conduct.max_parallel` needs `ship approve-charter`.

## How it works

```text
Antigravity Lead ──MCP──▶ ship mcp ──▶ engine ──▶ event log + snapshots + run output
                                          ▲
ship-reviewer subagent ──MCP (reviewer role: packet, search, report)
ship-builder subagents ──MCP (builder role: packet, write, edit, run, report)
```

- `cmd/ship`: the CLI and `ship mcp` server. It stays thin.
- `internal/engine`: modes, gates, proof, reviews, handoffs and stats.
- `internal/mcp`: tool schemas. The Lead gets seven tools, the Reviewer three, a Builder five.
- `internal/snapshot`, `internal/record`: working-tree snapshots and append-only records.
- `internal/connect`: the Antigravity installer and workspace hooks.
- `internal/worktree`: the git worktrees, merges and apply-back behind a crew.
- `assets/skill/SKILL.md`: the `/ship` skill. `assets/agents/`: the Reviewer and Builder roles.

## Development

```sh
go test ./...
go vet ./...
go test -race ./...         # for runner, concurrency or recovery changes
```

A build does not change the installed release. Run `./bin/ship connect antigravity` to install it.

To publish a release, bump `Version` in `internal/engine/engine.go`, commit, and push a tag such as `v0.2.8`. The release workflow tests, builds `linux/amd64` and `linux/arm64` archives and publishes them with checksums. See [RELEASING.md](docs/RELEASING.md).

More detail is in `docs/`: the [design](docs/ship-final-design.md), the [M2 guide](docs/m2-guide.md) and the [M2.5 status](docs/m25-status.md) the [M2.6 status](docs/m26-status.md) the [M2.7 status](docs/m27-status.md) the [M2.8 status](docs/m28-status.md) and the [M3 status](docs/m3-status.md) the [M3.1 status](docs/m31-status.md) the [M3.2 status](docs/m32-status.md) and the [M3.3 status](docs/m33-status.md).

## Roadmap

- **M2.6 (0.2.6):** notes under `notes/` or `scratch/` stay out of reviews, `node --test` is parsed, UI work needs a real-page check, the Reviewer's connection is logged, and `ship stats` works without an item id.
- **M2.7 (0.2.7):** new items start with a short list of likely files (builtin, graphify or codebase-memory), the Reviewer can read frozen line ranges and sets a confidence on each finding, packets list tests changed after RED and callers from the frozen tree, an optional meter shows where calls go, `ship doctor` checks skill folders, and the Lead can attach disclosures that never gate.
- **M2.8 (0.2.8):** fixes from the 0.2.7 App runs: `ship_start` comes first, likely files show lengths and line numbers for ranged reads, a short status answer while the Reviewer works, clearer retry after NO PACKET, argument hints for one-path scripts, repeat and owner-waiting items named at start, and caveats listed in VERIFIED.
- **M3.6 (0.3.6-new-system):** the Conductor. `ship_next` runs a spec build; the Lead pumps it and Builders do the creative steps. Crew `auto`, a lite Builder, commits on `ship/<spec>`, run scoping, spec health and presets, `ship conduct`, `ship workflow`, `ship meter quota`. See `m36-status.md`.
- **M3.4 (0.3.4):** spec intake. `ship_start(spec=PATH)` turns a requirements `.md` into an outline, the Lead plans parts and questions, and each part runs as a normal Build item you resume with `/ship continue`; `ship spec PATH` shows progress.
- **M3.3 (0.3.3):** shorter `ship_run` output for the Lead, and a release workflow whose publish step can be rerun after a half-made release.
- **M3.2 (0.3.2):** a 1.5 KB builder brief (smallest complete change, surgical edits, test anti-patterns) for Builders and a solo Lead, off until you turn on `"brief": "on"`; a note when a change adds a dependency; change size in `ship stats`.
- **M3.1 (0.3.1):** the Reviewer is off by default (a passing standard item ends "checked, not reviewed"; set `"review": "on"` to turn it on), and `ship commit ITEM` commits a finished item's files for you.
- **M3 (0.3.0):** parallel Builders: a task plan laid out in waves, isolated Builder subagents in engine-managed worktrees, one `ship_wave` tool for the Lead, merge and integration checks, apply-back that never overwrites your edits, crew stats, and owner decisions for retries and held work.
- **Next:** decide from App measurements whether parallel stays on by default; team use.

## License

[MIT](LICENSE)
