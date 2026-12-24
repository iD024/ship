# SHIP 0.3.1 plan

Branch `m31`, from the 0.3.0 commit on `m3`. Written 17 December 2026 after the owner's first App tests of 0.3.0 (A, B, C/D, F, G). This is a plan, not a schedule: nothing here is built yet.

## What the 0.3.0 tests showed

- The crew works in the App. F ran 4 tasks in 3 waves with 4 Builders, no retries and no early polls, and ended VERIFIED after one review. Two Builders overlapped for 46 seconds.
- Finished work stays uncommitted in the checkout, so the next item starts from a mixed tree. (Not committing was a deliberate design rule, see below.)
- The Reviewer costs a lot for what it adds on small work: F's packet was 52 KB and the Reviewer made 14 searches.
- One Builder start replied `NO TOOLS` and worked after one re-invoke (1 of 5 starts). One Reviewer start also needed a re-invoke in B.
- Every briefing repeats the same stale `ready_for_review` item from 12 December. Item `it_01M9K72B…` is still open and is mentioned in A, B, C and G.
- F started on a tree that already held earlier edits, so it isn't a clean baseline for F vs F0.
- Not yet tested in the App: F0, H, I, J, K, and the crew parts of E.

## Decisions (the owner's, 17 December)

1. **Reviewer on/off.** Add a setting to turn the Reviewer off. It starts off for now. (The owner said "for now turned it off"; I read that as the default being off. Say so if you meant only your own repository.)
2. **An item with review off ends as "Checked, not reviewed", never VERIFIED.** Every check still runs on the exact current code. A banner says no independent review happened.
3. **No lighter Reviewer mode yet.** On and off only.
4. **Commits.** SHIP still never commits on its own. The owner runs `ship commit ITEM` after the work is done. The Lead suggests the command and a drafted message once the item is finished.

## Work

### 1. Review setting

- Charter: `"review": "on" | "off"` (absent means off in 0.3.1, so existing repositories stop paying for review).
- **Turning it on is a tightening; turning it off is a relaxation.** So the charter treats `off` the same way as the other relaxations: an agent can't change it, and only `approve-charter` (the owner) can. The default of off needs no approval because the owner chose it.
- `reviewGate` (`internal/engine/review.go`): when review is off, skip the review requirement for standard risk. A review already requested or reported on the snapshot is still honoured, and a blocking finding still blocks.
- **Sensitive risk still requires a review**, or the owner's waiver, even when the setting is off. Switching the Reviewer off must not weaken the sensitive path.
- Result status for an off item: add `checked` as a terminal status, rendered as "Checked, not reviewed (review is off)". Compatibility needs a test: 0.3.0 and 0.2.8 must read a log with this status without crashing or showing it as VERIFIED (extend `scripts/compat-check.py`). If an old binary can't read it safely, fall back to `ready_for_review` with the same banner.
- Briefing and skill: the Lead doesn't call `ship_review_request` when review is off. The skill stays under 7,577 bytes.
- `ship doctor` and the briefing say whether review is on or off.
- Crew items: same rule. A Builder's own checks and the integration reruns still run.

### 2. `ship commit`

- `ship commit ITEM [--message "…"] [--project DIR]`, run by the owner in a terminal (refused from the Lead, like `ship clean`).
- Only for an item that finished VERIFIED or Checked, whose snapshot still matches the checkout. If the checkout changed since, refuse and say which files differ.
- Stages and commits **only the files in the item's verified snapshot**, with the drafted message. Your other changes stay unstaged. Nothing else: no push, no amend, no branch change, no hooks skipped.
- The draft message comes from the item's goal and criteria. The Lead puts the suggested command in the finish report: `ship commit <item> --message "…"`.
- Recorded as an effect (intent, then done), so an interrupted commit is inspected before any retry.
- It adds no commit trailer or tool name of its own. The owner can pass `--message`.
- Tests: commit only the item's files while an unrelated edit stays unstaged; refuse on drift; recover from an interrupted commit; refuse from the Lead.

### 3. Fixes from the notes

- **Stale items.** The briefing lists old `ready_for_review` items on every start. Show them once, then only a count, and let `ship decide ITEM cancel` close them in bulk (`ship decide --stale`, owner-only).
- **Empty `notes.md` in the repository root** appeared in the F notes. Check whether SHIP or the Lead creates it; if so, stop.
- **Builder `NO TOOLS`.** Keep the free re-invoke. Make the Builder message and the stats show the count, so the 1-in-10 release threshold can be measured without reading transcripts.
- **Meter OFF** on a crew run: `ship stats` says "no hook seen" because hooks don't fire in subagents. Say plainly which numbers are Lead-only.

### 4. Finish the 0.3.0 tests

Run on the new binary, from `m3-baseline` each time, and send the stats:

- **F0** (parallel off) and `ship stats F --compare F0`. This decides the default for `team.parallel`.
- **H** (integration-only failure), **I-a/I-b**, **J** (close the App mid-wave) and **K-1**.
- The decision rule from the M3 plan still applies: if F is slower than F0, or uses more than 1.5 times the calls, `team.parallel` defaults to off.

## Out of scope

A lighter Reviewer mode, auto-push, auto-commit, and any change to who may approve a review, waive a check or lower risk.

## Release checks for 0.3.1

- `go vet`, `go test -count=1 ./...`, `go test -race ./...`, the budget test, `scripts/e2e-crew.py` (add a review-off case and a `ship commit` case), `scripts/compat-check.py` against 0.3.0 and 0.2.8 in both directions, `scripts/smoke-install.sh`.
- Blockers: a VERIFIED without a review while review is on; an item with review off reported as VERIFIED; `ship commit` staging a file outside the snapshot or committing from the Lead; the Reviewer turned off by an agent; sensitive work finishing with no review and no waiver.
- Tag through the existing workflow only after the owner approves. The owner runs `git push`.
