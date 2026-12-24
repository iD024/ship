# M3.4 status (engine 0.3.4)

Branch `m34`, from the 0.3.3 commit on `m33`. Built on 17 December 2026. Design in the [plan](m34-plan.md). Nothing here is installed, tagged or pushed.

## What changed

| Part | What it does |
|---|---|
| Spec intake | `ship_start(project, spec=PATH)` makes a read-only **intake** item (mode answer). The engine returns an outline of the `.md` file (numbered sections with line ranges and sizes) and every open marker (`[NEEDS CLARIFICATION`, `TBD`, `TODO`, `???`, `(?)`) with its line, not the text. The Lead reads the spec once, then records parts, shared context sections and questions with `ship_record(kind=spec)`. |
| Plan checks | `ship_finish` on the intake is refused until there is at least one part, every section and dependency exists, there is no cycle, global sections stay under 25% of a long spec, and every marker line is covered by a question. It ends **SPEC PLANNED** with the part table and the open questions. |
| Parts | After intake, `ship_start(project, spec=PATH)` starts the next ready part as an ordinary Build item (the part's risk, reason "spec part P3"). Its briefing has the goal, the acceptance lines verbatim and the line ranges to read for its own and the shared sections. Criteria, RED/GREEN, crews and finish are unchanged. A finished part's result repeats its acceptance lines and names the next part. |
| Questions | A question with `assume` is decided by the Lead's stated default. One without blocks the parts it lists: criteria are refused until `ship_record(kind=decision, source=user_chat, ref=Qn, text=…)`. `part=P3` starts a blocked part so the question can be asked and answered on it. |
| Resume and status | `ship_start(continue=true)` resumes an open item, else starts the next ready part of the newest planned spec, in any session. `ship_status(project)` and `ship spec PATH` show progress ("spec docs/x.md: 4/9 parts done; next P5; P7 waits on Q2"). |
| Drift and replan | The briefing of a part says which of its sections changed or were removed since intake; a done part is never reopened. `replan=true` opens a new intake that shows the previous plan with statuses; part ids that stay keep their done items. |

A code review of the first build found seven edge cases, all fixed with regression tests (`m34_fix_test.go`): `continue` no longer sticks on a part waiting for review, a cancelled part says how to restart it (`part=Pn`), a UTF-8 BOM and an unclosed code fence no longer hide headings, answers survive a replan when the question is unchanged, a half-written intake is replaced, and a lowercase `ref=q1` counts.

Parts run one at a time. Details and limits (40 parts, 512 KB spec, `.md` inside the project) are in the plan.

## Compatibility

Only new event kinds (`spec_source`, `spec`) and optional start fields (`spec`, `spec_role`, `part`, `spec_intake`). A 0.3.3 binary reads these projects: the intake is an ANSWERED answer item and a part is a plain build item, which 0.3.3 can resume and finish. A 0.3.3 server ignores `spec`, `part` and `replan` on `ship_start` (it then demands a `request`, or starts a plain item if one is given) and refuses `ship_record(kind=spec)`. `compat-check.py` section 8 asserts all of this.

## Local checks

Development checks, not a SHIP verdict.

| Check | Result |
|---|---|
| `go vet ./...`, `go test -count=1 ./...` | pass (new tests in `internal/spec`, `internal/engine/m34_spec_test.go`, `internal/mcp/m34_test.go`) |
| `go test -race -count=1 ./...` | pass |
| `go build -o bin/ship ./cmd/ship` | `ship 0.3.4` |
| `python3 scripts/e2e-spec.py bin/ship` | 42 of 42 pass: intake, a refused finish, SPEC PLANNED, P1 VERIFIED, P2 in a new session via `continue`, P3 blocked on Q1 then unblocked by a recorded answer, drift note, 3/3 in status and `ship spec` |
| `python3 scripts/e2e-crew.py bin/ship` | 47 of 47 pass |
| `python3 scripts/compat-check.py ship-0.3.3 bin/ship` | 75 of 75 pass (new section 8) |
| `bash scripts/smoke-install.sh DIST v0.3.4` | pass on locally built linux tarballs (built as release.yml does) |

## Limitations

- Parts run one at a time; there are no parallel parts yet. Inside a part a crew still builds when 2+ tasks write 4+ files.
- The e2e uses a scripted Lead. Whether a real model splits a big spec into sensible parts is what the [test prompts](m34-test-prompts.md) measure.
- Drift compares sections by heading path. Renaming a heading shows as removed plus nothing new; use `replan=true`.
- Markers inside code fences are ignored. A spec of over 512 KB is refused: split it.
- The skill gained one line (spec); its size cap still holds.

## Owner steps

Install: `cd ~/Projects/ship-m34 && go build -o bin/ship ./cmd/ship && ./bin/ship version` (expect `ship 0.3.4`), then `./bin/ship connect antigravity` and, per repository, `ship connect antigravity --project DIR`. Then run the [test prompts](m34-test-prompts.md). Rollback: the pinned 0.3.3, 0.3.2 or 0.3.1 binary's `connect antigravity`, then `--project DIR`; open part items resume there as plain build items.
