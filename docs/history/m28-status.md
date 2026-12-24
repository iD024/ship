# M2.8 status: fixes from the 0.2.7 test runs

12 December 2026 · branch `m28` (from `m27`) · engine `0.2.8`

0.2.7 was tested in the Antigravity App with three runs: an Answer, a Debug, and a standard Build that continued in a new conversation. Resume, the single design ask, the start map and the review all worked. 0.2.8 fixes the gaps those runs showed. It adds no tools or arguments. The rule for VERIFIED is unchanged, and event logs are unchanged. 0.2.7 was never published, so 0.2.8 is the first release with the M2.7 work ([M2.7 status](m27-status.md)).

## What changed

| Gap in the 0.2.7 runs | Behaviour now |
|---|---|
| The Answer run called codebase-memory's `list_projects` before `ship_start`. That server's own instructions say to call it first. | The skill now opens with "Your first tool call is `ship_start`. Nothing before it", and names those tools and says their instructions don't apply during /ship. Before, the skip rule sat inside rule 1, after the agent had already acted. |
| Every run read whole files, including the 600-line `styles.css` and the 270 to 330-line test files. | **Likely files** now shows each file's length and the line of each matched name, for example `src/app.js (275 lines): has renderCountsAndFilters (L52)`. Files over 150 lines get "Read files over 150 lines in ranges around the named lines, not whole." The skill's reading rule says the same, including for stylesheets and test files. |
| The Debug run loaded `taste-skill` and `web-design-guidelines` (about 150 lines) to restore missing markup. | UI design skills are named for Build only. Debug gets `systematic-debugging`. |
| The first Reviewer reported NO PACKET; the retry worked. | `servers.jsonl` showed the Reviewer's server starting only at the retry, and the next review in the same App session reused it. So the first start in a conversation can begin before its tools load. SHIP can't change when Antigravity starts the server. Instead, the retry is now part of the engine's instructions: the packet message, and the Lead's status while waiting, both say to invoke the Reviewer once more after NO PACKET. The skill already retries once and then names the cause, so this is reliable but costs one extra subagent call. |
| The Lead called `ship_status` while the Reviewer worked. | The skill says to end the turn after invoking the Reviewer. If the Lead polls anyway, the answer is a short note, not the full briefing: whether the packet has been fetched, the searches used, the deadline, "end your turn now", and the NO PACKET retry. The owner's CLI `ship status` still prints the full briefing. |
| The UI audit failed with a usage error every time, and the retry audited only `index.html`. | For an argparse-style refusal, the usage hint now names the positional arguments, lists what was refused, and says to run once per path (separate `ship_run` calls) instead of dropping paths. The skill says the audit script takes one path per run, to run it for each changed UI file, and that its score is a hint, not proof. |
| The Debug run opened a new item while an older item on the same bug waited for the owner's review. | When a new request overlaps an open item, the briefing says so. If that item waits for the owner, it names `ship decide <item> review-accept` or `cancel`, and asks the Lead to check with the user before redoing the work. Items waiting for the owner are listed with those commands. `ship status --project` marks them "waiting for you". PreInvocation no longer tells the Lead to "/ship continue" an item only the owner can close, and it prefers an item the Lead can act on. |
| Test 3 finished VERIFIED with two real P2 bugs that were easy to miss. | The result reads "VERIFIED with N caveat(s)" and lists each one, with the instruction to report them as known issues for a new item. P2/P3 still never block (option 1, pending the owner's choice). |
| One test covered the whole UI side of a 550-line feature. | The skill asks for each behaviour to have its own test, so a failure names the behaviour. This is guidance only; the engine doesn't enforce it. |

## Checks run (local development checks, not SHIP verdicts)

- `go vet ./...` and `go test -count=1 ./...` pass. `go test -race -count=1 ./...` and the race fixtures with `-race -count=20` pass.
- New tests are in `internal/engine/m28_test.go` (the waiting note, caveats in VERIFIED, the argument hint, repeat and owner-waiting items, PreInvocation choice, Debug skills) and `internal/codemap` (`TestRenderLinesAndAnchors`). One existing test, `TestReviewPacketShowsChangeAndCallers`, now expects the short waiting note for the Lead and the full briefing for the CLI.
- `scripts/compat-check.py`: 30 of 30 checks pass for 0.2.7 → 0.2.8 and for 0.2.6 → 0.2.8.
- `scripts/smoke-install.sh` passes for locally built v0.2.8 tarballs.
- The skill is 7.4 KB, up from 6.6 KB. Tool schemas are unchanged, and the schema budget test passes.

## Not yet proven

- The App runs. Rerun scenarios A, B and C from [the M2.7 test prompts](m27-test-prompts.md). Check four things: no `list_projects` before `ship_start`; no whole read of `styles.css`; no `ship_status` while the Reviewer works, or only the short note; and the UI audit run once per changed file with no usage error.
- Whether the Reviewer's first start always misses its tools. One run showed it, and the M3 probes are checking how Antigravity starts subagent servers.
