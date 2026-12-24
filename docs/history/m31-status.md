# M3.1 status (engine 0.3.1)

Branch `m31`, from the 0.3.0 commit on `m3`. Built on 17 December 2026 after the owner's first App tests of 0.3.0 ([plan](m31-plan.md)). Nothing here is installed or tagged; both are owner steps.

## What changed

| Part | What it does |
|---|---|
| Reviewer off by default | Charter `"review": "on" \| "off"` (absent means off). With it off, a **standard**-risk item whose checks all pass ends **CHECKED, NOT REVIEWED** (new terminal status `checked`), never VERIFIED. The briefing says `Review: off…`, the next action skips `ship_review_request`, and `ship doctor` shows the setting. Routine work is unchanged. **Sensitive** work still needs a review or the owner's waiver. A review that was requested and passes still verifies. Turning review off from an approved `on` needs `approve-charter`; turning it on is a tightening. A value other than `on` or `off` is refused. |
| `ship commit ITEM` | Owner-only. For a VERIFIED or CHECKED build/debug item whose checkout still matches its finish snapshot, it stages and commits only the files the item changed (`--dry-run` previews, `--message` sets the text; the default is drafted from the summary and criteria). Your other uncommitted changes stay as they are. It runs your repository's hooks, never pushes, amends or switches branch, and records an intent/done effect so an interrupted commit is inspected before any retry. Refused when the item is waiting for review, the checkout changed (it names the files), the files are already committed, or the Lead runs it. The finish result tells the Lead to suggest the command. |
| Old waiting items | An item that has waited for the owner's review for more than 3 days is counted in the briefing, not named, so it isn't raised at the start of every conversation. |
| Slow Builder starts | `ship stats` counts Builders that claimed their packet more than 90 seconds after it was issued, the trace a `NO TOOLS` re-invoke leaves. |
| Skill | Trimmed to 7,544 bytes and taught the review-off result and the commit suggestion. |

## About the empty `notes.md`

SHIP never creates a `notes.md`. The Lead (or the App) wrote it in the repository root, where it joins the snapshot because the default scratch globs cover `notes/**`, `scratch/**` and `*.notes.md` only. Add `"notes.md"` to `scratch` in the charter to keep it out.

## Local checks on this candidate

Development checks, not a SHIP verdict.

- `go vet ./...` and `go test -count=1 ./...`: pass. Existing review-gate fixtures set `"review": "on"` explicitly; new cases cover review off (standard ends CHECKED, routine VERIFIED, sensitive still needs a review, next action and briefing, validation and approval), `ship commit` (only the item's files, an owner edit left alone, drift refused, hook failure leaves nothing committed and a retry works, owner-only, refused while waiting for review) and the old-item briefing.
- `scripts/e2e-crew.py bin/ship`: all checks pass, including a crew item that ends CHECKED, then `ship commit --dry-run`, the commit, and the refusal of a second one.
- `scripts/compat-check.py` against 0.3.0, 0.2.8 and 0.2.7 binaries: all pass. New rows: the old binary reads a CHECKED log (`status`, `handoff`, `stats`, `log`) and never calls it VERIFIED (it re-finishes it as ready for review); the new binary's `ship commit` reads it.

## Limits

- Review off lowers what VERIFIED can mean only by never saying it: the item reads CHECKED. The owner can still turn review on per repository.
- `ship commit` uses your git identity and hooks; if either fails the files stay staged and nothing is committed.
- Not yet run in the App: F0, H, I, J and K from the [M3 test prompts](m3-test-prompts.md).

## Owner steps

Install: `cd ~/Projects/ship && git switch m31 && go build -o bin/ship ./cmd/ship && ./bin/ship version` (expect `ship 0.3.1`), then `./bin/ship connect antigravity` and, per repository, `ship connect antigravity --project DIR`. To turn review on for a repository, set `"review": "on"` in `.ship/charter.json`. Rollback: the pinned 0.3.0 or 0.2.8 binary's `connect antigravity`, then `--project DIR`.
