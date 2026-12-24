# SHIP 0.3.9: build status

Branch `m39` from `m38` (0.3.8, debug tools), with `main` (`74e0a8e`, the 0.3.7 CI test fix) merged in. Plan: the 0.3.9 plan written from a 20 Dec 2026 spec run (a Next.js study site) that collapsed into a solo build, plus the 0.3.7 code review. The owner chose the recommended option for all five decisions and asked for every item.

## What changed

**Keeping spec runs on the Builders**

- **A1 Run done checks ratchet.** A plan done check runs at every part's finish. It is advisory until it first passes in the run ("advisory: `npm run build` fails (expected until it first passes)", output shown once), then it gates every later part, and it always gates the last part. Whether a check applies yet is sharper: `npm|pnpm|yarn|bun run X` and `npm test` need `scripts.X` in package.json; `node file`, `sh file` and `./script` need the file. The audit, the part pointer and `ship stats --spec` say where each check first passed. Nothing new is stored: it is derived from the parts' runs.
- **A2 Shared assets.** At intake the engine finds untracked or ignored folders the spec or plan names and puts them in the plan as `assets`; the summary shows "Builders will see … read-only" and the one yes approves it. Builder worktrees link them like `share_dirs`; writes through the link are refused and part commits leave them out. An untracked asset stays out of the snapshot tree, but a digest of it is in the snapshot, so a changed asset voids proof. `team.share_dirs` now extends the defaults (`node_modules`, `.venv`, `venv`) instead of replacing them.
- **A3 RED for checks that aren't tests.** Each spec criterion is a `test` (a known runner) or a `check` (anything else: `node -e`, `test -f`, scripts, lint, build). For a `check`, the engine runs it once in the task's fresh worktree when the packet is issued (`base_run` event); a failure is the RED, so the Builder needs no RED run. A check that already passes is flagged in the packet and the part report ("AC2 already passes: it can't prove this task"). `expect_red` in the plan overrides. Not done: the weak-check flag at intake, because that would run commands during the read-only intake.
- **A4 Solo is the owner's call.** No engine text offers `solo=true` any more (a test greps for it). On a Conductor part, `ship_wave` answers "use ship_next", and the Lead's `ship_finish` is refused when Builders are out and the checkout has product edits, or when changed files fall outside the part's task writes. `ship_next(solo="<owner's words>")` switches the rest of the run to the Lead once, recorded as `lead_takeover` (reason `owner_solo`), shown in the handoff and `ship stats --spec`; each part is still finished and committed on its own. Limit: the finish guard starts once the Conductor has stepped the part.
- **A5 Intake validation in one shot.** `ship_record` on an intake records the valid parts, questions, done checks and gaps and refuses only the bad ones, all listed in one reply, each with the field, the problem and a corrected example. An unknown gap kind is mapped (`data_storage` becomes `data`, anything else `other`, keeping the word). A task with criteria and no `writes` still refuses its part. A refusal with nothing recorded comes back as a normal "NOT RECORDED." result instead of an MCP error (worth checking against the App). The guard now lets an intake write `docs/ship/<name>.json`, and `ship_record(kind=plan, file=…)` takes the whole plan.
- **A6 Count check.** The spec health compares "N <noun>" in the prose with the row count of a table whose heading or column names that noun ("39 lessons" against a 38-row lesson table). A mismatch must be asked about or recorded as a gap before the intake can finish.
- **A7 Worktrees outside the repo.** Builder worktrees live in the SHIP store (`<store>/wt/<project>/<item>/<task>`), so test runners, linters and compilers in the checkout never see them. A crew started by 0.3.8 under `.ship/wt` keeps its paths and resumes; `ship clean`, `ship doctor` and the crew tidy look in both places.

**Fewer turns, smaller replies, better debugging**

- **C1** ship_next's wait step really waits its budget (it wakes early when a Builder reports) and says one line: "Call ship_next again; say nothing until it returns something to act on." `ship_run(purpose=setup)` runs install and generation steps with no criterion and never counts as proof; a long one answers once "Still running… call ship_run with run_id when you're next needed." The plan reply suggests putting heavy generation in its own task.
- **B1** Snapshots no longer hash untracked build output into `.git`: 5,000 files in an untracked `node_modules` add no objects (before: about 4,750 objects) and take about 4 ms instead of about 300 ms. Snapshot trees, so IDs, are identical to 0.3.8's on 11 fixtures.
- **B2** VERIFIED, CHECKED and READY replies give the proof, the next step and where the full handoff is, not the whole handoff (1,881 to 549 bytes for a one-criterion item). The Ledger and Review lines print once per session, like Guard. Not done: the `ship_record` schema cut. Its 4.2 KB is structure (the parts and tasks objects), not prose; removing fields risks clients dropping them, so the long plan now goes through `file=` instead.
- **B4** `ship diagnose` with no arguments covers the newest spec run. The silent-gap and turns-per-task rules wait until an open item is 15 minutes old. In WSL the Antigravity log is also looked for on the Windows side (`/mnt/c/Users/*/.gemini/antigravity*/log`, `AppData/Roaming/Antigravity/logs`), and the note names the folder used. `ship debug bundle` no longer truncates the timeline: repeated rows are folded ("49 × called ship_record").

**Releases and tests**

- **B0** The MCP server writes the call counter before the reply (the cause of the 0.3.7 CI flake). The release workflow waits for the `ci` run on the same commit to pass, then runs plain `go test ./...`.
- **B3** Test knobs live on `Engine`; 354 of 369 engine tests run in parallel. `go test ./internal/engine` takes about 25 to 30 s here, down from several minutes.
- **SKILL.md** (7,576 of 7,577 bytes): plan files go to `docs/ship/<kind>.json`, installs and generation use `purpose=setup`, wait means call again and say nothing, and "go solo" is the owner's words passed as `ship_next(solo=…)`.

## Checks

All on the merged `m39` tip, 20 Dec 2026:

- `gofmt -l .` clean, `go vet ./...` ok, `ship version` says 0.3.9.
- `go test -count=1 ./...`: all packages ok in 31 s wall (engine 30 s); a second engine run 27 s.
- `go test -race -count=1 ./...`: all packages ok in 44 s wall.
- `scripts/e2e-spec.py`, `e2e-conduct.py`, `e2e-crew.py`, `e2e-debug.py` and the new `e2e-npm.py`: all checks passed. `e2e-npm.py` runs a 3-part npm-shaped spec through `ship_next` with fake Builders: untracked assets read through the worktree and never committed, no Builder RED for non-test criteria, build and test advisory until P3, 3 part commits, no takeover, and no worktree files visible in the checkout while Builders are out. `e2e-crew.py` was updated for worktrees in the store.
- `scripts/compat-check.py` with 0.3.8 and with 0.3.7 as OLD: all checks passed. New section 11: a 0.3.8 run with two Builders out under `.ship/wt` is resumed by 0.3.9 to SPEC VERIFIED, and the legacy folders are cleaned.

## How to test 0.3.9

1. Build and install the working build without touching the release: `cd ~/Projects/ship-m36 && go build -o bin/ship ./cmd/ship && ./bin/ship connect antigravity`. Start a new Antigravity conversation; `ship version` should say 0.3.9.
2. Copy the Next.js spec project to a fresh folder (spec, notes and source PDFs, no code, `git init` with one commit of the spec), then run `/ship build from docs/spec.md`.
3. At intake, check that the summary lists the PDF folders as read-only assets, any count mismatch shows as a gap, and no `ship_record` is rejected twice.
4. After your yes, let it run. Pass means: Builders build every part, `ship stats --spec` shows no `lead_takeover`, `ship/<spec>` has one commit per part, P1's `npm run build` and `npm test` show as advisory until they first pass, and `npm test` in the main checkout while Builders are out runs only the repo's own tests.
5. If you want the agent to build alone at some point, say so in your own words; it should pass them as `ship_next(solo=…)` and keep committing per part.
6. Afterwards run `ship diagnose` (no arguments) and `ship debug bundle --last`, and compare quota use and Lead turns per task with the 20 Dec run.

## Not yet proven

- No App run of 0.3.9 yet. Builders' file tools reading a worktree outside the workspace folder (A7) has not been tried in the App.
- The "NOT RECORDED" result in place of an MCP error (A5) has not been checked against the Antigravity host.
- The Windows-side App log folder (B4) is a guess until a real one is seen.
