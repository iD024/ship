# M3 status: parallel Builders (engine 0.3.0, in progress)

Branch `m3`, from the 0.2.8 commit `c276e16`. The engine version stays 0.2.8 until the Day 12 freeze. Nothing here is installed.

## Day 1 · Host probes: go

See [m3-probes.md](m3-probes.md). All headless gates passed: isolated subagents can write with `read_file, write_file, edit_file`; the older names are aliases; a misspelled tool fails at start; two subagents run concurrently; isolated servers connected in 12 of 12 starts. Two design consequences: Builders share one server process per conversation, so the engine attributes Builder calls by packet id; Antigravity's `branch` mode starts from committed HEAD and isn't cleaned up, so SHIP manages its own worktrees. The App-only checks (prompts, side-by-side cards, Stop) are still to run.

## Day 2 · Task plan and waves: done

- `ship_record` takes `tasks` with `kind=criteria` (in the same call as the criteria) or alone with `kind=plan`: `{id, title, criteria, writes, depends_on, serial}`.
- `internal/engine/plan.go` validates a plan and lays it out: at most 6 tasks; unique short ids; each task names its criteria (a task without its own check can't be proven alone, except a lead-first task) and each criterion belongs to at most one task; write sets are repository-relative paths or globs (`*`, `?`, `**`), never `..`, `.ship/` or `.git/`; dependencies must exist and be acyclic.
- A task that writes a dependency manifest or lockfile is lead-first: the Lead does it before wave 1.
- Waves are topological layers split greedily by write-set overlap, serial tasks and the 2-Builder cap. Overlap is exact between a glob and a literal path, existing or not, and conservative between two globs (an existing file matching both, or nested literal prefixes). Each later task says why it waits.
- A criterion no task owns is an integration criterion.
- A plan qualifies for a crew when a wave holds two tasks, the crew tasks write 4 or more files, and the Builder role is installed (`.agents/agents/ship-builder.md`; Day 5 adds the pinned-binary check and Day 8 the charter's `team.parallel`). Until then the result says `Crew: unavailable (…)` and the Lead builds the tasks in order.
- An invalid plan refuses the whole call: criteria sent with it aren't recorded.
- Compatibility: tasks ride on the existing `plan` event beside one step per task, so no new event kind was needed. A 0.2.x reader ignores unknown event kinds and unknown fields anyway (checked in `state.go` and `record`). Checked with the installed 0.2.7 binary: it shows a 0.3.0 task plan as steps and finished the item VERIFIED. Items with steps only brief exactly as on 0.2.8 (`testdata/steps_only_briefing.golden`, generated on `c276e16`).
- The `ship_record` schema grew by 548 bytes for `tasks` (budget updated deliberately; Gemini needs the item properties named).

Checks: `go vet ./...`, `go test -count=1 ./...`.

## Next

Day 3: `internal/worktree` (base commit from the snapshot, task worktrees under `.ship/wt/`, commit, merge with abort, apply, remove) and effect intents with recovery.
