# Working on SHIP

SHIP is an engineering workflow for coding agents: a local Go engine that runs the checks, ties each result to the code it tested and saves a handoff for the next session. This file is for whoever changes SHIP itself. [PROJECT_CONTEXT.md](PROJECT_CONTEXT.md) explains how it is built and where things are; [README.md](README.md) explains how to use it.

Follow the current request. A plan, roadmap entry or example command in a document describes possible work. It doesn't schedule anything, authorize an install or give the owner's approval. When a document and the code disagree, the code and its tests are right: fix the document. Everything in [docs/history](docs/history) was true when it was written and isn't kept up to date.

## Changing the engine

- Decisions belong in `internal/engine` and the packages it uses. The CLI (`cmd/ship`) and the MCP server (`internal/mcp`) stay thin and share the same rules.
- Old event logs, project files and clients must keep working. State is computed from the logs, so a changed fold changes the past: `state_golden_test.go` compares recorded logs. Add a reader for the old form instead of rewriting a log.
- Tables say what exists: `folds` (event kinds), `recordKinds` (`ship_record`), `commands` (the CLI), the tool list in `internal/mcp/tools.go`. Add an entry and a function; don't grow a switch.
- For a bug, write the test that fails first. For new behavior, write what must be observable, then the failing test. Never skip or weaken a test to get green.
- Treat verification, policy, storage, installation, evidence and what an agent may do as sensitive. Test the refusal, the interruption and the retry too.
- Every byte in a tool schema, the skill or a reply is read by an agent again and again. The size tests hold the limits; put long explanations into the reply that needs them. The App keeps one SHIP server for several conversations and SHIP can't tell them apart, so never leave out what the agent needs because it was "given before".
- A source file is named for what it does. A comment says why, and names a version only when the version matters.
- The module uses only the standard library. Run tools with `go run package@version`, so `go.mod` stays as it is.
- The repository is public. No names of people, home paths, private project names, logs, transcripts or credentials in code, tests, docs or commit messages.

## Checks

```sh
gofmt -l cmd internal assets
go vet ./...
go test ./...
go build -o bin/ship ./cmd/ship
```

- `go test -race ./...` for concurrency, runner or recovery changes. CI runs it, and also fails on a function nothing reaches and on one that is more complex than today's worst.
- `python3 scripts/e2e-NAME.py` drives a built binary over MCP and the CLI with scripted agents. `claude` runs the real Claude Code with a scripted model (no sign-in; skipped without `claude`). NAME is also `spec`, `next`, `fresh`, `shop` or `debug`; each file's first lines say what it covers and how to call it.
- In an agent's own terminal, `ship` refuses the owner's commands. Run the scripts there with `env -u CLAUDECODE -u ANTIGRAVITY_AGENT`.
- `python3 scripts/compat-check.py OLD_BINARY bin/ship` when records, tools or commands change.
- In WSL, take the `/mnt/...` entries out of `PATH` first; looking up commands on the Windows drive can make tests hang.

Tests and scripts use temporary homes and stores. A build never changes the installed SHIP; only `ship connect` does, and that is the owner's to run. So are pushing, tagging and releasing ([RELEASING](docs/RELEASING.md)).

Scripted agents show that the engine works. They don't show how Antigravity or a real model behaves: say which parts of a change still need a run in the App or in Claude Code.

## Using SHIP on a repository

When the user types `/ship`, follow the [skill](assets/skill/SKILL.md) and each reply's **Next:** line. Report what `ship_finish` returned, as it is. Only the owner accepts a review, waives a check, lowers a risk, extends a budget or takes over another live session.
