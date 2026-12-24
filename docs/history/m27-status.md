# M2.7 status: cheaper starts, sharper reviews, a meter

12 December 2026 · branch `m27` (from local `main` at 89cfd18) · engine `0.2.7`

M2.7 follows [the 2.7 final build plan](https://claude.ai/artifact/1MaNE3UeeZpdcGwygmUm24). It folds in the research ideas (ledger line, disclosures, confidence routing, schema budget) as well as Astra's build plan in [m27-build-plan.md](m27-build-plan.md). The rule for VERIFIED is unchanged. Event log changes are additive, new tool arguments are optional, and 0.2.6 reads every log 0.2.7 writes. The App runs (scenarios A to E) are still to do; see [the test prompts](m27-test-prompts.md).

## What changed

| Area | Behaviour now |
|---|---|
| Search budget (D1) | The 15-search cap per packet holds across processes. Two Reviewer servers, or a restarted one, share one budget, because the check runs under the log's file lock (`record.AppendSideIf`). The race test accepts exactly 15 of 30 parallel searches. |
| Server log (D1) | Each `servers.jsonl` line records the engine version and the resolved binary path, so a run can be tied to the build that served it. |
| Start map (D2, D5) | A new Answer, Build or Debug item starts with **Likely files**: at most three, with reasons, labelled "a starting point, not a limit". The builtin map ranks by file name, directory, declarations, HTML ids and selectors, storage APIs and working changes. It skips generated folders, lockfiles, binaries and scratch notes. Large repositories return a partial result. `.ship/project.json` can set `"context": {"provider": "graphify" \| "codebase-memory" \| "auto" \| "builtin" \| "off"}`. A stale, missing, slow (over 5 s) or broken provider falls back to builtin with a note, and never blocks start. A word written as a code name (`Add`, `get()`, "Fix Add:") is kept even when it is also a common verb. |
| Build next step (D2) | With no criteria, the Build briefing asks for one short proposal, then says to end the turn without calling `ship_status`. Once the user's agreement is recorded, it shows "Latest user decision" and says "Don't ask again". |
| Briefing (D3) | Stable lines first (repo, guard, adapters, done checks), then the item. A ledger line says the work is recorded and, for standard and sensitive items, checked by an independent Reviewer. The **Skills for this step** line names exact `SKILL.md` paths from the roots the App loads (`.agents/skills`, `~/.gemini/config/skills`, plugin skills), skipping symlinks, which the App doesn't follow. Other open items are limited to 3 from the last 7 days, and older ones are counted. PreInvocation injects again only when its note changes. |
| Skill (D3) | Adds call cards for the six Lead tools, so schemas need reading only if a call is refused. Also adds rules: skip other tools' startup routines (codebase-memory's `list_projects`, `index_status`, `get_architecture`) during /ship; ask one design question, then end the turn; read only the named skill files; keep notes under `notes/`; run installs with `purpose=check`; pass disclosures at finish. The skill is 6.6 KB, up from 5.5 KB. |
| Schema budget (D3) | `internal/mcp/budget_test.go` fails if a role's schemas, or one tool's, grow more than 5% over `testdata/schema_budget.json`. It also fails if a call shown in the skill, the Reviewer role or the packet footer uses an argument the server doesn't advertise. |
| Meter (D4) | The workspace hook records each tool call's class (read, search, write, run, schema, skill, graph, ship, agent, other), a repository-relative path, line range and actor to `projects/<pid>/meter.jsonl`, rotated at 4 MB. It never stores file contents, commands or output. `ship stats` adds pre-start calls, calls by class and actor, distinct files, ranged versus whole reads, schema reads, skills read versus named, and edits after VERIFIED. `"meter": false` in project.json turns it off. A meter failure never changes a hook decision. |
| Setup (D6) | A `purpose=explore` run that installs packages gets a hint to use `purpose=check`. A failing run that printed a usage line gets a usage hint. **The `setup` purpose was cut** (cut 4 in the plan): old explore calls keep working, and nothing new is needed from clients. |
| Reviewer reads (D7) | `ship_search(packet, path, lines={start,end})` returns up to 100 numbered lines (16 KB) of one file as reviewed. It refuses symlinks, directories, submodules and binaries, and counts against the same 15 searches. |
| Callers (D7) | Packet references find the enclosing function when only its body changed. They skip added lines, definitions and comments, and allow up to 12 hits per symbol. With a provider set, graphify or codebase-memory callers are added and re-checked against the frozen tree. Hints that can't be found there are dropped and counted. The packet says the list may be incomplete. |
| Notes (D7) | A report rejected for changed files that look like notes (a `.md` or `.txt` file at the root, or with a note-like name) names them, shows the effective scratch globs, and says SHIP never hides or moves them. |
| Tests changed after RED (D8) | The packet lists test files changed between each criterion's RED tree and the reviewed tree, including renames, with a diff of up to 8 KB. It shows "unknown" if the RED tree is gone. The Reviewer checks that changed tests still prove their criterion. |
| Confidence routing (D8) | A Reviewer sets `confidence` on each finding. If every open blocking finding at standard risk is a cited P1 with low confidence, the gate becomes **Ready for review** with an owner question (`dismiss-finding` or `review-accept`) instead of a fix round. Low confidence never reaches VERIFIED on its own. |
| Half rounds (D8) | A narrow delta round counts as half a review round: it touches no new files and changes at most 200 lines. A wide delta counts as a full round. The briefing and stats show, for example, "1.5 of 2 review rounds used". |
| Disclosures (D3) | `ship_finish` and `ship_review_request` take an optional `disclosures` text: special cases, skipped checks, stubs, tests changed after RED. It is recorded, shown to the owner in the handoff and to the Reviewer as "a claim to check, not a fact". It is never a gate. |
| Doctor (D9) | `ship doctor` checks the skill folders: symlinked roots or skills (with the copy command that fixes them), dangling links, missing frontmatter, shadowed names, and skills in `~/.gemini/skills`, which only the CLI loads. It also suggests a done check when the charter has none and a test command is detected, lists opted-in repositories whose Reviewer role pins another version, and notes a codebase-memory section in `~/.gemini/GEMINI.md` (it never edits that file). |
| Release (D10) | `scripts/smoke-install.sh` serves the built tarballs on localhost, runs `install.sh` into a throwaway HOME, and checks the version, the skill, the MCP entry, the Reviewer's pinned command and `--undo`. The release workflow runs it before publishing. `install.sh` accepts `SHIP_BASE_URL` for this. |
| Compatibility (D10, D11) | `scripts/compat-check.py OLD NEW` runs a mixed-version matrix in throwaway homes. |

## Checks run (local development checks, not SHIP verdicts)

- `go vet ./...`, `go test -count=1 ./...` and `go test -race -count=1 ./...` pass. The search budget, meter and PreInvocation race tests pass with `-race -count=20`. `go build -o bin/ship ./cmd/ship` builds 0.2.7.
- New tests: `internal/engine/m27_test.go`, `internal/engine/briefing27_test.go`, `internal/codemap/codemap_test.go`, `internal/mcp/budget_test.go`. They cover the search budget across servers and under race, frozen line reads and their refusals, same-file callers, graphify callers, tests changed after RED (including renames), low-confidence routing, delta round accounting, notes hints, disclosures, meter classes and stats, meter failure and latency, install and usage hints, the doctor checks, briefing order, skill paths, recent items, PreInvocation re-injection, the map scenarios A and B, providers with timeouts and fallbacks, and the schema budget.
- `scripts/compat-check.py` with 0.2.6 (built from `main`) and 0.2.7: 30 of 30 checks pass.
  - 0.2.7 resumes a 0.2.6 RED item and finishes it VERIFIED, and 0.2.6 reads it back.
  - A 0.2.7 standard item goes through two review rounds, with disclosures, a line read and a delta. 0.2.6 `status`, `handoff`, `stats` and `log` read that log.
  - A 0.2.6-style pattern search works on 0.2.7.
  - A 0.2.6 server ignores the new `disclosures` argument.
  - 0.2.6 starts in a repository whose project.json has the 0.2.7 `context` and `meter` settings.
- `scripts/smoke-install.sh` passes against locally built 0.2.7 tarballs, and fails as it should on a bad checksum.
- `ship doctor` with the 0.2.7 build ran read-only (temporary SHIP_HOME) against `~/Projects/ship-bench`. It found 11 CLI-only skills in `~/.gemini/skills`, a missing done check (`npm test`), and the GEMINI.md codebase-memory note.

## Upgrading from 0.2.6, and rolling back

- Install: `go build -o bin/ship ./cmd/ship && ./bin/ship connect antigravity`, then `ship connect antigravity --project DIR` in each opted-in repository. The second command writes the new Reviewer role pinned to 0.2.7. `ship doctor` lists repositories still pinned to 0.2.6.
- Open 0.2.6 items continue on 0.2.7, including RED checkpoints.
- Roll back: run the 0.2.6 binary's connect (`~/.local/share/ship/bin/ship-0.2.6-*  connect antigravity`, then `--project DIR`), or use `ship connect antigravity --undo`. 0.2.6 can finish items 0.2.7 started. It ignores disclosures, the map and the meter, and counts each delta round as a full round.

## Not yet proven

- Agent behaviour in the Antigravity App, for scenarios A to E in [m27-test-prompts.md](m27-test-prompts.md). This includes whether the call cards remove schema reads, whether the Lead stops after one design ask, whether the Reviewer uses line reads and confidence, and whether the meter sees the App's tool names as expected.
- The codebase-memory provider against a real index during an App run (it is tested with a fake CLI). graphify is tested with fixture graphs.
- Whether the half-round rule feels right to the owner. It changes how fast the round budget runs out.

## For M3

`internal/codemap` is a standalone package with a provider interface. The meter's `meter.jsonl` and `servers.jsonl` give per-run data for M3's measurements. The compatibility script and installer smoke test are reusable for each release.
