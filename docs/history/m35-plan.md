# SHIP 0.3.5 plan: talk once, plan once, then a crew builds

Written 18 December 2026, after the owner's first real spec run of 0.3.4 (Gym Widget, `ship-bench`, Flutter, 3 parts, all VERIFIED). Branch `m35`, from `m34`. Plan only: nothing is built yet.

## The owner's asks, in their words

1. "The builder builds the project aka parallel work (toggleable, default is on)."
2. "The builder have skills or similar custom skill like ponytail … for it to write better code."
3. "Take in the spec file, brainstorm, ask questions, then build a spec file and plan file, then it runs up agents/builders to build the project."
4. "The spec and plan file would be used as context for the builder" (my call).

Plus two bugs they hit: the parts ran one after another without them typing `/ship continue`, and `ship commit` refused P1 and P2.

## What actually happened in the run (checked in the code on m34)

| What they saw | Why (file:line on m34) |
|---|---|
| No real brainstorming. Two questions (platform, scope), then straight to code | Intake only asks about markers and gaps the Lead spots (`spec34.go:576`). There is no design step, no design file, no plan file. Handoffs say "No written plan" because a solo Build never records one; only Design mode asks for `kind=plan` (`handoff.go:184`). |
| Every part was told "Skills for this step: brainstorming", then told "the spec is the design, ask only about OPEN questions" | `skillsFor` gives Build items brainstorming whenever they have no criteria yet and ignores spec parts (`briefing27.go:100-115`). The intake answers live on the intake item, so the part never sees them (`:165`). The two instructions contradict. |
| No Builders ran | The crew is opt-in. The Lead has to invent `tasks=[…]` itself; the criteria **Next:** never mentions tasks (`handoff.go:81-91`). The only nudge is one line, "Crew: available for …" (`plan.go:513`). P2 (4 independent widget screens, 9 files) qualified and still went solo. |
| No coding skills | 0.3.2 **is** in the build (m31 → m32 → m33 → m34), but the brief is off unless the charter says `"brief": "on"` (`policy.go:51-58`), and it only reaches a Builder packet or a solo criteria result. Builders' role file has `skills: []`. Note: the value is the string `"on"`; `"brief": true` makes every SHIP call fail with "charter.json is not valid JSON". |
| Parts chained in one conversation | Nothing stops between parts; "new conversation keeps context small" is only a hint (`spec34.go:319`). The finish result also prints the full handoff, whose §9 says "Nothing: start a new item" right under "Next part: P2" (`ops.go:1013`). |
| Heavy token use (his estimate: ~96% of the daily limit by the time P2 started) | Not measured yet. Likely mostly the Lead writing ~2,000 lines of Dart itself in one long conversation, every turn re-reading everything before it. Smaller: each part's finish prints a ~5 KB handoff; every briefing repeats the same Guard/Adapters/done-checks/skills lines. |
| `ship commit` refused P1 and P2 | The drift check compares the **whole working tree** to the item's finish snapshot (`commit31.go:107-111`). Later parts add files, so earlier parts can never commit, even after P3 is committed. P3's commit took P3's `main.dart`, which imports untracked P1/P2 files, so that commit doesn't build. |
| P3 changed P1's `main.dart` and `widget_test.dart`; only P3's own criteria reran | A part's finish reruns its own criteria. The charter has no done checks, so nothing reran P1's and P2's tests. An earlier part could have broken silently. |

Smaller things from the transcript: `flutter analyze` as `purpose=check` reports "NO_TESTS … proves nothing" (noise for a lint); the first `flutter --version` hung the Lead for a while; Q2's answer was saved as a sentence fragment.

## How /ship should feel (the user's view)

This is the yardstick for every change below.

- **One door.** You type `/ship` and what you want. You never need to know about items, modes, parts or tools.
- **Talk once, up front, while you're there.** For anything bigger than a fix, SHIP asks the questions that change what gets built, shows the plan in a few lines, and asks for one yes. "Just build it" always works.
- **Then it goes, and stays quiet.** Builders do the coding in parallel. The Lead coordinates and keeps a small context, so a long project doesn't eat the daily limit. You get one short line per finished part, and it stops only for something only you can decide.
- **Honest at the end.** What's proven, what isn't, what changed, one command to commit.
- **Survives anything.** Close the window, come back tomorrow, `/ship continue`.
- **Cheap when small.** A one-line fix never pays for brainstorming, plans or a crew.

Today's spec flow breaks the third and fourth points: the Lead does all the coding itself in one ever-growing conversation, and committing doesn't work.

## The new spec flow

```
/ship build the project from docs/spec.md
   │
   1 Intake: read the spec, look at the repo                 (Lead, read-only)
   2 Brainstorm: questions that change what gets built       (you answer, or "just build it")
   3 Design + plan written to files, shown in ~10 lines      (one yes from you)
   4 Build part by part; inside a part, Builders in waves    (no questions unless blocked)
   5 After each part: all earlier tests rerun                (regression guard)
   6 Spec done: acceptance audit + one commit command         (you run it)
```

### 1–2. Intake and brainstorming (uses Superpowers, once)

- The intake briefing loads **Superpowers `brainstorming` and `writing-plans` once, at intake only**, with a SHIP override line: the spec is the request; read it and the repo before asking; ask only what changes what gets built; give each question a recommended answer; "just build it" accepts all recommendations.
- Questions come as **one batch** (most important first, each with its pick), not one-per-turn, because the owner wants to answer and leave. A second round is allowed only if an answer opens a new question that changes the build. Hard cap: 2 rounds.
- What the brainstorm must cover, when the spec doesn't already settle it: platform and stack (and what's installed), scope tier, data and storage, what "done" means as commands (test, lint, build), and anything the spec contradicts itself on. Markers (`TBD`, `[NEEDS CLARIFICATION` …) still become questions.
- Answers are recorded on the intake item **and copied into every part** (fixes the "part can't see Q1" gap).
- Cost: the two skills are ~28 KB, paid once per spec. Parts never load brainstorming again.

### 3. Design file and plan file (engine-written)

- The Lead records the design (stack, architecture, data model, key decisions with the user's answers, non-goals) and the plan (parts → tasks) with `ship_record(kind=design)` and `kind=plan`. **The engine writes the files** from those records, so the files always match the ledger:
  - `docs/ship/<spec-name>-design.md`
  - `docs/ship/<spec-name>-plan.md`
- The plan follows writing-plans' shape, trimmed: a **Global Constraints** list (stack, versions, folder layout, naming, test and lint commands), then per part its tasks, each with **files it writes, interfaces it consumes and produces, its criteria, and depends_on**. The engine validates: no cycles, every acceptance line of the spec covered by some task's criterion, write sets of tasks in the same wave don't overlap.
- Intake also proposes the charter's **done checks** (here: `flutter analyze`, `flutter test`), shown with the plan.
- The owner sees a ~10-line summary in chat (parts, task counts, crew waves, done checks, the decisions) plus links to the two files, and says yes once. Editing: say what to change and the Lead replans; hand edits to the plan file are detected by hash and re-validated on the next start (an invalid edit is refused with the reason).

### 4. Building: the crew is the default

- **Charter `team.parallel`: `"on"` (new default) | `"off"`.** `"auto"` stays accepted and means on. Max 2 Builders at once (charter can raise to 3), as today.
- A part starts **with its tasks already loaded from the plan**, so the Lead never has to invent `tasks=[…]`. The engine computes the waves and the part's **Next:** says `ship_wave(...)`. Dependent tasks still go to Builders one wave at a time: the point is that code is written in short Builder contexts, not in the Lead's.
- The Lead coordinates, integrates, fixes integration failures and runs the finish. It writes product code itself only when parallel is off, a task is a single small file, or a Builder failed twice.
- With parallel off, the Lead builds the tasks in order itself, as in 0.3.4, but now from the plan file.
- Parts still run one at a time (parallel *parts* stay for later; crews inside a part give most of the benefit).

### 4b. What a Builder gets (asks 2 and 4)

Each Builder packet, in this order, all size-tested:

1. Its task from the plan: goal, files, interfaces consumed and produced, criteria, test command.
2. The plan's **Global Constraints** (short, the same for every task).
3. The design file's sections the task names, as line ranges to read (not the whole file), plus the spec lines its criteria quote.
4. **The builder brief, now on by default** (charter `"brief": "on" | "off"`, absent = on). Ponytail ladder, never-cut list, surgical changes, test anti-patterns; 1,463 bytes.
5. A **UI brief** only when the task writes UI files (charter `ui` globs or Flutter/React/HTML view files): ~1.2 KB condensed from taste-skill and web-design-guidelines (spacing scale, states: empty/loading/error, touch targets, contrast, no placeholder lorem). Not the 31 KB skill.

Why not install Ponytail or full skill packs into Builders: the independent benchmarks still say long skills raise tokens 70–90% and can lower pass rates; short, specific rules and project conventions are what help. The owner decided he wants skills active, so the brief is **on by default** and the A/B on ship-bench becomes a measurement, not a gate. If the numbers come back bad, the owner can flip it off in one line.

### 5. Regression guard between parts

At each part's finish, the engine also reruns the criteria of every earlier verified part of the same spec (or the done checks, if set, which cover them). A part can't finish VERIFIED if it broke an earlier part. This would have caught it if P3's `main.dart` change had broken P1.

### 6. Spec done, and committing

- After the last part: **SPEC VERIFIED** (or what's missing): every spec acceptance line mapped to its proof, the done checks green on the final tree, one short summary.
- **`ship commit` fix:** drift is checked on the item's **own files** only. Files that belong to later verified items of the same spec don't count. The commit is built from the item's **finish tree** with a temporary index (`git read-tree` / `commit-tree` / `update-ref`), so P1 commits P1's version of `main.dart` even though P3 changed it later, and the owner's working tree and other changes are never touched. Afterwards the committed paths in the real index are reset to the new HEAD so `git status` stays clean.
- **`ship commit --spec docs/spec.md`**: commits every verified, uncommitted part in order, one commit per part with its drafted message. This is what the end report suggests, as one command. Refuses (and names the files) only if something outside the spec's items changed a part's files.
- Still never automatic: the owner runs it (his 17 Dec decision).

### Between parts: keep going or stop

**Decided 18 December (owner): keep going.** SHIP builds to the end without stopping, now that Builders do the coding and the Lead's context stays small; one line per finished part; stop only for a blocking question, a part that fails twice, or a budget limit. Default `spec.pause_between_parts: false`; set it to `true` to stop after each part. Either way the finish text stops contradicting itself: a part's finish shows a short "Spec progress / next part" block instead of the full handoff.

## Token and noise fixes

- Part finish prints a 3-line resume pointer, not the ~5 KB handoff (the full handoff stays in `ship status` and the CLI).
- Briefing lines that don't change within a conversation (Guard, Adapters, review off, done checks) print in full on the first item, then only when they change.
- `purpose=check` with zero tests and exit 0 says "check passed (no tests in this command)", not "proves nothing".
- Explore runs return after `wait_s` (default 30 s) with a running handle instead of holding the turn, so a slow first `flutter --version` can't stall the Lead. Verify first whether 0.3.3 already does this.
- `ship stats --spec docs/spec.md`: runs, Builder starts, lines added, minutes per part, so we can compare with this run.

## Not in 0.3.5

Parallel parts; installing third-party skill packs; a Builder search tool; auto-commit; the Reviewer (stays off by default, as decided).

## Work order (Sonnet subagents for coding, as before)

1. Skills: no brainstorming on spec parts; brainstorming + writing-plans once at intake; decisions copied into parts. Fix the finish-text contradiction and the short resume pointer.
2. `kind=design` and the plan with tasks per part; engine writes the two files; coverage and overlap validation; hash-checked hand edits; done checks proposed at intake.
3. Parts start with tasks from the plan; `team.parallel` default on; Lead **Next:** goes to `ship_wave`.
4. Builder packet: plan task, global constraints, design ranges, brief on by default, UI brief.
5. Regression rerun of earlier parts at part finish; SPEC VERIFIED audit.
6. `ship commit` per-item file drift + finish-tree commits; `ship commit --spec`.
7. Noise and token trims; `ship stats --spec`.
8. Keep going between parts by default; charter `spec.pause_between_parts: true` makes it stop after each part.
9. Skill text: spec flow in two lines, under the 7,577-byte cap. `Version = "0.3.5"`.

## Checks before it counts as built

- Unit and race tests; schema budget; skill cap; brief and UI brief size tests.
- `e2e-spec.py` extended: intake with a question round, design + plan files written and matching the ledger, a part built by a crew of 2 in 2 waves, a later part that breaks an earlier part's test is refused, `ship commit --spec` making 3 buildable commits in order on a chained 3-part spec while an unrelated edit stays untouched.
- `compat-check.py`: 0.3.4 reads a 0.3.5 project (design/plan events ignored, parts resume as build items); charter `"brief": true` gets a clear error that says to use `"on"`.
- Owner re-test: the same Gym Widget spec from a clean `ship-bench` (`git clean` back to just `docs/spec.md`), compared with this run (P1 13 runs, P2 20, P3 15; their quota estimate; Builder starts; whether the final tree builds).
