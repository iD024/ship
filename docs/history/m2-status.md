# M2 status: guards and independent review

Branch `m2-guard-review` (from `main` @ 535eed4), version `0.2.0-m2`. Committed by the owner as 3ae344b; the dedicated reviewer server and [hardening work](m2-hardening-plan.md) are uncommitted and uninstalled. Plan: the approved "SHIP M2 plan: guards and independent review" doc; host facts: [M2 probes](m2-probes.md).

## What M2 adds

| Area | Behaviour |
|---|---|
| Independent review | `ship_review_request` freezes a packet for the selected snapshot (goal, plan, criteria and proof, redacted diff, references to changed symbols, `.ship/standards.md`, the design doc) with a 15-minute deadline. The `ship-reviewer` subagent runs its own SHIP server (`ship_review`: `ship mcp --role reviewer`, only `ship_packet`, `ship_search`, `ship_report`), reads the packet, searches the reviewed tree and reports once. In an opted-in repository a report through any other server is rejected. The engine rejects late, superseded, duplicate or stale reports, checks every citation (±5 lines), disputes blocking findings whose quote isn't there, and counts a review only for its snapshot. 3 rounds per target per item; the owner's `extend-budget` adds 3. |
| Finish gate | Routine needs no review. A current blocking report still stops finish. Standard: a passing review verifies, otherwise ready for review (owner). Sensitive: a passing review (or the owner's `waive review`) and then the owner's acceptance. A failing or disputed review blocks until fixed and re-reviewed or the owner dismisses the finding (`ship decide ITEM dismiss-finding ID`). |
| Design mode | Design doc recorded and in the snapshot, criteria and plan, only the doc changed; standard and sensitive designs need a design review. Approval: standard from the owner's chat words (`ship_record kind=design_approval`), sensitive only via `ship decide ITEM approve-design`. DESIGN APPROVED switches the same item to build. |
| Review mode | `ship_start(mode=review, base=REF)`: reviews the starting tree against the base. Later changes are reported separately with unknown authorship. REVIEWED records the verdict, including a failing one. |
| Guard (hooks) | `ship hook EVENT`, opt-in per repository. PreToolUse: terminal denied while an item is open (plain `ship …` allowed, chained commands not), `ship decide`/`ship connect` denied in agent terminals, writes to `.ship/charter.json`, `project.json`, `standards.md`, `.agents/hooks.json`, the reviewer role file and the store denied, `ship_report` denied in hooked conversations. PreInvocation: one briefing line per new conversation. Stop: one nudge if the last SHIP call left the item mid-flight. Fails open; errors show as Guard DEGRADED. |
| Install | `ship connect antigravity --project DIR [--dry-run\|--undo]` merges the `ship_guard_m2` group into `DIR/.agents/hooks.json` (other groups kept) and writes `DIR/.agents/agents/ship-reviewer.md`; journaled in the store, undo restores or removes only SHIP's part and refuses to discard edits. The role file embeds the pinned binary and store; a later `ship connect antigravity` (upgrade) defers automatic refresh in workspaces with open items or unreadable state. After resolving those items, rerun the explicit project command to refresh. The global `connect` moves legacy `ship-critic`/`ship-reviewer` global agents aside (undoable). |
| Skill | Design and Review modes, the review flow, finding resolution, solo fallback, the Guard line, "read a tool schema only before calling it". |

## Hardening and verification on 11 December 2026

- Answer, standalone Review and project status use a store identity derived from the checkout path when no project file exists. The first writable start persists that ID. Existing project files take precedence. Keep the checkout at the same path while using the local identity.
- Standalone Review uses the selected base for risk and the starting tree for the packet, searches and citations. Search stays in the original checkout even if another clone shares its project ID. Answer and Review report drift without assigning blame. A malformed live charter blocks commands while the recorded baseline allows the frozen review to finish.
- Review requests bind the criteria, plan and design path. Changed requirements invalidate earlier decisions. File changes invalidate mutable reviews. An owner risk reduction covers the examined change. New sensitive changes can raise risk again.
- Use the full finding ID from status. It identifies the target, packet, round and finding. Historical short dismissals replay at their event position and only resolve when unique. P2/P3 caveats with valid citations appear in proof, status and handoff. The engine clock governs deadlines.
- Competing submissions and finish decisions check event order under the log lock. If the item changed, read status and retry. Fetch events preserve the caller's actor. Removing the role after requesting a dedicated review cannot authorize a Lead report.
- Hook path checks examine named write tools and path arguments, resolve symlinks and allow reads. Denials count toward the heartbeat. The hook keeps up to 512 calls per project on rewrite and ignores calls older than seven days. Notification markers expire during subsequent invocations. Workspace undo preserves other groups even after reconfiguration.

The uncached suite (`go test -count=1 ./...`), race suite (`go test -race -count=1 ./...`), vet, local build and repeated tests of engine, connect, MCP and record passed. These are developer checks.

A disposable clone of SHIP used the local binary, a temporary store and a fixture manifest pointing at the binary. Separate Lead and reviewer MCP processes exercised a Review against `535eed4`. The reviewer exposed three tools and refused `ship_run`. The guard denied a terminal call and a read-only edit. The engine rejected a Lead report. After a live file change, frozen search and citation validation succeeded, and REVIEWED showed the synthetic caveat and workspace drift. No `.ship` files appeared. Reconfiguring and undoing twice preserved a custom hook group. The scripted verdict tests the protocol only. No live installation or App review was performed.

## Earlier M2 checks (11 Dec 2026)

- `go vet ./...`, `go test ./...`, `go test -race ./...`, `go build -o bin/ship ./cmd/ship`: pass.
- New tests: review flow (packet, pass verifies, missed caller blocks until fixed and re-reviewed, owner dismissal, rejections, citations and corrections, timeout, sensitive review then owner, risk raised by path, tampering, rounds budget), Review and Design modes, guard decisions, fail-open and DEGRADED, PreInvocation once, Stop once, provenance, workspace install/undo including interruption at every step, legacy agents moved aside.
- Disposable end-to-end (temporary HOME and SHIP_HOME, built binary, real `ship mcp` and `ship hook` processes): connect, opt-in, guard decisions, build/standard item RED→GREEN, READY FOR REVIEW without a review, review request, the Lead's and a hooked subagent's `ship_report` denied by the guard and rejected by the engine, the reviewer server started from the role file's own definition refusing Lead tools, packet, search, report, VERIFIED, provenance "role reviewer", Stop, doctor Guard ON, both undos. PreToolUse hook latency about 2 ms.

## Limits

- Separation is guardrail-level, not authentication: it rests on the role file (protected by the guard, which fails open) and on the Lead not seeing the reviewer's server. Without the opt-in, a report through the Lead's server is accepted and its provenance says what the hooks saw.
- The role now uses a quoted command and block-style arguments. Its exact rendering still needs an App test. Hook coverage depends on the host sending recognized names and structured arguments. Shell commands and unobserved edits are outside the file hook's guarantees.
- Hooks cannot watch the Reviewer (it runs without hooks).
- Not yet exercised in Antigravity with the M2 build: needs a reviewed commit, an install, and an opt-in of a real repository.

## Next

Review the local changes. The remaining acceptance step is the [Windows App checklist](m2-probes.md#remaining-windows-app-checks) with the owner's chosen candidate.
