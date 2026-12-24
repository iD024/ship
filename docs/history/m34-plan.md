# SHIP 0.3.4 plan: build a project from a spec file

Written 17 December 2026. Branch `m34`, from 0.3.3 (`m33`). Owner's goal: "I feed SHIP an .md file with the project's build requirements and all the details; the ship skill reads it and builds the project from it." The first real test is one of the owner's major projects.

## Recommendation in one paragraph

Add a **spec** layer above items. `ship_start(project, spec=<path>)` makes a short **intake** item: the engine reads the file, hashes it and returns an outline (numbered sections with line ranges, sizes and the open-question markers it found), not the whole text. The Lead reads the spec once, splits it into **parts** (each a self-contained deliverable with its sections, acceptance lines, dependencies and risk), lists the questions, and finishes intake. From then on every part is an ordinary Build item with the criteria, RED/GREEN, crew waves and review SHIP already has. The engine picks the next ready part, gives the Lead only that part's sections to read, gates parts on unanswered questions, and notices when the spec file changes. Resuming in a later session is `ship_start(project, continue=true)`, as today.

## What others do, and what we take

| Tool | How the spec becomes work | Take | Leave |
|---|---|---|---|
| github/spec-kit | spec, plan, tasks.md; `[NEEDS CLARIFICATION]` markers; `[P]` parallel hints; `/analyze` cross-checks | The markers, and a deterministic coverage check | Generated prose (the most common complaint: more markdown to review than code) |
| Kiro specs | requirements.md (EARS "WHEN … THE SYSTEM SHALL …"), design.md, tasks.md; tasks cite requirement ids; "run all" groups tasks into waves | Parts cite spec sections; waves come from dependencies | 16 criteria for a small fix: ceremony |
| BMAD | PRD → architecture → epics → story files; the Dev agent loads only the current story | Per-part context: read only the part's sections plus a few global ones | Persona chain and per-stage approvals |
| Superpowers writing-plans / subagent-driven | Bite-sized tasks with files and interfaces; a ledger (`progress.md`) + git is the resume state; one implementer at a time | A ledger the engine owns; resume trusts the ledger over memory | Sequential-only, many review rounds per task |
| Task Master `parse-prd` | PRD → tasks.json with dependencies and status; `next` returns the next unblocked task | `next ready part` computed by the engine | Over-splitting; tasks drifting from the PRD |

The gap in all of them: acceptance stays prose and progress is self-reported. SHIP already has engine-run checks, so the new part is only the layer that turns one document into a sequence of items.

## How a spec maps into SHIP

```
spec.md ──intake item──► parts P1..Pn (ledger in the intake item's log)
                          │  each part = one Build item, started by the engine
                          ▼
                part item: criteria (+ tasks → crew waves) → RED → GREEN → finish
```

- **Spec → parts.** A part is what one item can finish and prove in one or two sessions: one feature, one service, one screen group. Hard limit 40 parts; a part with more than 6 tasks is two parts. Each part: `{id: "P1", title, goal, sections: ["S3","S4"], accept: [lines quoted from the spec], depends_on: [], risk}`. The spec's own acceptance lines travel with the part, so the part's criteria are written against the spec's words, not a summary.
- **Global sections.** Intake also records `context: ["S1","S2"]`: the sections every part must see (stack, conventions, non-functional requirements). Kept short; the engine refuses more than 25% of the spec as global.
- **Parts → criteria and waves.** Unchanged: inside a part the Lead writes criteria and tasks as today, and a crew builds when 2+ tasks write 4+ files. Parts themselves run one at a time (one Lead). Running independent parts in parallel is a later release, after 0.3.3's crew numbers are in.
- **Dependencies.** `depends_on` between parts; the engine refuses cycles and unknown ids. A part is ready when every dependency is verified, checked or reviewed. A dependency that is only ready for review lets dependents start, with a warning in the briefing. A cancelled or blocked dependency stops its dependents and the result names it.

## How much goes into context

- **Intake:** the engine returns the outline (about 1 line per heading) plus the marker lines. A spec up to 40 KB is read whole, once, in ranges of 150 lines. Bigger: the Lead reads sections in outline order and writes parts as it goes.
- **A part session:** the briefing gives the part's goal, its acceptance lines verbatim, and line ranges for its own and the global sections. The Lead reads only those ranges. The intake reasoning and other parts' text are never re-read. This is BMAD's "current story only" idea, made by the engine instead of by sharding files.
- **The /ship skill grows by one line.** All intake instructions live in the engine's results, so only a session that uses a spec pays for them.

## An ambiguous spec

- The engine scans for `[NEEDS CLARIFICATION`, `TBD`, `TODO`, `???` and `(?)` outside code blocks and reports each with its line.
- At intake the Lead must account for every marker, plus anything else it finds vague, as a question: `{id: "Q1", text, line?, assume?, blocks: ["P3"]}`. A question with `assume` is decided by the Lead's stated default (spec-kit's "don't guess" is too strict for "just build it"). A question without `assume` must be asked.
- **One ask, at intake.** The Lead shows the part table and the open questions in chat, once, and ends its turn, like Design. Answers are recorded as `ship_record(kind=decision, source=user_chat, ref=Q1)`. If the owner says "just build it", the Lead assumes and goes on.
- An open question blocks only the parts it lists: the engine refuses criteria on a blocked part until a `user_chat` decision with that `ref` exists, and `continue` skips to the next unblocked part.

## Resuming across sessions

- The ledger is the intake item's event log (spec path, hash, section hashes, parts, questions) plus each part item's own log. Part status is projected, never stored: a part is done when its item is terminal and good.
- `ship_start(project, continue=true)`: an open item resumes first, as today. With none open and a spec with ready parts, the engine starts the next ready part itself (mode build, the part's risk, reason "spec part P4"). `ship_start(project, spec=<path>)` does the same for a named spec.
- After a part finishes, **Next:** names the next part and how to start it. The owner can stop between parts; nothing is lost.
- `ship_status(project)` shows each spec's progress: "docs/spec.md: 4/9 parts done, P5 next, P7 waiting on Q2".
- **Spec drift.** Sections are hashed by heading path. When a part starts and its sections (or a global section) changed since intake, the briefing says which. A changed done part is reported, never reopened. `ship_start(project, spec=<path>, replan=true)` opens a new intake that sees the old parts and their status; part ids that stay keep their done items.

## Engine changes

1. `internal/spec`: outline parser (ATX headings, fenced code skipped), marker scan, section hashes, part and question validation, dependency order and cycle check. Pure functions, unit-tested.
2. `ship_start` gains `spec` and `replan`. Intake items use mode `answer`, so they edit nothing and an older binary sees an ANSWERED item. New event kind `spec` (parts, context, questions, outline hash); new optional start payload fields `spec`, `part`. Older binaries ignore both.
3. `ship_record(kind=spec, parts, context, questions)`; parts may arrive in several calls (upsert by id). `ship_finish` on an intake refuses while a marker is unaccounted for, a ref names an unknown section, or a dependency loops; the result is **SPEC PLANNED** with the part table and the next part.
4. Part items: briefing section "Spec part", criteria gate for open questions, the part's acceptance lines repeated in the criteria result and in `ship_finish` (an acceptance line not covered by a criterion goes in disclosures).
5. `ship_status(project)` and `ship stats` show spec progress. CLI `ship spec PATH` prints the same for the owner.
6. Schema budget: `spec` adds to `ship_start` and `ship_record`; parts and questions are loosely typed in the schema and validated by the engine, so the growth stays small. The budget file is updated on purpose.
7. Skill: one line under Classify ("A spec or requirements `.md` to build from: `ship_start(project, spec=<path>, request, risk, reason)`; follow **Next:**"), paid for by trimming elsewhere so the 7,577-byte cap holds.
8. `Version = "0.3.4"`.

## Checks before it counts as built

- Unit: outline (nested headings, code fences, setext ignored, CRLF), markers, part validation (unknown section, cycle, too many parts, too much global), next-part choice for each dependency status, question gate, drift by section, replan keeps done parts.
- MCP: `ship_start(spec=…)` on a fixture spec through stdio; refusals for a missing file, a path outside the repo, a non-`.md` file and a spec over 512 KB.
- e2e: new `scripts/e2e-spec.py`: scripted intake of a 3-part fixture spec with one blocking question, two parts built to VERIFIED (one with a crew), a resume in a new session, then a spec edit flagged as drift.
- Compat: `scripts/compat-check.py` gains a section: a 0.3.3 binary reads a project with an intake item and part items (no crash, intake shows ANSWERED, parts resume as plain build items); a 0.3.4 binary reads 0.3.3 projects unchanged.
- `go vet`, `go test ./...`, `go test -race ./...`, schema budget, skill size, smoke-install. Not tagged, not pushed, not installed.
- Owner test prompts in `docs/history/m34-test-prompts.md`: a small fixture spec first, then the owner's major project.

## Open choices (defaults taken; owner can change them)

1. **No approval gate on the part table** unless the spec has open questions or a part is sensitive. The owner sees the table at intake and can stop it. Default chosen because the owner asked SHIP to "start building".
2. **Parts run one at a time.** Parallel parts wait for the 0.3.3 crew numbers.
3. **After a part, the Lead continues to the next part in the same conversation** unless the owner said otherwise; the briefing suggests a fresh session every 3 parts to keep context small.
