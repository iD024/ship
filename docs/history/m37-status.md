# SHIP 0.3.7: build status

Branch `m37` from `m36` (`ec652eb`). Plan: the 0.3.7 fix plan written from the first real spec run of 0.3.6 (a Flutter gym app built in the Antigravity App, 19 Dec 2026). Each fix below names the failure it answers.

## What changed

- **F1 Commits on a repository with no commits.** `ship commit`, `ship commit --spec` and the Conductor's part commits ran `git read-tree ""` and failed when HEAD was unborn. The first commit is now made from an empty tree with no parent, and `update-ref` creates the branch.
- **F2 The server stops cleanly.** Antigravity stops `ship mcp` with SIGTERM and kills it 5 s later. SHIP ignored the signal, so a long command (here `flutter doctor`) was orphaned and its run never ended. `ship mcp` now stops on SIGTERM and SIGHUP, cancels its runs and waits up to 8 s. A run started by a server that has since died is reaped at the next finish or `ship_next` (recorded as abandoned, "its SHIP server stopped"), and the handoff says so.
- **F3 A regression fix packet carries the failure.** When an earlier part's check failed at a later part's finish, the fix packet had no output and only the wrong task's files. The packet now includes each failing check of this part and every regression with the last 60 lines of its output. It goes to the task that owns the first failing criterion, or else the task that wrote the first file named in the output. Its writes are the part's files plus the product files the output names. Earlier parts' tests are read-only.
- **F4 "Fix it" grants a Builder fix.** When fix attempts ran out, the Lead edited product files itself. Now the owner's words go back through `ship_next(fix="…", hint="…")`, which grants one more Builder fix with the Lead's diagnosis in the packet. The same words twice are refused. Lead edits after an ask are recorded as a `lead_takeover` (reason `after_ask`) and counted in `ship stats --spec`.
- **F5 `ship commit --spec` lands the branch.** The report told the owner to `git merge --ff-only ship/<spec>`, which fails when the checkout holds the run's files untracked. `ship commit --spec PATH` now moves the current branch to `ship/<spec>` when HEAD is still where the run started and every file on disk matches the branch tip, then resets the index for those files. No new commits. It refuses and names the files when they differ. When HEAD has moved, it commits the parts anew as before. `--dry-run` says which it would do.
- **F6 The plan's done checks gate the run.** The plan listed done checks (here `flutter analyze`, `flutter test`) but nothing ran them, because the charter had none. After the one yes they now gate every part of the run, once their stack exists (for example `pubspec.yaml` for flutter commands). The charter's own checks still apply, and SHIP never edits the charter.
- **F7 Tidy part commits and crew branches.** Part commits are titled `P1: <part title>` instead of "built by the SHIP conductor". After the branch commit, the crew worktrees and `ship/<item>/*` branches are removed and the integration commit is kept under `refs/ship/keep/<item>`. A finished Conductor part's handoff points at `ship_next`, not `ship commit ITEM`.
- **F8 NO TOOLS is retried by the engine.** The first Builder of a run can start before its tools are ready and reply NO TOOLS. When the Lead calls `ship_next` and a packet has not been fetched 15 s after it was handed out, `ship_next` hands the same packet out again. After two such retries it asks the owner to restart the App. `ship stats --spec` counts the retries.
- **F9 Flutter preset floor: a boot test.** The app built and its tests passed, but it crashed at start. The `flutter-app` preset floor adds `F-boot`: a test starts the app through the same init `main()` runs.

## Decisions taken (owner's recommended picks)

1. `ship commit --spec` moves the branch to `ship/<spec>` when the files match, instead of committing again.
2. "Fix it" from the owner grants one more Builder fix through `ship_next(fix=…)`; the Lead does not edit product files.
3. The intake yes turns the plan's done checks into gates for every part of that run.

## Checks

- `go build ./... && go vet ./...`: ok
- `go test -count=1 ./...`: all packages ok
- `go test -race -count=1 ./internal/engine/... ./internal/mcp/... ./internal/runner/... ./internal/conduct/...`: ok
- `scripts/e2e-spec.py`, `e2e-conduct.py`, `e2e-crew.py` against `bin/ship`: all checks passed. The conduct script now checks the NO TOOLS retry over MCP and the `ship commit --spec` line in the report.
- `scripts/compat-check.py` with 0.3.5 and with 0.3.6 as OLD: all checks passed.
- Manual: `ship mcp` with a running `sleep` command exits 0 on SIGTERM and the command's process group is gone.

## Not yet proven

- No App run of 0.3.7 yet. The next spec of that size should show whether F3 and F4 keep the Lead out of product files and whether F8 removes the NO TOOLS stall.
- The repository from the 0.3.6 run still holds 15 crew branches from before F7. `ship clean ITEM` for each part item removes them.
