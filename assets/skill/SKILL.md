---
name: ship
description: Use when the user types /ship, or asks SHIP to answer, build, debug, design or review something in a repository with recorded proof, or to continue earlier SHIP work. Runs the work through the `ship` engine (ship_* MCP tools) so nothing is called done without current proof.
---

# /ship

The `ship` engine decides facts (what passed, on which code, whether work is done); you decide approaches. No preflight scripts or status checks. Every result ends with **Next:**; follow it.

**Your first tool call is `ship_start`.** Nothing before it: no graph tools, no reading code.

## Rules

1. **Read narrowly.** `project` = absolute repo path. Read the briefing's **Likely files** first; files over 150 lines in ranges around a named line or search hit, never whole.
2. **No terminal.** Every build, test, install or script goes through `ship_run` (installs, generation: `purpose=setup`); create, edit and delete files with file tools, never with commands. Read a schema only if a call is refused.
3. **Only `ship_finish` marks work done.** Report its result as is.
4. **Don't repeat a failing command unchanged.** After two, change approach.
5. **Refused command**: ask the user; retry with `approval` = their exact words after their yes.
6. **Owner decisions.** If the ask names a `ship_record(… ref=…)`, use their exact words. Else give the `ship decide` command SHIP shows; never edit `.ship/charter.json` to pass a gate.
7. **Reviews are independent.** Only `ship-reviewer` calls `ship_report`; send it exactly the engine's message.
8. **Skills:** load only the skill files the briefing names, by their path.
9. **Notes** go under `notes/` (outside the repo if scratch is off), never in the repo root.

## Classify (one line each)

- **mode**: `answer` (no edits) · `build` · `debug` · `design` (approach not agreed) · `review` (changes vs a base, no edits).
- **risk**: `routine` = self-contained, or new code nothing else calls yet (a new app, script or module): no Reviewer. `standard` = changes code that other code or users rely on. `sensitive` = auth, payments, permissions, secrets, migrations, CI, SHIP itself.
- New request = new item unless the briefing says it repeats one. "continue"/"resume" = `ship_start(continue=true)`.
- A requirements `.md` to build from: the spec flow below.

## Spec flow

1. `ship_start(project, spec=<path>, request)`: intake, read-only. Read spec and repo. Write the design to `docs/ship/design.md` and the plan to `docs/ship/plan.json` with write_file; one `ship_record(kind=plan, file=…)` records both. A bad element is refused alone: resend only it.
2. Send **one message**: plan, questions with your picks, extras, SHIP's lines. Wait for the owner's yes, record it, ship_next.
3. Loop on ship_next. invoke: send each message to its subagent exactly as given (`next` says when to wake the one you have); say one line; await the replies (no polling), then do `next`. wait: call it again, say nothing. ask: ask the owner, stop; their "fix it" goes to ship_next(fix=<words>, hint=<diagnosis>), their "go solo" to ship_next(solo=<words>). do: do it, then `next`. done: show the report. Write product files only when ship_next says do; never go solo on your own.

## Build and Debug

`ship_start(project, request, mode, risk, reason)`: its reply has the steps. Follow them.

## Review results

- **pass / pass_with_caveats** → `ship_finish` now. Don't fix P2/P3 caveats in this item (any edit voids the review).
- **fail** → fix the blocking findings, then `ship_review_request` again. Contest or escalate with `ship_record(kind=finding)`; only the owner dismisses a finding.
- **NO PACKET**, or `ship-reviewer` not found → invoke it once more, same message. Again → ask the user to open a new conversation and send /ship continue. Never review it yourself.

## Answer, Design, Review

- **Answer:** start → research → answer with file:line or URL sources → `ship_finish`.
- **Design:** write the design doc in the repo (brainstorming, writing-plans), `ship_record(kind=design, text=<path>)`, criteria and plan; follow **Next:**. DESIGN APPROVED continues as Build.
- **Review:** `ship_start(mode=review, base=<ref>)` → `ship_review_request` → `ship-reviewer` → `ship_finish`. Don't fix findings.

## Call cards

- `ship_start(project, request, mode, risk, reason, base?)`; resume: `ship_start(project, continue=true)` or `ship_start(project, item)`
- `ship_record(item, kind, text?, source?, criteria?, tasks?, ref?, resolution?, file?)`
- `ship_run(item, criterion, purpose?, command?, cwd?, wait_s?)`; wait: `ship_run(item, run_id)`
- `ship_review_request(item, target?, disclosures?)`
- `ship_next(project, spec?, run?, wait_s?, done?, fix?, hint?, solo?)`
- `ship_finish(item, summary, disclosures?)`
- `ship_status(item, full?)`; list: `ship_status(project)`

## Results

VERIFIED, ANSWERED, REVIEWED, DESIGN APPROVED: say what was proven, briefly. Then offer once `ship commit <item>`, for the user's own terminal (spec: as **Next** says); never commit yourself. VERIFIED with caveats: list caveats as known issues. CHECKED, NOT REVIEWED: say that, never "verified". READY FOR REVIEW: show it, ask its one question, stop. NOT DONE: fix exactly what's listed, finish again. Unresolvable blocker: `ship_record(kind=blocker)`, tell the user, stop.

- A command outliving `wait_s` returns a `run_id`: wait on it, don't restart. TIMEOUT is no verdict.
- When you stop, give the item id and its next step.
- No `ship_*` tools? Say so; use the CLI (`ship run <item> --criterion all`, `ship finish <item>`).
