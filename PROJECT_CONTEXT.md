# SHIP project context and roadmap to Keel

**19 December 2026 · `m37` (from `m36`) · Engine `0.3.7`**

Prepared by OpenAI Codex from the owner’s project discussions, Claude’s consolidated design, and the Arch Linux checkout. This is a dated handoff. Later code, tests and user decisions can supersede it.

## Current baseline

**M1 is committed at `535eed4`. The M2 implementation is committed at `3ae344b`. M2 hardening and M2.5 are committed; 0.2.5 is the installed release. The public history starts at one squashed `main` commit (SHIP 0.2.5); the old history stays local in `archive/main`, `m2-guard-review` and `m25-lighter`. M2.6 (0.2.6) is on `m26` and in local `main` (89cfd18); see the [M2.6 status](docs/m26-status.md). M2.7 (0.2.7) is on `m27`; the owner installed it and ran three App tests ([M2.7 status](docs/m27-status.md), [test prompts](docs/m27-test-prompts.md)). M2.8 (0.2.8) on `m28` fixes what those runs showed ([M2.8 status](docs/m28-status.md)); it is the first release candidate with the M2.7 work. M3 (0.3.0, parallel Builders) is built and frozen on `m3` from the 0.2.8 commit, tagged `v0.3.0` locally and awaiting the owner's push after limited App tests. M3.1 (0.3.1) on `m31` turns the Reviewer off by default and adds `ship commit` ([M3.1 status](docs/m31-status.md), [plan](docs/m31-plan.md)). M3.2 (0.3.2) on `m32` adds the builder brief, off until an A/B shows it pays ([M3.2 status](docs/m32-status.md), [plan](docs/m32-plan.md)). M3.3 (0.3.3) on `m33` shortens command output and makes the release publish step rerunnable ([M3.3 status](docs/m33-status.md)). M3.4 (0.3.4) on `m34` adds spec intake: `ship_start(spec=PATH)` reads a requirements `.md` into an outline, the Lead plans it into parts and questions, and each part then runs as a normal Build item, resumable with `/ship continue` ([M3.4 status](docs/m34-status.md), [plan](docs/m34-plan.md), [test prompts](docs/m34-test-prompts.md)). M3.5 (0.3.5) on `m35` fixes the first real spec run: the intake brainstorms once (one batch of questions), records a design and a plan with tasks per part, writes `docs/ship/<spec>-design.md` and `-plan.md`, and needs one yes; parts start with their tasks so Builders do the coding (crew and builder brief on by default); earlier parts' checks rerun at each part's finish; SPEC VERIFIED audit; parts keep going without stopping (charter `spec.pause_between_parts`); `ship commit` judges only an item's own files and commits from its finish tree, and `ship commit --spec` commits every part in order ([plan](docs/m35-plan.md), [design as built](docs/m35-design.md)). M3.6 (0.3.6) on `m36` adds the Conductor: after the one yes the Lead only calls `ship_next`, the engine hands out Builders, integrates, checks, fixes once and commits each part to `ship/<spec>` ([M3.6 status](m36-status.md)). M3.7 (0.3.7) on `m37` fixes the first real Conductor run (a Flutter app): commits on an unborn HEAD, a clean stop on SIGTERM, regression fix packets with output, owner "fix it" as a Builder fix, `ship commit --spec` moving the branch, plan done checks as run gates, tidy crew branches, NO TOOLS retried by `ship_next`, and a Flutter boot-test floor ([M3.7 status](docs/m37-status.md)). 0.3.5, 0.3.6 and 0.3.7 are merged to local `main` and tagged for release in that order.** The [M2 status](docs/m2-status.md) records automated acceptance and limits. M2.5 (lighter /ship: six Lead tools, one-call proof, cosmetic-edit tolerance, delta reviews, a 5 KB skill) is described in the [M2.5 status](docs/m25-status.md). Answer and Review can start without writing repository configuration. Review freezes the starting tree against the chosen base. Build, Debug and Design still require current evidence. The [probe notes](docs/m2-probes.md) separate observed host behaviour from outstanding App checks.

| Question | Current answer |
|---|---|
| What are we building? | SHIP, a personal engineering workflow that can resume interrupted tasks and verify what an agent actually completed. |
| Where does it run? | The Antigravity App runs on Windows, with the active development environment, CLI, MCP configuration and SHIP data in Arch Linux on WSL2. |
| What can it do now? | Installed (M1): one Lead handles Answer, Build and Debug with recorded proof, handoffs and resume. On the M2 branch: Design and Review modes and an independent Reviewer subagent. |
| What can it enforce? | The engine applies its rules to operations it receives (checked mode). On the M2 branch, opted-in repositories add workspace hooks that refuse terminal commands during an item, writes to SHIP's protected files and self-submitted reviews; hooks fail open, so the engine stays the authority. |
| What is Keel? | The intended public product built around the same engine. The project may be labeled “Kneel” in the sidebar. Use **SHIP** for the current workflow and **Keel** for the product described in the design. |

### Next decision

Push `main` and the tags `v0.3.5`, `v0.3.6`, `v0.3.7` one at a time (owner), waiting for each release workflow, so 0.3.7 ends as Latest. Then install 0.3.7 and run one GymApp-sized spec in the App to check F3, F4 and F8 from the [M3.7 status](docs/m37-status.md) before planning 0.4.

For an interrupted SHIP task, resume the specific item instead of assuming “continue” means start M2. The engine’s current work item and handoff hold the relevant goal, proof and next action.

## Why SHIP exists

The owner moves between Antigravity, Claude and Codex. Each change of session can lose the original requirement, a rejected approach, a decision about scope or the reason a test is currently failing. Agents can also claim success after a later edit has invalidated a passing result.

The first release should solve those problems during personal daily development. Use SHIP to build Keel gradually. The owner intends to make the system public once it works reliably. Pricing, enterprise workflows, hosting and competitive positioning are deferred.

The primary measure is whether a fresh participant can continue correctly without asking the owner to reconstruct the task. Also track false completions, stale results, repeated effects, time to resume, unnecessary interventions and cost where observable.

## How the design evolved

- **Original SHIP** coordinated Python scripts, Antigravity hooks, Superpowers, AgentMemory, ContextShield, RTK and code tools. It established useful practices around test-first work, risk checks, UI inspection and recovery. Temporary state, fragile hook assumptions and unbounded commands made it unreliable.
- **Claude’s v3** introduced explicit role contracts, fresh reviewers, structured reports, specialist checks and a Harness²-inspired improvement loop. Several core operations assumed Keel already existed.
- **Codex’s v4** proposed standalone operation, staffing by risk, snapshot-bound verification, measured experiments and a two-session demonstration. It considered a temporary local implementation.
- **Claude’s final design** selected a shared Go engine. SHIP can run independently today. Keel can add connectors, a dashboard and shared project services around the existing packages. MCP is the preferred agent interface, with the CLI sharing the same rules. This is the direction implemented in M1.

The repository’s [final design](docs/ship-final-design.md) contains the full rationale, workflows, role contracts, failure analysis and roadmap. Earlier design drafts explain decisions. Resolve current behavior against the implementation and dated findings.

## What M0 established

The full investigation is in [M0 findings](docs/m0-findings.md). Several assumptions in the design changed after testing.

- The old Python repository contained **125 tests**. M0 recorded 123 passes and two failures related to locally changed stop behavior. Use the old suite as behavioral reference, without assuming one-to-one coverage in Go.
- The original `ctx` was the owner’s own ContextShield Python script. It supported bounded code and document reads. The code graph and RTK serve different purposes.
- The WSL side hosts the active Antigravity configuration. M0 found legacy post-hook output that the host rejected, a guard that could wait for stdin, and a stop loop. A hook being loaded provides insufficient evidence that the host accepts its response.
- AgentMemory and network stalls sometimes delayed work. Keep external services off the essential execution path. Distinguish an agent-service outage from a stuck child process.
- M1 addressed old skill copies shadowing the new skill. Headless terminal calls could be denied. Check the resolved skill, actual tool visibility and model availability when troubleshooting. Headless CLI behavior and App UI behavior require separate checks.

## What is in the code

| Start here | Responsibility |
|---|---|
| [cmd/ship/main.go](cmd/ship/main.go) | CLI dispatch, MCP startup, user decisions, diagnostics and connection commands |
| [assets/skill/SKILL.md](assets/skill/SKILL.md) | The user-facing Antigravity workflow and mode instructions |
| [internal/mcp](internal/mcp) | Tool definitions, request handling and long-run control |
| [internal/engine](internal/engine) | Work-item lifecycle, orchestration, finish checks, event projections, briefings and handoffs |
| [internal/record](internal/record) | Per-item hash-chained events, writer leases and fencing epochs |
| [internal/runner](internal/runner) | Bounded execution, output limits, cancellation and process-group cleanup |
| [internal/snapshot](internal/snapshot) and [internal/evidence](internal/evidence) | Content and environment identity, check identity, parser results and proof validity |
| [internal/policy](internal/policy) and [internal/secrets](internal/secrets) | Charter, budgets, risk floor, command checks, secret scanning and redaction |
| [internal/connect](internal/connect) | Pinned installation, skill and MCP registration, configuration backup and undo |

The eight M1 tools are `ship_start`, `ship_status`, `ship_record`, `ship_run`, `ship_run_wait`, `ship_finish`, `ship_handoff` and `ship_doctor`. Future tool names in the design are proposals.

### Local data and recovery

On first use, the engine can initialize `.ship/project.json` and `.ship/charter.json` in a target repository. Project-level status lookup can also initialize these files. Use a disposable repository for experiments where first-use writes would be surprising.

The store location follows `SHIP_HOME`, then `$XDG_DATA_HOME/ship`, then `~/.local/share/ship`. Work-item events live under `projects/<project-id>/items/<item-id>/events.jsonl`. The engine derives state and writes a readable `handoff.md`. Keep the event history authoritative when diagnosing conflicting summaries.

A session can expire while its work survives. A single writer holds a lease and stale epochs are rejected after takeover. A torn final log line can be recovered. Earlier corruption needs investigation. Save editor buffers before verification. A snapshot identifies saved content and cannot restore an absent working tree on another machine.

### What counts as proof

Keep these four identities distinct when changing the engine.

| Identity | What it answers |
|---|---|
| Snapshot | Which saved repository contents and additional declared inputs were checked? |
| Environment | Which runtime, resolved executable and declared environment inputs were in effect? |
| Command key | Which normalized command and working directory define this check? |
| Evidence record | What happened during one particular engine execution? |

For a behavioral fix, reproduce the intended failure, record it as RED, fix the problem and run the same check to GREEN. A valid RED is an intentional (`purpose=red`), parsed test failure recorded for that criterion's current definition; missing executables, setup errors, zero tests, unparsed output and exploratory runs never qualify. It is historical proof that the regression existed and survives later edits and sessions. A GREEN must be current to count toward completion, and the newest run on the current inputs decides. If the tool path changes between a Conda environment and system Python, investigate the environment before assuming the source changed.

At finish, Build and Debug validate criteria, rerun missing criterion checks and every charter done check under the same command policy and run budget as `ship_run`, look for changes during verification, scan added lines for secrets (built-in rules, plus gitleaks when it is installed) and check for unresolved blockers. Every mandatory step fails closed. A routine item can reach verified. Standard and sensitive work reaches `ready_for_review` pending the owner’s decision. That decision is bound to the successful attempt: its snapshot, its effective charter and the evidence it cited. Later runs, edits, requirement or charter changes, a failed finish or a resumed session in a different environment cancel it. An agent's prose cannot substitute for that decision.

The charter's approved baseline is kept per item and per project in the store. A charter edit that relaxes it blocks runs and finish until the owner runs `ship decide ITEM approve-charter --reason "…"`.

The handoff records the goal, mode and checkpoints, plan position, changes, proof, questions, lessons, failed approaches and next action. Treat the handoff as a summary of the last observation. Reconcile it with the current worktree on resume.

### M1 acceptance baseline

[M1 status](docs/m1-status.md) records the suite and race checks, a two-process MCP exercise and a real headless Antigravity exercise. In the latter, a session stopped after reproducing a duration formatting error. A new conversation resumed at the fix and finished with eight passing tests. Separate checks covered rejection of stale proof, cleanup of hanging children and operation without optional integrations. These are historical results for the original M1 build.

The hardening pass added regression tests for every review finding and ten disposable end-to-end scenarios with the built binary over MCP and the CLI, including install, interruption, retry and undo in a temporary home. Those are local development checks. They do not replace a repeat of the Antigravity run on the hardened build.

The strongest recurring regression scenario is to stop at a deliberate RED, end the process, resume, reach GREEN, edit a relevant input and attempt to finish. The engine should preserve the original reproduction, recognize the stale pass and require current evidence. Both the handoff and the gate should agree about what remains.

## Roadmap and design boundaries

| Stage | Planned outcome | Proof worth asking for |
|---|---|---|
| M2 | Host guards, fresh independent review, Design and Review modes | Probe the App, detect a missed caller, reject a stale or timed-out review, and show degraded enforcement honestly. |
| M3 | Scouts, builders, dependency waves, integration and acceptance auditing | Merge independent changes, preserve user edits and catch a failure visible only after integration. |
| M4 | UI, security and performance specialists | Demonstrate a keyboard or mobile defect, a sensitive-code finding and a measurable performance check. |
| M5 | Controlled improvement inspired by Harness² | Replay matched tasks, reject a harmful proposal, show cost and retain rollback. |
| M6 | First Keel product view over the shared store | A fresh participant can recover the same handoff and choose the correct next action. |
| M7 onward | Additional agent connectors, shared policies, synchronization, stronger approvals and product UI | Move an actual task between hosts with scope, decisions and current proof intact. |

**Optional early experiment.** Before the full Keel product, give a fresh Codex or Claude session a read-only handoff for an Antigravity task on the same machine. Check whether it identifies the correct next action without a verbal recap. Change a test input and repeat. Keep the writer with SHIP during this experiment. The nickname M1.5 came from discussion and is outside the consolidated milestone list.

### Decisions to revisit at the relevant milestone

- **M2.** Confirm the rendered role loads in the App, its actual tool list, hook argument names, cancellation and permissions. Require a submission from the dedicated server for opted-in packets. A missing hook event cannot identify a reviewer.
- **M3.** Keep write sets separate, detect collisions on newly created paths and rerun checks after integration. A worktree alone cannot confine a process. Match claims of isolation to host capabilities.
- **M4.** Consider Playwright CLI, existing design tokens, accessibility checks and optional design skills for UI work. Use threat-model-aware review, dependency checks and deterministic scanners where appropriate. Load specialties when relevant.
- **M5.** Use evidence from repeated problems. Compare the current and candidate workflows on matched tasks with hidden checks. Count both arms and repetitions in the budget. Six tasks with one run per arm already use twelve executions. Keep an unchanged baseline as a valid outcome. The owner approves permanent changes.
- **Keel.** Reconcile the original SQLite-first architecture with the implemented JSONL record. The consolidated design favors a rebuildable SQLite projection. Version formats, protect compatibility and avoid parallel authorities.

## Longer-term product context

Keel aims to preserve work, project rules and evidence across agents and people. Two questions guide feature choices. Can another participant continue correctly? Can the owner see which original requirements still have valid proof?

The proposed charter defines project rules, sensitive areas and completion checks. Future memory distinguishes outside observations, unconfirmed lessons, trusted project knowledge and owner-approved rules. Give each lesson scope, provenance and a way to challenge or retire it. Keep the Go core model-independent. Optional tools can supplement its records.

The owner is interested in Teaching, Mentor and Council later. Teaching could guide a developer through real work. Council could gather independent proposals, compare evidence and keep dissent alongside the owner’s decision. These ideas belong to later product exploration. The current priority is SHIP.

Research into Entire was for market awareness. Its session capture, project memory, graph and review gates are useful references. There is no requirement to integrate it or build a Git hosting service. Evaluate tools such as RTK, Codebase Memory, AgentMemory, Superpowers and Playwright against specific problems observed in daily use.

## Keeping this context useful

When a milestone changes, update the baseline date and revision, evidence link, remaining limitations and next decision. Keep detailed probe results in the milestone reports. Review machine-specific notes and historical logs for private details before any public release.
