# M3.3 status (engine 0.3.3)

Branch `m33`, from the 0.3.2 commit on `m32`. Built on 17 December 2026 as the small speed and robustness pass. Nothing here is installed or tagged.

## What changed

| Part | What it does |
|---|---|
| Shorter command output | `ship_run` shows a passing run with parsed test counts as a 600-byte tail (was 4 KB) and a failure as at most 2.5 KB. The run output is re-read on every later turn, so this is the cheapest token saving. The full output stays in the evidence blob; the evidence signature and every verdict are unchanged. |
| Release publish step | The release workflow's Publish step is safe to rerun: a release a failed attempt left half-made is completed with `gh release upload --clobber` instead of failing on "already exists", and it retries three times with a pause. |

## Checked and left alone

- **Large repositories.** A synthetic repository of 21,000 tracked files plus an ignored `node_modules` of 5,000 files starts an item in 0.6 s, so snapshots scale to a major project. Nothing to change.
- **Reviewer packet.** Its diff is already capped at 30 KB; the 52 KB seen in F was that cap plus the criteria, callers and the Tasks section. With the Reviewer off by default the cost is paid only on sensitive work or when you turn review on. No change.
- **Builder `ship_outline` (`ast-grep`).** Builder file reads aren't visible to SHIP, so there is no evidence yet that reads dominate. Not built; the 0.3.2 brief A/B stats show Builder calls and lines and will say whether it's worth it.
- **Skills frontmatter and the shared token budget.** These can only be probed in the Antigravity App, not from the engine. Still open.

## Local checks

Development checks, not a SHIP verdict: `go vet`, `go test -count=1 ./...` and `go test -race ./...` (results in the thread), plus a new test that holds the output shapes (short on a pass, capped on a failure).

## Owner steps

`git switch m33 && go build -o bin/ship ./cmd/ship && ./bin/ship version` (expect `ship 0.3.3`), then `./bin/ship connect antigravity` and `--project DIR` per repository. For a major project, if a Builder task needs more than 20 minutes, raise `"team": {"builder_deadline_min": 40}` in `.ship/charter.json`; that needs `ship decide ITEM approve-charter`.
