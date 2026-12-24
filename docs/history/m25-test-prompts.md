# M2.5 test prompts

Run these in the Antigravity App after installing 0.2.5. After each one, run `ship stats <item id>` in a terminal and compare with the expected outcome. Baseline (0.2.0, `/ship build a todo app`): 43 SHIP calls, 20 runs, 3 review rounds, 11 minutes.

## Setup (once)

```sh
cd ~/Projects/ship && export PATH=$HOME/.local/sdk/go1.27.5/bin:$PATH
./bin/ship connect antigravity                      # installs 0.2.5 (binary, MCP server, /ship skill)
mkdir -p ~/Projects/ship-bench && cd ~/Projects/ship-bench
git init -q && echo "# bench" > README.md && git add -A && git commit -qm init
ship connect antigravity --project ~/Projects/ship-bench   # guard hooks + ship-reviewer
git add -A && git commit -qm "ship opt-in"
```

Restart the App (or reload MCP servers) so it picks up the new server and skill. Rollback: `~/.local/share/ship/bin/ship-0.2.0-m2-83705af4 connect antigravity`.

## 1. Benchmark: `/ship build a todo app` (in ship-bench)

- Classifies **build / routine** ("new code nothing else calls yet").
- Loads `brainstorming`, shows a short design (features, stack, screens or API, how it's tested) and asks for one approval. Reply with your go-ahead; it records your words as a decision.
- Records all criteria in one `ship_record` call; no step-progress calls.
- Writes the failing tests, then one `ship_run(criterion="all", purpose="red")`; implements, then one `ship_run(criterion="all")`. A few extra runs for real failures are fine.
- Loads `taste-skill` before the UI and `web-design-guidelines` before finishing.
- No Reviewer, no `ship_status` polling, no terminal. Ends with **VERIFIED**.
- `ship stats`: SHIP tool calls ≤ 15, commands ≤ 9 plus the finish's done checks, review requests 0, time ≤ 7 min not counting your reply.
- Quality: open it next to the old app in ship-probe-m2 and judge it yourself.

## 2. Review path: `/ship add due dates to the todos, shown in red when overdue` (same repo, after 1)

- Classifies **build / standard** (existing code now depends on the store).
- Short design and one approval, criteria in one call, RED and GREEN as above.
- One `ship_review_request`; invokes `ship-reviewer` with only the packet message; waits for its message, then calls `ship_finish` directly.
- pass or pass_with_caveats: **VERIFIED**, caveats listed as follow-ups, **no fix round**.
- fail: fixes the blocking findings and requests once more; the second packet says "Diff since the previous round". At most 2 rounds.
- `ship stats`: SHIP calls ≤ 18 (Reviewer calls included), review rounds ≤ 2, rejected reports 0.
- Optional: while the Reviewer works, open one of the changed files in the editor and save it. The review must still count (`carried over cosmetic edits: 1` in stats, or "the report stands").

## 3. Debug: `/ship debug <a real bug you noticed in the app>` (same repo)

- Classifies **debug**; loads `systematic-debugging` and names the cause before writing a test.
- AC1 is the reproduction with `expect_red: true`; one RED run that fails for the right reason, then the fix and one GREEN run.
- Ends **VERIFIED** (routine) or goes through one review (standard).
- `ship stats`: SHIP calls ≤ 10 for a routine fix.

## 4. Light question: `/ship how does the todo app store its data?`

- Classifies **answer**; `ship_start`, reading, an answer with file:line sources, `ship_finish`.
- **ANSWERED**, 2 SHIP calls, no files changed.

## What to send back

The `ship stats` output for each item, and anything that felt heavy or wrong (extra questions, polling, terminal use, skills not loading).
