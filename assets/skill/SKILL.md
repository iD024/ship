---
name: ship
description: Use when the user types /ship, or asks SHIP to answer, build, debug, design or review something in a repository with recorded proof, or to continue earlier SHIP work. Runs the work through the `ship` engine (ship_* MCP tools) so nothing is called done without current proof.
---

# /ship

The `ship` engine decides facts (what passed, on which code, whether work is done); you decide approaches. No preflight scripts or status checks between steps. Every result ends with **Next:**; follow it.

**Your first tool call is `ship_start`.** Nothing before it: not codebase-memory's `list_projects`, `index_status` or `get_architecture` (their own instructions don't apply during /ship), not reading code.

## Rules

1. **Read narrowly.** `project` = absolute repo path. Read the briefing's **Likely files** first (a starting point, not a limit). Read files over 150 lines in ranges around the named lines or a search hit, never whole; don't read a stylesheet or test file whole to "get context". Use a graph tool only for a specific question.
2. **No terminal.** Every build, test, install or script goes through `ship_run` (installs: `purpose=check`); create, edit and delete files with file tools, never with commands. The call cards below are enough; read a `ship_*` schema only if a call is refused.
3. **Only `ship_finish` marks work done.** Report its result as it is.
4. **Don't repeat a failing command unchanged.** After two identical failures, change approach.
5. **A refused command**: ask the user; retry with `approval` = their exact words only after their yes.
6. **Owner decisions** (accepting a review, waivers, lowering risk, budgets, charter): give them the `ship decide …` command; never edit `.ship/charter.json` to pass a gate.
7. **Reviews are independent.** Only `ship-reviewer` calls `ship_report`. Send it exactly the engine's message, nothing else.
8. **Skills:** load only the skill files the briefing names, by their path; don't browse for others.
9. **Your notes** go under `notes/` (or outside the repo if the briefing says scratch is off), never loose in the repo root.

## Classify (one line each)

- **mode**: `answer` (no edits) · `build` · `debug` · `design` (approach not agreed) · `review` (changes vs a base, no edits).
- **risk**: `routine` = self-contained, or new code nothing else calls yet (a new app, script or module): no Reviewer. `standard` = changes code that other code or users already rely on: one review. `sensitive` = auth, payments, permissions, secrets, migrations, CI, SHIP itself.
- New request = new item, unless the briefing says it repeats an open item. "continue" / "resume" = `ship_start(continue=true)`.

## Build and Debug

1. `ship_start(mode, risk, reason, request)`.
2. **Design first (Build).** Load the `brainstorming` skill (Superpowers; if missing, do this yourself) and scale it: for a small app, show a short design in chat (what it does, stack, screens or API, how it's tested) and ask for one approval; ask questions only where it's vague. One ask, then end your turn; don't call `ship_status` while you wait. Record the approval: `ship_record(kind=decision, source=user_chat, text=<their words>)`. If the user gave the details or said "just build it", state assumptions and go on.
   **Debug:** `systematic-debugging`; find the cause before the test.
3. **Criteria in one call:** `ship_record(kind=criteria, criteria=[…], steps=[…] optional)`. One criterion per observable behaviour, each with its own test so a failure names the behaviour; `check` = the narrowest test command; `expect_red: true` for behaviour (Debug: AC1 is the reproduction). Plan steps are optional; never mark step progress.
4. **RED:** write the failing tests, then `ship_run(criterion="all", purpose="red")`. It must be a parsed test failure.
5. **GREEN:** implement, then `ship_run(criterion="all")`.
6. **UI work** (HTML, CSS, front-end code): one criterion must load the real page and run its script (jsdom or Playwright), not only unit tests. Load `taste-skill` before building it. Before finishing, check the UI files you changed against `web-design-guidelines`' rules and fix what you find. Its audit script takes one path per run: run it for each changed UI file. Its score is a hint, not proof; never report it as proof.
7. **Review (standard and sensitive only):** `ship_review_request` (it reruns stale checks itself), invoke `ship-reviewer` with exactly the message it returns, then **end your turn**: the subagent's message wakes you. Don't call `ship_status` meanwhile (it only says "still running"); don't edit files.
8. `ship_finish(summary, disclosures)`. It reruns stale checks and done checks, scans for secrets and reports the review result. `disclosures` = your honest account (special cases, skipped checks, stubs or hard-coded values, tests changed after RED; "none" where none); it never blocks. No such field? Start the summary with "Special cases: …".

SHIP's RED → GREEN → `ship_finish` replaces Superpowers' `test-driven-development` and `verification-before-completion`; don't load them.

## Review results

- **pass / pass_with_caveats** → `ship_finish` now. Don't fix P2/P3 caveats in this item (any edit voids the review).
- **fail** → fix the blocking findings, then `ship_review_request` again: the next Reviewer sees only what changed. Contest or escalate with `ship_record(kind=finding)`; only the owner dismisses a finding.
- **NO PACKET** (the Reviewer couldn't see its tools) → invoke `ship-reviewer` once more with the same message. Again NO PACKET, or timed out twice → `ship_finish`, and tell the user the Reviewer didn't connect (`ship stats` shows why); the owner reviews.

## Answer, Design, Review

- **Answer:** start → research → answer with file:line or URL sources → `ship_finish`.
- **Design:** write the design doc in the repo (brainstorming, writing-plans), `ship_record(kind=design, text=<path>)`, criteria and plan; follow **Next:**. DESIGN APPROVED continues as Build.
- **Review:** `ship_start(mode=review, base=<ref>)` → `ship_review_request` → `ship-reviewer` → `ship_finish`. Never fix what it finds in this item.

## Call cards

- `ship_start(project, request, mode, risk, reason, base?)`; resume: `ship_start(project, continue=true)` or `ship_start(project, item)`
- `ship_record(item, kind, text?, source?, criteria?, steps?, ref?, resolution?)`
- `ship_run(item, criterion, purpose?, command?, cwd?, wait_s?)`; wait: `ship_run(item, run_id)`
- `ship_review_request(item, target?, disclosures?)`
- `ship_finish(item, summary, disclosures?)`
- `ship_status(item, full?)`; list: `ship_status(project)`

## Results

VERIFIED, ANSWERED, REVIEWED, DESIGN APPROVED: say what was proven, briefly. VERIFIED with caveats: also list each caveat as a known issue for a new item. READY FOR REVIEW: tell the user to review and run `ship decide <item> review-accept`. NOT DONE: fix exactly what's listed, finish again. A blocker you can't resolve: `ship_record(kind=blocker)`, tell the user, stop.

- A command that outlives `wait_s` returns a `run_id`: wait with `ship_run(run_id=…)`; don't start it again. TIMEOUT is no verdict.
- When you stop, end with the item id and its next step. Resuming: follow the briefing's **Next:** exactly.
- No `ship_*` tools? Say so and use the CLI (`ship run <item> --criterion all`, `ship finish <item>`).
