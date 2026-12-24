# M2.6 status: fixes from the M2.5 test runs

12 December 2026 · branch `m26` (from the public `main`) · engine `0.2.6`

M2.6 fixes what the four M2.5 test runs exposed. It adds no tools or modes. The rule for VERIFIED is unchanged, and event log changes are additive. The plan is in [the M2.6 plan](https://claude.ai/artifact/TsiTkcE3Ejjt6Q4JXgkWZB).

## What changed

| Problem in the M2.5 runs | Behaviour now |
|---|---|
| A notes file saved in the repo voided three reviews (run 3) | Untracked files matching the charter's `scratch` globs stay out of snapshots, so they never make proof stale, void a review or reach a packet. The defaults are `notes/**`, `scratch/**` and `**/*.notes.md`. `"scratch": []` turns this off. Adding a glob beyond the approved charter needs the owner's approval, as weakening any rule does. A tracked or staged file always counts. New charters write the defaults out. |
| Rejected reports didn't say why | A report rejected for changed files names them, up to eight, and points to the scratch paths. |
| `node --test` failures didn't count as RED (run 1) | Node's test runner is parsed, from both the default spec output and TAP. It is detected by command or by its summary, so `npm test` works too. A test file that fails to load (missing module, syntax error) is a setup error, as a Go build failure is. |
| A look-around run deleted test files (run 1) | A run that changes files names them. For `purpose=explore` the note says to use file tools. The skill says to create, edit and delete files with file tools, never with commands. |
| The Reviewer once started without its tools (run 2) | Every `ship mcp` server logs its start and each tool list to `servers.jsonl` in the SHIP home, rotated at 1 MB. For a packet nobody fetched, `ship stats` says whether a Reviewer server started, listed its tools, or never connected. The skill retries the Reviewer once after NO PACKET, then finishes and names the cause. |
| A broken page passed every test (run 2) | The skill requires one criterion for UI work that loads the real page and runs its script, using jsdom or Playwright. The Reviewer checks that tests reach the real entry point. |
| 56 Reviewer searches (run 3) | `ship_search` allows 15 calls per packet. The 16th is refused with "report now". Searches are recorded as `review_search` side events, which don't fence the Lead or an owner decision. |
| `ship stats` printed only usage | With no item, `ship stats` shows the newest item of the current repository. `ship stats --all` prints one line per item. |
| Plan steps stayed "todo" after VERIFIED (run 1) | If no step progress was recorded, the briefing and handoff list the plan without statuses and don't name a "current step". |
| The agent read all six schemas up front | The skill says to read a schema only just before its first use. The skill is 5.5 KB. |

## Checks run

- `go vet ./...`, `go test -count=1 ./...` and `go test -race -count=1 ./...` pass.
- There are new regression tests:
  - `internal/engine/m26_test.go`: scratch notes keep a review, rejections name files, explore warnings, the search budget, Reviewer connection in stats, untracked plans, and stats without an item.
  - `internal/snapshot` (`TestScratchUntrackedLeftOut`) and `internal/policy` (`TestScratchDefaultsAndApproval`).
  - `internal/evidence`: parser cases using real node v26 output, in spec and TAP, for passes, failures, load errors and zero selected tests.

## Upgrading from 0.2.5

- In a repository with untracked files under `notes/` or `scratch/`, or named `*.notes.md`, snapshot ids change once. Proof recorded on 0.2.5 then reruns, and `ship_finish` and `ship_review_request` do this themselves.
- Run `ship connect antigravity --project DIR` again in opted-in repositories to get the new Reviewer instructions.

## Not yet proven

- Agent behaviour in the Antigravity App. Rerun prompts 1 to 3 from `docs/history/m25-test-prompts.md`. The targets are: Build at 15 calls or fewer; due dates reaching a Reviewer verdict, or one retry followed by a named cause; Debug at 15 calls or fewer with no rejected report while you edit a file under `notes/`.
- Whether an agent's `mcpServers` entry accepts `env` (an App probe). It would let the Reviewer's server use the Lead's PATH and SHIP_HOME.
