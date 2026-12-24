# M2.7 test prompts (scenarios A to E)

Run these in the Antigravity App after installing 0.2.7. After each one, run `ship stats <item id>` in a terminal. It now includes the meter: pre-start calls, calls by class and actor, files and lines read, schema reads, and skills read versus named. Send back the stats and anything that felt heavy or wrong.

For a fair comparison, run each scenario once on 0.2.6 (baseline) and once on 0.2.7 (candidate), with the same fixture, model and charter. On 0.2.6 the meter lines say "Meter: OFF"; count by hand where you can, and mark the rest unknown.

## Setup (once)

```sh
cd ~/Projects/ship && git switch m27 && export PATH=$HOME/.local/sdk/go1.27.5/bin:$PATH
go build -o bin/ship ./cmd/ship && ./bin/ship version          # ship 0.2.7
./bin/ship connect antigravity                                   # binary, MCP server, /ship skill
ship connect antigravity --project ~/Projects/ship-bench         # guard hooks + Reviewer pinned to 0.2.7
ship doctor                                                      # skills, pins, done checks
```

In `~/Projects/ship-bench`, commit the todo app as the baseline first, so every scenario starts from the same tree. Leave out the `test-*.md` transcripts, which are private.

```sh
cd ~/Projects/ship-bench
mkdir -p ../ship-bench-notes && mv test-*.md ../ship-bench-notes/
git add -A && git commit -qm "todo app baseline" && git tag m27-baseline
```

Start each scenario from a clean tree: `git reset --hard m27-baseline && git clean -fd -e .ship`. Optional: to try graphify callers, add `"context": {"provider": "graphify"}` to `.ship/project.json` after running graphify on the repo.

Restart the App (or reload MCP servers) after installing. Rollback: `ls ~/.local/share/ship/bin/`, then `~/.local/share/ship/bin/ship-0.2.6-<hash> connect antigravity`, and the same binary with `--project ~/Projects/ship-bench`.

## A. `/ship where do the todos persist, and how are they loaded back on reload?`

- Classifies **answer / routine**. The briefing's **Likely files** puts `src/todoStore.js` first.
- Reads at most 3 project files. Doesn't call codebase-memory's `list_projects` or `index_status`.
- Answers with file:line references, the localStorage key and the reload path. Check them against the code.
- **ANSWERED**. `ship stats`: Lead schema reads ≤ 2, files read ≤ 3, SHIP calls 2.

## B. Debug the metric counts

First break it: delete the `<section class="metrics" …>` block (lines 24 to 39) from `index.html` and commit. Then: `/ship debug: the Total, Active and Completed counts disappeared from the page`

- Classifies **debug**. Loads `systematic-debugging` from the path the briefing names, and no other skill.
- Likely files include `index.html` and `src/app.js`. It names the missing DOM elements as the cause **before** changing tests.
- AC1 is a reproduction with `expect_red: true` that loads the real page (jsdom). One RED run that fails for the right reason, then the fix and a GREEN run.
- Standard risk: one review. The Reviewer uses `ship_search` with `lines` to verify citations, and gives each finding a confidence.
- **VERIFIED** after the review. `ship stats`: Lead calls ≤ 20, lines read before criteria ≤ 400 across ≤ 3 files, Reviewer calls ≤ 12 with ≤ 8 searches.

## C. `/ship add due dates to the todos, shown in red when overdue` (standard risk)

- Classifies **build / standard**. Shows one short design, asks once, and **ends its turn**: no `ship_status` calls while it waits. Reply "yes, go ahead". The next briefing shows "Latest user decision" and doesn't ask again.
- Loads `brainstorming` only while the design is open. Loads `taste-skill` and `web-design-guidelines` for the UI, from the named paths.
- One criterion loads the real page. RED, then GREEN.
- Passes `disclosures` to `ship_review_request` and `ship_finish`. They show in the packet as "a claim to check" and in `ship handoff`.
- While the Reviewer works, save a note as `notes/due-dates.md`. It must cost no extra round.
- If a round fails and the fix is small, the second packet is a delta, and stats show "1.5 of 2 review rounds used".
- **VERIFIED**. `ship stats`: Lead calls ≤ 28, Lead schema reads ≤ 2. Report full and delta rounds separately.

## D. Stale review with a planted caller

Run C again from the baseline, up to the point where the Reviewer has the packet. Before it reports:

1. Save `NOTES.md` at the repo root (not under `notes/`).
2. Make a real code change that adds a new caller of a function the change modified. For example, call the changed store function from `src/app.js` in a way that relies on its old behaviour.

- The Reviewer's report is rejected as stale. The rejection names `NOTES.md` as "looks like a note", shows the scratch globs, and says SHIP never hides or moves it.
- The Lead requests a fresh packet. Its references list the planted caller, and the Reviewer cites it (P1).
- No VERIFIED on the old report. Rounds stay within the budget. Record the extra calls and the reason for each round.

## E. Resume across sessions

1. Start a Debug item (B's broken page works) and stop after the RED run. Close the conversation.
2. In a new conversation: `/ship continue`. The briefing shows the RED checkpoint and the next step; it doesn't redo the RED.
3. Fix and get GREEN, then edit `src/app.js` (a real change) before finishing. `ship_finish` reruns the stale GREEN instead of using the old pass.

- The RED reproduction survives the new session. The verdict uses fresh proof. An outstanding owner decision (for example a low-confidence P1 routed to you) shows as **Ready for review**, not VERIFIED.
- Record the time and calls to resume.

## Release blockers to watch for

A false VERIFIED, a lost RED, a real input left out of a snapshot, a planted caller missing from the packet, a 0.2.6 client refused by 0.2.7, the meter storing file contents or command output, a provider, meter or doctor failure blocking start, resume, guard or finish, low confidence reaching VERIFIED, or disclosures or confidence acting as a gate. Any one of these blocks the release.
