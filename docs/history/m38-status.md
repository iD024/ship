# SHIP 0.3.8: build status

Branch `m38` from `v0.3.7` (`8523355`). Plan: the 0.3.8 logging and debugging plan (debug-logging-plan.md in the project). The goal is to answer "what happened and why" after a run from SHIP's own records, without asking the agent and without costing it a single token.

## The rules it keeps

1. **Zero agent tokens.** No tool schema, server instruction, tool answer, skill, role file, briefing or packet changed. `TestTraceTokenPromise` (internal/mcp/m38_test.go) runs a scripted session per role (Lead, Builder, Reviewer) with `SHIP_TRACE` on and off. `initialize`, `tools/list` and every answer match: byte for byte, or after blanking ids, hashes and times, which differ between any two sessions. `TestSchemaBudget` and the skill are unchanged. `ship doctor`'s tracing line is printed by the CLI only, because `ship_doctor` is an MCP tool.
2. **Never changes behaviour.** Every trace write is best-effort and swallowed, including a panic inside the writer. It sits outside every hash chain, like `meter.jsonl`.
3. **Rules, not a model.** Diagnosis is plain Go, one file per rule.
4. **One timeline.** Lines carry the spec, run, item, step, packet, task, server pid, version and MCP session. Hook lines also carry the conversation.
5. **Made for a person.** Plain sentences in local time, ⚠ for anomalies and ⏸ for long silences, with JSON underneath.
6. **Private and bounded.**
   - No file contents are stored. Arguments are summarised (keys, values clipped at 60 characters, at most 300 bytes) and passed through `secrets.Redact`.
   - Answers are kept as their size, their first line (200 characters at most) and a 12-hex hash.
   - Each trace file rotates at 8 MB, keeping 3 old files.
   - `SHIP_TRACE=off`, `ship debug off` or `"trace": false` in `.ship/project.json` turns tracing off.

## What was built

### L1: the trace (`internal/trace`, `internal/engine/trace38.go`)

`projects/<pid>/trace.jsonl` holds call, hook, run, conduct, git, gate and slow lines. Server lines, and lines from before a project is known, go to `trace.jsonl` in the store root. Field names follow OpenTelemetry where it has them: `mcp.method.name`, `gen_ai.tool.name`, `mcp.session.id`, `jsonrpc.request.id`.

The trace is written from these places:

- **MCP dispatch** (`internal/mcp/trace38.go`): `initialize`, `tools/list` and the end of every `tools/call`. A call line carries the tool, role, item, argument summary, answer size, first line and hash, the error flag and text, and the duration in ms.
- **Server exit paths:** start, `stdin_closed`, signal (naming the signal), and exit with its code.
- **Item log** (`handle.append`): every event the timeline shows becomes a trace line. These include runs (start, end, exit code, pgid, killed or orphaned), Conductor steps, packets (a fix packet carries its fix text), NO TOOLS retries, fix grants, takeovers, branch commits, git effects, finish gates and status changes.
- **Refusals and hooks:** git refusals from `ship commit`, `ship commit --spec` and the Conductor's part commits. Review requests that were refused. Hook decisions with a reason code (`run_command_open_item`, `protected_path`, `owner_command`, `read_only_item`, `report_not_reviewer`, `ship_review_server`, `stop_check`, `open_item_note`).

Cost: about 12 µs per append and 45 µs per traced call (`TestTraceOverhead`, `BenchmarkTraceCall`).

`calls.jsonl` and `servers.jsonl` are still written, so `ship stats` and `compat-check.py` keep working.

### L2: crashes and hangs

- **Panics.** A panic in a tool handler writes `crash/<time>-<role>.txt`, with the stack, version, role, call summary and the last 50 trace lines. It also writes a panic line. The agent gets the same `internal error: …` answer as before.
- **Slow calls.** A call still running after 15 s gets a slow line and a goroutine dump (pprof, debug=2) in `crash/`.
- **`ship debug dump`** sends SIGUSR1 to live SHIP servers. It finds them through their start lines, checks each pid is alive and its `/proc` cmdline names ship, and the server writes a goroutine dump.
- **`ship debug on --deep`** keeps the Go 1.25+ runtime flight recorder for 24 h. Its window is written to `crash/` on a slow call, a panic or a stop signal.

### L3: commands (CLI only)

- `ship timeline [ITEM|--spec PATH|--last|--since 2h] [--json|--html FILE]`: the merged timeline of a run. Noise (reads, hook allows, handshakes) is folded into the next row, and a Builder's writes collapse per packet. Rows are marked ⚠ for anomalies: failed calls, refused gates, orphaned runs, a killed server with no stop line, a live orphaned process group, NO TOOLS retries, an empty fix packet, a takeover. `⏸ N min with no SHIP call` marks a gap over 5 min while an item is open. `--html` writes one static page with collapsible rows and the tails of failing runs.
- `ship watch`: the same timeline, live. It adds a status line such as "waiting on Builder T2 for 3m12s" or "flutter test running 41 s".
- `ship diagnose [ITEM|--spec PATH|--last] [--json]`: 13 rules in `internal/diagnose/rule01…rule13`, each with fixtures. Every finding gives what happened, the evidence lines (with times, ids and a file reference), the likely cause, where in SHIP (file and function) and the next step. On records older than the trace it runs degraded: it rebuilds lines from `events.jsonl`, `calls.jsonl`, `servers.jsonl`, `hook-calls.jsonl` and `meter.jsonl` (loader in `internal/engine/debug38.go`).
- `ship debug bundle`: one redacted markdown file of at most 30 KB in `.ship/debug/`. That folder gets its own `.gitignore` containing `*`. The bundle holds the versions, the charter's done checks, the findings, the timeline, failing run tails and host log lines.
- `ship debug clean --older 14d`, `ship debug on [--full|--deep]`, `ship debug off` and `ship debug dump` are owner-only, like `ship decide`. `--full` stores each answer's whole text in `trace-full/` and turns itself off after 24 h.
- `ship doctor` prints a tracing line: on or off, sizes, and the full and deep switches. `ship help` lists the new commands.

The rules:

| # | Finds | Failure in that run |
| --- | --- | --- |
| 1 | A Builder or Reviewer server started at the same moment as its packet was handed out, then NO TOOLS / NO PACKET | m28 Reviewer, #3 |
| 2 | A server started with no stop line and a later server took over (killed by the host). Degraded mode needs an orphaned run as proof. It joins Antigravity's "stop mcp instance" line | #2 |
| 3 | A run with no end whose process group is still alive | #2 |
| 4 | A fix packet with only boilerplate fix text, or whose writes include no file the failing output names | #4 |
| 5 | Lead writes while no Builder packet was out (a takeover outside a wave) | #4 |
| 6 | A `ship_status` answer disagreeing with the Conductor's state (needs the live trace) | #9 |
| 7 | The same check failing 3+ times in an item, or the same normalised error in 2+ items within 14 days | |
| 8 | The plan proposed done checks but the charter and the run had none | #6 |
| 9 | A git refusal (unborn HEAD, `read-tree`, files that would be overwritten) | #1, #5 |
| 10 | A call slower than 15 s (`ship_run` waits excluded), or a gap over 5 min while an item is open | |
| 11 | Lead turns per Builder task above 8 (the "Now building… / Waiting on…" pattern) | |
| 12 | Hooks installed but none seen while SHIP calls happened | |
| 13 | A server panic, with its crash file | |

### L4: host adapters (`internal/host`, read-only)

- **(a) Antigravity log.** Reads the glog files `~/.gemini/antigravity*/log/cli-*.log`, plus `/mnt/c/Users/*/.gemini/…` under WSL. It finds the lines about ship MCP instances (`failed to cleanly stop mcp instance "ship"`, connection closed) and subagent starts in the run's window. The year comes from the file name and local time is converted to UTC. Lines naming another workspace are dropped. These lines appear with role `host`. When nothing is found it prints one line, "Antigravity CLI log: not found".
- **(b) Token probe.** Reads `conversations/<uuid>.db` through the `sqlite3` CLI: `-readonly`, `mode=ro`, never `immutable`, 5 s per database. Protobuf is decoded by hand. Usage comes from `gen_metadata` #1.#4, skipping rows where #3 ≠ #9+#10. The workspace, created time, parent and title come from `trajectory_metadata_blob`. `ship stats --spec` prints a token section (Lead, then Builders per part) only when rows decode. It prints `Tokens: unknown` when conversations exist but none decode. No new Go dependency.

**Probe on this machine (20 Dec):**

| Location | DBs | Newest 20: rows decoded / skipped |
| --- | --- | --- |
| `~/.gemini/antigravity` | 502 | 525 / 0 |
| `~/.gemini/antigravity-cli` | 69 | 93 / 0 |
| `~/.gemini/antigravity-ide` | 310 | 3809 / 0 |
| `/mnt/c/Users/<name>/.gemini/antigravity` | 35 | 707 / 0 |
| `/mnt/c/Users/<name>/.gemini/antigravity-ide` | 26 | 769 / 0 |

No row anywhere failed the skip rule. For the Flutter run of 19 Dec there are 15 conversations with 294 rows: the Lead (`c27580e8`) and 12 Builder subagent conversations whose parent is the Lead.

`ship stats --spec docs/spec.md` on a copy of the store:

| Who | Conversations | Input | Output | Cache-read | Thinking |
| --- | --- | --- | --- | --- | --- |
| Lead | 1 | 1,125,100 | 42,311 | 6,241,007 | 15,746 |
| Builders | 12 | 617,285 | 257,708 | 3,893,311 | 130,442 |
| P1 | 3 | 91,107 | 35,454 | 412,432 | 13,858 |
| P2 | 2 | 97,313 | 44,605 | 650,336 | 19,024 |
| P3 | 3 | 174,405 | 66,526 | 1,364,980 | 37,331 |
| P4 | 2 | 98,627 | 45,530 | 617,995 | 16,666 |
| P5 | 2 | 155,833 | 65,593 | 847,568 | 43,563 |

### L5: token promise

See rule 1 above. The benchmark is about 45 µs per call, well under 1 ms.

## Replay: the first Conductor run (a Flutter app, 19 Dec)

I ran `ship diagnose --spec docs/spec.md` with `SHIP_HOME` pointed at a copy of `~/.local/share/ship`, never the live store. It ran degraded, since there is no trace before 0.3.8, and reported 11 findings:

- **#2 server killed by the host.** Run `run_01MA799PQPVWMFEFZH4X` (started 19:24:09 IST) was left open and later reaped as abandoned, and a new Lead server started. It is joined to Antigravity's own log line at 19:24:27: `failed to cleanly stop mcp instance "ship", continuing: signal: killed`.
- **#4 fix packet without the failing output.** `tk_01MA7D6RQ0DQW5FBXHAN` (P3, T2) carries only the two standard sentences. Its writes are the rest-timer-bar files, while the failing output names `test/core/project_config_test.dart` and `test/features/log/log_screen_test.dart`.
- **#5 takeover outside a wave.** The Lead edited `timer_preference_repository.dart` and `lib/main.dart` at 20:36:20 with no packet out.
- **#7** the same Gradle compilation error in two items (an earlier project).
- **#8 no done checks.** The plan proposed `flutter analyze` and `flutter test`; the charter and the run had none.
- **#9 git refused:** `git read-tree: fatal: Not a valid object name` on P1's branch commit. This is the unborn-HEAD failure 0.3.7 F1 fixed.
- **#10** a silent gap of 46 min while the intake was open (19:26 to 20:12).
- **#11** Lead turns per Builder task: P1 33, P2 26, P3 14.7, P4 9.5.

All three findings the plan expected (#2, #4, #6 via rule 8) are present. Failure 1 of that run shows up too (rule 9).

## Checks

- `go vet ./...`: ok
- `go test -count=1 ./...`: all packages ok
- `go test -race -count=1 ./...`: all packages ok. The new packages were also run with `-count=3`.
- `scripts/e2e-spec.py`, `e2e-conduct.py` and `e2e-crew.py` against the m38 binary: all checks passed.
- `scripts/e2e-debug.py` (new) runs a fault fixture through the real binary. It kills the server with SIGKILL mid-call while `sleep 600` runs, then starts a second server. `ship diagnose` finds rules 2 and 3, and the timeline marks the killed server. The script also checks that no file contents reach the trace, that `SHIP_TRACE=off` writes nothing, and that `ship debug on` is refused from an agent's terminal. All checks passed.
- `scripts/compat-check.py ship-0.3.7 ship-0.3.8`: all checks passed. A 0.3.7 store reads, and an item 0.3.7 left mid-run resumes.
- Fault fixtures for panic, hung run and Builder-before-server are covered as follows:
  - panic: unit test (crash file and panic line) and rule 13 fixtures
  - hung run: e2e-debug (rule 3)
  - Builder started before its server: rule 1 fixtures

## Deviations from the plan

- **Token probe.** It shells out to `sqlite3`; there is no Go SQLite driver and go.mod has no dependencies. It scans every `~/.gemini/antigravity*` directory, including `-ide`. A conversation's id is its file name, because #6 is the root conversation in subagent databases. Builders are matched to parts by the conversation title ("SHIP Builder P5 T2") first, because part windows overlap.
- **`ship stats`** reads the trace only for the new token section. Its existing figures still come from `calls.jsonl`, `servers.jsonl` and the event logs. That is the compatibility path, and it gives the same numbers.
- **Call lines are written just before the reply**, not after. A client that quits at once still leaves the line. This adds about 45 µs; the answer is unchanged.
- **Conversation ids** appear only on hook lines. The MCP server never learns which conversation called it. Call lines carry the step only for `ship_next`.
- **Rule 13 (panic)** is an addition to the 12 rules in the plan. Rule 10 does not count `ship_run` waits as slow calls. Rule 12 fires for a finished run too.
- **`ship debug bundle`** is not owner-only. It only reads, plus writes the bundle file.
- **"Builder started before its server"** is proven with fixtures, not with a live Antigravity run.

## Owner test steps

1. Build and try it read-only on your real records first. This reads, but never writes, the store and the repository:
   ```sh
   cd ~/Projects/ship-m36 && git checkout m38 && go build -o bin/ship ./cmd/ship
   cd ~/Projects/flutter-app
   ~/Projects/ship-m36/bin/ship diagnose --spec docs/spec.md
   ~/Projects/ship-m36/bin/ship timeline --spec docs/spec.md --html /tmp/timeline.html   # open it in a browser
   ~/Projects/ship-m36/bin/ship stats --spec docs/spec.md                                # token section at the end
   ```
2. Install it in your normal way (tag `v0.3.8` and the release workflow, or `./bin/ship connect antigravity`). Then run one small spec in the App.
3. While it runs, keep `ship watch` open in a terminal. Afterwards run `ship timeline --last`, `ship diagnose --last` and `ship debug bundle --last`, and check that the bundle reads well and holds nothing private.
4. Check the cost of tracing. The token figures in `ship stats --spec` should look like those of a 0.3.7 run of the same size. Nothing new appears in the agent's answers.
5. Optional: `ship debug on --full` for one run, `ship debug dump` while a server is up, then `ship debug off` and `ship doctor`.
