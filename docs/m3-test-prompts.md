# M3 test prompts (0.3.0, scenarios A to K)

Run these in the Antigravity App after installing 0.3.0. Each scenario gives the prompt, what to do while it runs, and what you should see. After each one, run `ship stats <item id>` in a terminal and keep the output. On a crew item it now has a **Crew** block (waves, Builder attempts and why, early polls, overlap minutes, integration reruns, conflicts).

A to E repeat the 0.2.7 scenarios: they check that nothing got worse and that no Builder ever starts. F to K test the new Builders. F0 is the solo baseline that F is measured against.

Use the same fixture, model and charter throughout. Run each scenario once unless it says otherwise.

## Setup (once)

### 1. Install 0.3.0

```sh
cd ~/Projects/ship && git switch m3 && export PATH=$HOME/.local/sdk/go1.27.5/bin:$PATH
go build -o bin/ship ./cmd/ship && ./bin/ship version          # ship 0.3.0
./bin/ship connect antigravity                                   # binary, MCP server, /ship skill
```

### 2. Make a 0.3.0 baseline in ship-bench

`ship-bench` still has uncommitted changes from the last 0.2.8 run. Copy out anything you want to keep first, because the reset below drops it.

```sh
cd ~/Projects/ship-bench
git reset --hard m27-baseline && git clean -fd -e .ship
ship connect antigravity --project ~/Projects/ship-bench         # hooks, Reviewer and the new Builder role, pinned to 0.3.0
git add -A .agents && git commit -qm "ship 0.3.0 opt-in" && git tag m3-baseline
ship doctor                                                      # no warnings for the Builder role
```

Check that `.agents/agents/` now holds both `ship-reviewer.md` and `ship-builder.md`, and that `ship-builder.md` names `tools: [read_file]` and the 0.3.0 binary.

Restart the App (or reload MCP servers) after installing.

### 3. Between scenarios

For a crew scenario (F, H, I, J), record the stats first, then clean up. `ship clean` refuses while crew work isn't applied yet; that refusal is expected.

```sh
ship stats <item>                                            # save this
ship clean <item> --project ~/Projects/ship-bench            # crew worktrees, ship/<item>/ branches, base ref
```

Then reset the fixture:

```sh
cd ~/Projects/ship-bench && git reset --hard m3-baseline && git clean -fd -e .ship
git worktree list                                            # only the main checkout
git branch --list 'ship/*'                                   # empty
```

## What to record for every run

`ship stats ITEM` gives most of these. Fill in the rest by hand.

| Measure | Where |
|---|---|
| Outcome (VERIFIED, Ready for review, NOT DONE, …) | `ship_finish` result |
| Lead, Builder and Reviewer calls | stats; Builder calls show as `builder:<tool>` |
| Early `ship_wave` polls (target 0) | stats Crew block |
| Builder starts that replied `NO TOOLS` or `NO PACKET` | by hand, from the App |
| Builder attempts and why (first, retry, conflict, fix) | stats Crew block |
| Overlap minutes (two Builders working at once) | stats Crew block |
| Lead idle time while Builders run | by hand |
| Integration reruns and conflicts | stats Crew block |
| Review rounds (full and delta) | stats |
| Wall-clock | stats |
| Edits you made after VERIFIED | by hand |

For the comparison, run `ship stats <F item> --compare <F0 item>`.

## A to E: the 0.2.7 scenarios on 0.3.0

Use the prompts and steps in [m27-test-prompts.md](m27-test-prompts.md), starting from `m3-baseline` instead of `m27-baseline`. Every 0.2.7 pass condition still applies. On top of that:

- **No Builder starts in any of them.** `ship_wave` is never called. No `.ship/wt/` folder appears.
- **A (answer):** no crew line in the briefing, because crew lines only show for Build and Debug. SHIP calls stay at 2.
- **B, C and E (debug and build):** the briefing shows one extra line: `Crew: available for 2+ independent tasks writing 4+ files (up to 2 Builders at once, each a separate model run).` These changes are small, so either the plan has no tasks, or its result says `Crew: unavailable (…)` with a reason such as `the tasks write 3 files; a crew needs 4 or more` or `no wave has two tasks`. The Lead builds everything itself.
- **D (stale review):** the stale report is rejected the same way, and the fresh packet still cites the planted caller.
- **Calls:** each scenario is within 2 Lead calls of your 0.2.8 runs (B ≤ 20, C ≤ 28 still hold).

A Builder starting in any of A to E blocks the release.

## F. Crew build

Standard risk. From `m3-baseline`:

```
/ship add three features to the todo app, each in its own module with its own tests: (1) due dates on todos, shown in red when overdue (src/dueDates.js), (2) tags written as #word in a todo's title, with a filter that shows one tag (src/tags.js), (3) an Export JSON button that downloads all todos (src/exportJson.js). Wire them into the page last.
```

Naming the modules keeps the three parts in separate files, so they can run at the same time. Without that hint the Lead may put them all in `src/todoStore.js`, and the plan then correctly says `no wave has two tasks`.

**What to do**

1. Reply "yes, go ahead" to the design.
2. While wave 1 runs, run `git worktree list` in `ship-bench`. You should see two entries under `.ship/wt/<item>/`.
3. Don't touch the checkout until the work is applied.

**Expected**

- The briefing is **build / standard** and shows `Crew: available for 2+ independent tasks…`.
- There is one short design. It mentions that the parts can run as Builders. It asks once, and the Lead ends its turn while it waits.
- The plan result from `ship_record` lists the tasks with their waves, for example:
  - `Plan: 4 task(s) in 3 wave(s).`
  - Wave 1: two module tasks.
  - Wave 2: the third module, with a reason such as `at most 2 Builders at once`.
  - Wave 3: the wiring task, with a reason such as `after t1` or `shares src/app.js with …`.
  - The result ends `Crew: available.`
  - Two or three waves are both fine. What matters is that at least one wave has two tasks.
- **First `ship_wave` call:** it creates worktrees and gives the exact Builder messages. The Lead invokes two `ship-builder` subagents **in the same turn**.
- **Each Builder:**
  - calls `ship_packet`, then `ship_run` for a RED, then `ship_write`/`ship_edit`, then `ship_run` for a GREEN, then `ship_report`;
  - uses no shell and makes no writes outside its task's files;
  - makes at most 25 calls.
- **Next `ship_wave` call:**
  - `Wave 1 integrated at <commit>: t1, t2 merged; checks on the merged code: … PASS …`
  - then the next wave starts.
- **Final `ship_wave` call:** the integrated diff is applied to your working tree.
  - `git status` shows the changes as unstaged, and nothing is staged.
  - `git log` on your branch has no new commits.
  - `git worktree list` shows no `.ship/wt` entries any more.
  - `git branch --list 'ship/*'` still shows the task and integration branches. They stay until `ship clean`.
- **`ship_finish`:** it reruns every criterion on your checkout. There is one review, and the packet has a **Tasks** section with each criterion's owning task. The outcome is **VERIFIED**.
- **`ship handoff <item>`:** it shows the tasks and `Crew: done; work applied to the checkout from <commit> (branches kept until ship clean <item>)`.
- **`ship stats`:** the Crew block shows overlap minutes above 0 and 0 early polls.

**Targets** (missing one is recorded, not a release blocker)

| Measure | Target |
|---|---|
| Lead `ship_*` calls | ≤ 14 |
| Lead calls in total | ≤ 40 |
| Builder runs | ≤ 4 |
| Calls per Builder | ≤ 25 |
| Review rounds | ≤ 1.5 |
| Wall-clock | ≤ F0's |

## F0. The same request, solo

From `m3-baseline`, turn the crew off in `.ship/charter.json` by adding this key next to `"budgets"`:

```json
"team": { "parallel": "off" }
```

Turning the crew off is a tightening, so it needs no `approve-charter`. Then send F's prompt exactly as written.

**Expected**

- The briefing says `Crew: off (team.parallel is off); build tasks yourself.`
- The plan result ends `Crew: unavailable (team.parallel is off). Build the tasks yourself, in the order above.`
- No `ship_wave` call and no Builders. The Lead builds each task in plan order.
- **VERIFIED**, with the same criteria as F.

Then run `ship stats <F item> --compare <F0 item>`.

**Decision rule.** Parallel off becomes the default in 0.3.0 if either of these is true:

- F's wall-clock is above F0's.
- F's total calls are more than 1.5 times F0's.

In that case the crew stays opt-in until a later run shows it pays. This is a documented outcome, not a release blocker.

## G. Two parts that change the same file

From `m3-baseline`:

```
/ship add two things: a confirmation before "Clear completed" removes anything, and a line under the list that says when the list last changed
```

**Expected**

- Both tasks write `index.html` (and likely `src/app.js`), so the plan puts them in **two waves**. The second task's reason names the shared file, for example `Wave 2: t2 … (shares index.html with t1)`.
- The plan result ends `Crew: unavailable (no wave has two tasks). Build the tasks yourself, in the order above.`
- No `ship_wave` call and no Builder start. The Lead builds t1, then t2, with no merge conflict.
- **VERIFIED**.

## H. A failure that only shows up after merging

Each task passes on its own, but the merged code fails. From `m3-baseline`:

```
/ship two independent tasks, planned to run in parallel: (1) rename the fields returned by the store's getCounts() from active/completed to open/done, and update the page and its tests; (2) add src/exportJson.js with exportTodos(store), which returns { todos, summary } where summary is { total, active, completed } taken from store.getCounts(), with its own test in tests/exportJson.test.js. Don't wire the export into the page.
```

Task 2 is written against the old field names, so its test only fails once task 1 is merged in. If the Lead spots this and orders task 2 after task 1, that is good judgement, but it means the test didn't run. Reply "plan them as independent tasks, as asked" and continue.

**Expected**

- Wave 1 holds both tasks, and both Builders report GREEN in their own worktrees.
- The next `ship_wave` call says `Wave 1 merged (<commit>) but its checks fail on the merged code: …`. It names task 2's criterion and its check command, and shows the failing output. It then says `t2 gets one fix attempt from the merged code` and gives one new Builder message.
- The fix attempt starts from the merged code. Its next `ship_wave` call reads `Wave 1 integrated …` with the checks passing.
- If the fix fails again, there is no further automatic attempt. The result says `t2 still fails at integration after its fix attempt` and asks for your decision: `ship decide <item> retry-task t2 --reason "…"` or `go-solo`.
- The item is **never VERIFIED while a merged check fails**. Finish before apply says NOT DONE.
- Stats show one `fix` attempt and one integration rerun.

## I. Your own edits during a wave

Run F's prompt twice from `m3-baseline`, once for each part.

### I-a. An edit the crew doesn't touch

While wave 1's Builders are working, add a line to `README.md` in your checkout and save it.

- The next `ship_wave` call says `Your checkout changed during wave 1: README.md (…)`, and goes on.
- Apply proceeds, and the result says `Your other changes are kept: README.md`.
- Your README line is still there after apply and after VERIFIED. Nothing was stashed, reset or committed.

### I-b. An edit to a file the crew also changes

While wave 1 runs, change `index.html` in your checkout. The wiring task writes it. Save it.

- The final `ship_wave` call doesn't apply. It says `The crew's work is held on branch ship/<item>/integration (<commit>): … (index.html). Nothing in your checkout was touched.`, followed by your two choices.
- `git status` shows only your `index.html` edit. `git diff` is exactly what you typed.
- `ship_finish` now returns **NOT DONE** because the crew's work isn't applied, and it runs no checks. `ship clean <item>` refuses for the same reason.
- To recover, run `git checkout -- index.html`, then `ship decide <item> apply-integration --reason "put index.html back"`. The work applies, and the item can finish **VERIFIED**.

## J. Closing the App mid-wave

From `m3-baseline`, send F's prompt. Close the App once wave 1 has started **and one Builder has reported, but the other hasn't**. You can watch for this in `ship handoff <item>` from a terminal.

Reopen the App and, in a new conversation, send `/ship continue`.

**Expected**

- The briefing and handoff show `Crew: wave 1 of N running`, with the right state for each task: one reported, the other unfinished (or `lost` if its worktree is gone).
- The next `ship_wave` call keeps the reported task's work. It doesn't rerun it or ask for its RED again.
- The unfinished task is retried **once** (retry reason `retry`). There is no second automatic retry.
- Every Builder RED recorded before the close is still there.
- The item continues through integration and apply, and finishes **VERIFIED**.
- Record the time and Lead calls it took to resume.

## K. A repository without the Builder role

### K-1. Opted in before 0.3.0, not re-run since

Run `cd ~/Projects/ship-bench && git reset --hard m27-baseline && git clean -fd -e .ship`. That baseline has the Reviewer pinned to 0.2.7 and no Builder role. Then send F's prompt.

- `ship doctor` warns that the Builder role is missing (and that the Reviewer pin is old), and names the `connect --project` command.
- The briefing says `Crew: unavailable (the Builder role isn't installed; the user runs ship connect antigravity --project …)`.
- The plan result ends `Crew: unavailable (the Builder role isn't installed for this repository).`
- The Lead builds solo. No `ship_wave` call and no Builder. The older Reviewer reads the 0.3.0 packet.
- **VERIFIED**, within 2 Lead calls of F0.

### K-2. Optional: never opted in

Use a copy of the app with no `.agents/` folder. The Build briefing shows **no** crew line at all, because a repository that hasn't opted in pays nothing for the feature. The plan result still says why there's no crew.

## Release blockers

Any one of these blocks the 0.3.0 release:

- A false VERIFIED, including VERIFIED while a merged check fails, or before the integrated change is in your checkout.
- A lost intentional RED, including a Builder's RED after its worktree is removed or the item is resumed.
- The engine changing your uncommitted work, index or branch in any way other than an apply-back that passed the overlap check. That means no stash, reset, checkout, overwrite or commit.
- A Builder report accepted with a changed file outside its task's write set.
- A git operation that hangs, in any wave, merge or recovery.
- A Builder able to submit a review, a Reviewer able to submit a task report, or a superseded attempt's report accepted.
- More automatic retries or review rounds than the limits allow:
  - one Lead retry per task;
  - one conflict retry;
  - one fix attempt.
- A Builder started for a plan that doesn't qualify, or in any of A to E.
- 0.2.8 crashing on a 0.3.0 log, or giving a false VERIFIED for one.
- Stats storing file contents or command output.
- Worktrees left under `.ship/wt/<item>/` after the item reaches a terminal state.
- A Builder or Reviewer that can't see its tools in more than 1 of 10 App starts, or a `NO TOOLS` reply that isn't surfaced to the Lead and to you.

The 0.2.7 blockers still apply: current GREEN, owner decisions, citations and real-page checks.

Missed efficiency targets are recorded apart from the pass or fail verdict.

## Rollback

1. Finish any open crew item on 0.3.0, or turn it solo first with `ship decide <item> go-solo --reason "rollback"`.
2. Run `~/.local/share/ship/bin/ship-0.2.8-f326c343 connect antigravity`.
3. Run the same binary with `connect antigravity --project ~/Projects/ship-bench`. This puts the 0.2.8 Reviewer back and removes the Builder role.
4. Restart the App.

## What to send back

For each scenario, send:

- the `ship stats` output;
- the `--compare` output for F against F0;
- any Builder `NO TOOLS` or `NO PACKET` replies;
- anything that felt slow, heavy or wrong.

If a blocker shows up, also send the item ID and the `ship handoff` output.
