# Working on SHIP

SHIP is a personal engineering workflow for Antigravity, backed by a Go engine on Arch Linux in WSL2. The same engine will later power Keel. The current goal is reliable daily use. The owner plans to make the project public after proving it in practice.

## Start here

1. Read the **Current baseline** and **Next decision** in [PROJECT_CONTEXT.md](PROJECT_CONTEXT.md). Check the current branch, working changes and recent commits before relying on that snapshot.
2. For actual behavior, follow the code, tests and latest observations. [M1 status](docs/m1-status.md) records acceptance results. [M0 findings](docs/m0-findings.md) explains the machine and legacy failures. Consult the relevant section of the [final design](docs/ship-final-design.md) for intent and future milestones.
3. Follow the current user request. A roadmap entry or an example command in a document describes possible work. It does not schedule a milestone, authorize an install or grant a human approval.

## Developing the engine

- Keep the CLI and MCP server thin. Put shared decisions in `internal/engine` and the relevant packages. Keep agent-specific behavior in adapters, connection code and the skill.
- Preserve existing event logs, project files, commands and client behavior when changing a contract. Add a versioned migration or a backward-compatible reader when required.
- For a bug, reproduce it and add a focused regression case. For new behavior, specify observable acceptance criteria. Exercise the normal CLI or MCP path when it changes.
- Treat changes to verification, policy, storage, authorization, installation or evidence as sensitive. Test rejection and recovery paths, including interruption and retries.
- Keep the installed SHIP release separate from the working build. Test installation changes with temporary homes and fixture repositories. A build alone does not update the installed skill or binary.
- Keep private logs, transcripts, credentials, local paths and personal project data out of reusable fixtures and public examples.

## Local development checks

Use the Linux toolchain in the repository root. The M1 module targets Go 1.27.5 and uses the standard library. If the SDK is missing from PATH, see M0 §6 for the original installation location.

```sh
go test ./...
go vet ./...
go build -o bin/ship ./cmd/ship
```

Run the checks relevant to the change. For concurrency, runner or recovery changes, also run `go test -race ./...`. For timing-sensitive work, repeat the affected package tests with `-count`. Keep the results of local development checks distinct from an engine-issued SHIP verdict.

## Using the installed workflow

When the user requests `/ship`, follow [the runtime skill](assets/skill/SKILL.md) and the tool schemas in [tools.go](internal/mcp/tools.go). Ordinary repository development can use the development checks above.

- M1 supports **Answer**, **Build** and **Debug**. Start or resume through `ship_start`. Prefer the explicit item ID when several items are open. Check the returned goal and working directory before editing.
- Use `ship_run` for recorded checks. Wait on an existing run with `ship_run_wait`. A timeout, setup failure or empty test selection cannot prove the intended regression.
- Report the actual `ship_finish` outcome. **Ready for review** means human review is outstanding. Only the owner may accept a review, waive a check, lower risk, take over another live session or expand a budget.
- Preserve an intentional RED checkpoint across sessions. A later edit or environment change can make a passing result stale. The latest handoff should identify the next useful action.

When reporting work, give the change, the checks actually run, remaining limitations and the next meaningful step. For an active SHIP item include its ID and current gate state. Update the context file when a milestone or durable decision changes.
