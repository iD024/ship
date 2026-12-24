# M3 status: parallel Builders (engine 0.3.0)

Branch `m3`, from the 0.2.8 commit `c276e16`. Engine `0.3.0`, frozen for App testing on 13 December 2026. Nothing here is installed or tagged; both are owner steps (below).

## What 0.3.0 adds

A Build or Debug item can be split into tasks that separate **Builder** subagents build at the same time, each in its own git worktree. The engine owns the plan, the worktrees, the merges and the proof. The only path to VERIFIED is still `ship_finish` rerunning every check on your checkout.

| Part | What it does |
|---|---|
| Task plan (`ship_record`, `tasks`) | Up to 6 tasks, each owning its criteria and its write set. The engine lays them out in waves (dependencies, overlapping write sets, serial tasks, at most 2 Builders at once). Manifest changes are lead-first. A criterion no task owns is an integration criterion: its RED comes first, in your checkout. |
| Crew line | The plan result says `Crew: available` or why not (not opted in, `team.parallel: off`, no wave with two tasks, under 4 files). Build and Debug briefings in an opted-in repo show whether a crew can run. |
| `ship_wave(item, retry?, solo?, reason?)` | The one new Lead tool. Each call does what comes next: start a wave (base commit from the snapshot, worktrees under `.ship/wt/<item>/`, packets, the exact Builder messages), report task states on an early call, merge a finished wave in plan order and rerun its checks on the merged code, start the next wave, and finally apply the integrated diff to your working tree (nothing staged). |
| Builder (`ship-builder`, `ship mcp --role builder`) | An isolated subagent with only `read_file` and its own server: `ship_packet`, `ship_write`, `ship_edit`, `ship_run` (its own criteria's checks only, no free commands) and `ship_report`. Writes outside the task's files, symlink escapes and writes after the attempt ends are refused. A report needs a RED (if expected) and a current GREEN per criterion on the worktree, and no files outside the task; the engine then commits the worktree to `ship/<item>/<task>`. |
| Limits | 20-minute Builder deadline, 10-minute stall warning, one Lead retry per task, one automatic retry after a merge conflict, one fix attempt after an integration failure; more need `ship decide ITEM retry-task TASK`. Raising these, or sharing a new directory into worktrees, needs `approve-charter`. |
| Apply-back | Applies only when nothing you changed since wave 1 overlaps the crew's files and the patch applies cleanly; otherwise the work is held on `ship/<item>/integration`, the checkout is untouched, and `ship decide ITEM apply-integration` retries after you put the files back. Your other edits are kept. |
| Finish and review | Finish on a crew item is NOT DONE until the work is applied (or the crew went solo). Builder REDs count as the criteria's REDs; Builder GREENs never prove your checkout. The review packet gains a Tasks section and each criterion's owning task; the Reviewer may mark acceptance per criterion, which blocks only through a cited finding. |
| Solo fallback | `ship_wave(item, solo=true)` (or `ship decide ITEM go-solo`) stops the crew, applies any integrated work, and the Lead builds the rest; criteria and Builder REDs carry over. |
| Recovery | Every git operation is an intent/done effect; an interrupted one is inspected before anything reruns. A lost worktree shows as lost; a lease takeover fences the old Lead; checkout edits during a wave are reported. |
| Owner tools | `ship decide ITEM retry-task TASK / go-solo / apply-integration`, `ship clean ITEM` (worktrees, `ship/ITEM/` branches, base ref; refused while work isn't applied), `ship stats ITEM` Crew block, `ship stats ITEM --compare OTHER`, doctor warnings for a missing or mismatched Builder role and crew leftovers. |
| Install | `ship connect antigravity --project DIR` writes `.agents/agents/ship-builder.md` beside the Reviewer, checks every role file before writing anything, and `--undo` removes it (refusing over an edited role). |

The skill gained a Crew paragraph and the `ship_wave` call card and stays under 7.4 KB (7,572 bytes, now tested). The Lead's schemas grew by 676 bytes (`ship_wave`), the Reviewer's by 408 (`acceptance`).

## Commits

| Day | Commit | Content |
|---|---|---|
| 1–2 | `cb75418` | Host probes ([m3-probes.md](m3-probes.md)), the task plan and waves |
| 3 | `60bca0f` | `internal/worktree` and recorded git effects |
| 4 | `972520b` | Builder server, task packets, write guard, report checks |
| 5 | `6d7c116` | Builder role file, workspace install and undo, doctor checks |
| 6 | `6c38aa4` | `ship_wave`: start, poll, integrate, retry, solo, apply |
| 7 | `9592376` | Finish gate, crew review packet, acceptance, `ship decide` crew actions, `ship clean` |
| 8 | `fe181a4` | Skill, briefing crew line, handoff crew block, team limits |
| 9 | `a06a012` | Crew block in `ship stats`, `--compare` |
| 10 | `866dc69` | Recovery, races and resume |
| 11 | `20d2557` | `scripts/e2e-crew.py` with the built binary |
| 12 | this commit | Version 0.3.0, mixed-version rows, smoke-install Builder checks, docs |

## Local checks on the frozen candidate

These are development checks, not a SHIP verdict.

- `go vet ./...`, `go test -count=1 ./...`, `go test -race ./...`: pass.
- `go test -race -count=20` on the concurrent report, claim and Builder tests: pass.
- `scripts/e2e-crew.py bin/ship`: 29 of 29 checks pass (two tasks VERIFIED after review with an owner edit kept; conflict retry then owner decision; integration-only failure with one fix; solo, retry cap and out-of-task writes; connect and undo with the Builder role). About 1.5 s in all.
- `scripts/compat-check.py` against the installed 0.2.8 and 0.2.7 binaries: all checks pass, including the new crew rows (the old binary reads a crew log, can't finish an unapplied crew item VERIFIED, an old Reviewer reads a crew packet and reports without acceptance, an old server ignores `tasks`).
- `scripts/smoke-install.sh` on locally built v0.3.0 tarballs: install, Reviewer and Builder pins, and undo pass.

## Limits

- A worktree doesn't confine a process. A Builder can only write through `ship_write`/`ship_edit`, but its criterion checks run real commands; a check that writes into your checkout through an absolute path is detected (reported at the next `ship_wave`, and held at apply if it overlaps), not prevented.
- Builder file reads aren't visible to SHIP (hooks don't fire in isolated subagents); stats say so.
- Whether App Builders start reliably and overlap in practice is measured only in the App. `NO TOOLS` on a first start is handled by re-invoking with the same message.
- Parallel stays available by default (`team.parallel` absent means auto) until the App matrix decides whether it pays.

## For the owner: App tests (Day 13)

Run on the installed 0.3.0 with a repository opted in by `ship connect antigravity --project DIR` (that writes the Builder role). The matrix is in the M3 plan; the short list:

1. **A to E** (the 0.2.7 scenarios): same results as before, and no Builder starts.
2. **F, crew build**: a three-part request at standard risk (for example due dates with overdue styling, a tag filter and JSON export). Expect `Crew: available`, `ship_wave`, two Builders working at once, wave integration, apply, one review, VERIFIED, and the tasks in the handoff. Then `ship stats ITEM`.
3. **F0**: the same request with `"team": {"parallel": "off"}` in `.ship/charter.json`, for `ship stats F --compare F0`.
4. **G**: two parts that both change `index.html`: sequenced into two waves with the reason.
5. **H**: an integration-only failure: caught at integration, one fix attempt.
6. **I**: edit `README.md` during a wave (kept), then `index.html` (apply held, branch named).
7. **J**: close the App mid-wave, reopen, `/ship continue`: states right, retry once, finishes.
8. **K**: a repo that isn't opted in: no crew, solo build, VERIFIED.

Report Builder starts that reply `NO TOOLS` twice in a row; more than 1 in 10 blocks the release.

## Install and release (owner steps)

```sh
cd ~/Projects/ship && git switch m3
go build -o bin/ship ./cmd/ship
bin/ship connect antigravity                       # pins and wires 0.3.0
bin/ship connect antigravity --project PATH/TO/REPO  # adds ship-builder.md; refreshes the Reviewer
```

Rollback: the pinned 0.2.8 binary's `connect antigravity`, then `--project DIR` (removes the Builder role). Finish open crew items on 0.3.0, or turn them solo, first. To release after the App tests: merge `m3` to `main` and push the tag `v0.3.0` ([RELEASING.md](../RELEASING.md)).
