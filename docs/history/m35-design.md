# SHIP 0.3.5 design as built (companion to docs/history/m35-plan.md)

Implementation decisions taken while building the plan. The plan says *what*; this says
*how*, so every part of the build agrees. Compatibility rule for all of it: 0.3.4 must
still read every 0.3.5 log (new event types are ignored by `Project`; new JSON fields are
`omitempty`), and 0.3.5 must read 0.3.4 logs and charters unchanged.

## A. Intake: brainstorm, design, plan with tasks (plan items 1–2)

**Data model (`internal/spec`).** Additive fields, all `omitempty`:

- `Plan.Constraints []string` – the Global Constraints (stack, versions, layout, naming,
  test and lint commands). At most 20 lines of 1–200 chars.
- `Plan.DoneChecks []DoneCheck` – `{name, command, cwd?}` proposed for the charter.
- `Part.Tasks []Task` with `Task{ID "T1", Title (1-80), Writes []string (>=1),
  Consumes []string, Produces []string, Criteria []TaskCriterion (>=1), DependsOn []string
  (task ids in the same part), Design []string (design section titles)}`.
- `TaskCriterion{ID, Expect, Check, Cwd, Covers []int}`. `Covers` are 1-based indexes into
  the part's `accept` lines. Criterion ids are unique within a part (`AC1`…, same regexp as
  engine criteria).

**Final validation** (`spec.Validate(final=true)` plus engine-side layout check), all
reported at once, so the intake can't finish until:

- every part has ≥1 task; task ids unique per part; depends_on names tasks of that part;
  no task cycle;
- every accept line of every part is covered by some criterion's `covers`; covers in range;
- write sets of tasks that could run in the same wave don't overlap (the engine runs the
  same `LayoutPlan` a part will run, per part, and reports its error);
- a design is recorded;
- a user decision (source=user_chat, no ref) was recorded after the latest plan/design
  change: the "one yes". "Just build it" recorded as that decision counts.

**Recording.** On an intake item:

- `ship_record(kind=design, text=<markdown>)` → event `spec_design {text, sha}`. Text is the
  design itself (stack, architecture, data model, decisions with the user's answers,
  non-goals), 1 B – 24 KiB. Its `## ` headings are the section names tasks refer to.
  (On non-intake items `kind=design` keeps its Design-mode meaning: a path.)
- `ship_record(kind=plan, …)` on an intake is the same handler as `kind=spec` (both accept
  `parts` with `tasks`, `context`, `questions`, `constraints`, `done_checks`).

**Files.** When the intake finishes (SPEC PLANNED) the engine writes
`docs/ship/<spec-base>-design.md` (the design text, with a one-line generated header) and
`docs/ship/<spec-base>-plan.md` (Global Constraints, done checks, parts → tasks with files,
interfaces, criteria, depends_on, and at the end a fenced ```json block holding the
machine-readable `{constraints, done_checks, parts}`). `<spec-base>` is the spec file name
without `.md`. It records `spec_files {design: {path, sha}, plan: {path, sha}}` on the intake.
Files are written with the project's normal permissions; existing files are overwritten.

**Hand edits.** On the next `ship_start(spec=…)` (part start or continue), if the plan
file's sha differs from `spec_files.plan.sha`: parse the json block; if it is missing or
invalid (same final validation) the start is refused, naming the problems and saying to
fix the file or `git checkout` it; if it changes a part that already has an item, refused
("replan instead"); otherwise the engine appends a new `spec` event (merged plan) and a new
`spec_files` (new sha) to the planned intake and continues. A missing file is not an edit
(it is rewritten from the ledger).

**Briefing.** The intake briefing names Superpowers `brainstorming` and `writing-plans`
(once, at intake only) plus this override line:
`SHIP override: the spec is the request. Read it and the repo before asking. Ask only what changes what gets built, all at once (most important first), each with your recommended answer; "just build it" accepts them all. At most 2 rounds.`
Spec parts never get brainstorming. `intakeNext` walks: read spec → record parts/tasks
(and questions) → ask the batch, end turn → record answers → record design → show the
~10-line summary + ask for one yes, end turn → record the yes → `ship_finish`.

**Decisions reach parts.** A part's "Spec part" block lists every question of the plan
that is answered or assumed (not only the ones that block it), clipped, plus the design
and plan file paths.

## B. Parts start with tasks; crew by default (plan items 3, 8)

- Charter `team.parallel`: `"on"` (default when absent) | `"off"`; `"auto"` accepted, means on.
- When a part item is created and its plan part has tasks and no open question blocks it,
  the engine records, in the new item, the criteria (from every task's criteria,
  `expect_red: true`) and the task plan (engine `Task{ID, Title, Criteria: ids, Writes,
  DependsOn, Consumes, Produces, Design}` through the normal `layoutTasks`/`recordTasks`).
  If a question blocks it, the same load happens on the first start/resume after the
  answer. The Lead's Next then comes from `crewNext` (`ship_wave(item=…)`), or the solo
  order when the crew doesn't qualify (and then the start text carries the builder brief).
- Keep going between parts: charter `spec.pause_between_parts` (bool, default false). A
  finished part's result ends with a short block: progress, the next part, and either
  "Start it now: ship_start(project, spec=…). Don't wait for the user." or, with pause on,
  "Stop here: tell the user one line; they continue with /ship continue." A part's finish
  never prints the full handoff; it prints a 3-line resume pointer (item, status, next
  action). A terminal part's NextAction is the spec's next step, never "start a new item".

## C. Builder packet (plan item 4)

Packet order: task (goal, files, consumes/produces, criteria, test command) → Global
Constraints → design ranges (`docs/ship/x-design.md:L12-30 (Data model)`, read only those)
and the spec accept lines its criteria cover → builder brief (charter `brief`, absent = on)
→ UI brief (`assets/brief/ui-brief.md`, ≤1,300 B) only when the task writes UI files
(`uiExt`, `.dart` under `lib/` whose path has screen|widget|page|view|ui, or charter `ui`
globs). Charter `"brief": true` (or any non-string) gets: `.ship/charter.json "brief" must be the string "on" or "off" (not true/false)`; same for `review`.

## D. Regression guard and SPEC VERIFIED (plan item 5)

At a part's finish, after its own criteria: if the charter has done checks they run as
today and cover earlier parts. Otherwise the engine reruns, on the current tree, the
distinct (check, cwd) of every criterion of every earlier part of the same spec whose item
is VERIFIED/CHECKED/READY_FOR_REVIEW. A failure is a Missing line:
`Earlier part P1 (it_…) AC2 fails now: `cmd` – this part broke it. Fix it, then finish again.`
After the last part: `SPEC VERIFIED` (all VERIFIED) or `SPEC CHECKED, NOT REVIEWED` (any
CHECKED) or what's missing; each accept line → part/criterion/run id; done-check results;
and the one commit command `ship commit --spec <path>`.

## E. ship commit (plan item 6)

- Own files of an item = `ChangedPaths(BaseTree, LastFinish.Tree)` minus `.ship/wt/`.
- Drift: an own file whose checkout content differs from the finish tree is drift unless a
  later (created after) VERIFIED/CHECKED item of the same spec also has it as an own file.
  Changes to other files never block. Refusal names the files.
- Base check: for each own file, HEAD's content must equal the item's base content or its
  finish content; else refuse ("commit the earlier part first" when an earlier spec part
  owns it).
- Commit from the finish tree with a temporary index (`GIT_INDEX_FILE`): `read-tree HEAD`,
  `update-index` each own file from the finish tree (or `--remove`), `write-tree`,
  `commit-tree -p HEAD`, `update-ref HEAD <new> <old>`. Then `git reset -q <new> -- <files>`
  so the real index matches. Working tree untouched; no hooks run (commit-tree), said in
  the output. Recorded through the existing `owner_commit` effect.
- Already committed: every own file at HEAD equals the finish content.
- `ship commit --spec PATH [--dry-run]`: every VERIFIED/CHECKED, uncommitted part in plan
  order, one commit each with its drafted message; stops at the first refusal and reports
  what was committed before it.

## F. Noise (plan item 7)

- `purpose=check`, verdict NO_TESTS, exit 0 → note `Check passed (no tests in this command).`
- `ship_run` with purpose=explore and no wait_s waits 30 s (others keep 45).
- Briefing lines that repeat (Guard, Adapters, review off, done checks) print in full on the
  first briefing of an MCP session, then only when their text changes (state kept per
  session under the store).
- `ship stats --spec PATH`: per part: item, status, runs, Builder starts, lines added,
  minutes; totals.

## Notes from the build

- The intake refusal lists plan problems and a missing design together; the "one yes" is
  asked for only once the plan and design are complete (a yes to an unfinished plan means
  nothing). A question without `assume` still blocks only the parts it names, as in 0.3.4.
- `ship commit` builds commits with `commit-tree`, so repository hooks don't run; the output
  says so.
- Briefing lines that repeat are deduplicated per MCP process. If one MCP process ever
  served two conversations, the second would see "(Unchanged since earlier in this
  session: …)" instead of the full lines; session state files older than 7 days are removed.
- Not measured yet: token use against the 0.3.4 run (the owner's re-test on ship-bench).

## Fixes from the first ship-bench re-test (Gym Widget spec)

- `ship_record`'s `parts`, `questions` and `done_checks` name every field, down to a part's
  tasks and their criteria. Antigravity's `call_mcp_tool` had turned each untyped object
  element into `true`, so `kind=spec` could not be recorded at all. A test walks every tool
  schema (no object without properties, no array without typed items), and another keeps
  the spec schemas equal to the engine's types. The engine also accepts elements, or the
  whole array, sent as JSON strings. `ship_record` grew from 3.6 KB to 5.2 KB per turn.
- A command run by `ship_run` gets `SHIP_SESSION`, and a `ship` CLI started inside
  `ship_run` takes that session, so `ship record` there writes as the lease holder instead
  of being refused. Nothing else can name a session. The CLI record takes `--tasks`,
  `--constraints` and `--done_checks` too.
- Untracked tool output stays out of snapshots and Builder commits: `.dart_tool/`,
  `node_modules/`, `__pycache__/` and similar always; `build/` only next to `pubspec.yaml`
  or a Gradle file, `target/` next to `Cargo.toml` or `pom.xml`. A tracked file is work
  wherever it lives. A task that may write a manifest may also write its lockfile
  (`pubspec.lock` with `pubspec.yaml`, `package-lock.json` with `package.json`, …).
- A complete spec is checked against the checkout: when files its parts wrote are gone, it
  says how many, names the commit that deleted the first, and tells the Lead not to report
  the spec as built (restore it, or replan with new part ids).
- A Builder replying NO TOOLS is Antigravity starting the subagent before its MCP server is
  connected (the server answers `initialize` at once). Unchanged: the free re-invoke and the
  `ship stats` slow-start count already handle it.

## Fixes from the second ship-bench run

- The intake records its design before it asks. The one message the user sees has a short
  proposed design and plan (and where the design and plan files will go) with the
  questions, and "just build it" answers them and is the one yes. Before, the questions came
  first with no word about the design, so the run looked like 0.3.4.
- The examples in the intake instruction and the refusal format are valid JSON. Gemini had
  copied the old shorthand (`{id:"P1",title,goal,…}`) into its arguments: 8 of 14
  `ship_record` calls arrived as `["{command:", …]` or `[true]`. Such a refusal now says
  the call's JSON was malformed, and the instruction asks for one part per call.
- An open intake with nothing planned, designed or answered, whose session is gone, is
  cancelled and replaced by a new one instead of resumed. One with a plan, or held by this
  session, is resumed as before.

## Fixes from the third ship-bench run (native Android)

- `ship_run` parses Gradle test tasks (`./gradlew test`, `:app:testDebugUnitTest`, …:
  `N tests completed, M failed`, per-test PASSED/FAILED lines, "No tests found" as an
  empty selection, Kotlin/Java compile failures as setup errors), Maven Surefire, XCTest
  and swift-testing (`xcodebuild test`, `swift test`) and `dotnet test`. The unparsed-RED
  note lists what SHIP reads and says that printing a summary line yourself doesn't count
  (the Lead had tried).
- `ship_wave` refuses to start a crew whose checks run a repository script (`./gradlew`)
  that is missing or not executable, and says to make it with `ship_run` first. Builders
  write text files only. On ship-bench the Builder's RED was "command not found" and the
  Lead went solo (`ship_wave(solo=true)`, recorded): no takeover.
- A replan while the spec's built files are gone is a fresh plan: earlier part items don't
  count for it and ids start again at P1 (the earlier notice had asked for new ids, which
  gave P4–P6).
- The regression guard reruns only parts of the current plan. A part a replan dropped (an
  older stack, deleted code) is not guarded; on ship-bench P1–P3 of the deleted Flutter
  app refused P7 for 9 missing test files.
- Why the Lead skipped Builders in P4 and P7: both parts began with setup that needs a
  command (`gradle wrapper`; `flutter create` and removing the old Android scaffold), which
  Builders can't run, and `ship_wave(solo=true)` hands the Lead the whole item. The crew's
  start line now says such setup is the Lead's, with `ship_run`, before `ship_wave`, and
  that solo takes the whole item.
