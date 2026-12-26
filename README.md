<h1 align="center">SHIP</h1>

<p align="center">
  <strong>See what your coding agent tested. Pick up where it left off.</strong>
</p>

<p align="center">
  <a href="https://github.com/iD024/ship/actions/workflows/ci.yml"><img src="https://github.com/iD024/ship/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI on main"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.5-007D9C?logo=go&amp;logoColor=white" alt="Go 1.27.5"></a>
  <a href="https://github.com/iD024/ship/releases"><img src="https://img.shields.io/badge/Linux-WSL2-334155" alt="Linux and WSL2"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-16835D" alt="MIT license"></a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#workflows">Workflows</a> ·
  <a href="#verification">Verification</a> ·
  <a href="#cli-reference">CLI reference</a> ·
  <a href="#development">Development</a>
</p>

SHIP is a local Go engine for coding agents. It runs checks, ties each result to the code it tested, and saves a handoff for the next session. Use it through the `/ship` skill in [Antigravity](https://antigravity.google) or [Claude Code](https://code.claude.com), the MCP server, or the CLI.

```text
/ship debug The date label shows yesterday for users in UTC+05:30.
```

The agent writes a test that reproduces the bug. SHIP records the failure, then runs the test again after the fix. If the agent changes the date logic once more, the earlier pass is stale. SHIP needs a fresh result before it can verify the fix.

**Already halfway through?** Open a new conversation in the same repository and type `/ship continue`. The agent gets the goal, decisions, check results, and next action, even if you stopped at the failing test.

## Quick start

You need **Linux or WSL2** (x86-64 or ARM64), Git, curl, and Antigravity or Claude Code for the slash command. The release binary runs without Go.

Run the [installer](scripts/install.sh) from a shell where your project's tools are on `PATH`. The MCP server inherits that path.

```sh
curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh
```

The installer checks the release archive against its published SHA-256 checksum, links the binary at `~/.local/bin/ship`, and registers the MCP server and skill. It backs up the Antigravity configuration before changing it.

Make sure `~/.local/bin` is on your `PATH`, then check the installation.

```sh
ship version
ship doctor
```

Start a **new Antigravity conversation** in a Git repository. Try a read-only question first.

```text
/ship answer Where does this project load its configuration?
```

### Claude Code

After the install, connect SHIP to Claude Code (tested with 2.1.358) and start a new session. Without Antigravity, put `SHIP_HOST=claude` before the last `sh` of the install command instead.

```sh
ship connect claude
```

```text
/ship:ship answer Where does this project load its configuration?
```

Claude Code has its own `/ship`, which opens pull requests, so SHIP's command there is `/ship:ship`. To use plain `/ship` for SHIP, run `ship connect claude --short`, which turns Claude Code's own command off.

SHIP adds one folder, `~/.claude/skills/ship`, and nothing to your projects. Its tools need no permission prompt, except those that run commands; `--allow-mcp` lets those run without asking too. Work is kept in one place, so what you start in Antigravity can go on in Claude Code. `ship connect claude --undo` removes the folder, and `--dry-run` shows the changes first.

<details>
<summary><strong>Preview, update, or undo the installation</strong></summary>

Preview the configuration changes before installing.

```sh
curl -fsSL https://raw.githubusercontent.com/iD024/ship/main/scripts/install.sh | sh -s -- --dry-run
```

To update, rerun the installer and start a new conversation. To pin a release, replace the final `sh` in the install command with `SHIP_VERSION=vX.Y.Z sh` using a [published tag](https://github.com/iD024/ship/releases).

Repositories with open items keep their pinned binary. Once those items are finished or cancelled, run `ship connect antigravity --project .` in each affected repository.

To restore the previous Antigravity configuration, run `ship connect antigravity --undo`. Your work history stays in `~/.local/share/ship`.

</details>

## Workflows

| Mode | Example prompt | What happens |
| --- | --- | --- |
| **Answer** | `/ship answer How are retries scheduled?` | Traces the code without editing it. |
| **Build** | `/ship build Add CSV export to the reports page.` | Pairs each agreed behavior with a check. |
| **Debug** | `/ship debug Retrying a payment creates a duplicate receipt.` | Reproduces the failure before testing the fix. |
| **Design** | `/ship design How should we queue large exports?` | Records a design for approval before implementation. |
| **Review** | `/ship review Compare this branch with main.` | Reviews a snapshot of the changes without editing them. |

### Build from a Markdown spec

```text
/ship build from docs/requirements.md
```

SHIP outlines the document. The agent asks its questions in one batch, then records a design and a plan with tasks per part, a spec health line and a preset floor of checks, and waits for your one yes. Where the spec would leave a user stuck, it also offers up to three extras: a plain yes builds only your spec, "yes, with 1" adds the first. The same message says which parts get an independent review. After that the agent only calls `ship_next`. The engine runs setup commands, writes each part's work into a file, hands it to one Builder, runs the checks itself, sends what fails back to the same Builder, and commits each part to the branch `ship/<spec>`. The Builder works in your checkout; your HEAD is not touched. The run ends with a report that names the proof for each acceptance line, and lists the lines that need your own eyes. The verdict is **SPEC VERIFIED**, or **SPEC CHECKED, NOT REVIEWED** when a part had no review (the default for standard parts). To take the work, say yes when the agent asks, or run `ship commit --spec docs/requirements.md` (add `--dry-run` to preview): when your branch hasn't moved and the files match, it moves your branch to `ship/<spec>` with no new commits.

The folder can hold just the spec. SHIP checks for a git repository, a first commit, the agent files and the commands the plan needs before it asks, lists what is missing in the same message as the plan, and sets it up after your yes. Its first commit holds only the spec, a `.gitignore` and SHIP's own files; everything else stays untracked. An existing repository's history is never changed. After your yes, SHIP asks you once to open a new conversation and type `/ship continue`: the build then starts with a short history, which uses far fewer tokens, and the App knows the agent files.

A task can list `run` commands that make files an agent can't write, such as images. You approve them with the plan, and SHIP runs them after the task's files are written and before its checks.

For a web app the plan also holds **journeys**: up to five short click-throughs in the page's own words, such as `click "Add to cart" in "Monstera"` and `see "1 item" in "Cart"`. SHIP does them itself in a hidden browser at phone and desktop width, once the part is built and after every later part. It reports a step that doesn't work, script errors, missing files, sideways scrolling, text too pale to read and buttons without a name. The report comes with one page of pictures of what each journey saw last. If there is no browser, the plan asks to install Chromium (needs Node.js); without it the build still finishes and the report says what was not checked. `ship journey PLAN.json` runs the journeys by hand.

If a check still fails after two fixes, the agent asks you. Say "fix it" and the agent passes your words to the Builder through `ship_next`, instead of editing the code itself. Only you can switch the rest of a run to the agent building alone: say so, and it passes your words as `ship_next(solo=…)`. Each part is still committed on its own. You can also answer these in the chat: waive a missing failing test, go solo, try a task again, restart or cancel a part, unblock, and accept a part that the Reviewer passed. The final report lists them with your words and says how an accept was checked. Waiving a review, risk, charter changes and the final `ship commit` stay in the terminal.

If a crash damages git's files, the next `ship_next` rebuilds the lost commit from SHIP's records and says so, or names the file it can't get back.

Folders the spec names that git doesn't track (source PDFs, raw data) are listed in the plan, and the Builder is told to only read them. The work files are in `.ship/runs/`, which git ignores.

The plan's done checks run at every part. Each one is advisory until it first passes, then it gates every later part, and it always gates the last part. Use `ship spec docs/requirements.md` to see progress and `ship stats --spec docs/requirements.md` for figures per part.

Optional charter keys: `team.parallel` (`auto`, `on`, `off`), `spec.commit` (`branch`, `off`), `spec.pause_between_parts` and `conduct.fix_attempts` (0 to 2).

With `team.parallel` on `auto` or `on`, one Builder builds each part. Your agent builds a part itself when a Builder can't: when `team.parallel` is `off`, when the part changes the list of packages and the plan has no command that installs them, or when a Builder changed nothing twice. The choice is fixed when a part starts, and `ship stats --spec` shows it with its reason.

## Verification

SHIP checks the current working tree against the recorded evidence when the agent finishes. For behavior changes, the usual sequence is **RED** (the check catches the missing behavior) followed by **GREEN** (the same check passes after the change).

| Build or Debug result | What it means |
| --- | --- |
| **VERIFIED** | The current code satisfies the required checks and review rules for its risk level. |
| **CHECKED, NOT REVIEWED** | Standard-risk work passed its checks with independent review switched off. |
| **READY FOR REVIEW** | The item is waiting for your decision. |
| **NOT DONE** | A requirement is still unmet. Use `ship status ITEM` to see what remains. |

**Independent review is off by default for standard work.** To enable it, connect the repository below and set `"review": "on"` in `.ship/charter.json`. Sensitive work still requires independent review or an explicit waiver. Only you can accept a review, waive a check, lower risk, or extend a budget.

### Optional repository setup

This is for Antigravity; in Claude Code the agents and hooks come with `ship connect claude`. Run these commands from the repository root to preview and then install the workspace hooks and agent definitions.

```sh
ship connect antigravity --project . --dry-run
ship connect antigravity --project .
```

- **Reviewer** inspects a frozen copy of the goal, criteria, evidence, and diff. SHIP checks quoted lines against that snapshot.
- **A Builder** gets one part of a spec build as a file and has only the tools to read and edit files. SHIP runs the checks, puts back a file it changed outside its part, and keeps the Builder's version in git. Other work is always built by your agent itself.
- **Workspace hooks** can block direct terminal commands and writes to protected files. Hooks can fail open. The engine enforces its rules on operations it receives.

The first Build, Debug, or Design item creates `.ship/project.json` and `.ship/charter.json`. Commit these files to share the project rules. To remove the repository integration, run `ship connect antigravity --project . --undo`.

## CLI reference

Run `ship status` in your repository to find an item ID. Substitute it for `ITEM` below.

| Command | Purpose |
| --- | --- |
| `ship status ITEM` | Inspect the goal, evidence, and next action. |
| `ship handoff ITEM` | Read the handoff for the next session. |
| `ship log ITEM` | Inspect the raw event history. |
| `ship stats --all` | Compare calls, runs, review rounds, and time across items. |
| `ship spec PATH` | See completed parts, dependencies, and open questions. |
| `ship commit ITEM --dry-run` | Preview the files SHIP would commit for a finished item. |
| `ship doctor` | Diagnose environment and integration issues. |
| `ship timeline --last` | Read what happened in the last run, in order, with problems marked. |
| `ship diagnose --last` | Find why a run stalled or failed: evidence, likely cause, next step. |
| `ship debug bundle --last` | Write one redacted report to attach to a bug. |
| `ship clean --old-versions --dry-run` | See which old SHIP binaries nothing uses any more. Without `--dry-run` they are removed. |

SHIP keeps a debug trace beside its records (`trace.jsonl` in the SHIP store, rotated at 8 MB). It never reaches the agent, never stores file contents and never changes a result. `SHIP_TRACE=off`, `ship debug off` or `"trace": false` in `.ship/project.json` turns it off.

Run `ship commit ITEM` yourself to commit the previewed changes. SHIP checks that the checkout still matches the finished item and never pushes.

Run `ship` without arguments for the full command list, including `ship start`, `ship run`, and `ship finish` for agents without MCP.

## Development

This checkout contains **SHIP 0.4.0** ([changelog](CHANGELOG.md)). The project is pre-1.0 and interfaces may change. See [Releases](https://github.com/iD024/ship/releases) for published builds.

With **Go 1.27.5 or newer**, run the following from the repository root.

```sh
go test ./...
go vet ./...
go build -o bin/ship ./cmd/ship
./bin/ship version
```

Read [AGENTS.md](AGENTS.md) before changing the engine. Run `go test -race ./...` for concurrency, runner, or recovery changes. The local build stays separate from your installed release. To use it with Antigravity, run `./bin/ship connect antigravity` or `./bin/ship connect claude`.

The [CLI](cmd/ship) and [MCP server](internal/mcp) share the same [engine](internal/engine). Start with the [skill](assets/skill/SKILL.md) for agent behavior or follow a check through the [runner](internal/runner), [snapshots](internal/snapshot), and [evidence rules](internal/evidence).

[How it is built](PROJECT_CONTEXT.md) · [Changelog](CHANGELOG.md) · [Design](docs/ship-final-design.md) · [History](docs/history) · [Releasing](docs/RELEASING.md) · [MIT license](LICENSE)
