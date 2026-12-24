# SHIP 0.3.10: build status

Branch `m310` from `m39` (0.3.9). Fixes only: the brief lists nine, all from one bad run (the study site built with 0.3.9 on 20 to 22 Dec 2026). The owner approved all nine. Three rounds followed after real runs in the App. Rounds 1 to 3 have each had a run there. Round 4 fixes what the third run showed, mostly in the reports, and has no App run yet. Nothing is pushed, tagged or released: that waits for the owner.

**Pass mark:** a spec build from an empty folder (no git, no agents) reaches SPEC VERIFIED with one yes and no terminal command. `scripts/e2e-fresh.py` does that with scripted agents. In the App, the first two shops needed help (rounds 2 and 3). The third landed all six parts with one yes and one accept in chat, and the terminal only for the landing. It ended SPEC CHECKED, NOT REVIEWED instead of SPEC VERIFIED, because standard parts aren't reviewed by default.

## What changed

1. **Protect the work** (`b3cdbc1`, `5314a24`, `7cf70a1`, `57d1cf1`). SHIP's own git calls flush objects and refs to disk. Hidden refs keep each open item's starting files and each part's finished files. A branch, commit or base that git can't read is found before it is trusted: SHIP builds it again from its records or the checkout and says so, or asks and names the file. Landing stops on any git error, dry run included. A part is committed in the call that finishes it. SPEC VERIFIED needs every part committed and a readable branch. SHIP's logs can be read after a crash left NUL bytes in them. Damaged objects are moved to `<git dir>/ship-damaged/`, never deleted.
2. **Check everything up front** (`84ae774`). A spec can be read in a folder without git. What is missing (repository, first commit, identity, agent files, commands the plan needs) is listed in the one message the owner says yes to, and set up after the yes.
3. **One solo setting per part** (`f021f4e`). Who builds is recorded when a part starts, and every command reads that record. Go-solo works in every state and can be repeated. A Builder's files are saved before its worktree goes.
4. **Fair failing-test rule** (`adfac53`). Tests come first and SHIP records the failure. When the code is already there, SHIP derives the failure from the files before the part. A check that passes either way is reported as weak proof. No waiver is needed in a spec part.
5. **`run` commands** (`3cc4dd1`). A plan task can list commands that make files a Builder can't write. The owner sees them in the plan; SHIP runs them before the checks.
6. **Decisions in chat** (`264f4f2`). Waive a RED, go solo, retry, restart, cancel and unblock can be answered in chat and are listed in the final report. SHIP suggests a `ship decide` only when it would accept it at that moment. SHIP's own unchanged files no longer raise the risk.
7. **Builders only when two or more can work at once** (`f087335`, `5f326e8`). With `team.parallel` on `auto`, the Lead builds a wave of one task. `ship stats --spec` says who built each wave and why.
8. **Test from an empty folder** (`f2f3aa3`). The new script covers the pass mark, agents installed in the middle of a part, a power cut right after a part's commit, and go-solo while Builders are out. It found one more bug, fixed in `57d1cf1`: a crash before SHIP had noted a commit made the run go on with a second branch.
9. **The evidence** (`a8a6e5a`, `ebe9476`). The bundle's timeline stopped at 00:58 because all its rows differed, nothing folded, and the size limit cut off the rest. It now keeps the start, the end and every warning, counts the rows between them, and says so. `ship diagnose` has six new rules, reported before the others: a finished part without a commit (17), what git can't read (18), the gap a crash left (19), a go-solo that changed nothing (16), who builds changing inside a part (15), and the owner's decisions with their reasons (14).

## Where this differs from the brief

- **1:** files a part changed outside its tasks' writes are still committed with the part, and named. Other differing files are named and not committed.
- **2:** without a git identity, part commits also use the fallback `SHIP <ship@noreply.invalid>`, not only the first commit. `.gitignore` is left to the plan when a task writes it. Installing the agents also adds SHIP's guard hooks. In an existing repository the agent files are installed but not committed.
- **3:** when Builders never start after three tries, the Lead builds the parts in that conversation; a new conversation tries Builders again.
- **5:** files that the Lead's own commands leave behind stay in the checkout and are committed with the part, named.
- **6:** extending a budget, approving a sensitive design, applying held Builder work and closing with an exception stay in the terminal. Restart exists only in chat.
- **7:** a headless run (`ship conduct`) has no Lead, so `auto` uses Builders for every wave there. In `auto`, the older conditions for working in parallel still hold: at least four files, and every interface made in the part itself. Otherwise the part goes one task at a time, so to the Lead. `off` used to run one Builder at a time and now means the Lead builds.
- **9:** a refused `ship decide` now leaves a line in the debug trace. In a 0.3.9 record its text is missing, so rule 16 can only say that commands changed nothing. When the warnings alone don't fit in a bundle, the ones that differ only in numbers share a line; when even that is too much, the middle goes and the bundle says how many lines.
- Commits carry the trailer `Co-Authored-By: Claude Code`, not the model-named one the brief asked for.

## Round 2: after the first real run

The owner built a plant shop with this version on 23 Dec 2026. It landed, but nine things went wrong on the way, and one more was found while reading the records. The owner chose to fix them all, and to allow accepting a review in chat. The version stays 0.3.10. Unless another file is named, the tests are in `internal/engine/m310_run1_test.go`.

| # | What it does now | Commit | Test |
|---|---|---|---|
| 1 | A `.git` counts only when git accepts it. An empty one in the parent folder no longer stops the start. | `312e5ae` | `TestM310HollowGitFolderIsNoRepository`, `TestM310RealGitStillCounts` |
| 2 | The count check compares singulars, so a gap about "category" settles "5 categories". | `b2b43f3` | `TestM310CountGapMatchesThePlural` |
| 3 | The yes stands while a recorded gap changes nothing that will be built. A real change still cancels it. | `3bc675d` | `TestM310YesSurvivesAReworkedGap` |
| 4 | `ship commit --spec` tried too early names the part that waits and the next step. The final report no longer says the waiting part's own files "differ". | `f68e6dc`, `a29c0cc` | `TestM310EarlyLandingNamesThePartThatWaits`, `TestM310WaitingPartIsNotReportedAsChangedFiles` |
| 5 | One finish runs each distinct command once. A look-around run that changes no file leaves the review standing. READY FOR REVIEW is never shown when accept would refuse. | `4d30a59` | `TestM310AcceptWorksRightAfterTheFinish`, `TestM310SharedCheckStillGuardsEarlierParts`, `TestM310LookingAroundKeepsTheReview`, `TestM310ReadyForReviewIsAlwaysAcceptable` |
| 6 | Independent tasks that read an earlier part's file run at the same time. When tasks go one at a time, the plan summary says why. | `4ee737e` | `TestM310TasksThatReadAnEarlierPartsFileRunTogether`, `TestM310SummarySaysWhyTasksRunOneAtATime` |
| 7 | The message at the yes says once that the Reviewer needs a new conversation. A Reviewer that doesn't start is tried once more; then SHIP says what to do. | `ab31812` | `TestM310YesMessageSaysTheReviewerNeedsANewConversation`, `TestM310ReviewerThatNeverStartsIsRetriedOnceThenAsked` |
| 8 | One command shared by several criteria is one attempt for the same-failure limit. | `eab62f1` | `TestM310SharedCommandIsOneAttempt`, `TestM310SameCriterionAgainStillCounts` |
| 9 | The Lead's draft JSON files go after the yes. A check whose script file is missing says "not built yet". A landing leaves a trace line. | `0f5d7de`, `44be6c7`, `c620495` | `TestM310IntakeFilesAreRemovedAfterTheYes`, `TestM310CheckThatIsNotBuiltYetSaysSo`, `TestM310LandingIsTraced` |
| 10 | The owner can accept a reviewed part by replying in chat. | `eb979ce` | `m310_accept_test.go` |
| 11 | `scripts/e2e-shop.py`: the run's shape from start to landing. | `165a972` | the script |

One more bug came up in the final checks: SHIP killed between a part's commit and the record of it, with the commit lost, went on under a second branch name. It is older than round 2. Fixed in `dae46e0`, test `TestM310UnrecordedCommitLostKeepsTheBranch`.

### Accept in chat

- It works for `review-accept` only, for built work in READY FOR REVIEW, when the ship-reviewer passed exactly these files through its own SHIP server. A waived, dismissed or failed review, and one reported by the Lead's own server, stay in the terminal. So does every other decision that was terminal-only.
- READY FOR REVIEW shows the files, the Reviewer's result, the open caveats and one question. SHIP notes when it was shown for these files. Words from before that don't count.
- The proof is one of three, and it is recorded with the words:
  1. "checked against the conversation": the App's hook named the transcript, and the user's message is there, after READY FOR REVIEW.
  2. "matches the user's last message as the App reported it; its time was not checked": no transcript could be read.
  3. "passed on by the agent, not checked": the hook saw nothing. This is the weak case: an agent that made the words up would get through.
- Without the message's time, words that already answered something in the same build are refused, so the plan's yes can't be used again.
- The text must be the user's whole message. A subagent's call, a Builder, a Reviewer and `ship record` in a terminal are refused.
- The item's record, the final report and `ship stats` say "accepted in chat" with the words and the proof. `ship decide ITEM review-accept` works as before.

### Why the hooks and the Reviewer were missing in that run

Antigravity reads a project's hooks when a user message starts a turn. The owner's yes started its turn at 01:26:17. SHIP wrote the hooks and the agents at 01:26:23, inside that turn, and the whole build ran in it. So no hook fired and the App did not know ship-reviewer. The next message came at 01:40:19, in the same conversation, after the App had reloaded, and both worked. A new conversation is the safe advice; whether a message alone is enough is not proven. SHIP can't put the agents there at the start without writing before the yes, and agents installed for the whole user account would compete with the project's own.

### Where round 2 differs from its brief

- 1: a damaged repository with real contents in the project folder itself still counts as one, so that git's own error is shown.
- 4: a part that was started and isn't finished now stops the landing. Before, the finished parts landed without it.
- 5: both halves are in one commit.
- 6: a spec still can't list `consumes` for a file that no task makes, also when the repository has it. The Lead is told to drop it.
- 7: no hook can log the turn in which it is installed. The cause above is reported, not fixed.
- 9: a refused draft counts too: any `docs/ship/*.json` that was recorded, was made in this run, didn't change since and isn't ignored by git is removed. A copy stays in SHIP's records.
- 11: at most two Builders run at once by default, so the script expects two of the three tasks together and the third from the Lead.

## Round 3: after the retest

The owner built a second shop with round 2 on 23 Dec 2026. It landed, but two finished Builders' work was refused by git, and reading the records gave nine things to fix. The owner chose to fix them all. The version stays 0.3.10. Unless another file is named, the tests are in `internal/engine/m310_retest_test.go`.

| # | What it does now | Commit | Test |
|---|---|---|---|
| 1 | A Builder's work is committed whatever the shared folders look like: links, one inside another, `node_modules` ignored without a slash, `source/photos` shared while `source/` is ignored. A shared folder never enters a commit, also when the repository tracks it. Snapshots, saved work, part commits and go solo use the same way. | `0d5f10f` | `TestM310SharedFoldersNeverStopOrEnterACommit`, `TestM310TrackedSharedFolderStaysAsItWas`, `TestM310BuildersHandInWithNestedSharedFolders`, `TestM310SavedWorkHoldsNoSharedFolder` |
| 2 | A hand-in that fails inside SHIP or git is stored as an event and said at once, with the real error and what helps. SHIP hands the same files in again after "continue"; it starts no other Builder for it and never calls it a missed deadline. | `e14d9b8` | `TestM310FailedHandInIsSaidAtOnceAndNotRepeated`, `TestM310GoSoloAfterAFailedHandIn` |
| 3 | A Builder's deadline starts when it fetches its packet. One that never fetches is started again twice, then the owner is asked. | `9fdb22a` | `TestM310DeadlineStartsAtTheFetch`, `TestM310BuilderThatNeverFetchesIsAskedAbout` |
| 4 | Go solo brings back, for every open task, the newest attempt that has files. Newer work in the checkout stays, and is saved first. | `ac836cd` | `TestM310GoSoloBringsBackAnEarlierAttemptsFiles`, `TestM310GoSoloKeepsTheCheckoutsVersion` |
| 5 | The notice names Builders and Reviewer and comes again right after the yes. When the first step that needs one comes in the same conversation, SHIP stops once: open a new conversation and send `/ship continue`. | `81d2aac` | `TestM310NewAgentsNeedANewConversation`, `TestM310NoStopInAConversationOpenedAfterTheYes`, `TestM310NewReviewerNeedsANewConversation` |
| 6 | A check runs once per command and version of the files, and the result is recorded for each criterion that has it. | `313f157` | `m310_once_test.go` |
| 7 | `ship diagnose` no longer calls the snapshot of a folder that had no git damaged. | `7a6ce97` | `TestM310DebugNoFalseAlarmForAFolderThatHadNoGit` (`m310_debug2_test.go`) |
| 8 | Rule 20 of `ship diagnose` shows each `ship_report` that failed, with its error, also for older runs. Tests that fail because they are written first no longer count for rules 4 and 7. | `46c4739` | `TestM310FailedReportsRule`, `TestM310PlannedFailingRunsAreNoFinding` (`internal/diagnose`), `m310_debug2_test.go` |
| 9 | A design given as a Markdown file is read, and a draft in `docs/ship/` goes after the yes like `plan.json`. SHIP used to record the path as the design. | `9c2381e` | `m310_design_test.go` |

`scripts/e2e-shop.py` has the retest's shape now (`bba2147`). Check runs in it: 81 before item 6, of which 35 repeated a command on unchanged files; 46 after, none repeated.

### What one run per version means

- Same command, folder, files, environment and extra inputs: the pass stands. Any change to a file in the snapshot means a new run. SHIP ticking a task in the plan file is such a change, so the finish after a task's `done` runs its checks once more.
- A failing run is only reused as another criterion's RED. It is never a pass, and a check that failed runs again at the next finish.
- Only runs SHIP made to prove something (green and done) are reused. One made to try a command isn't, nor one that changed the files.
- The charter's done checks used to run at every finish. They now stand like the criteria's checks. When a done check depends on something that isn't in the snapshot (a server, a database, an ignored folder), SHIP doesn't notice a change there until a file changes too. An ignored file it depends on belongs in the charter's `extra_inputs`.
- Accepting compares the files as they are at that moment with the ones that were checked, as before.

### Where round 3 differs from its brief

- 6: the first finish after a `done` can't reuse that run, because the plan file's tick lies between them (see above).
- 5: SHIP asks once per run. An owner who goes on in the same conversation gets the invoke as before, because the App may have reloaded the agents by then. Three tries later the Lead builds.
- 8: rule 4 (fix packet aimed at the wrong files) counted planned failing runs too, and gave two false alarms in the retest. The same change covers it.
- 9: a design file elsewhere in the repository is read but not removed, and neither is one that is reached through a link.

## Round 4: after the third run

The owner built a third shop with round 3 on 24 Dec 2026. All six parts landed, both Builders of a wave handed in at the first try, and the accept in chat was checked against the conversation. The build was sound, but the final report called four proven lines NOT PROVEN, and other reports had smaller faults. The owner chose to fix them all and to keep reviews of standard parts optional. The version stays 0.3.10. Unless another file is named, the tests are in `internal/engine/m310_report_test.go`.

| # | What it does now | Commit | Test |
|---|---|---|---|
| 1 | A criterion that shares its command with another counts as proven by the shared run, when that run passed on the finished files. A check that failed, never ran or is out of date still says NOT PROVEN. The handoff's checkpoints use the same rule. | `2f5d181` | `TestM310ReportProvesEveryCriterionOfASharedCheck`, `TestM310ReportStillSaysNotProven`, `TestM310ReportNamesTheCriterionThatIsMissing` |
| 2 | The done checks in the final report come from the part that finished last, not the last one in the plan, and the line names that part. | `b0e1abb` | `TestM310ReportQuotesTheChecksOfThePartBuiltLast`, `TestM310FirstPassFollowsTheOrderBuilt` |
| 3 | The plan summary says before the yes which parts get a review, which end as "checked", and how to turn reviews on. The final report says why a part got none: the default, or the charter's setting. | `fa610f5` | `TestM310ThePlanSaysWhichPartsAreReviewed`, `TestM310ReviewsTurnedOnBeforeTheYes`, `TestM310ReportSaysWhyAPartWasNotReviewed` |
| 4 | After NO TOOLS the Lead calls `ship_next` at once. It starts only that Builder again and leaves the others alone. | `6fe28aa` | `TestM310NoToolsRestartsOnlyThatBuilderAtOnce`, `TestM310ASlowStarterIsNotStartedTwice` |
| 5 | Acceptance lines that need a person's eyes are listed under "Needs your eyes". They don't block the build. | `3af918e` | `TestM310LinesForTheOwnersEyes`, `TestM310ReportListsWhatNeedsTheOwnersEyes` |
| 6 | `ship diagnose` doesn't count the Lead's tasks as Builders' tasks, doesn't report one ordinary accept as a finding, and says how it was checked. A late server start is found, or its absence is said plainly. | `5fa821c` | `internal/diagnose/m310_run3_test.go`, `m310_debug3_test.go` |
| 6 | The debug bundle names the build commit and the binary's SHA-256, and lists expected failures apart from real ones. The timeline does the same. | `c76d3c9`, `f5a19a0` | `cmd/ship/m310_bundle_test.go`, `TestM310TimelineExpectedFailureIsNoWarning` |
| 6 | The host note names the App's own log, or the places searched. | `c6cee58` | `internal/host/m310_app_test.go` |
| 7 | The lessons file no longer shows as an untracked file after a landing. | `57d8027` | `m310_lessons_test.go` |
| + | Asking for the final report again no longer adds minutes to the last part. | `38eacf0` | `TestM310AskingAgainDoesNotLengthenThePart` |
| + | `ship stats` counts the Builders' own runs too. The run budget still counts only the gate's. | `08617d5` | `TestM310SpecStatsCountTheBuildersRuns` |

The last two came up when the new reports were compared with the third run's records.

### What to know about round 4

- **Reviews:** the charter's default and the rule for VERIFIED are unchanged. `"review": "on"` in `.ship/charter.json` turns reviews on for standard parts.
- **Eyes:** SHIP recognises such lines by their words ("looks tidy", "easy to read"). A line with something to measure as well is listed too, with the check that passed. Lines SHIP doesn't recognise are reported as before.
- **NO TOOLS:** a Builder that is only slow to start isn't started twice. While several Builders haven't fetched their packets, SHIP waits 30 seconds instead of 15 before it starts one again.
- **Lessons:** SHIP writes `.ship/memory/.gitignore`, which names `lessons.jsonl` and itself, the way `.ship/debug/` already works. The project's own `.gitignore` isn't touched, and later runs still read the lessons. If the project tracks that folder, or has its own `.gitignore` there, SHIP leaves it alone. To share the lessons: `git add -f .ship/memory/lessons.jsonl`.
- **App log:** the App (2.42.0) writes nothing about SHIP's servers in it. The note says so instead of guessing.

## Checks

Round 4, 24 Dec 2026, at `455b94a`: `gofmt` and `go vet` clean; `go test -count=1 ./...` and `go test -race -count=1 ./...` all packages ok (engine 44 s, 82 s under `-race`); all seven end-to-end scripts pass; `scripts/compat-check.py` passes with 0.3.9, 0.3.8, 0.3.7 and 0.3.5 as OLD. 0.3.7 is the public version people will update from; its binary was built from the tag. `e2e-shop.py` has the third run's faults: the round 3 build fails five of its checks. On a copy of the third run's records, a script compared all 35 lines of the new final report with the event logs, and all match. Two flaky tests were fixed on the way, `TestM36DoctorAgyAllPass` and `TestSpecStatsShowsPartsRunsAndTotals` (`92c8cdd`, `a3de902`).

Round 3, 23 Dec 2026, at `9c2381e` plus the scripts of `bba2147`: `gofmt` and `go vet` clean; `go test -count=1 ./...` and `go test -race -count=1 ./...` all packages ok (engine 43 s, 122 s under `-race`); all seven end-to-end scripts pass; `scripts/compat-check.py` passes with 0.3.9, 0.3.8 and 0.3.5 as OLD. `ship diagnose` on a copy of the retest's records no longer reports damaged git objects and names the two hand-ins that failed. The size tests for the tool list and the skill pass. Four older tests now fetch the packet before they let a deadline pass, and `e2e-fresh.py` opens the new conversation SHIP asks for. `TestM36DoctorAgyAllPass` failed once in one full run and passed since; its code was not changed.

Round 2, 23 Dec 2026: `gofmt` and `go vet` clean; `go test -count=1 ./...` and `go test -race -count=1 ./...` all packages ok; all seven end-to-end scripts pass; `scripts/compat-check.py` passes with 0.3.9, 0.3.8 and 0.3.5 as OLD, and 0.3.9 reads the log of a part accepted in chat. `e2e-spec.py` was changed: it expected that recording the same plan again cancels the yes.

Round 1, 23 Dec 2026, on this branch at 0.3.10:

- `gofmt -l .` clean, `go vet ./...` ok.
- `go test -count=1 ./...`: all packages ok in 52 s (engine 49 s).
- `go test -race -count=1 ./...`: all packages ok (engine 108 s). Afterwards only the row counts in one bundle test were lowered, because that package took 72 s under `-race`.
- `scripts/e2e-spec.py`, `e2e-conduct.py`, `e2e-crew.py`, `e2e-debug.py`, `e2e-npm.py` and `e2e-fresh.py`: all checks passed. Each tries every `ship decide` SHIP suggests on a copy of the store. Only one came up, in `e2e-fresh.py`, and it worked; the engine tests cover the others.
- `scripts/compat-check.py` with 0.3.9, 0.3.8 and 0.3.5 as OLD: all checks passed. New section 12: a 0.3.9 run stopped in its second part, with the first part's commit emptied, ends SPEC VERIFIED on 0.3.10 with one commit per part, and 0.3.9 can still read it.
- `ship diagnose` on a temporary copy of the bad run's records and the repository backup finds the lost commit, the uncommitted last part, the deadlocked first part, all five waivers (ten owner decisions in total) and the crash gap.
- Cost of writing to disk: a `ship run` after one changed file takes about 66 ms (0.3.9: 63 ms), after 500 changed files about 283 ms (0.3.9: 143 ms). Three runs each on this machine.

## Not proven

- No App run of round 4. The Lead, the Builders and the Reviewer in every test are scripts. Its reports were tried on a copy of the third run's records; the faster restart after NO TOOLS and the new lines in the plan summary were not seen in the App.
- The crash tests empty or delete git objects and kill SHIP. No real power cut or WSL stop was made, so the flush to disk is tested only by what git is told.
- Whether Antigravity's Lead always passes on the owner's whole message with the right `ref` for a decision in chat, and whether every new conversation loads the agent files SHIP has just written. Both worked in the third run, once each.
- One refusal in the bad run is unexplained: P4 was refused once with "Running the checks changed the tree" although the recorded tree was the same.

## Found and left alone

- When the App is closed while a Builder is at work, SHIP can't see that the Builder is gone. `/ship continue` waits until its deadline, up to 20 minutes from the fetch. "Start T2 again" ends the wait. Not in the nine.
- A packet that fixes a finished part's failing checks says the Builder may write every file of the part, but the engine accepts only the files of the task the packet names. Not in the nine fixes. The likely fix is one line.
- `go test` can hang without output on this machine when Windows folders are on `PATH` (Go's test cache looks at them). Take the `/mnt/` folders out of `PATH` first.

## How to test it

1. Finish or cancel open SHIP items, then install the working build:
   `go build -o bin/ship ./cmd/ship && ./bin/ship connect antigravity`. All rounds call themselves 0.3.10, so check `readlink -f "$(which ship)"`: it must no longer end in `b827d42d` (round 3). `ship debug bundle` also names the commit it was built from.
2. Make an empty folder and copy only the spec and its source files into it. No `git init`. Open it in Antigravity, start a new conversation and type `/ship build from docs/spec.md`.
3. Expect one message with the plan, "After your yes, SHIP will: …" and the note about the new conversation. It also says which parts get a review. Say yes once. The drafts in `docs/ship/` are gone after it (`plan.json`, `design.md`), and the notice about the new conversation comes once more.
4. Open a new conversation in the same folder and type `/ship continue`. If you go on in the old one, SHIP should stop before the first Builder or Reviewer and ask for a new one.
   With shared folders in the spec (`source/` and `source/photos/`), both Builders of a wave should hand in at the first try.
5. For a part with sensitive files (a CI file is enough), expect READY FOR REVIEW with the files, the review, the caveats and one question. Before you answer, run `ship commit --spec docs/spec.md`: it must name that part and change nothing.
6. Answer in chat in your own words, for example `accept P3`. The reply should say "accepted in chat" and "checked against the conversation". If it says "passed on by the agent, not checked", the hook did not see the call: please keep that conversation.
7. It passes when no line of the final report says NOT PROVEN, lines about looks are under "Needs your eyes", `git status` shows nothing from `.ship/memory`, `ship/spec` has one commit per part, and you needed the terminal only for `ship commit --spec docs/spec.md` at the end. With reviews off (the default) the verdict is SPEC CHECKED, NOT REVIEWED; for SPEC VERIFIED set `"review": "on"` in `.ship/charter.json` first.
8. If you like, stop WSL in the middle (`wsl --shutdown`), start again and type `/ship continue`. It should repair what was lost, say so, and go on.
9. Run `ship stats --spec docs/spec.md` and `ship diagnose`.
10. To go back, run `connect antigravity` with the older binary from `~/.local/share/ship/bin/`.

## Releasing it

0.3.8 and 0.3.9 were never released, so 0.3.10 follows 0.3.7 directly and carries both. `main` is an ancestor of `m310`, so it can fast-forward. The `release` workflow needs the tag `v0.3.10` on a commit of `main` whose `ci` run has passed. The steps are in [RELEASING](../RELEASING.md). The owner decides when.
