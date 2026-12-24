# M3.2 status (engine 0.3.2)

Branch `m32`, from the 0.3.1 commit on `m31`. Built on 17 December 2026 to the approved [0.3.2 plan](m32-plan.md) (coding skills for the Builder). Nothing here is installed or tagged. **The brief is off until the A/B below passes**, so installing 0.3.2 changes nothing for you until you turn it on.

## What changed

| Part | What it does |
|---|---|
| The builder brief | 1,463 bytes (about 365 tokens), embedded in the engine (`assets/brief/builder-brief.md`). An options ladder (don't build it, reuse, standard library, installed dependency, minimum code), surgical-change rules, a never-cut list, three test anti-patterns and a report rule. Credits (MIT) sit beside the embed: Ponytail, Matt Pocock's skills and the Karpathy guidelines. A test holds it to 1,600 bytes and checks it names no tool a Builder can't call. |
| Where it goes | Into a **Builder's task packet** as a "How to build" section after the standards, and **once** into the Lead's plan result, the first time criteria are recorded on a Build or Debug item that the Lead builds alone (no crew plan). Never the skill (still 7,544 bytes), never the briefing, never Answer or Design items, and not the Lead of a crew. |
| Setting | Charter `"brief": "on" \| "off"`. Absent means off. Turning it on needs no approval. Any other value is refused. |
| New-dependency note | A change that adds a dependency to `package.json`, `go.mod`, `Cargo.toml`, `Gemfile` or a `requirements*.txt` gets a note: in the finish result's proof, in a Builder's wave integration text, and in `ship stats`. A note, never a block. |
| Stats for the A/B | `ship stats ITEM` adds `Change: files, +added/-removed lines; tests: files, +/- lines` and `New dependency: …` for the item, plus lines and new dependencies per Builder task. `ship stats A --compare B` adds lines added, removed and test lines added. |

## Local checks on this candidate

Development checks, not a SHIP verdict.

- `go vet ./...`, `go test -count=1 ./...` and `go test -race ./...`: pass (results below).
- New cases: brief size and tool names; off by default and never in the briefing; once for a solo Build and Debug item and not repeated; not given to the Lead of a crew but present in the Builder's packet; packet unchanged with the brief off; a bad charter value refused; manifest parsing and new-dependency detection in a real git repository; stats showing change size and a new dependency.
- `scripts/e2e-crew.py bin/ship`: all checks pass, including a "builder brief" scenario with the setting on and off.
- `scripts/compat-check.py` against 0.3.1, 0.3.0, 0.2.8 and 0.2.7: all pass. New row: a 0.3.x Builder server reads a 0.3.2 packet that carries the brief.

## The A/B you run before it is the default

On ship-bench from the same baseline each time: C (solo build), E (solo debug) and F (crew), brief off then on, two runs each, 12 App runs. Turn it on with `"brief": "on"` in `.ship/charter.json`. Compare with `ship stats ITEM --compare OTHER`.

Keep it on if lines added drop by 20% or more, total calls (Lead plus Builder) don't rise more than 10%, and no criterion, finish or integration result gets worse. If it fails, it stays off and we try the test-quality lines alone. The result holds for the model you run in Antigravity (note which one); the published numbers are Claude-only and unmeasured on Gemini.

## Limits

- The evidence for the brief is the plan's cited benchmarks, not a SHIP run. Skills hurt on average when injected blindly, which is why it ships off.
- Dependency detection reads the manifests' declared names only: it doesn't resolve lockfiles or catch a dependency added in `pyproject.toml`.
- Not yet run in the App: F0, H, I, J and K (see the [M3 test prompts](m3-test-prompts.md)), and the 12 A/B runs.

## Owner steps

Install: `cd ~/Projects/ship && git switch m32 && go build -o bin/ship ./cmd/ship && ./bin/ship version` (expect `ship 0.3.2`), then `./bin/ship connect antigravity` and, per repository, `ship connect antigravity --project DIR`. Rollback: the pinned 0.3.1, 0.3.0 or 0.2.8 binary's `connect antigravity`, then `--project DIR`.
