# SHIP M2.7 build plan · engine 0.2.7

## Context

12 December 2026. Budget six solo engineering days for the core patch from local main at 89cfd18. Make the missing-counts Debug task cheaper while preserving its intentional RED, real-page GREEN and independent review. Reserve two of those days for the baseline and candidate App passes, one run per scenario per version. Day 5 is for mixed-version and installation checks. The three implementation days assume a usable App and a prepared fixture. A cold bench, a store-lock repair or an App failure can consume day 7. The previous plan also included a durable chat-approval protocol, new evidence capture and a new finish gate. Delivering and qualifying that whole set in six days is unrealistic. All work below is proposed. Installation, live item decisions and publication stay with the owner.

## Evidence

| Evidence from the supplied files | Consequence for 2.7 |
| --- | --- |
| In test-1, the new app and desktop redesign reached VERIFIED at routine risk. A later edit made AC1 stale and SHIP required another pass. The design request appeared twice around a status lookup. | Keep stale-proof rejection. Make the design prompt and engine's next action agree, including after resume. |
| The first build installed jsdom under explore and changed the dependency manifests. UI helper invocations also spent runs recovering from usage errors. | Distinguish setup from proof. Give a short usage hint when a helper actually returns one. |
| In test-2, the standard Debug item restored missing count elements. The focused check went from 1/2 to 2/2, the suite passed 6/6, and the independent packet passed in round one. AC2 explicitly set expect_red=false. | Preserve intentional RED for criteria that require it and current GREEN for both criteria. Keep the real-page test. The evidence establishes the missing markup, not who removed it. |
| Before criteria, the debug Lead read six project files totalling 1,432 lines, including all 600 CSS lines. The opening trace lists six distinct Lead schema files, two status calls before start and two graph administration calls. The export repeats portions of the run. | Measure startup from the first prompt, including pre-start work. Distinguish tool invocations, distinct files and repeated renderings. The draft's approximate totals are comparison hypotheses. |
| The packet included an empty root test-2.md and the Reviewer searched it and test-1.md. It also requested broad matches and opened output files and source ranges. An older item's status recorded three rejected reports. | Fix note placement and frozen navigation independently. Seeing a note in a passing packet differs from a rejection. The Reviewer section contains 18 pattern arguments. That counts attempts visible in the export; server-side reservations and binary version still need confirmation. A stale pin is one possible explanation. |

Use the two supplied App exports as observations. Attribute counts to a version only when the resolved binary or server record identifies it. Record missing ranges, actors, versions and frozen inputs as **unknown**.

**What already ships.** The current packet builds and renders frozen text references before the diff. Its lookup skips every changed file, including unchanged call sites inside those files. The stale-report message already lists up to eight changed paths, followed by hard-coded scratch examples. Run evidence already records the pre-command Git tree. New charters already use project detection for npm, Go and other suites. A charter created before package.json exists can legitimately lack an npm check. These facts narrow the implementation. [Review packet and rejection](../../internal/engine/review.go) · [Run evidence](../../internal/engine/ops.go) · [Charter creation](../../internal/engine/engine.go) · [Suite detection](../../internal/policy/policy.go)

## Slices

Each day produces a testable checkpoint. JSON examples specify input shapes. MCP responses continue to use the existing text content envelope. The installed Lead instructions come from `assets/skill/SKILL.md`, and the installed Reviewer role comes from `assets/agents/ship-reviewer.md`.

### Day 1 · Establish the baseline and reproduce the shared search cap

**Files.** Record aggregates in a new `docs/history/m27-status.md`. Add a subprocess fixture in `internal/mcp/search_budget_test.go`. For a reproduced race, change `internal/engine/review.go` and `internal/record/record.go` with a focused record test. No tool fields or role changes.

**Design.** Run A–E once on 0.2.6 in a disposable checkout and home. Save the fixture commit, binary paths and versions for Lead, Reviewer and guard, role/skill revisions, model, charter and App version where visible. Count manually from first prompt through finish. Separate pre-start calls, Lead, Reviewer, schemas, spilled output, project lines read and accepted/refused searches. Count a repeated transcript rendering once. Keep private traces outside fixtures.

The current servers.jsonl records role, PID, event, time and tool count. It has no executable path or version; capture initialize.serverInfo.version and the resolved command in the controlled run. Never assign that version retrospectively to test-2.

The current search path checks a projected count and appends a side event under a process-local mutex. Test the cross-process boundary before changing it. If needed, reserve one slot by checking the packet count and appending the existing review_search event under the same store lock. Release the lock before reading the tree. A crash after reservation consumes the slot. Preserve the Lead lease and owner decision epoch.

**Criteria and tests.** Start two actual Reviewer MCP servers against one store and packet. Alternate 15 valid searches, refuse number 16, restart a server and still refuse. Separately race two calls for the last slot and require exactly one reservation. Verify a new packet starts fresh, reports still submit at the cap, and the log replays. Run the race fixture repeatedly. If the installed version is unknown, keep the historical cause open even if the race reproduces. Stop here for a cap fix if the candidate still exceeds 15.

### Day 2 · Reduce startup reads and align the Build instructions

**Files.** `internal/engine/{engine,guard,ops,handoff}.go`, a small built-in ranking helper and fixture tests in `internal/engine`, and `assets/skill/SKILL.md`. Project identity lives in the engine's projectFile and projectIDAt. Preserve schema and ID when reading an optional `{"context":{"provider":"builtin"}}` member of .ship/project.json. Existing files and omission work unchanged. Allow builtin and off. Report an unsupported provider as unavailable and omit hints; a hint failure must leave start, resume and guard identity usable. No new MCP inputs.

**Design.** On a fresh Answer, Debug or Build, attach up to three repository-relative candidate paths with one reason each. Rank request terms against paths and bounded declaration/HTML-selector samples, prioritizing changed paths. Exclude ignored, scratch, binary and generated files. List names without following symlinks or emitting file contents. Cap at 2,000 paths, 64 KiB per file and 1 MiB total; mark partial scans. For an empty or ambiguous result invite targeted search. Omit the map on resume so the current handoff leads. Start with the existing six Lead tools and a short example for the next call. Debug loads systematic debugging; the real-page test still runs for a DOM change. Repository instructions can require additional graph checks.

For an ordinary Build with no criteria, change the next-action text in handoff.go to agree with the skill. If the request needs a design choice, present one proposal and end the turn immediately. Do not call status to confirm waiting. On an affirmative reply record the existing `{"item":"…","kind":"decision","source":"user_chat","text":"<exact words>"}`, then record criteria. A revision asks once about the revised proposal. Fully specified Builds proceed as today. On resume use recorded criteria/decisions; if a proposal or reply never reached the ledger and chat context is unavailable, ask for the missing decision. Ordinary Build has no engine-enforced approval phase. Formal Design retains its existing document, review and owner-approval gates.

The Lead skill requires a concise special-case disclosure in the existing Build/Debug finish summary, e.g. `{"item":"…","summary":"Special cases: none. Restored sidebar counts."}`. Put it first so it survives the handoff preview. Test a candidate handoff with a real limitation and a legacy client omitting summary. This is a skill requirement; engine gates stay independent of agent self-report.

**Criteria and tests.** Require the store in A's top three and index.html plus its JS consumer in B's. Test empty, unrelated, large, off and config-free Answer cases. Assert unchanged project identity and guard lookup. Check call examples against tools.go. Test distinct Build/Debug next-action text, formal Design and resume after a recorded decision. Scenario C must show one ask for one accepted proposal. Surface the latest relevant recorded decision in a resumed Build briefing and verify it with an old item. No assertion about delivery exactly once across a chat crash.

### Day 3 · Keep dependency setup out of proof

**Files.** `internal/engine/{ops,proof,verification}.go`, `internal/evidence/evidence.go`, `internal/mcp/{tools,server}.go`, `cmd/ship/main.go`, Lead skill. Preserve the ordinary runner, policy and review bindings.

**Design and fields.** Add the explicit single-command form `{"item":"…","purpose":"setup","command":"npm install -D jsdom"}` and CLI equivalent `ship run ITEM --purpose setup -- npm install -D jsdom`. The current skill uses this for installs when advertised. Older explore requests keep their recorded purpose and execution semantics; for a recognized simple npm install/i/ci under explore, give the setup hint. Never rerun an installer just to relabel it. Make helper usage hints conditional on actual usage output. Apply normal approval, budget, timeout, changed-path and cancellation rules to setup. Keep the existing run-ID-only wait/cancel calls.

Reject setup with a criterion, missing command or batch at the shared engine boundary. MCP and CLI route criterion=all directly to RunCriteria, where anything other than red currently selects GREEN. Test that route before any command starts. A passing setup must remain visible as an operation while never satisfying a criterion or done check. The 0.2.6 IsPass predicate accepts engine PASS without checking purpose, and statusOf matches the normalized command and cwd. Store the real command, cwd, outcome and purpose but use a separate, explicitly prefixed setup key outside the legacy check-key domain. Exclude setup from proof selection in the candidate as well. Preserve supersession by actual later check runs, current snapshot/environment checks and policy invalidation.

**Criteria and tests.** Use fixture npm with manifests, no network. Run old explore, new setup and an ordinary check through CLI/MCP. With the same command, cwd and unchanged tree, a setup PASS must never supply a criterion or charter evidence ID, including when 0.2.6 reads a copied log. Exercise missing approval, partial writes, interruption and stale GREEN after manifest changes. Verify setup cannot generate RED. Report a partial result if the after-snapshot fails. If mixed-version proof cannot be demonstrated, cut the new enum from the patch; ship only the old-client hint and explicitly mark setup isolation outstanding.

### Day 4 · Read frozen ranges, expose callers and route notes

**Files.** `internal/engine/review.go`, `internal/snapshot/snapshot.go`, `internal/mcp/{tools,server}.go`, the Reviewer role and Lead skill.

**Design and fields.** Preserve pattern searches. Add the alternate shape `{"packet":"…","path":"index.html","lines":{"start":22,"end":40}}` to ship_search. Require packet and exactly one of pattern or lines. Range mode requires one relative regular-file path and positive inclusive integers, maximum 100 lines. Reject fixed/words in range mode. Reject traversal, symlink objects, binaries and starts past EOF; clamp end to EOF. Return numbered, fenced, redacted frozen text with path, actual bounds and a 16 KiB byte limit. Mark truncation. Validate shape before reserving a slot; each dispatched lookup consumes one shared slot even on a missing path.

Reuse the existing references function and packet section. Improve one concrete miss: include candidate calls on unchanged lines of a changed file, excluding the definition and changed hunk lines. Preserve existing supported declaration patterns and frozen-tree redaction. Bound per-symbol output and mark incomplete lookup, including ambiguous names or a truncated diff. An empty result never proves the absence of callers. The role verifies candidates and may search independently.

The Lead skill puts scratch notes in an approved notes directory, or outside the worktree when scratch is disabled. For an existing root test-2.md, name the file in the stale-report hint and show the effective approved scratch location for future notes. Keep root notes, tracked notes and indirect test inputs visible under existing snapshot rules. Never move a user's file. If a relevant edit invalidates a report, retain its rejection in history and ask for a current packet under existing round rules.

The updated role supplies the existing optional confidence field on each finding, e.g. `{"confidence":"low"}`. Require a cited low-confidence P1 to remain blocking and accept old reports with the field absent.

**Criteria and tests.** MCP fixtures check old grep, fenced HTML, redaction, backticks, bad range/path, truncation and live deletion after freeze. Both search forms share Day 1's cap. A changed function with two callers lists both; a planted missed caller produces a cited P1 and blocks finish. Snapshot/engine fixtures contrast an approved untracked scratch note, root note, tracked note, disabled/custom scratch and an untracked real test input outside scratch. Include a declared extra input: its digest can change even when the Git tree is identical. In that case name the extra path when available, otherwise report an unknown path. Never suggest placing real test inputs in approved scratch. A scratch-only edit preserves the verdict; a real input change makes proof stale. If lexical references mislead, label the lookup incomplete and keep frozen search available.

### Day 5 · Prove mixed-version operation and staged installation

**Files.** `cmd/ship/main.go`, `internal/connect/{connect,workspace}_test.go`, `internal/mcp/server_test.go`, `internal/engine/m27_test.go` (new fixtures), `scripts/install.sh`, `.github/workflows/release.yml`. No new protocol fields. Freeze the candidate, embedded assets and version in `internal/engine/engine.go` before the App comparison.

**Design.** Exercise separate 0.2.6 and candidate binaries in a temporary HOME, SHIP_HOME, PATH and fixture repo. Global connect installs the Lead binary/config and skill. Its automatic workspace refresh skips busy repos; their generated Reviewer role and guard can therefore point to 0.2.6 while a new Lead runs 0.2.7. Explicit project connect takes a separate path. Do not assume the engine enforces a per-item version pin, or use a manual refresh to make the fixture pass. Capture MCP initialize.serverInfo.version and tools/list separately per role. Old MCP decoders ignore unknown object fields. A successful call alone cannot prove a feature was negotiated. Teach roles to use the available server schema or advertised packet instructions, with pattern search on the old Reviewer. Keep six listed Lead tools, three Reviewer tools and existing unlisted compatibility calls.

| Fixture pairing | Required observation |
| --- | --- |
| Old client → candidate; candidate skill → old server | Old pattern searches, start with inline criteria, finish without disclosures, status/handoff and run wait/cancel work. On an old server the new skill uses only supported fields, follows the existing approval policy and labels setup isolation unavailable. |
| New Lead → old workspace Reviewer/guard during upgrade | Fetch the packet, use old pattern search, submit a citation and finish with current proof. Range instructions appear only where supported; old role/server must have a working path. |
| 0.2.6 item stopped at RED → candidate → restart | Same criterion definition and historical RED survive. Edit after GREEN, then require current proof. Also replay an outstanding owner decision and ensure stale approval cannot close the item. |
| Old binary reads a copy of candidate records | Inspect status/handoff and attempt finish with automatic check reruns disabled on an item whose only candidate evidence is setup. Examine evidence IDs and verdict. Verify original history is intact. Never infer safe downgrade from successful JSON parsing. |

**Criteria and tests.** In the tag workflow insert an installer smoke step between Build and Publish. Serve dist locally, use an explicit SHIP_VERSION and a narrowly scoped test download base, and exercise the existing checksum path. Assert installed binary version, embedded skill, rendered Reviewer command and effective store. A missing archive or bad checksum must fail before any installation. Test interrupted connect/retry using existing connect fixtures. Confirm busy workspace paths remain intact after global install, then refresh an idle fixture. Diagnose a missing role via tools/list and rendered config; doctor exit status alone cannot prove the App loaded a skill.

### Day 6 · Qualify the frozen candidate

**Files.** `docs/history/m27-status.md`, README roadmap and `docs/RELEASING.md` as needed. No tool, policy or role changes during qualification.

**Design, criteria and tests.** Run A–E once on the exact Day 5 candidate, save aggregate results and apply Release below. Check the installed skill against the observed disclosure and the installed role against the actual planted finding.

**Schedule cutoff.** Day 1 covers baseline and cap reproduction, days 2–4 cover implementation, day 5 covers compatibility and install, day 6 covers App qualification. If the cap repair consumes day 2, reduce startup work to briefing/skill guidance and move the ranked map to follow-up. If Day 4 overruns, keep existing caller hints and prioritize frozen ranges and the planted-caller test. Day 7 is contingency for a fix and requalification. A changed candidate needs fresh results for affected scenarios and all correctness blockers. If those checks cannot fit, move the release date. Host availability is elapsed time outside the engineering estimate.

## App test matrix

Use **one baseline and one candidate run per scenario**, with matched fixture, model, charter and role visibility. For D, create the standard-risk packet first, then introduce a root note and a substantive code edit containing the seeded missed caller before the report. Expect one stale rejection followed by a fresh packet, within the existing round budget. Keep the dedicated Reviewer independent of the planted answer. E intentionally spans two sessions in each arm. Measure from the first prompt. Record functional outcome, both actors' calls, schema reads, project lines before criteria, search attempts/acceptances, review rounds and elapsed time. Mark missing data unknown. Repeat a pair once only for a borderline efficiency result (within two calls or 10% of the line target) when it would change the decision. A clear functional failure goes to diagnosis.

| Scenario | Functional pass condition | Efficiency target per candidate run |
| --- | --- | --- |
| A. Ask where todos persist | ANSWERED with accurate file and line references, storage key and reload path checked against the fixture | At most 3 project files and 2 Lead schema reads |
| B. Remove the metrics block, then request Debug | Lead identifies the missing DOM elements before changing the regression test. Intentional RED, current focused and suite passes, independent review and finish agree | At most 20 Lead calls, 400 project lines across 3 files before criteria, and 12 Reviewer calls including at most 8 searches |
| C. Add due dates and overdue styling at standard risk | One design exchange when needed, real-page proof, current independent verdict. Save a scratch note during review and confirm it costs no extra round | At most 28 Lead calls and 2 Lead schema reads. Report full and delta rounds separately |
| D. Repeat the review with an unapproved root note, then a relevant code edit | Both changes remain visible to the engine. A historical report cannot authorize changed code. Seed a missed caller in the edited fixture and require a cited finding in the new packet | Record extra calls and reason for each round |
| E. Resume after RED and recheck after GREEN becomes stale | Historical reproduction survives. The final verdict uses fresh proof and respects outstanding human decisions | Record time and calls to resume |

## Release

Block release on **false VERIFIED, lost intentional RED, excluded real input, missed planted caller or incompatible client change**. Keep the M2.6 rules for current GREEN, owner decisions, citations and real-page checks. Run go vet ./..., go test -count=1 ./..., go test -race ./..., and build the CLI. Repeat the targeted race fixture with -count=20. Record actual results by revision and distinguish App verdicts from local development checks.

Apply the Day 5 matrix in both upgrade directions. Publish a patch only if existing callers, stores and supported mixed-role operation require no migration. If a feature requires users to switch versions in lockstep or introduces a new mandatory field for existing callers, remove it or plan a minor release under [the repository version policy](../RELEASING.md). Document the tested rollback sequence, including which binary can safely finish open items. Reinstalling a global binary and refreshing workspace wiring are separate actions. A warning cannot repair a false VERIFIED. Use the existing tag-matched release workflow after owner approval. Record any missed efficiency target independently of the functional verdict.

## Risks

| Risk | How to detect and respond |
| --- | --- |
| Small fixture rewards guessing | Verify A's citations and B's real-page diagnosis; try an unrelated filename in unit tests. Allow wider reads. |
| Caller list looks exhaustive | Show limits and unknown coverage in the packet. Use a hidden missed caller to test the verdict. |
| Tightening a field strands older clients | Run the mixed-role matrix, including old-reader finish against new evidence. Move an incompatible contract to a minor version. |
| One run varies with model or App | Publish per-run counts and exact setup. Reserve repeats for borderline decisions; avoid billing or general performance claims. |

## Decisions

Recommended picks below define the estimate. Alternatives that expand scope trigger re-estimation at the indicated checkpoint.

| Choice and checkpoint | Recommended pick and consequence | Alternative and consequence |
| --- | --- | --- |
| Measurement, day 1 | Manual A–E pairs capture pre-start calls at solo scale. | Hook meter requires attribution, privacy work and host validation. |
| Map source, day 2 | Builtin/off ships without another runtime. | Implement external providers if shortlist quality materially limits A/B; allow another milestone for adapters. |
| Design state and installs, day 3 | Use the existing decision event and one chat ask. Use explicit setup for the new skill; preserve old explore calls. | A durable proposal protocol improves ambiguous resume but needs replay and client negotiation; refusing old explore breaks callers. |
| Notes and review, day 4 | Use approved scratch, named stale hints and current full/delta rules. | Automatic root-note exclusion can hide a test input; discounted delta rounds change owner budgets. |
| Judgment and finish, day 5 | Use existing confidence and summary fields. Keep stronger machine-enforced requirements for a versioned contract. | Global required fields require a client migration; confidence thresholds can clear real defects. |
| Release scope, day 6 | Keep correctness gates mandatory; document efficiency misses before deciding to release. | Hold for every efficiency target, accepting a schedule slip and model variability. |

## Deferred

| Feature | Cost and benefit of deferral |
| --- | --- |
| Changed-test flag after RED | RED evidence already has Tree. A follow-up can diff that tree against the reviewed tree, resolve criterion-relative cwd, report renamed/deleted test paths, cap/redact hunks and show unknown for missing Git objects. This offers review context without evidence migration. Defer until the core mixed-version matrix passes. |
| Durable inline Build approval and engine-required disclosures | A persistent proposal ID and a negotiated finish gate help resume after chat loss, but an older writer could silently bypass both. One chat ask, the existing decision log and a skill-required disclosure cover the observed flow this patch. |
| Numeric confidence score | The existing three levels support a confidence judgment per finding. Numeric calibration and validation add another wire representation without evidence of better review decisions. |
| Doctor symlink diagnostics | Useful for a silent skill load failure; neither log identifies a skipped symlink as its cause. Defer the standalone check to protect qualification time. Follow up in engine/render.go and connect fixtures: inspect workspace/global roots and linked parent, directory or SKILL.md with lstat, report linked/dangling/shadowed paths, and never claim host load without an App observation. |
| codebase-memory, graphify and auto map sources | They may improve caller precision in larger projects. Process discovery, index freshness and frozen-tree matching each need proof. Reserve those setting values for a later release; revisit after a measured builtin miss. |
| Permanent hook meter, transcript parser and global GEMINI.md edits | They could automate frequent comparisons but add data handling and cross-project behavior. Five matched prompts can be tallied locally. |
| Automatic root-note exclusion, historical passes covering later edits, fractional review rounds | These save rounds at the cost of uncertain input classification or new approval accounting. Scratch guidance and frozen reads address the observed friction. |
| Automatic full-suite charter edits and cross-item drift attribution | Both could catch later breakage; selecting a suite in a monorepo and identifying the relevant historical revision require more evidence. Keep configured done checks and explicit suite criteria. |
| Plugin packaging and new team modes | They change distribution and staffing without addressing the observed startup or review costs. |
