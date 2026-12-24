# M2.5 status: lighter /ship

11 December 2026 · branch `m25-lighter` (uncommitted, on top of the uncommitted M2 hardening, whose state is kept at `refs/ship/m2-hardening-wip`) · engine `0.2.5`

M2.5 makes the common path cheaper without weakening the gate that decides VERIFIED. Plan and baseline: [M2.5 plan](https://claude.ai/artifact/M7PGeEaenN6Vm5cBR9wB6v). The baseline todo-app item (`it_01M9JVCCBY24AE825Z5E`) took 43 `ship_*` calls, 3 review rounds and 11 minutes.

## What changed

| Area | Behaviour now |
|---|---|
| Lead tools | Six listed: `ship_start`, `ship_status`, `ship_record`, `ship_run`, `ship_finish`, `ship_review_request`. `ship_handoff`, `ship_run_wait` and `ship_doctor` still answer when called (older skills) but aren't listed; the reviewer tools are listed only on the reviewer server. |
| One-call proof | `ship_run(criterion="all")` runs every criterion check that needs it (`purpose=red` for REDs). CLI: `ship run ITEM --criterion all [--purpose red]`. |
| Review requests | `ship_review_request` reruns stale criterion checks itself and refuses, naming the failing check, if one fails. |
| Cosmetic edits | Blank lines, trailing whitespace and line endings after a review keep the review (`review_carried` event) and a report in flight. Indentation, new, deleted or renamed files and mode changes are real changes. |
| Step progress | Marking plan steps no longer voids a review. Requests recorded by 0.2.0 still match their old binding. |
| Review budget | Standard and routine: two rounds that reach a verdict (one full, one delta); sensitive keeps three. Requests without a verdict are capped at twice the budget. `extend-budget` adds the base again. |
| Delta packets | After a round with a verdict, standard work's next packet shows only the diff since that round plus its findings. Sensitive work and Review mode keep full packets. |
| Packet size | Diff capped at 30 KB; the packet names files left out. Reviewer asked for terse reports. |
| Start and record | `ship_start` takes `plan`; `ship_record(kind=criteria)` takes `steps` too. |
| Measuring | The MCP server counts every call per item (`calls.jsonl` in the item directory, capped at 1 MB). `ship stats ITEM` reports calls, commands, review rounds, packet sizes and time. |
| Skill | 5.1 KB (was 11.2 KB). Routine now covers new code nothing else calls yet. Build loads Superpowers `brainstorming` (scaled, one approval), Debug loads `systematic-debugging`, UI work loads `taste-skill` and `web-design-guidelines`; TDD and verification skills are not loaded because the engine enforces both. Caveats finish the item; fixing them is a later item. Next-step texts say to wait for the Reviewer's message and then call `ship_finish`, without polling. |

## Checks run

- `go vet ./...`, `go test -count=1 ./...`, `go test -race -count=1 ./...` pass; review-related engine tests pass with `-count=3`.
- New regressions in `internal/engine/m25_test.go`, `internal/snapshot/snapshot_test.go` (`TestCosmetic`) and `internal/mcp/server_test.go` (`TestLighterSurfaceAndCallCounting`), including a replay of the todo run's round-2 case (end-of-file blank lines).
- End-to-end through the built binary with separate Lead and reviewer `ship mcp` processes on a temporary store: a standard two-criterion build, a failed round, a delta round with an editor-style blank line added mid-review, VERIFIED, 11 SHIP calls in all.

## Not yet proven

- Agent behaviour in the Antigravity App (does it follow the shorter skill, load the named skills, wait instead of polling). The benchmark prompts are the acceptance test.
- Whether Antigravity exposes Superpowers' plugin skills by name to `/ship`; the skill says to do the steps itself if not.
