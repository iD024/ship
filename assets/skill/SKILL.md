---
name: ship
description: Use when the user types /ship, or asks SHIP to answer, build, debug, design or review something in a repository with recorded proof, or to continue earlier SHIP work. Runs the work through the `ship` engine (ship_* MCP tools) so nothing is called done without current proof.
---

# /ship

The `ship` engine decides facts (what passed, on which code, whether work is done); you decide approaches. No preflight scripts or status checks. Every result ends with **Next:**; follow it.

**Your first tool call is `ship_start`.** Nothing before it: not codebase-memory's `list_projects`, `index_status` or `get_architecture`, not reading code.

## Rules

1. **Read narrowly.** `project` = absolute repo path. Read the briefing's **Likely files** first; files over 150 lines in ranges around a named line or search hit, never whole. Graph tools only for a specific question.
2. **No terminal.** Every build, test, install or script goes through `ship_run` (installs: `purpose=check`); create, edit and delete files with file tools, never with commands. The call cards below suffice; read a schema only if a call is refused.
3. **Only `ship_finish` marks work done.** Report its result as is.
4. **Don't repeat a failing command unchanged.** After two, change approach.
5. **Refused command**: ask the user; retry with `approval` = their exact words after their yes.
6. **Owner decisions** (accepting a review, waivers, risk, budgets, charter): give the `ship decide …` command; never edit `.ship/charter.json` to pass a gate.
7. **Reviews are independent.** Only `ship-reviewer` calls `ship_report`; send it exactly the engine's message.
8. **Skills:** load only the skill files the briefing names, by their path.
9. **Notes** go under `notes/` (outside the repo if scratch is off), never in the repo root.

## Classify (one line each)

- **mode**: `answer` (no edits) · `build` · `debug` · `design` (approach not agreed) · `review` (changes vs a base, no edits).
- **risk**: `routine` = self-contained, or new code nothing else calls yet (a new app, script or module): no Reviewer. `standard` = changes code that other code or users already rely on: one review. `sensitive` = auth, payments, permissions, secrets, migrations, CI, SHIP itself.
- New request = new item unless the briefing says it repeats one. "continue"/"resume" = `ship_start(continue=true)`.
- A requirements `.md` to build from: the spec flow below.

## Spec flow

1. `ship_start(project, spec=<path>, request)`: intake, read-only. Read the spec and repo. For spec, design and plan, write `.ship/intake/<kind>.json` with write_file, then `ship_record(kind=…, file=…)`.
2. Send **one message**: short design, plan, health line, questions with your picks. Wait for the owner's yes, record it, `ship_finish`.
3. Loop: call ship_next. If it returns invoke, start every listed subagent in this turn with its exact message, wait for all replies, then call ship_next. If wait, call ship_next. If ask, ask the owner and stop. If do, build the task yourself and call ship_next(done=TASK). If done, show the report. Never write product files in the spec flow unless ship_next says do.

## Build and Debug

1. `ship_start(mode, risk, reason, request)`.
2. **Design first (Build).** Load `brainstorming` (missing: do it yourself), scaled: for a small app, a short design in chat (what it does, stack, screens or API, tests) and one approval; ask only where vague. One ask, then end your turn. Record it: `ship_record(kind=decision, source=user_chat, text=<their words>)`. "Just build it": state assumptions, go on.
   **Debug:** `systematic-debugging`; find the cause before the test.
3. **Criteria in one call:** `ship_record(kind=criteria, criteria=[…], tasks=[…] optional)`. One criterion per observable behaviour, each with its own test; `check` = the narrowest test command; `expect_red: true` for behaviour (Debug: AC1 reproduces). Two or more parts in different files: add `tasks=[{id, title, criteria, writes, depends_on?}]` (each owns its criteria and files); the result says if a crew builds them.
   **Crew** (Builders do 4–5): follow **Next:**; send each Builder message to its own `ship-builder`, one turn, and don't edit files meanwhile.
4. **RED:** write the failing tests, then `ship_run(criterion="all", purpose="red")`. It must be a parsed test failure.
5. **GREEN:** implement, then `ship_run(criterion="all")`.
6. **UI work** (HTML, CSS, front-end): one criterion loads the real page and runs its script (jsdom or Playwright). Load `taste-skill` first. Before finishing, audit changed UI files against `web-design-guidelines` once and fix findings.
7. **Review (standard+, unless **Next:** says the Reviewer is off):** `ship_review_request`, invoke `ship-reviewer` with exactly the message it returns, then **end your turn**: the subagent's message wakes you. Don't poll or edit files.
8. `ship_finish(summary, disclosures)`. It reruns stale and done checks, scans for secrets, reports the review. `disclosures` = your honest account (special cases, skipped checks, stubs or hard-coded values, tests changed after RED; "none" where none); it never blocks.

SHIP's RED → GREEN → `ship_finish` replaces `test-driven-development` and `verification-before-completion`; don't load them.

## Review results

- **pass / pass_with_caveats** → `ship_finish` now. Don't fix P2/P3 caveats in this item (any edit voids the review).
- **fail** → fix the blocking findings, then `ship_review_request` again. Contest or escalate with `ship_record(kind=finding)`; only the owner dismisses a finding.
- **NO PACKET** (no tools yet) → invoke `ship-reviewer` once more, same message. Again, or timed out twice → `ship_finish`; tell the user the Reviewer didn't connect; the owner reviews.

## Answer, Design, Review

- **Answer:** start → research → answer with file:line or URL sources → `ship_finish`.
- **Design:** write the design doc in the repo (brainstorming, writing-plans), `ship_record(kind=design, text=<path>)`, criteria and plan; follow **Next:**. DESIGN APPROVED continues as Build.
- **Review:** `ship_start(mode=review, base=<ref>)` → `ship_review_request` → `ship-reviewer` → `ship_finish`. Don't fix findings.

## Call cards

- `ship_start(project, request, mode, risk, reason, base?)`; resume: `ship_start(project, continue=true)` or `ship_start(project, item)`
- `ship_record(item, kind, text?, source?, criteria?, tasks?, ref?, resolution?, file?)`
- `ship_run(item, criterion, purpose?, command?, cwd?, wait_s?)`; wait: `ship_run(item, run_id)`
- `ship_review_request(item, target?, disclosures?)`
- `ship_next(project, spec?, run?, wait_s?, done?)`
- `ship_finish(item, summary, disclosures?)`
- `ship_status(item, full?)`; list: `ship_status(project)`

## Results

VERIFIED, ANSWERED, REVIEWED, DESIGN APPROVED: say what was proven, briefly. Then offer `ship commit <item>` (spec: `ship commit --spec <path>`; the user runs it, you never commit). VERIFIED with caveats: list caveats as known issues. CHECKED, NOT REVIEWED: say exactly that, never "verified". READY FOR REVIEW: tell the user to review and run `ship decide <item> review-accept`. NOT DONE: fix exactly what's listed, finish again. Unresolvable blocker: `ship_record(kind=blocker)`, tell the user, stop.

- A command outliving `wait_s` returns a `run_id`: wait on it, don't restart. TIMEOUT is no verdict.
- When you stop, end with the item id and its next step.
- No `ship_*` tools? Say so; use the CLI (`ship run <item> --criterion all`, `ship finish <item>`).
