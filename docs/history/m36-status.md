# SHIP 0.3.6: build status

Branch `m36` from `3.5` (`02cde7c`). Spec: `m36-new-system-build.md` (kept outside the repo).

Released as `0.3.6` (the build was tagged `0.3.6-new-system` while in testing; the release workflow needs the tag to equal `ship version`). Known problems from the first real run (a Flutter app, 19 Dec 2026) are fixed in 0.3.7.

## Phase 0 baseline (18 Dec 2026, before any 0.3.6 change except the version string)

- `go build ./... && go vet ./...`: ok
- `go test ./...`: all packages ok (engine 88 s)
- `python3 scripts/e2e-spec.py bin/ship`: all checks passed
- `python3 scripts/e2e-crew.py bin/ship`: all checks passed
- `python3 scripts/compat-check.py <0.3.5 bin> bin/ship`: all checks passed (0.3.5 built from `3.5` HEAD)

Version parsing: `scripts/compat-check.py` compared versions with `int()` on each dot field, which breaks on
`0.3.6-new-system`. It now uses `vtuple()`, which ignores a pre-release tag. `.github/workflows/release.yml`
compares the tag text exactly (`v0.3.6-new-system` ↔ `ship 0.3.6-new-system`), and `doctor27.go` `rePinned`
already accepts a pre-release tag, so neither needed a change.

## What changed, per phase

- **1** `ship_record(file=)` reads spec/design/plan/criteria from a project-relative JSON file; JSON errors give line, column and an example; schemas trimmed.
- **2** Spec types (`Setup`, `Pre`, `Floor`, `Gaps`, `Manual`, `Preset`); interface owners; setup and pre deny list; line check, gaps (`kind=gap`), health line, `## Assumed by SHIP`, 5 presets with a floor.
- **3** `spec_run` event and `State.Run`; replan or mostly-deleted code starts a new run; `regressionGuard` is run-scoped; done checks run after each wave merge.
- **4** The Conductor: `Engine.Next` (setup, pre, waves, integrate, finish with the item held, one fix step, optional review, part summary, commit to `ship/<spec>`, final report, `do` fallback). Every result is a `conduct_step`, so a repeated call starts nothing twice.
- **5** `team.parallel` `auto` (default) via `ParallelPart`; `team.builder_model`; lite Builder with one escalation to `ship-builder`; `lead_takeover` recorded from checkout drift.
- **6** `ship_next` Lead tool; `ship_wave` left `tools()` but dispatches in `call()`; SKILL.md rewritten (7,570 of 7,577 bytes); SPEC PLANNED and part texts point at `ship_next`; schema budget regenerated.
- **7** `ship stats --spec` figures, `ship meter quota N` (`quota_reading`), ticked plan file (`- [x] Proven`), lessons (`.ship/memory/lessons.jsonl`), charter `integrity` strict.
- **8** `internal/conduct` (`Loop`, agy runner), `ship conduct [--runner agy] [--detach]`, `ship doctor --runner agy`, `ship workflow` with the experimental template, `conduct.max_parallel`.
- **9** Scripts and docs (this commit): `e2e-spec.py` expects `ship_next`, the health line and gaps, and drives a second small spec through `ship_next`; new `e2e-conduct.py`; `compat-check.py` rows for 0.3.5 and 0.3.6; README section; this file.

## Deviations from the brief

- `ParallelPart` sits beside `Qualify`; `Qualify` is unchanged for non-conductor items (the brief said the auto rule goes in `Qualify`).
- The lite Builder needs its own role file (`.agents/agents/ship-builder-lite.md`). Without it every attempt goes to `ship-builder`.
- The "refused calls" stat counts only refused Builder reports.
- The ticked plan is a `- [x] Proven` bullet per task. `planHash` ignores the box. The plan SHA recorded at intake is now `planHash` (test `m35_intake_test.go` changed for that).
- The run log `.ship/runs/` is excluded through `.git/info/exclude` (`EnsureExclude`), so it never changes a snapshot under review.
- `ship conduct --detach` writes its output to the run log (`.ship/runs/<run>/conduct.log`) and prints that path.
- `ship doctor --runner agy` prints pass or fail per line but does not exit nonzero on a failed line.
- `TestM35Schema` does not exist in the repo (the brief's name). The schema checks are `TestSchemaBudget`, `TestCallCardsMatchTools` and `TestBuilderCallsMatchTools`.
- `conduct_step` events and the `Run` field are used for idempotence instead of a separate lock table.
- `e2e-spec.py` still drives the legacy `ship_start` part items with `ship_wave` for P1 (it still dispatches), because those flows are what `ship commit --spec` and the regression guard are checked on. The Conductor itself is covered by `e2e-conduct.py`, the new second spec in `e2e-spec.py` and the unit tests.
- `compat-check.py` detected crews with `"ship_wave" in tools`; that is now `ship_wave` or `ship_next`.
- Net non-test Go lines exceed the +3,000 target (see below).

## Final results (19 Dec 2026)

```text
go build ./... && go vet ./...                       ok
go test -count=1 ./...                               all packages ok (engine 128.8 s, conduct 5.0 s, mcp 6.5 s, runner 4.2 s)
go test -count=1 -race ./internal/engine/... ./internal/conduct/...
                                                     ok engine 170.2 s, ok conduct 9.9 s
TestSchemaBudget, TestSkillSize, TestCallCardsMatchTools, TestBuilderCallsMatchTools: PASS
TestM35Schema: does not exist
python3 scripts/e2e-spec.py bin/ship                 all checks passed
python3 scripts/e2e-conduct.py bin/ship              all checks passed (23 checks)
python3 scripts/e2e-crew.py bin/ship                 all checks passed
python3 scripts/compat-check.py <0.3.5> bin/ship     all checks passed (87 PASS; 0.3.5 built from branch 3.5 in a scratch dir)
```

Nothing is red. Net non-test Go lines against `3.5` (`git diff --numstat 3.5 -- '*.go' ':!*_test.go'`):
**+3,416 / -145 = +3,271**, which is 271 over the +3,000 target. The biggest files: `conductor36.go` 848, `health36.go` 405,
`plan.go` (spec) 212, `spec35.go` 199, `conduct/conduct.go` 191, `setup36.go` 162, `ops.go` 155, `conduct/agy.go` 134.

## Owner test (brief section 8.3)

1. Reinstall: `cd ~/Projects/ship-m36 && go build -o bin/ship ./cmd/ship && ./bin/ship connect antigravity && ./bin/ship connect antigravity --project ~/Projects/ship-bench`, then restart the App.
2. Clean ship-bench to just `docs/spec.md` (Gym Widget). In a new conversation: `/ship build docs/spec.md`. One message comes back with the design, plan, health line, preset floor and questions. Answer, then say "just build it".
3. Expected: the Lead only pumps `ship_next`; Builders write all code; setup runs without the Lead; each part is committed on `ship/spec`; the final report has proof per line and the assumptions.
4. Record: whether the final tree builds, SPEC VERIFIED, quota before and after (`ship meter quota N` at start and end), Builder starts, Lead-built tasks (should be 0), takeovers (should be 0), minutes (`ship stats --spec docs/spec.md`). Compare with the 0.3.5 runs.
5. Headless probe: `ship doctor --runner agy`, then `ship conduct docs/spec.md` on a fresh clone of the same spec.

## Known risks

- Headless `agy -p` has had non-TTY output problems (antigravity-cli issue #76). Automated loops on consumer sign-in may be rate-limited or questioned under the terms, so `conduct.max_parallel` defaults to 1 and the pump stays the default runner.
- `/run-workflow` custom-subagent selection is unverified. The workflow template is experimental.
- A flash (lite) Builder may produce weaker code. The one-step escalation to `ship-builder` and the owner's bench decide whether `team.builder_model: auto` stays the default.

## Known limits

- `ship doctor --runner agy` cannot prove MCP servers load in headless runs; the owner test does.
- No runners for other vendors, no parallel parts, no auto-merge of `ship/<spec>` (out of scope for 0.3.6).
- The scripts use shell fixtures, so no real toolchain, preset detection or model is exercised; the owner test is the first real run.
- The net Go line count is over the target by 271 lines.
