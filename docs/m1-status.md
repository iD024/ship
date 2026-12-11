# M1 status: standalone core

Status: **done, then hardened.** M1 was built and accepted on 11 Dec 2026 (engine `0.1.0-m1`, commit `3b4882c`). A review found correctness and reliability defects; the hardening pass on the same day fixed them (engine `0.1.1-m1`). The historical acceptance results below were obtained with `0.1.0-m1` and are kept as they were recorded. The hardening results are local development checks and disposable end-to-end runs; the hardened build has **not** yet been installed or exercised in Antigravity.

## What was built

| Part | Package | Notes |
|---|---|---|
| Command runner | `internal/runner` | `bash --noprofile --norc`, stdin closed, output to a file (no pipe to block on), own process group, deadline + idle limit + output cap, TERM then KILL to the whole group, survivors counted and killed, non-interactive env (`PAGER=cat`, `GIT_TERMINAL_PROMPT=0`, `CI=true`, …). Output beyond the cap gives `output_limit` (no verdict) even when the process exits on its own. |
| Event log | `internal/record` | Append-only, hash-chained JSONL per item. Torn last line repaired; corruption elsewhere refused. |
| Leases and stale-writer protection | `internal/record` | flock + fencing epoch. A lease is free when expired or its owner process is dead. A writer whose epoch was superseded gets `ErrStaleWriter`. Within one session, a mutation reserves the item (see Concurrency). |
| Snapshots | `internal/snapshot` | Content identity `sn_`: git tree of the working copy (temp index, tracked + untracked, `.gitignore` honoured) plus declared extra inputs. Works in a fresh repository with no commits or index. Environment identity `en_`: OS, kernel, resolved tool, charter `env_keys`. Unreadable extra inputs are errors, not digests. |
| Evidence | `internal/evidence` | `ev_` per engine run, output stored as a content-addressed blob that is re-verified before it is cited. Parsers for go, pytest, jest, vitest, flutter/dart, cargo. A run counts only if the engine ran it on the current snapshot and environment, and the newest such run decides. |
| Gates | `internal/engine` (`verification.go`) | One evaluator for finish, status, handoff, next action and review acceptance. Details below. |
| Policy and budgets | `internal/policy` | Destructive and external commands need your verbatim approval; long-running servers refused; risk floor from sensitive globs; 80 runs per item; the same failure 3× stops identical reruns until a dead end or decision is recorded. The same checks apply to commands the finish gate runs. |
| Charter baseline | `internal/engine`, `internal/policy` | The approved charter is recorded per item and per project (in the store, outside the repo). A charter that weakens it blocks runs and finish until you approve. |
| Handoff | `internal/engine/handoff.go` | Nine-field note, rewritten after every event. `ship_handoff` and `ship status` render from the log against the live tree. |
| Secrets scan | `internal/secrets` | Built-in rules on added lines; gitleaks as well when installed. |
| MCP server | `internal/mcp` | 8 tools: `ship_start`, `ship_status`, `ship_record`, `ship_run`, `ship_run_wait`, `ship_finish`, `ship_handoff`, `ship_doctor`. Long runs return a `run_id` to wait on or cancel. Closing the conversation cancels its runs. |
| CLI | `cmd/ship` | `status`, `handoff`, `log`, `decide`, `doctor`, `connect`, plus `start/continue/record/run/finish` as a fallback. |
| `/ship` skill | `assets/skill/SKILL.md` | Answer, Build, Debug. Installed by `ship connect antigravity`. |
| Install | `internal/connect` | Pinned binary in `$SHIP_HOME/bin/`, `~/.local/bin/ship` symlink, MCP entry, skill, old `ship_guard` hooks disabled. Every change is journaled before it happens; `ship connect antigravity --undo` reverses it. |

Go 1.27.5, standard library only.

## How the hardened gates work

**Finish (Build and Debug).** In order: the charter must not weaken its approved baseline; no command may be unresolved; the risk floor is computed (a failure stops the finish); criteria must exist. With `run_checks` (the default) every criterion without current proof and **every done check, fresh,** runs through the same authorization, budget and same-failure rules as `ship_run`; a refused or failed check is reported once with its reason. Then every requirement is re-evaluated from the log: a valid RED where `expect_red`, and a current pass whose output blob still matches its digest. Then the secrets scan, open blockers, a final snapshot (it must succeed and equal the first) and an unchanged charter. Any failing step leaves the item active. A cancelled finish is recorded as such.

**RED.** Valid only for a `purpose=red` run recorded for that criterion, after the criterion's current definition, of its check command, that the engine parsed as a test failure with tests selected and no setup error. Missing executables (126/127), build or collection errors, zero tests, unparsed output and `explore`/`check` runs never qualify. A valid RED survives later implementation edits and new sessions; redefining the criterion (check, cwd, wording or `expect_red`) requires a new one.

**Currency.** Only runs of the criterion's command recorded after its current definition count. On the current snapshot and environment the newest run decides, so a pass followed by a failure (or a run with no verdict) is not GREEN anywhere: finish, status, handoff and next action use the same function.

**Review.** A successful standard or sensitive finish records its snapshot, a digest of the effective charter and the IDs of the evidence it cited. `ship decide ITEM review-accept` accepts that attempt only if the files are unchanged, the charter is the same, each cited record is still the newest for its check, every required RED holds and every cited blob is intact. Any later run, criteria, mode, risk, waiver or charter event, failed finish, or resume on different files returns the item to active. Acceptance does not re-resolve tools in your terminal's environment, so a different terminal PATH cannot block it or substitute other proof. A resumed agent session whose environment differs from the one that produced the evidence records that and cancels the pending review.

**Waivers.** `waive secrets` covers only the snapshot it was granted on. `waive red:AC1` covers AC1 as currently defined and lapses if AC1 is redefined. Waivers from earlier logs follow the same rules.

**Charter baseline.** Each new item records the project's approved charter. Removing or changing a done check, raising a budget, removing an env key, extra input or sensitive glob, or adding a secrets allowance requires `ship decide ITEM approve-charter --reason "…"`, which approves the current file for that item and makes it the project baseline for new items. Strengthening changes need no approval. Any change to `.ship/` also raises the item to sensitive. Items started before hardening use the charter in their starting Git tree as their baseline; a project's first baseline comes from the newest such item, else the committed charter, else the charter as found.

**Concurrency.** The lease fences other sessions. Within one session (one MCP connection), a run, finish, record, resume or decision reserves the item; a conflicting call is refused at once with "busy". `ship_status`, `ship_handoff`, `ship_run_wait` and cancellation never wait. A long background run keeps its item busy until it ends or is cancelled.

**Persistence.** Evidence that cannot be stored becomes an `error` verdict and the call reports the failure. A `handoff.md` that cannot be written never blocks or undoes the recorded event: the stale file is removed, the result carries a warning, and the next successful write or `ship_handoff` recovers it.

**gitleaks.** Optional. When installed, it scans the same added lines via `gitleaks stdin` (8.19 or later) in the repository root, bounded to 30 s, with its output discarded so a report cannot leak a secret into the log. Detection, a failed scan or a timeout fail the finish; the proof line names which scanners ran. When it is not installed the built-in rules run alone and the briefing says so.

**Installation and undo.** `ship connect antigravity` journals each change (original backed up once, digests of what it writes, created paths, the previous `~/.local/bin/ship` target) before making it, so an install interrupted at any step can be retried or undone. Reconnecting keeps the original backups. Undo first checks every path and changes nothing if it would discard something SHIP did not write: files added to the skill folder, an edited skill or hooks file, a repointed link, an occupied path. Configuration edits made after installing (another MCP server, other settings) are kept: undo removes only SHIP's `mcp_config.json` entry and `mcp(ship/*)` rule. An interrupted undo finishes when run again, and connect refuses until it does.

## Compatibility with M1 data

- Existing event logs, evidence blobs and items read unchanged; no migration is needed. New fields (`evidence_ids`, `policy_id`, `env_changed`, `charter_approved`) are additive.
- Command identities are unchanged for every command M1 recorded (M1 stored commands already normalized). New commands with quoting, escapes or line breaks keep their exact text.
- Historical REDs from parsed runners (pytest, go, …) still count. An M1 RED from an unparsed runner, or one whose output blob is missing, no longer does; rerun it as RED before the fix, or waive it.
- An M1 item left in `ready_for_review` has no evidence binding: it shows as active and must be finished again before acceptance.
- An M1 secrets waiver without a snapshot no longer applies.
- M1 install manifests (no journal) are undone as M1 did: backups restored, moved skills put back.

## Verification performed (11 Dec 2026, local development checks)

| Check | Result |
|---|---|
| `gofmt -l cmd internal assets` | clean |
| `go vet ./...` | clean |
| `go test -count=1 ./...` | pass (all packages) |
| `go test -race -count=1 ./...` | pass |
| `go test -count=4` for engine, mcp, runner, connect, record, snapshot | pass |
| `go test -race -count=3` for engine, mcp, runner, connect | pass |
| `go build -o bin/ship ./cmd/ship`, `git diff --check` | ok |
| Read-only probe of the five real M1 items (copied store, Git writes redirected) | all render; historical pytest REDs still valid; no charter prompts |

Regression tests cover each finding, including: automatic checks refused by policy and budget; failed re-verification, edits, new criteria, runs, blockers, charter edits and resumed-environment changes cancelling a review; acceptance bound to the cited evidence from a terminal with another PATH; strict RED (missing executable, unparsed, exploratory, other criterion, redefinition); pass-then-fail on identical inputs; charter weakening within and across items; scoped waivers; Git `write-tree` and `diff-tree` failures; fresh repositories; shell text; fast output bursts; evidence and handoff write failures; damaged blobs; gitleaks detection, failure and privacy; MCP busy refusal during a finish and a background run with responsive status, wait and cancel; cancelled finish; legacy logs; and install or undo interrupted before each of their changes, with retry, reconnect, preserved later edits, refused undo and legacy manifests.

### End-to-end acceptance (disposable repositories, isolated `SHIP_HOME` and `HOME`, built binary over MCP and CLI)

| # | Scenario | Result |
|---|---|---|
| 1 | Intentional RED, MCP process killed, new process resumes (`RED ✓`), GREEN, finish | VERIFIED |
| 2 | Edit after GREEN | status `GREEN stale`; finish without reruns refused |
| 3 | Ready for review, then a failing finish | NOT DONE; `review-accept` refused |
| 4 | Missing executable as RED; exploratory failure | neither counts; finish lists both criteria |
| 5 | Done check `git push -h`; budget of 1 run | refused at finish, never executed; budget refusal and blocker |
| 6 | `ship_record` sent while `ship_finish` runs a slow check | record refused as busy, status answered, finish VERIFIED without AC2 |
| 7 | Sensitive globs cleared with an auth change | current item and the next new item blocked pending `approve-charter` |
| 8 | Pending review, then a new run; then a session with a different `env_keys` value resumes | both cancel the review; a fresh attempt is accepted from a terminal with a different PATH |
| 9 | `git init` with no commits or index | VERIFIED; real index untouched |
| 10 | Dry run, install interrupted by a malformed hooks file, retry, reconnect, undo refused for a user file, undo | every original file and link restored; later MCP edit kept; pinned binary removed |

The live installation (`~/.local/bin/ship`, `~/.gemini`, the store and its items) was checksummed before and after and is unchanged.

## Historical acceptance results (11 Dec 2026, engine 0.1.0-m1)

Two separate `ship mcp` processes against `~/Projects/ship-acceptance-demo` (a Python date-label bug), PATH limited to `~/conda/bin:/usr/bin:/bin`, no RTK, AgentMemory, gitleaks or Keel.

| # | Criterion | Result |
|---|---|---|
| 1 | Start and complete a real task | Debug item started, criterion recorded, fixed, **VERIFIED** with the charter's full suite (5/5) run fresh. |
| 2 | Resume in a fresh conversation | Session 1's process was killed mid-task. Session 2 (`continue=true`) took the lease (dead owner detected), showed `RED ✓` and "implement the fix". |
| 3 | Preserve an intentional failing checkpoint | RED (0/1 passing) kept across the restart and listed as a checkpoint. A first attempt whose "failing" test actually passed was refused as RED. |
| 4 | Reject stale evidence | After an edit following GREEN: status showed `GREEN stale`; finish without reruns refused ("stale proof does not count"); finish with reruns ran the check on the broken tree and refused with the assertion line. |
| 5 | Kill hanging commands and children | A command that spawned `sleep 917` and then slept: stopped at 5.0 s, zero `sleep 917` left. |
| 6 | Independent of Keel and integrations | Run with the minimal PATH above; doctor shows gitleaks missing and the built-in scanner in use. |
| 7 | Accurate handoff | Nine sections with goal, checkpoints, changed files, proof, lessons, dead ends and next step; consistent with the gate after each finish attempt. |

### Real Antigravity run (agy 1.2.2, gemini-4-hydrogen-medium, headless, two separate conversations)

On a fresh bug (`duration_label(5400)` gave `90 min` instead of `1 h 30 min`):

1. Conversation 1: `/ship fix this bug: … go only as far as the failing test`. The agent called `ship_start`, explored via `ship_run(purpose=explore)`, recorded AC1, wrote `test_duration_hours`, and got a valid RED (`AssertionError: assert '90 min' == '1 h 30 min'`). It stopped there and pointed to `/ship continue`.
2. Conversation 2 (new conversation): `/ship continue`. The engine handed over the lease (previous owner gone), the agent implemented the fix, ran GREEN, and `ship_finish` returned **VERIFIED** with the full suite run fresh (8/8) and a clean secrets scan. The agent's report quoted the engine's proof IDs.

Two install problems surfaced and were fixed before this run succeeded:
- `/ship` resolved to an **old** skill: `skills/ship.backup.20260929_194111/` also declares `name: ship` and won. `ship connect` now moves any other skill folder named `ship` into its backup dir (restored by `--undo`).
- In headless mode any terminal command is auto-denied and ends the turn. The agent's first move was `find .` in the terminal. The skill now says: no terminal at all; look around with the file tools, or `ship_run(purpose=explore)`. (In the App you'd get a permission prompt instead.)

Fixed during acceptance: the handoff used to describe the snapshot of the last run rather than the last finish attempt, so after a failed finish it could say "all criteria have current proof". It then used the newest observation, showed `GREEN lost` on a regression, and quoted the assertion instead of pytest's progress dots.

## Limitations (by design for M1, or not yet verified)

- **Checked mode only.** The engine enforces gates for work done through `ship_*` tools. Nothing stops an agent from running tests in the terminal and claiming success, or from editing the store directly; the skill tells it not to. Hooks arrive in M2.
- **No Reviewer, no subagents.** Standard and sensitive items stop at `ready_for_review`; you accept with `ship decide <item> review-accept`.
- **The hardened build is not yet installed or tested in Antigravity.** Reinstall with `ship connect antigravity` when you choose to, then repeat the two-conversation run.
- **Environment changes inside one agent session** (a tool upgraded on disk between finish and acceptance) are visible in that session's status but are not rechecked by `review-accept`; a new or resumed session detects them.
- **Same-session busy refusals.** While a long `ship_run` is in the background, notes and criteria for that item must wait until it ends or is cancelled.
- **Charter done checks must be commands SHIP allows without approval**; a done check such as `git push` can never pass at finish.
- **gitleaks must be 8.19 or later** if installed; an older one fails every finish until upgraded or removed.
- **Undo cannot merge an edited hooks file**; it stops and names the original backup for you to compare.
- **Headless `agy` needs `mcp(ship/*)` allowed** (see m0-findings §10). You added it on 11 Dec. The App prompts per tool instead.
- **Same machine only.** Store is `~/.local/share/ship` in WSL.
- **`agy` default model is stale** in `~/.gemini/antigravity-cli/settings.json`; pass `--model` or fix the setting.
- **Environment identity includes the resolved tool path.** Proof made with conda's `python3` is stale for a session whose PATH finds `/usr/bin/python3`; status says "ran in a different environment" rather than "older tree".
- **Unsaved editor buffers are invisible** to snapshots; save before `ship_run`.

### Outstanding M2 preparation (not started)

- Windows App capability probes: subagents, the cancel button, permission prompts, child MCP visibility.
- Reviewer isolation marker experiment (fresh-context reviewers).
- Host-hook compatibility checks: actual hook responses, cancellation and Stop behaviour in the App.

## How to use

1. Restart Antigravity (or open a new conversation) so it loads the `ship` MCP server and the `/ship` skill.
2. In a project: `/ship fix <bug>`, `/ship build <feature>` or `/ship <question>`.
3. Next day, new conversation: `/ship continue`.
4. From a WSL terminal: `ship status`, `ship handoff`, `ship log <item>`, `ship decide <item> review-accept`.
5. Per-project rules: `.ship/charter.json` (done checks, sensitive globs, budgets), created on first use. After a change that relaxes it, approve with `ship decide <item> approve-charter --reason "…"`.
6. To revert the install: `ship connect antigravity --undo`.

Rebuild after changes: `export PATH=$HOME/.local/sdk/go1.27.5/bin:$PATH; go test ./... && go build -o bin/ship ./cmd/ship && ./bin/ship connect antigravity`.
