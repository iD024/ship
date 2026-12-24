# SHIP M2 hardening work

This note summarizes the local M2 hardening changes made after the initial implementation at `3ae344b`. The hardening changes are in the working tree and have not been committed or installed. The intended sequence and acceptance criteria are in [plan.md](m2-hardening-plan.md).

## Review and state tracking

- Review finding identifiers now include the target and packet, so a design finding and a code finding cannot collide. Old short IDs are resolved during replay only when they identify one finding. Owner dismissals are recorded against the resolved full ID or packet.
- Review requests bind the packet to the current criteria, plan and design path. Changes to those requirements invalidate prior reviews and design approvals. Reports from stale requests, changed mutable snapshots, expired deadlines and superseded packets do not pass the gate.
- A standalone Review uses the selected base for risk assessment and its starting tree for the packet, search and citation checks. Later checkout edits are reported separately as drift with unknown authorship.
- Review and finish decisions check the event sequence under the record log lock. A concurrent state change causes the operation to be retried instead of accepting an obsolete result.
- Risk checks respect an owner reduction for the examined tree and re-evaluate later sensitive changes. Review deadlines use the engine clock. Valid P2/P3 caveats appear in status, finish proof and handoff.
- Reviewer packet search is tied to the checkout recorded for its item, even if another checkout uses the same project ID. Packet IDs are checked against their stored filenames, and search output is redacted.

## Workspace and guard behavior

- Answer and Review can establish project identity in the SHIP store without creating `.ship/` files in a fresh repository. A first writable item persists the same checkout identity.
- Read-only finish reports workspace drift rather than attributing edits to the current conversation. A malformed live charter does not rewrite a frozen Review's recorded baseline, while commands remain blocked.
- Hook inspection covers named file mutation tools and explicit path arguments. It resolves symlinked paths for protected files and the SHIP store, allows read and listing tools, and can deny writes associated with an open Answer or Review conversation.
- Guard denial counts are recorded. Hook call records are bounded and old records are ignored. Expired notification markers are cleaned during later invocations. Missing hook observations are no longer presented as proof of reviewer identity.
- Workspace hook updates and undo preserve unrelated hook groups, including groups added after the first install. Automatic upgrade refresh is deferred if a workspace has open or unreadable items.
- Finish output names REVIEWED and DESIGN APPROVED explicitly.

## Reviewer, CLI and documentation

- The reviewer role uses block-style arguments and directs the Reviewer to use frozen packet search for changed code, callers and citation checks. Lead and reviewer MCP servers retain separate tool sets.
- MCP descriptions and the `/ship` skill now explain frozen Review, drift, caveats, full finding IDs, read-only modes and the distinct finish outcomes. The skill advises skipping legacy preflight work and unrelated reads.
- Updated project context, M2 status and probe notes describe the implementation and the remaining Windows App acceptance checks. The App checks have not been run as part of this hardening.

## Regression coverage

Added `internal/engine/m2_hardening_test.go` and extended engine, connect, MCP and record tests. Coverage includes read-only identity and drift, requirement invalidation, deadline handling, risk reduction, nested and symlinked guard paths, conversation-specific read-only enforcement, hook history cleanup, finding dismissal replay, workspace undo preservation, stale finish/report races, and frozen search across checkouts.

## Checks run

- `go test -count=1 ./...` passed.
- `go test -race -count=1 ./...` passed.
- Affected engine, connect, MCP and record tests passed with `-count=3`.
- `go vet ./...` passed.
- `go build -o bin/ship ./cmd/ship` passed.
- `gofmt` and `git diff --check` passed.
- Disposable end-to-end run passed with a temporary clone, store and local binary. It exercised workspace connection and repeated undo, hook decisions, separate Lead and reviewer MCP processes, the restricted reviewer tool list, an M2 Review against the M1 commit, frozen search and citation checks after a live edit, caveat reporting, drift, and absence of `.ship/` writes in a fresh read-only checkout. The report was scripted to test the protocol, so this does not establish reviewer quality.

## Not performed

- No installation, commit or App-based acceptance was performed.
- The Windows Antigravity App still needs checks for loading the reviewer role, actual hook tool names and arguments, permissions, cancellation, hook delivery and fresh-context isolation. See [the probe checklist](m2-probes.md#remaining-windows-app-checks).
- Existing untracked `.ship/` data and `Test.md` were preserved and are not part of this summary of authored M2 changes.
