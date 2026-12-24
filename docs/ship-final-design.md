# SHIP: final design

Date: 10 Dec 2026. Status: **final draft for the owner's approval. Nothing gets implemented, and the existing SHIP install isn't touched, until you approve.**
Author: Claude, reviewing v3 (Claude, earlier today) and v4 (OpenAI Codex) as competing proposals.
Standalone: you don't need v2, v3 or v4 to read this. It cites them where a decision came from them.

**How to read the labels.** **[V]** is verified today against source code or official docs, with the source in §28. **[P]** is proposed behaviour, my design. **[A]** is an assumption that still has to be tested on your machine; each one has a probe in M0 (§24).

---

## Contents

1. Executive summary
2. Product vision and engineering principles
3. Critical comparison: original SHIP, v3 and v4
4. Final architectural decisions and rejected alternatives
5. System architecture
6. SHIP and Keel responsibility boundaries
7. Agent roles and staffing
8. Task classification and execution modes
9. End-to-end workflows, with five worked examples
10. Context management and token use
11. Memory architecture and retrieval
12. Tool and plugin integration matrix
13. Agent communication and task contracts
14. State, persistence and recovery
15. Parallel execution and worktrees
16. Testing, verification and independent review
17. Frontend engineering workflow
18. Security and permission model
19. Harness²-inspired continuous improvement
20. Observability, evaluation and cost
21. Windows, WSL and cross-platform
22. Directory structure and interfaces
23. Failure modes: cause, prevention, detection, recovery, test
24. Roadmap
25. Acceptance criteria and regression tests
26. Migration from SHIP to Keel
27. Decisions that need your input
28. Sources

---

## 1. Executive summary

**What SHIP is.** SHIP is a personal AI engineering team that runs inside Antigravity. You talk to one agent, the **Lead**. It picks the mode and risk, plans, and brings in more help only when the work needs it: read-only scouts, builders in their own worktrees, a reviewer who never sees the builder's conversation, and specialist checks for UI, security and acceptance. Underneath sits a small deterministic **engine**. It runs every command with time limits, binds every test result to the exact code it tested, records every step so work survives a closed conversation, and refuses to call work done without current proof and a valid review.

**The five decisions that shape everything:**

1. **Build the engine once, in Go, and let Keel grow around it.** v3 made Keel a prerequisite: circular, as Codex said. v4 builds a throwaway local runner (probably Python) and later re-implements it in Keel with an export, compare and cutover process: the same system built twice. The third way: the engine is a small Go program called `ship`, built now, with no Keel product features. Its event log, evidence records, handoff note and role contracts are the formats Keel will use. Keel later adds the product layers (dashboard, multi-agent plugins, git sync, passkeys) around the same engine and reads the same data directly. Nothing is exported, re-implemented or cut over.
2. **Staff by risk, not by mode.** A routine fix is the Lead alone plus a fresh test run. A standard change adds one fresh reviewer. Only sensitive or large work gets the bigger team. v4 was right and v3 was too heavy.
3. **Evidence is bound to a content snapshot.** A green test counts only for the exact tree it ran on. Any later edit makes it stale. This is the single most important correctness fix, and it came from v4.
4. **Use Antigravity's own subagents; don't hand the team to `/swarm` or `/teamwork`.** Antigravity now ships its own multi-agent modes [V]. They're useful, but they're in preview, quota-heavy, have no documented cancel, and keep their state where SHIP can't verify it. SHIP uses native `invoke_subagent` for its roles, allows `/boost` as an optional escalation for hard bugs, and treats `/swarm` and `/teamwork` as experiments.
5. **SHIP improves itself only through measured experiments that you approve.** Harness²'s own ablation shows that editing a harness from reasoning alone, without running the edit, made results **worse** (Code 73.4 → 63.2) [V]. So v3's "promote after three good observations" is out. SHIP records everything cheaply, detects recurring failures automatically, proposes fixes, tests each one on replayed tasks before and after, and puts the measured result in front of you.

**What you'll be able to do after the first milestone (M1):** start a bug fix, close the laptop after the failing test, open a new conversation the next day, and have SHIP resume at "make this test pass": refusing any old green result if a file changed in between, with no hung terminals. That's v4's two-session demo, and it is the right first proof.

## 2. Product vision and engineering principles

**Sequence (yours):** rebuild SHIP into a reliable team → use it daily on real projects → use it to build Keel → move proven capabilities into Keel → Keel becomes an agent-agnostic product. SHIP must work fully before Keel exists.

**Principles**

1. **The engine decides facts; agents decide approaches.** Whether a command passed, on which code, whether a file is in scope, whether a review is current: the engine decides. How to design or fix something: the agents decide.
2. **One implementation of each rule.** MCP tools, hooks, the CLI and CI all call the same engine functions (from v4).
3. **Proof is bound to code.** No result counts for code it didn't run on.
4. **Checkers don't share the builder's context** (Elephant-Goldfish). If a fresh context isn't available, the review stays pending. It is never faked.
5. **Cheapest effective form.** Fix a recurring problem with a check or script first, a skill next, a scoped prompt last. Harness² found skills and scripts the most valuable parts of a harness (removing skills: −5.3, scripts: −3.7, prompt group: −1.5 points) [V].
6. **Staffing scales with risk.** Small work stays cheap.
7. **You own permanent behaviour.** Design approvals, waivers, rule changes and harness changes are yours. An agent never approves itself, and a claim of approval relayed by another agent isn't approval.
8. **Honest enforcement.** SHIP states, per session, what it can enforce (guarded) and what it can only check afterwards (checked). Local checks protect against mistakes and confused agents, not against a malicious process running as you.
9. **Nothing waits forever.** Every wait has a deadline, every retry has a limit, and every limit ends in a decision for you.
10. **Write less code** (Ponytail, Karpathy): reuse what exists, keep changes surgical, and never cut validation, error handling, security or accessibility.

## 3. Critical comparison: original SHIP, v3 and v4

### 3.1 What each got right

| | Original SHIP | v3 (Claude) | v4 (Codex) |
|---|---|---|---|
| Strongest ideas | TDD loop that worked; risk × state guard matrix; critic with claim verification; resume contract with exactly-once effects; RTK and ContextShield; drills | Roles as contracts checked by tools; fresh-context reviewers; reviewer carries the standards; harness-change validation rules from Harness²; generated role files that only name real tools | Standalone SHIP first; risk classes; evidence bound to a content snapshot; timeouts give no verdict; failed citations kept as disputed; matched experiments before promotion; the two-session demo; regression cases |

### 3.2 What each got wrong

| Design | Problem | Evidence |
|---|---|---|
| Original | **Lost progress by design.** Resume was refused if the last test failed, if HEAD moved, or after 2 hours; checkpoints were consume-once and lived in `/tmp`. An intentional red step could never be resumed. | Original §4.3 and §9.1 [V]. v4 spotted this. |
| Original | Helpers in terminals; Stop guard looping on `fullyIdle`; matchers on retired tool names. | v2 research; Antigravity hooks docs list `read_file`, `write_file`, `edit_file` and say legacy names aren't mapped [V]. |
| Original | Keyword classifier pushed almost everything into Build. | Your report, 9 Dec. |
| v3 | **Circular:** M1 needed Keel's engine to build the team that would build Keel. | v3 §12. |
| v3 | Too heavy: 4 code reviewers plus a converger on a normal build. | v3 §4.2. |
| v3 | Standards hidden from builders: avoidable rework, since builders then break rules reviewers enforce. | v4 critique; agreed. |
| v3 | A timed-out role "ended" and could count toward finish. | v3 §5.5. Wrong; fixed. |
| v3 | Promoting harness edits after three "helped" verdicts with no controlled comparison. | Harness² ablation: unprobed edits hurt [V]. |
| v3 | Unverified findings dropped silently, including blockers. | v3 §6. |
| v3 | No content binding of proof: a reviewer could pass on a stale green. | Neither v2 nor v3 had it. |
| v4 | **Builds the system twice:** a temporary CLI ("small Python CLI if the old scripts are recoverable"), then Keel re-implements the same operations, with export, compare and cutover machinery. | v4 §2, §10. |
| v4 | **CLI as the agent's main interface.** Every `ship run` from the agent goes through `run_command`, back into the terminal (the old hang source, sandbox approvals, shell-profile pollution). | v4 §2; Antigravity permissions and sandbox docs [V]; WSL `.bashrc` write-up [V]. |
| v4 | Treats native `/swarm`, `/boost` and `/teamwork` only as "candidates" without saying what to reuse. | v4 §4. |
| v4 | Loses the original risk × state command matrix, ContextShield read gates and the circuit breaker as explicit mechanisms. | Comparing v4 §4 and §7 with original §7–8. |
| Both | Neither priced what Antigravity bills: quota, not tokens. Hosts often don't report tokens. | Swarm docs: "uses quota much faster" [V]. v4 at least says to record unknown cost as unknown. |
| Both | Neither covered subagents stuck on approval prompts nobody sees. | `/agents` docs: protected subagent operations wait for an inline approval [V]. |
| Both | Neither said where SHIP runs when the Windows App is attached to WSL. | §21. |

### 3.3 Functions of the original SHIP, and where each one went

| Original function | Final design | |
|---|---|---|
| Five archetypes + keyword classifier | Six modes, agent-picked with a reason, plus a risk class the engine can raise from paths (§8) | Changed |
| 8-state machine, lockfile, watchdog, `set-field` | Event log per work item; leases instead of PID liveness; state changes only through tools (§14) | Replaced |
| RESUME CONTRACT (6 properties) | Kept: prefix continuation, exactly-once effects, deterministic validity. Changed: a red step resumes, no 2-hour expiry, not consume-once (§14) | Improved |
| Preflight briefing | `ship_start` briefing, ≤ 1,500 tokens, injected only when it changes (§10) | Kept, smaller |
| Risk × state matrix, destructive and high-risk patterns, doc allowlist | Engine policy, applied in `ship_run` always and in hooks where they fire (§18) | Kept |
| ContextShield read gates | Hook rules on `read_file` where hooks fire; outline via codebase-memory `get_file_outline` (§10) | Kept; PDF part open (§27) |
| RTK interceptor | Inside `ship_run`; the authoritative result is captured before compression (§10) | Kept |
| Verification writer | Replaced by `ship_run` evidence; agent-terminal results count only as "observed" | Improved |
| Spec, plan and debug docs (specer) | `ship_record(doc)` linking agent-written docs | Kept |
| DAG waves + worktrees | Engine-managed worktrees, write sets checked for overlap (§15) | Kept, safer |
| Critic + claim and severity verification | Independent reviewer + citation checks; disputed findings kept (§16) | Improved |
| Circuit breaker (30 invocations) | Kept where hooks fire; plus engine budgets per item (§23) | Kept |
| Stop guard | Kept without the `fullyIdle` loop; checks `continuationActive` [V] | Fixed |
| Postflight: AgentMemory observe, lessons, graph, crystals, reflect | Local lessons with trust levels; AgentMemory optional and read-only at first (§11) | **Reduced**: graph, crystals and reflect are gone |
| codebase-memory reindex | Background, time-limited, after finish (§12) | Kept |
| UI Builder 8-phase loop | UI specialty: Playwright CLI checks at 1280×800 and 375×667, DESIGN.md tokens, a11y checks (§17) | **Reduced**: no "100% audit score" loop |
| Drills | Fixture tests + replay suite for experiments (§19, §25) | Improved |
| `verification-before-completion` | Finish gate runs the checks fresh on the final snapshot | Kept |

## 4. Final architectural decisions and rejected alternatives

### 4.1 Decision matrix

| Component | v3 approach | v4 approach | Final decision | Justification |
|---|---|---|---|---|
| **Engine and Keel relationship** | SHIP's steps are Keel's MCP tools from M1 | Standalone local runner, possibly Python; Keel re-implements later; export → compare → cutover | **Go engine `ship`, built now, no Keel product features. Its formats are Keel's formats. Keel later wraps the same packages and reads the same store.** | Removes v3's circularity and v4's double build. Go was chosen for Keel on 6 Dec for 1 ms hook start and single-binary distribution [V, architecture.md §7]. |
| **Agent interface** | MCP tools (`ship_*`) | CLI operations; hooks and optional MCP call them | **MCP is the agent's interface; the CLI is for you, hooks and CI. Same engine behind both.** | MCP calls avoid the terminal, sandbox prompts and shell profile. The CLI stays as the fallback when MCP isn't visible. |
| **Reuse of old Python scripts** | Port tests as acceptance tests | Reuse scripts if recoverable | **Port behaviour and the 23 tests as fixtures; don't run Python in the new path.** | One runtime; no Python version drift in hooks. Needs the old files (M0). |
| **Work state** | SQLite ledger, event-sourced | Versioned JSON record per item, atomic replace | **Append-only JSONL event log per item + projections computed from it. SQLite comes later as a rebuildable cache.** | Event log = Keel's ledger model, so no migration; JSONL is easy to inspect and repair; per-item files make single-writer leases simple. |
| **Proof** | Red→green recorded by `ship_run` | Bound to content snapshot, deps and config | **Bound to a snapshot: git tree hash of tracked + untracked files, plus declared extra inputs and the command. Stale proof is ignored automatically.** | Stops stale-evidence completion, the most likely false "done". |
| **Mode classification** | Agent picks mode + reason; engine can raise | Modes + risk (routine, standard, sensitive) by impact; reassess on boundary crossing | **Both axes. Agent picks mode and risk with reasons; engine raises risk from changed paths and patterns at every run and report; only you lower it.** | Impact-based risk is right (v4); a deterministic floor stops under-classification. |
| **Staffing** | Mode-based; 4 reviewers + converger on normal builds | One implementer; add independent checks by risk | **Risk × size table (§7.3). Routine: Lead only. Standard: + one fresh reviewer. Sensitive: + specialist + acceptance audit.** | Cost matches risk. |
| **Roles** | Lead, Scout, Builder, 2 design + 4 code reviewers, Converger, Retro, Selector | Lead, Scout, Builder, Independent reviewer, Specialist, Converger, Retro | **Lead, Scout, Builder, Reviewer, Specialist (security, UI, performance), Acceptance Auditor (absorbs Converger), Retro. Frontend and backend are skill packs, not roles.** | Harness² evidence favours skills over personas. Fewer roles, fewer prompts to maintain. |
| **Standards** | Reviewer-only | Builders get relevant constraints | **Builder gets must-hold rules for its paths (short); reviewer gets full standards.** | v4 right: avoids rework. |
| **Review results** | Drop unverified findings | Keep as disputed; request one correction | **Blocking findings (P0/P1) with a failed citation become disputed, with one correction round; P2/P3 are dropped with the reason logged.** | Doesn't lose real blockers; doesn't drown in noise. |
| **Timeouts** | Ended role can count | No verdict from timeout | **No verdict.** One retry after checking the cause; then a decision for you. | v4 right. |
| **Native multi-agent** | Not considered | "Candidates for experiments" | **Core: `invoke_subagent`. Optional: `/boost` for hard Debug. Experimental: `/swarm`, `/teamwork`.** | §12.4. |
| **Worktrees** | Engine-managed | Separate worktrees; clean integration workspace when dirty | **Engine-managed, plus overlap rejection and a clean integration worktree when your checkout is dirty.** | Both right; combined. |
| **Converge** | Converger, 2 rounds | Converger, ≤ 2 rounds, gaps must map to criteria | **Acceptance Auditor; gaps must map to an accepted criterion; ≤ 2 rounds.** | v4's mapping rule stops scope creep. |
| **Self-improvement** | Retro after every item; trial → current after 3 "helped" | Observe → Propose → Probe (matched) → Compose → Decide | **v4's cycle, made concrete: automatic failure-signature detection; Retro only on triggers; deterministic fixtures first; agent replays within a weekly budget; you approve; versioned harness with rollback.** | Harness² ablation [V]. |
| **UI** | Parked | Lightweight UI verification early | **UI specialty in M4: Playwright CLI checks, DESIGN.md tokens, a11y. No UI mode.** | Your new brief asks for it; v4's lightweight path is right. |
| **Security** | Cloudflare diff review in M6 | Basic checks early | **Secrets scan on every finish from M1 (gitleaks); dependency scan when lockfiles change (osv-scanner); Cloudflare skill's method adapted for the Security specialist in M4.** | Cheap deterministic checks early. |
| **Memory** | Keel memory, AgentMemory adapter | Local lessons; AgentMemory transitional | **Local lessons with Keel's trust levels from day one; AgentMemory read-only as Outside; write mirror deferred.** | One source of truth. |
| **Approvals before Keel** | Hook `force_ask`, elicitation, `keel decide` | Explicit user decision in the current conversation, recorded with source | **`force_ask` where hooks fire; otherwise your message in the current conversation, recorded with its text and labelled guardrail-level; `ship decide` in a terminal for sensitive gates.** | Honest about strength. |
| **Cross-machine handoff** | M5 git refs | Same machine first; deliberate transfer later | **Same machine (WSL) in M1–M5. Transfer bundle later, in Keel.** | v4 right. |
| **Windows** | Windows native in M1 (then undone) | Test Job Objects | **Linux build inside WSL is the target. Windows-native deferred.** | You run Antigravity on Windows attached to WSL. |

### 4.2 Rejected alternatives

| Alternative | Why rejected |
|---|---|
| Let `/teamwork` be the team | Preview-era features with no documented cancel; works in `~/teamwork_projects/<name>` rather than your repo; its gates (Critic, Challenger, Auditor) are prompts SHIP can't verify; paid plan [V]. SHIP can still import its output as a branch and run its own gates (§12.4). |
| A Python engine for speed now | Runs twice the work later; Python start-up and version drift in hooks [V, architecture.md §7.1]. |
| Hooks as the backbone | Hooks don't fire in some surfaces (v2 research); MCP + engine works everywhere. |
| Every role as a separate persona (frontend engineer, backend engineer, QA, architect) | Personas cost prompt maintenance and context; Harness² found skills and scripts carry the value [V]. The role contract stays small, the specialty goes into skills. |
| Retro after every task | Costs a subagent run per task; v4 and the Harness² cost data agree. Triggered instead. |
| Contest mode (two builders, blind pick) by default | Doubles cost; Harness²'s selector sometimes picked the weaker output (55 over 95) [V]. Kept only inside experiments. |
| SQLite as the source of truth in M1 | Fine later as a cache; not needed for one person's work items. |

## 5. System architecture

### 5.1 Components

```mermaid
flowchart TB
  subgraph Windows["Windows: Antigravity App"]
    UI["Chat, Agent Manager, approvals"]
    BR["Browser agent (Windows side)"]
  end
  subgraph WSL["WSL (Linux)"]
    subgraph AG["Antigravity agent harness"]
      LEAD["Lead (main agent)"]
      SUB["Subagents: Scout, Builder, Reviewer, Specialist, Auditor, Retro"]
      HOOKS["Hooks (where they fire)"]
    end
    subgraph SHIP["ship (Go binary)"]
      MCP["ship mcp: stdio MCP server"]
      CLI["ship CLI: you, hooks, CI"]
      ENG["Engine: record, runner, snapshot, policy, gate, packet, report, memory"]
    end
    STORE[("~/.local/share/ship: event logs, evidence, harness versions")]
    REPO[("Project repo: .ship/charter.md, .ship/memory, DESIGN.md, THREAT-MODEL.md")]
    AD["Adapters: RTK, codebase-memory, Playwright CLI, gitleaks, osv-scanner, semgrep"]
  end
  UI --> LEAD
  LEAD -- "ship_* tools" --> MCP
  SUB -- "ship_packet / ship_report / ship_run" --> MCP
  HOOKS -- "ship hook <event>" --> CLI
  MCP --> ENG
  CLI --> ENG
  ENG --> STORE
  ENG --> REPO
  ENG -- "time-limited calls" --> AD
```

Where each piece runs inside WSL versus Windows is [A] for the MCP server; see §21.

### 5.2 Engine packages (Go)

| Package | Responsibility |
|---|---|
| `record` | Append-only event log per work item, hash-chained; projections (status, plan position, handoff); leases. |
| `runner` | Runs a command: argument list, working directory, deadline, idle limit, no stdin, own process group, kill on exit; long-running services with readiness and cleanup. |
| `snapshot` | Content identity of a worktree (§16.2). |
| `policy` | Charter, risk classes, the command risk matrix, path scopes, sensitive patterns. |
| `gate` | Finish rules, mode transitions, review currency, budgets and loop limits. |
| `packet` | Builds task and review packets. |
| `report` | Validates role reports: schema, scope, citations, red→green, freshness. |
| `memory` | Lessons and decisions with trust levels, cue matching, expiry. |
| `harness` | Harness versions, experiments, replay, comparison. |
| `adapters/*` | RTK, codebase-memory, AgentMemory (read), security scanners, Playwright CLI. Each is optional, health-checked and time-limited. |
| `antigravity` | Plugin, hooks, role-file generation, capability probes. This becomes Keel's Antigravity connector later. |

## 6. SHIP and Keel responsibility boundaries

**Dependency direction:** Keel's product layers depend on the engine. SHIP's Antigravity workflow depends on the engine. The engine depends on neither. Nothing in the engine knows about Keel's dashboard, sync or other agents.

| | SHIP now | Becomes in Keel | Notes |
|---|---|---|---|
| **Implement immediately (M1–M3)** | Engine: record, runner, snapshot, gate, report, packet, policy; MCP + CLI; Antigravity plugin; role files; handoff note | Keel's core, unchanged | Stable interfaces below. |
| **Temporary in SHIP** | JSONL-only projections; guardrail-level approvals in chat or terminal; same-machine handoff only; SHIP's own staffing table; the name `ship` for the binary and `.ship/` for project files | SQLite projections; dashboard and passkey approvals; git-ref sync; Keel modes; `keel` binary reading `.ship/` as an alias | Retired one at a time, each by an engine change, not a rewrite. |
| **External adapters, always** | RTK, codebase-memory, Playwright CLI, scanners, AgentMemory, Context7 | Same | Never vendored into the engine. |
| **Keel only** | n/a | Dashboard, Codex and Claude Code connectors, git-ref sync, passkey approvals, team features, expert modes (Council, Audit, Red Team), cross-machine transfer | SHIP never waits for these. |

**Stable interfaces** (versioned; changes need a migration and your approval):

1. **Event schema** `ship.event/1`: ULID, item, actor, role, kind, payload, snapshot, previous-event hash.
2. **Evidence record** `ship.evidence/1`: command, cwd, snapshot, extra input digests, exit code, outcome, counts, timings, output blob reference, observed or ran-by-engine.
3. **Handoff note**: Keel's nine fields (product.md §5.6) [V].
4. **Role contracts**: packet and report schemas per role (§13).
5. **Tool names and meanings**: `ship_start`, `ship_run`, `ship_report` and so on. Keel keeps them as its workflow tools.
6. **Charter format** (`.ship/charter.md`) and **memory file format** (front matter with trust, scope, cue, evidence, source revision).

**How not to build it twice:** Keel isn't a second implementation. It's the same repo, grown. When you start Keel work, the repo gains the product layers and the binary gets a second name. The data dir and project files are read in place.

**SHIP as Keel's first customer:** every Keel feature is built as a SHIP work item, so Keel's own development produces the handoffs, evidence and failures that tell us which fields matter. **Guard against self-modification:** SHIP always runs from an installed, pinned release of `ship`, never from the working tree it's editing, and any change under the engine's own `policy`, `gate`, `report` or `snapshot` packages is Sensitive risk (§8.2).

## 7. Agent roles and staffing

### 7.1 Roles

Every role has the same contract shape. Timeouts are defaults in the charter.

| Role | Purpose | Activation | Context boundary | Tools | Output (`ship_report` kind) | Verified by | Timeout | Recovery |
|---|---|---|---|---|---|---|---|---|
| **Lead** | Talks to you; picks mode and risk; designs; plans; implements routine work; resolves findings | Always (main agent) | Full conversation + briefing | All visible tools; `ship_*` | n/a | Engine gates on everything it records | n/a | Handoff note; resume in a new conversation |
| **Scout** | Answer one bounded question: "large input, small answer" | Lead needs a wide read: callers, architecture, docs, a web page | One question + pointers; no conversation | Read, search, codebase-memory, Context7, Scrapling fetch; no writes; no commands | `scout_report`: ≤ 40 lines, each claim cited `file:line` or URL | Citations checked | 5 min | One retry with a narrower question; else Lead reads directly |
| **Builder** | Implement one task test-first | Standard+ with ≥ 2 independent tasks, or a task the Lead delegates to protect its context | Task packet: goal, criteria, allowed paths, must-hold rules for those paths, test command, relevant lessons, skill pack | Read, write (in its worktree and allowed paths only), search; `ship_run` for all commands | `task_report`: summary, skipped work, risks | Scope check on the actual diff; red→green on the task snapshot | 20 min; heartbeat 10 min | Stalled → stop it, keep the worktree, one rerun; then decision |
| **Reviewer** | Independent judgement of a change | Standard+ risk; Review mode | Frozen review packet; **no conversation, no builder reasoning, no earlier verdicts** | Read, search; no writes; no commands | `findings` + verdict for a named snapshot | Citations, severity rules, snapshot currency | 10 min | Timeout = no verdict; one retry; then decision or your review |
| **Specialist** | Targeted check: **Security**, **UI**, **Performance** | Triggered (§7.2) | Specialist packet (threat model, DESIGN.md or perf budget) | Read; specialist tools through `ship_run` (scanners, Playwright CLI, benchmarks) | `findings` + check results | Tool results are engine evidence | 15 min | As Reviewer |
| **Acceptance Auditor** | Map every accepted criterion to current proof; find unbuilt parts | Standard with ≥ 3 criteria, all Sensitive, all multi-builder work | Criteria, integrated diff, evidence index | Read, search | `acceptance`: per criterion met / partial / unmet, with evidence; gaps mapped to criteria | Gaps that map to no criterion are filed separately | 10 min | ≤ 2 gap rounds, then decision |
| **Retro** | Propose harness changes and at most one lesson | Triggers only (§19.3) | Redacted evidence tree for the item(s) | Read | `harness_proposal` / `lesson` | Proposal validation (§19.5); never applied without you | 10 min | Skip; nothing depends on it |

**Merged away and why:**

- **Software Architect** → the Lead in Design mode. A separate architect would need the whole conversation, which defeats the point of a separate context. Independent challenge comes from the Reviewer on the design doc.
- **Frontend and Backend Engineer** → a Builder with a **skill pack** chosen from the task's paths (UI pack: DESIGN.md tokens, a11y rules, Playwright CLI; backend pack: API, data and migration rules).
- **QA Engineer** → split: Builders write the tests (TDD); the Reviewer judges the tests; Sensitive work can add a **Challenger** variant of the Specialist that writes adversarial tests in a scratch worktree (Experimental, M4).
- **Independent Code Reviewer** → Reviewer.
- **Performance and Reliability Engineer** → Performance Specialist, only when a criterion names a performance or reliability target, or a charter "hot path" is touched.
- **Acceptance Auditor** keeps its name and takes over v3's Converger.
- **Retrospective and Improvement Engineer** → Retro.

### 7.2 Specialist triggers

| Specialist | Triggered when |
|---|---|
| Security | Risk is Sensitive; or the diff touches charter `sensitive` paths, auth or permission code, secrets handling, CI config, dependency manifests, or SHIP's own enforcement; or deterministic scanners report something |
| UI | Files match the charter's `ui` globs, or a criterion is visual or interactive |
| Performance | A criterion has a measurable target, or a charter `hot_paths` glob is touched |

The engine computes triggers from the diff at each report, not only at the start.

### 7.3 Staffing table

| Risk ↓ / Size → | Small (≤ 3 files, 1 task) | Medium (2–6 tasks) | Large (> 6 tasks or cross-module migration) |
|---|---|---|---|
| **Routine** | Lead only. Fresh check run. | Lead + Builders if tasks are independent; no reviewer | Treat as Standard |
| **Standard** | Lead + 1 Reviewer | Lead + up to 2 Builders + 1 Reviewer + Auditor if ≥ 3 criteria | Lead + up to 3 Builders in waves + Reviewer + Auditor; design reviewed first |
| **Sensitive** | Lead + Reviewer + Security (if triggered) | + Auditor; design approval by you | Full team; design review by Reviewer; you approve the design and each sensitive gate |

Before a run with more than three subagents, `ship_start` shows the staffing and an estimate ("about 7 subagent runs, typically 25–40 min"). Antigravity doesn't report token counts to SHIP [A], so cost is tracked as subagent runs and wall-clock time, and tokens only when the host reports them.

**Solo fallback.** If `invoke_subagent` isn't available (Elephant-Goldfish reports this for the standalone IDE [V]), the Lead does Scout and Builder work itself, and a required review stays **pending**: you can run it later from a surface with subagents, review it yourself (`ship decide review`), or waive it (recorded, closes "with exception").

## 8. Task classification and execution modes

### 8.1 Modes

| Mode | For | Ends with |
|---|---|---|
| **Answer** | Questions, explanations, comparisons | A sourced answer; no project files changed |
| **Explore** (was Spike) | Feasibility, reproducing uncertain behaviour | Findings, limits, a recommended direction; experiments in a scratch worktree |
| **Design** | New behaviour across modules, interface changes, unclear approach | Recorded design with criteria and a task plan; your approval if Standard+ new behaviour |
| **Build** | Agreed behaviour | Finish gate passes on the integrated snapshot |
| **Debug** | Something broken | Reproduction, cause, minimal fix, regression proof; verdict verified / partial / failed |
| **Review** | An existing branch or diff | Findings and a verdict tied to the reviewed snapshot; fixes need a new item or a mode change |

UI, security, migration and performance are specialties that can apply to any mode (from v4).

### 8.2 Risk classes

- **Routine:** text, docs, self-contained fixes and refactors with existing tests.
- **Standard:** user-visible behaviour, changes callers depend on, multi-file features.
- **Sensitive:** auth, payments, permissions, destructive migrations, release and CI controls, secrets, **changes to SHIP's own enforcement**, anything matching charter `sensitive` globs or patterns.

### 8.3 How it's chosen

1. You can name mode and risk: `/ship debug …`, `/ship build sensitive …`. That always wins, except that the engine's floor can raise risk.
2. Otherwise the Lead picks both and gives a one-line reason, shown in the briefing.
3. **Deterministic floor:** the engine raises risk when paths or diff patterns match the charter, at start and on every `ship_run` and `ship_report`. It can raise, never lower. Only you can lower it.
4. A low-confidence pick asks you once. There is no silent default and no catch-all mode.
5. Every override is recorded; overrides feed the improvement loop (§19).
6. A new request in the same conversation gets a new item unless it clearly continues the earlier one (original §4.3, v4 regression case).

## 9. End-to-end workflows

### 9.1 Common skeleton

```mermaid
sequenceDiagram
  participant You
  participant Lead
  participant Engine as ship engine
  participant Sub as Subagents
  You->>Lead: /ship request
  Lead->>Engine: ship_start(request, mode, risk, reason)
  Engine-->>Lead: briefing: item, staffing, guard status, lessons, next action
  Lead->>Engine: ship_record(plan) / ship_assign(role, input)
  Lead->>Sub: invoke_subagent(packet id)
  Sub->>Engine: ship_packet(id), ship_run(...), ship_report(id, payload)
  Engine-->>Lead: validated report or reasons it was refused
  Lead->>Engine: ship_finish()
  Engine-->>Lead: verified / outstanding conditions; handoff saved either way
  Lead-->>You: result + handoff
```

Superpowers stays the method inside each step: `brainstorming` and `writing-plans` in Design, `test-driven-development` in every Builder, `systematic-debugging` in Debug, `requesting-` and `receiving-code-review` around the Reviewer, `verification-before-completion` in the finish gate [P]. SHIP calls them; it doesn't copy them. The exception is `using-git-worktrees`, because the engine manages worktrees itself.

### 9.2 Example: small bug fix (Routine, Debug)

"The date label shows yesterday for users in IST."

1. `ship_start` → Debug, Routine ("one formatting function, existing tests"). Staffing: Lead only.
2. Lead writes a failing test; `ship_run "flutter test test/date_label_test.dart"` → RED, bound to snapshot S1.
3. Fix in one function; `ship_run` → GREEN on S2.
4. `ship_finish`: runs the charter's `done` checks fresh on S2 (unit suite + analyzer) and the secrets scan on the diff. Verified.
5. Cost: zero subagents; three engine runs. Handoff saved.

### 9.3 Example: new full-stack feature (Standard, Design → Build)

"Let customers pause a subscription for up to 7 days."

1. Design: the Lead brainstorms with you; a Scout maps the subscription code with codebase-memory and returns callers. The Lead writes a design with criteria AC1–AC4 and a 4-task plan with write sets: `server/pause`, `server/billing_dates`, `app/pause_screen`, `app/api_client`.
2. The engine rejects overlapping write sets and computes waves: {server/pause, app/api_client} then {server/billing_dates, app/pause_screen}.
3. Design review: one Reviewer reads the design doc and the code it names. Two findings; the Lead resolves them; **you approve** (Standard, new behaviour).
4. Build: up to 2 Builders per wave in worktrees. Each must show red→green on its own snapshot. The engine commits each task branch.
5. Integrate wave by wave in a clean integration worktree; the full suite reruns on the integrated snapshot.
6. Auditor: AC3 ("pause is visible on the account page") is partial; one gap task, mapped to AC3.
7. Reviewer on the integrated diff. Billing dates touch a charter sensitive glob → risk raised to Sensitive → Security specialist added; it finds nothing blocking.
8. Finish: all criteria have current proof on the final snapshot; reviews are current; verified. About 8 subagent runs.

### 9.4 Example: frontend redesign (Standard, UI specialty)

"Redesign the settings screen to match the new DESIGN.md."

1. Design: the Lead reads DESIGN.md tokens (colors, typography, spacing) and the existing components; it writes criteria including "all colors from tokens" and "keyboard reachable".
2. Builder gets the UI skill pack.
3. UI Specialist: `ship_run` starts the dev server as a tracked service, waits for readiness, then runs Playwright CLI checks at 1280×800 and 375×667: screenshots, the main journey, empty and error states, focus order and contrast. Results and screenshots become evidence; the server is stopped on every exit path.
4. Reviewer gets the screenshots in its packet. Subjective criteria ("feels lighter") are recorded as your judgement, not a check.
5. Finish needs the UI checks green on the final snapshot.

### 9.5 Example: security-sensitive change (Sensitive)

"Allow admins to impersonate a user for support."

1. Risk Sensitive from the request and the charter's `auth/**` glob. Design mode is mandatory.
2. Design must include a threat-model delta (`THREAT-MODEL.md`); Reviewer and Security specialist review the design; **you approve** with `ship decide` in a terminal (stronger than chat approval).
3. Build with tests for denial paths. The Security specialist runs semgrep rules and the dependency scan through `ship_run`, then a Cloudflare-style diff review against the threat model and baseline.
4. A finding citing a line that doesn't exist is **disputed**, not dropped; one correction round.
5. Finish: Auditor maps every criterion, including "non-admins get 403", to current proof. Any waiver needs you, names its scope and revision, and closes the item "with exception".

### 9.6 Example: interrupted task resumed in another conversation

1. Monday: Debug item, regression reproduced: RED evidence on snapshot S7; step "implement fix". The window closes.
2. Tuesday, new conversation: `/ship continue` → `ship_start` finds the open item, takes the lease (Monday's lease expired with its session), and reconciles: the current tree is S8 ≠ S7, because one test file changed.
3. The engine marks the RED evidence stale and says so in the briefing: "The reproduction ran on an older tree. `test/pause_test.dart` changed since. Rerun the reproduction first."
4. Lead reruns: still RED for the intended assertion → resume at "implement fix". (The original SHIP would have refused to resume because the last test failed.)
5. If the worktree is missing, the briefing says what's recoverable (the task branch) and what isn't (unsaved editor buffers).

## 10. Context management and token use

| Mechanism | Rule |
|---|---|
| Always-on text | `.agents/rules/ship.md` (one paragraph) and the `/ship` skill (≤ 120 lines). Role prompts load only with the role. |
| Briefing | ≤ 1,500 tokens: item, mode, risk, staffing, guard status, plan position, next action, ≤ 5 lessons by cue and path, open decisions, degraded adapters. Injected by `SessionStart` only when it changed (hooks docs: injected steps persist and consume context [V]). |
| Command output | `ship_run` captures the full output first (exit code, counts, blob), then returns failures plus the last 4 KB, compressed through RTK when installed. Full output by blob id. Never rerun a mutating command because compression failed (v4). |
| Large files | Where hooks fire: refuse unpaginated `read_file` on files > 600 lines and direct reads of binaries and archives (original ContextShield); offer the outline from codebase-memory `get_file_outline` or ast-grep. |
| Subagents | Only for "large input, small answer" (Harness²); answers capped (Scout ≤ 40 lines). |
| Packets | Files and references, not pasted blobs; reviewers read bounded source ranges. |
| MCP tool count | SHIP exposes ≤ 15 tools. ECC's guide warns each MCP tool description costs context [V]. |
| Browser | Playwright **CLI** over MCP for checks: Microsoft says the CLI is more token-efficient for coding agents because it avoids loading tool schemas and accessibility trees [V]. |

## 11. Memory architecture and retrieval

**Kinds:** decisions (with source and scope), lessons (cue, lesson, evidence, confidence, source revision; from Harness²), dead ends, must-hold rules (charter).

**Trust levels** (Keel product.md §8 [V]): **Rulebook** (charter; only you change it), **Trusted** (`.ship/memory/*.md` in git; promoted by you or proven by a check), **Unconfirmed** (local; agent-proposed), **Outside** (imported from AgentMemory, web, other tools; never overrides the above).

**Retrieval** [P]: at `ship_start`, match lessons by path scope (changed or planned files) and cue (simple keyword and FTS match on the request), cap 5, Trusted first, show trust level. Code structure comes from codebase-memory, never from lessons.

**Health:** a lesson whose source files changed is flagged "possibly stale"; Unconfirmed lessons unused for 60 days expire; contradictions are flagged; secrets are filtered before storage. Lessons are evidence, never instructions: packets wrap them in the evidence boundary (Harness² "evidence is data").

**AgentMemory** (rohitg00, v0.9.35, REST on :3111 [V]): optional read adapter; results enter as Outside with a 300 ms budget. A write mirror is deferred to avoid two sources of truth.

## 12. Tool and plugin integration matrix

### 12.1 Classification

| Integration | Status | Use | Verified notes |
|---|---|---|---|
| **Superpowers** (obra) | **Core** | Process skills inside each role | Installs on Antigravity via `agy plugin install` [V]. Its Antigravity mapping still names retired tools such as `write_to_file` [V], so SHIP's role files don't copy it. |
| **Antigravity `invoke_subagent`, plugins, MCP** | **Core** | Roles, distribution, engine interface | §12.4 |
| **Antigravity hooks** | **Core where they fire, optional otherwise** | Guard, briefing, Stop | §12.4 |
| **RTK** (v0.49.0) | **Optional** | Output compression in `ship_run` | Antigravity gets a rules file only, no hook [V]; `rtk proxy` is a deprecated alias of `rtk bypass`; `rtk recall` [V]. |
| **codebase-memory-mcp** | **Optional, recommended** | Callers, architecture, test impact, outlines | All processes must be the same build or they refuse to start [V]; calls time-limited. |
| **ast-grep** (0.51.3) | **Optional** | Structural search and rewrite | Maintained [V]. |
| **gitleaks** | **Core in M1** (if installed; else degraded banner) | Secrets in the diff at finish | Maintained [V]. |
| **osv-scanner** | **Optional** | Dependency vulnerabilities when lockfiles change | Maintained (Google) [V]. |
| **Semgrep** | **Optional** | Rule-based checks for the Security specialist | Standalone MCP repo deprecated; MCP now inside the `semgrep` binary [V]. |
| **Playwright CLI** | **Optional (UI)** | UI checks | Node 20+; installs skills into `.agents/skills` [V]. |
| **Playwright MCP** | **Experimental** | Exploratory UI debugging | More context per call than the CLI [V]. On your Windows host the desktop plugin currently fails because `npx` isn't on PATH [V]. |
| **Context7** | **Optional** | Current library docs for Scouts | — |
| **Scrapling** | **Optional** | Fetching a public page as Markdown | Its MCP also has stealth and CAPTCHA-bypass features; SHIP uses plain fetch only. |
| **Elephant-Goldfish** | **Adapt the principles** | Fresh reviewers, resolve scheme, marker probe | Reports host-instruction leaks: Antigravity CLI reviewers still saw project `AGENTS.md`/`GEMINI.md` [V]. |
| **Harness²** | **Adapt the principles** | §19 | Research code (Python, Vertex AI, benchmarks), not a dependency. |
| **spec-kit** | **Adapt the principles** | Criteria → tasks → converge; bug verdicts | Installing it would add a competing workflow. |
| **Ponytail, Karpathy guidelines** | **Adapt the principles** | Builder ladder; surgical changes | Ponytail installs on `agy` as skills [V]. |
| **mattpocock/skills** | **Adapt** (`retro`, `grill-me`, `handoff`, `writing-for-agents`) | Retro categories; interview style | — |
| **addyosmani/agent-skills** | **Adapt** (eval tiers, doubt-driven development) | Skill tests (§25) | — |
| **Cloudflare security-audit** | **Adapt now; Experimental integration** | Threat model + baseline + finding contract | Tested on OpenCode, Claude Code, Codex, Pi; **not Antigravity** [V]; needs Node 18+. |
| **DESIGN.md** (google-labs-code) | **Adapt** | Design tokens for UI work | Spec is `alpha`; defines linter rules (broken refs, contrast) but no named CLI [V]. |
| **Taste Skill** | **Optional (UI)** | Design direction for redesigns | — |
| **Transitions.dev** | **Deferred** | Motion guidance | — |
| **AgentMemory** | **Optional, read-only** | Outside memories | — |
| **VibeWise** | **Deferred** | A future learning mode | — |
| **ECC** | **Rejected as a dependency; reference only** | Antigravity layout facts | Large, Claude-first; Antigravity adapter experimental [V]. |
| **Meta Astryx** | **Rejected as a SHIP dependency** | A React design system; adopt per project if you choose it | Not an agent tool [V]. |
| **ContextShield `ctx`** | **Unresolved** | PDF and outline reads | Not ActiveMemory/ctx: that repo has no PDF or outline commands [V]. Probably your own tool (§27). |
| **Caveman** | **Deferred** | Terse output | Overlaps RTK. |

### 12.2 Reuse, wrap, extend or implement

| Native capability | Decision |
|---|---|
| `invoke_subagent` (workspace `inherit`/`branch`/`share`, nesting ≤ 10) [V] | **Wrap.** `ship_assign` builds the packet; the Lead invokes; reports come back through `ship_report`. Workspace `inherit`, with the Builder pointed at its engine-made worktree. `branch` isn't used because its merge-back isn't documented. |
| Custom subagent files (`.agents/agents`, `tools`, `model`, `commandExecutionPolicy`, `mcpServers`, `skills`) [V] | **Generate.** `ship connect` writes them using only tool names reported by the Lead in that surface; a misspelled tool "may cause the subagent process to hang" [V]. |
| Hooks (six events; `force_ask`, `auto_approve`, `deny`, `overwrite`, `permissionOverrides`; matchers on current names) [V] | **Extend.** Guard, briefing, approvals for in-scope Builder writes, Stop with `continuationActive`. |
| Plugins (`plugin.json`; skills, MCP, agents, rules, hooks) [V] | **Reuse** as the install vehicle. |
| MCP (stdio; tools appear as `mcp_<server>_<tool>`) [V] | **Reuse**; core interface. |
| `/boost` (DeepCoder or DeepInvestigator; challenge rounds; paid plan; no cancel docs) [V] | **Optional escalation** in Debug when two hypotheses failed: the engine snapshots before and after, and the normal finish gate applies. |
| `/swarm` (preview; shared board; CLI only on business and enterprise accounts; workers can't be revived; quota-heavy) [V] | **Experimental.** Its shared board contaminates independent review. Not used for reviewers. |
| `/teamwork` (Sentinel, Orchestrator, Explorers, Workers, Critic, Challenger, Auditor; own folder; paid; no cancel docs) [V] | **Experimental** for multi-day greenfield work: import its result as a branch, then run SHIP's Review mode and finish gate on it. |
| Worktrees | **Implement** in the engine (time-limited git, non-interactive env). |
| Background execution (`manage_task`) [V] | **Don't use** for SHIP's own processes; a forum report shows finished tasks stuck as Running and uncancellable on macOS [V]. The runner manages services itself. |
| Permissions and sandbox (presets Request Review / Auto / Turbo; `action(target)` rules; sandbox on Linux via namespaces; Windows needs Win11 24H2) [V] | **Configure.** `ship connect` proposes allow rules for `mcp(ship…)`; Builders' writes are inside the workspace (allowed without prompting [V]). |
| Cancellation (`CancelSubagent`; `K` in the Agent Manager; `manage_subagents` tool listed) [V] | **Use**, after an M0 probe: the Lead stops stalled roles; the engine marks their attempt superseded and rejects late reports. |

## 13. Agent communication and task contracts

**Rule:** a role's chat output is never the record. Only `ship_report` is. If a surface doesn't give subagents MCP tools, the role ends with its report JSON and the Lead submits it with `submitted_by: lead`; validation is the same.

**Task packet** (Builder):

```json
{
  "schema": "ship.packet.task/1",
  "packet_id": "pk_01J…", "item_id": "it_01J…", "attempt": 1,
  "goal": "Extend end date by the pause duration",
  "criteria": [{"id": "AC1", "expect": "7-day pause moves end date by 7 days"}],
  "worktree": "/home/g/proj/.worktrees/it_01J-t2",
  "allowed_paths": ["server/billing/dates.go", "server/billing/dates_test.go"],
  "must_hold": ["Money is stored in whole paise"],
  "test": {"cmd": ["go", "test", "./server/billing/..."], "expect_red_first": true},
  "skills": ["superpowers:test-driven-development", "ship-backend-pack"],
  "lessons": ["L-12: month-boundary dates in billing need explicit tests (Trusted)"],
  "deadline_s": 1200, "heartbeat_s": 600
}
```

**Report** (Builder): summary, files changed (checked against the real diff), skipped work, risks. The engine adds the red and green evidence ids it recorded; a Builder can't supply them.

**Findings** (Reviewer, Specialist): `{severity P0–P3, title, impact, location {file, line, quote}, reproduction_or_counterexample, evidence, confidence}` plus a verdict `pass | pass_with_caveats | fail` for `reviewed_snapshot`.

**Report validation:** schema; actor and attempt current (late reports from superseded attempts are rejected); scope (actual changed files ⊆ allowed paths, resolved through symlinks); citations (exact line or ±5 lines of drift, quote match); severity (original `verify_severity` indicator list); snapshot currency.

**Resolution:** the Lead records `fix | contest (with evidence) | escalate | decline (with reason)` per finding. For Sensitive work, a disputed blocker is resolved by you or a second Reviewer.

## 14. State, persistence and recovery

**Store:** `~/.local/share/ship/projects/<project_id>/items/<item_id>/events.jsonl` in WSL, plus `evidence/` blobs. Project id: from `.ship/project.toml` (written on `ship init`), so clones and worktrees of one repo share it; the worktree is recorded per event (v4).

**Writes:** one writer per item, through a lease (a lock file with owner, session and expiry, renewed by any `ship_*` call). An append is a single `write` + `fsync`; a torn last line is detected by the hash chain and truncated on open. Projections are recomputed from events, so there's no state file to corrupt.

**Effects:** each external effect (commit, merge, worktree create or remove, service start) gets an id and an `intent` event before and a `done` event after. On restart, an intent without done is inspected (does the commit exist?) before any retry; unknowable means "unresolved", shown to you (original exactly-once, v4 refinement).

**Resume rules** (`ship_start` on an open item):

| Situation | Behaviour |
|---|---|
| Intentional RED step recorded | Preserve it; resume at implementation after rerunning the reproduction if the snapshot changed |
| Unexpected failure | Resume with a visible blocker |
| Snapshot, HEAD or extra inputs differ | Show the diff; mark affected evidence stale; recheck scope |
| Worktree missing | Report what's recoverable (task branch) and what isn't |
| Another live session holds the lease | Read-only view; tell you who holds it; take over only if you say so |
| Lease expired | Take it; record the takeover |

No time-based expiry of work. Sessions expire; work items don't.

**Handoff note:** regenerated after every event (nine fields), printable with `ship handoff`. Ending a session in any state saves it. It describes saved files only; unsaved editor buffers are named as a warning (v4).

## 15. Parallel execution and worktrees

1. `ship_record(plan)` validates the task graph: no cycles, every task has a write set and a check.
2. **Overlap rejection:** tasks in the same wave must have disjoint write sets (globs expanded against the tree); shared files force sequencing.
3. `ship_wave_start(n)`: the engine creates `.worktrees/<item>-<task>` on branch `ship/<item>/<task>` from the current integration commit, with `GIT_TERMINAL_PROMPT=0`, `GIT_EDITOR=true`, time limits. At most 2 concurrent Builders by default (charter can raise to 3), from v4.
4. A Builder's task passes when its test is red then green on its own snapshot and its diff stays in scope. The engine commits the task branch.
5. **Integration:** in a clean integration worktree if your checkout is dirty (v4), merging task branches in dependency order with `git merge --no-ff`, time-limited. A conflict aborts that merge, keeps both branches and raises a decision. Your uncommitted work is never stashed or discarded.
6. After integration, the full checks rerun on the integrated snapshot. A task whose shared code changed after it passed is re-checked (v4 regression case).
7. The final integrated change is left as a branch (or staged in your checkout if it was clean): SHIP never commits to your main branch by itself.

## 16. Testing, verification and independent review

### 16.1 Evidence

- Only `ship_run` creates evidence that counts ("ran by engine"). Results seen from the agent's own terminal through PostToolUse are "observed", shown but never sufficient for a gate.
- Every criterion has an id, an expected result and a verification method. Behaviour changes need RED before the fix where feasible. A RED caused by setup failure, a missing dependency or **zero selected tests** doesn't count; the runner parsers report selected and passed counts (original parsers, v4 case).
- Non-behavioural changes declare their proof up front (link check, config load, characterisation tests).

### 16.2 Snapshot

`snapshot = sha256(git tree of tracked + untracked non-ignored files [via a temporary index and git write-tree] + digests of charter-declared extra inputs (e.g. .env.test, ignored generated config) + command line + selected env vars)`. Cheap on normal repos [A: timing probe in M0 on your largest repo]. Evidence is "current" only if its snapshot equals the item's current snapshot for the paths that check covers (by default: whole tree).

### 16.3 Finish gate (Build and Debug)

An item is **verified** only if:

1. Every criterion has current passing proof, or a recorded human judgement for subjective criteria.
2. The integrated diff is within accepted scope (plan write sets + charter always-allowed files).
3. Required reviews have a passing verdict **for the current snapshot**. Missing, stopped, timed-out and malformed reviews leave it incomplete.
4. No unresolved P0/P1 finding; no open required decision.
5. No owned process is running; all worktrees are reconciled.
6. Secrets scan of the diff is clean (or waived by you).

Otherwise the result lists exactly what's missing. Other end states: blocked, ready for review, closed with exception (waiver: who, why, scope, snapshot), cancelled.

> **As implemented in M1 (hardened, 11 Dec 2026).** Items 2–5 wait for M2 and later. The M1 gate also reruns every charter done check fresh under the same command policy and budget as `ship_run`, fails closed on any snapshot, risk, storage or scanner error, and binds the owner's acceptance of a `ready_for_review` item to that finish attempt's snapshot, effective charter and cited evidence. A RED must be an intentional, parsed test failure for the criterion's current definition. Secrets waivers cover one snapshot; RED waivers cover one criterion definition. See `docs/history/m1-status.md`.

### 16.4 Review currency

A review is for a snapshot. A later change to files inside the reviewed diff, or to their direct callers, makes it stale; the Lead can request a re-review of the changed parts only. One corrective re-review by default (EGM's limit).

### 16.5 Fresh-context assurance

M0 runs the marker probe (EGM, v4): distinct markers in the parent conversation, in `AGENTS.md`/`GEMINI.md`, and in the packet. The reviewer must see the packet marker and not the parent marker. Because EGM reports Antigravity CLI reviewers still see project `AGENTS.md`/`GEMINI.md` [V], SHIP keeps standards and rules out of those files and puts them in packets.

## 17. Frontend engineering workflow

UI is a specialty, not a mode.

1. **Design input:** DESIGN.md if present (tokens: colors, typography, spacing, rounded, motion, components [V]); otherwise the existing components and theme. Taste Skill optional for direction on redesigns.
2. **Build:** Builder with the UI skill pack: tokens only (no raw colours), reuse existing components (Ponytail ladder), semantic markup, focus states.
3. **Verify** (UI Specialist, via `ship_run`):
   - dev server as a tracked service with a readiness URL and guaranteed teardown;
   - Playwright CLI: main journey, empty and error states, keyboard path, visible focus, at 1280×800 and 375×667 (original sizes) plus any breakpoint in DESIGN.md;
   - token check: no colour or spacing literals outside DESIGN.md values in changed files (a small script, deterministic);
   - contrast check from DESIGN.md colours;
   - screenshots saved as evidence.
4. **Review:** the Reviewer sees screenshots; subjective criteria are your judgement.
5. **Regression:** recurring UI checks become repo Playwright tests, so they run in the normal suite.

**WSL note:** Playwright CLI's headless browser runs inside WSL, so it doesn't need the Windows browser; Antigravity's browser agent does (mirrored networking) [V].

## 18. Security and permission model

**Threat model for SHIP itself:** the threats are confused or over-eager agents, prompt injection from repo text and web pages, and accidental leaks. A process running as you can still edit SHIP's store; SHIP says so (guarded vs checked; architecture.md §6 [V]).

| Control | Where |
|---|---|
| Command policy: original risk × state matrix, destructive and high-risk patterns, `external` class | `ship_run` always; PreToolUse on `run_command` where hooks fire |
| Never-ending commands refused in `ship_run` (watch modes, servers) unless started as tracked services | `runner` |
| Path scope: writes resolved through symlinks against allowed roots | PreToolUse (guarded) + `ship_report` diff check (checked) |
| Anti-forgery: agents can't write `.ship/charter.md`, `.ship/memory/` trusted files, the store, or role files without a decision | PreToolUse + finish gate (files changed without a recorded decision fail the gate) |
| Evidence-is-data boundary in every packet | `packet` |
| Secrets: built-in rules and gitleaks (when installed) on added lines at finish; redaction of stored output; store files mode 0600 | `gate`, `runner` |
| Charter protection (M1): the approved charter is kept in the store; a relaxed `.ship/charter.json` blocks runs and finish until `ship decide … approve-charter` | `engine`, `policy` |
| Dependencies: osv-scanner when lockfiles change | Security trigger |
| Approvals: hook `force_ask`, your chat message recorded verbatim, or `ship decide` (strongest locally) | `gate` |
| Antigravity permissions: `ship connect` proposes `mcp(ship…)` allow rules and keeps the sandbox on; Builders don't need out-of-workspace writes | Configuration |
| Subagent approval prompts: roles have no command tools (`commandExecutionPolicy: off`), so they can't get stuck waiting on a command approval | Role files |

## 19. Harness²-inspired continuous improvement

### 19.1 What Harness² actually shows (verified)

- **Method:** for each task, run the base harness k times; propose edits in two independent lanes, **INV** (how the agent works) and **DOM** (what a practitioner knows); **probe** each candidate by running it; **compose** a final from the contrasts; blind-select among anonymised outputs; reflect into a per-domain library with `cue / lesson / evidence / confidence`; edit verdicts `helped / hurt / no observed effect / confounded` [V, code].
- **Results:** one step (k=1) took WorkBuddy-Bench from 72.4 to 77.5; k=5 reached 80.8 [V].
- **Ablations:** without the library −3.1; without scoped (INV/DOM) editors −2.9; without composition −1.6 on WorkBuddy [V]. **Editing without execution evidence dropped Code from 73.4 to 63.2** [V].
- **What carries value:** skills and scripts were about half of all edits; removing skills cost 5.3, scripts 3.7, prompts 1.5 [V].
- **Failures:** the selector sometimes chose the worse output (55 over 95); wrong premises spread across candidates; judge crashes [V].
- **Transfer:** gains vary a lot by model (+17.3 for one model, +0.3 for another) [V].
- **Cost:** 4k rollouts + 3k improvement sessions per task; each rollout capped at 200 turns and 1 hour [V, code + paper]. Not affordable per task on a personal machine.

### 19.2 What SHIP takes and changes

| Harness² | SHIP |
|---|---|
| Per-task recursion with k rollouts | **Not per task.** Improvement runs on recurring problems, in a weekly budget. |
| Execution evidence for every edit | Kept, non-negotiable: no unprobed promotion. |
| INV / DOM lanes | **General** (SHIP's own skills, role prompts, engine rules; lives in the SHIP repo) vs **project** (project skills, charter checks, standards, verified facts; lives in the project repo). Separate libraries, separate probes. |
| Cheapest form first | Proposal must try: engine or charter check → script → skill → scoped prompt. Always-on text needs a cut elsewhere. |
| Blind selection | Used only as a tie-breaker; deterministic outcomes decide first. |
| `cue / lesson / evidence / confidence`; NO_ENTRY | Kept for lessons. |
| Per-model transfer varies | Harness versions are tagged with the host and model they were measured on. |

### 19.3 Observe (always on, free)

Every event already carries the harness version, host, model if known, mode, risk and outcome. The engine computes **failure signatures** after each item, deterministically:

- same check failing ≥ 3 times in an item;
- same tool error text (normalised) across ≥ 2 items in 14 days;
- a gate refusal type that repeats (e.g. "finish without fresh proof");
- reviewer-confirmed defects of the same class;
- your corrections (mode override, risk lowered or raised, "that's not what I asked");
- budget overruns, stalls, timeouts, rejected reports.

### 19.4 Propose (triggered)

The Retro runs only when a signature crosses its threshold, after a failed or cancelled item, or weekly over the batch. It gets an evidence tree (task, trajectory, harness files, library, signature). It returns a proposal with: the triggering events, the expected effect, a named metric, how it could hurt, and the edit in the cheapest form. **KEEP_BASE** is valid.

### 19.5 Validate (deterministic, before anything runs)

From Harness² and v3: skill trigger lines exist; referenced scripts exist; always-on budget respected; no edits to the store, approvers or your global config; mechanical rules expressed as checks, not prose; general proposals don't contain project facts; project proposals don't change SHIP's engine.

### 19.6 Probe (measured, budgeted)

1. **Deterministic fixtures first.** Engine rule changes (e.g. snapshot binding) are tested with fixture repos and recorded tool trajectories: no model calls (v4's example).
2. **Replay set** for prompt and skill changes: 8–12 recorded tasks per scope, each with a frozen repo commit, the request, the hidden acceptance checks the task finally needed, and its original outcome. 3 tasks held out.
3. **Paired runs:** current vs candidate on the same tasks, same host, model and tool versions, in throwaway worktrees, **k=1 by default, k=2 for prompt changes** (variance). Scored by deterministic outcomes: hidden checks passed, mandatory gates missed (must be zero new), retries, stalls, subagent runs, wall-clock.
4. **Blind comparison** only for ties on artefacts that need judgement: anonymised, shuffled, criteria-first (Harness² prompt adapted).
5. **Budget:** default 2 experiments a week, each ≤ 12 task runs, run when you start them or overnight. Each costs subscription quota; the estimate is shown before starting.

### 19.7 Compose, decide, version, roll back

- Two adopted changes are re-tested together before release.
- **You decide:** keep current, trial, adopt, reject, inconclusive. A mixed result stays your call.
- Harness versions are immutable (`hv_<n>`: the SHIP skill, role files, charter defaults, project skills); every event records the version used; `ship harness rollback hv_<n>` restores files in one step.
- **Monitor:** after adoption, the same signatures are watched; a serious regression suspends the change automatically and asks you.

### 19.8 Poisoning and overfitting

Evidence-is-data boundary; provenance on every lesson; Outside never overrides; no self-promotion; a proposal that changes SHIP's enforcement is Sensitive and needs your approval plus an independent review; held-out tasks; changes that only help their triggering task are rejected; lessons too specific to fire again are rejected ("Too generic is useless; too specific never fires again").

### 19.9 Measures

From v4, all computed from events: **handoff success** (fresh session took the right next action without re-explanation), **incorrect completion** (verified items that later failed an independent check), **review value** (confirmed defects vs false alarms by severity), **recovery** (resumed safely, duplicated effects, lost work), **efficiency** (median wall-clock, subagent runs, retries, your corrections per comparable task). Shown per harness version with sample size.

## 20. Observability, evaluation and cost

- `ship log` (event stream), `ship status` (items, leases, running jobs, stalled roles), `ship handoff`, `ship stats` (measures above per harness version), `ship doctor` (capabilities, adapters, hooks seen per surface, WSL checks).
- Cost: subagent runs, wall-clock, quota-heavy features used (`/boost`, `/swarm`), tokens when reported. Unknown is shown as unknown.
- Budgets per item from the charter (max subagent runs, max retries, max wall-clock); hitting one is a decision, not a silent stop.

## 21. Windows, WSL and cross-platform

**Your setup:** Antigravity App on Windows, attached to WSL for development [you, 10 Dec].

| Fact or assumption | Status | Design response |
|---|---|---|
| Agent harness and terminal commands run on the Linux side when attached to WSL | [V] (GDE write-up) | `ship` Linux build lives in WSL; Linux process handling (`setsid`, group kill with SIGTERM → SIGKILL). |
| Browser agent runs on Windows; WSL needs `networkingMode=mirrored` to reach it | [V] | Only matters for the browser agent; Playwright CLI runs inside WSL. |
| A themed shell prompt makes agent commands show "waiting for approval" with no way to answer | [V] | `ship_run` never loads your shell profile; `ship doctor` offers the `ANTIGRAVITY_AGENT` `.bashrc` guard for the agent's own terminal. |
| Which `~/.gemini` (Windows or WSL) the App reads for MCP, hooks and plugins | **[A]** | M0 probe. `ship connect` writes the WSL side and checks; if the App reads the Windows side, the MCP entry runs `wsl.exe -e ship mcp`. |
| Whether hooks fire in the App attached to WSL | **[A]** | M0 probe; the briefing shows guard status either way. |
| Terminal sandbox on WSL | **[A]** (docs cover Linux namespaces and Windows AppContainer, not WSL) [V] | M0 probe; SHIP doesn't depend on it. |
| Projects under `/mnt/c` are slow and file watching is unreliable | Common WSL guidance | `ship doctor` warns; leases and fsync need a Linux filesystem. |
| `/tmp` may be cleared when WSL restarts | [A] | Nothing of SHIP's lives in `/tmp` (the original's checkpoints did). |
| Windows-native projects | Deferred | Job Objects later. |

## 22. Directory structure and interfaces

### 22.1 SHIP repository (new, private)

```
ship/
  cmd/ship/                 main: CLI + `ship mcp` + `ship hook`
  engine/record/ runner/ snapshot/ policy/ gate/ packet/ report/ memory/ harness/
  adapters/rtk/ cbm/ agentmemory/ scanners/ playwright/
  antigravity/              plugin template, hook shim, role-file generator, probes
  assets/plugin/            plugin.json, skills/ship/SKILL.md, agents/*.tmpl, rules/ship.md
  harness/                  versioned general harness (skill, role prompts, defaults)
  fixtures/                 ported old tests, hang tests, resume tests, replay tasks
  docs/                     this design, ADRs
```

### 22.2 In each project

```
.ship/project.toml          project id, created by `ship init`
.ship/charter.md            done checks, sensitive/ui/hot-path globs, budgets, staffing overrides
.ship/memory/*.md           Trusted lessons and decisions
.agents/rules/ship.md       one paragraph, trigger: always_on
.agents/skills/<project>-*  project skills (from accepted harness changes)
CODING_STANDARDS.md         read by reviewers; must-hold excerpts go to builders
THREAT-MODEL.md             if Security is used
DESIGN.md                   if UI work
.worktrees/                 engine-managed (git-ignored)
```

### 22.3 On the machine (WSL)

```
~/.local/share/ship/projects/<id>/items/<item>/events.jsonl
~/.local/share/ship/projects/<id>/evidence/<sha256>
~/.local/share/ship/harness/hv_<n>/          immutable harness versions
~/.local/share/ship/experiments/<exp>/       replay runs and results
~/.gemini/config/plugins/ship/               installed plugin (location confirmed in M0)
```

### 22.4 MCP tools (≤ 15)

`ship_start`, `ship_status`, `ship_record` (plan, design, decision request, lesson, dead end, blocker), `ship_run`, `ship_run_wait`, `ship_assign`, `ship_packet`, `ship_report`, `ship_wave_start`, `ship_integrate`, `ship_review_request`, `ship_finish`, `ship_handoff`, `ship_doctor_report`.

### 22.5 CLI

`ship init | connect antigravity | doctor | status | log | handoff | decide | waive | lease take | harness (list|diff|rollback) | experiment (new|run|report) | stats | hook <event>`.

## 23. Failure modes

**D** = enforced deterministically by the engine. **I** = depends on an agent following instructions (with how it's detected).

| Failure | Root cause | Prevention | Detection | Recovery | Acceptance test | D/I |
|---|---|---|---|---|---|---|
| Hanging terminals, orphaned processes | Commands in agent terminals; children holding pipes; stdin waits; pagers | All SHIP commands via `ship_run`: own group, no stdin, pagers off, deadline + idle limit, done when main process exits | Runner timers | Kill group (TERM→KILL); mark run incomplete if a child survives | `sh -c 'echo ok; sleep 600 &'` returns in ≤ 3 s with no survivor | D |
| Subagents stuck | Approval prompts in subagents; invalid tool names; no heartbeat | No command tools in roles; generated tool lists; heartbeats | No `ship_*` call within heartbeat | Stop via cancel; mark attempt superseded; one rerun; decision | Fake role silent past heartbeat → stalled, late report rejected | D (detection), I (stop needs Lead or you) |
| Hooks failing silently | Surface doesn't fire hooks; renamed tools | Matchers on current names only; MCP backbone doesn't need hooks | Heartbeat per hook event; guard status in every briefing | Run in checked mode; gates still apply | Disable hooks → briefing says "Guard OFF"; finish still enforced | D |
| Incorrect tool names | Docs drift; copied mappings | Role files from `ship_doctor_report` | `ship doctor` compares role files vs reported tools | Regenerate; solo until fixed | Role file with an unknown tool is never written | D |
| Excessive context | Long briefings, injected repeats, big outputs | §10 caps | Briefing size check; output caps | Truncate with references | Briefing > 1,500 tokens fails a unit test | D |
| Unnecessary token spend | Over-staffing; reviewer sprawl | Risk × size staffing; estimates shown | Subagent-run counts per item | Budget decision | Routine fix uses 0 subagents | D |
| Skipping required steps | Agent ignores the skill | Gates refuse transitions without required events | Gate refusals logged | Lead told exactly what's missing | Build without RED is refused at finish | D |
| False completion claims | "Done" from chat | Only `ship_finish` sets verified; handoff shows state | Chat claims don't change state | n/a | Agent says done without finish → item still active | D |
| Stale verification evidence | Edits after green | Snapshot binding | Snapshot mismatch | Rerun required checks | Edit after GREEN → finish refuses | D |
| Reviewers sharing builder context | Same conversation; inherited instructions | Fresh subagent + packet only; rules kept out of AGENTS.md | Marker probe (M0, after host updates) | Pending review; your review or waiver | Parent marker visible → review not counted | D (probe) + I |
| Lost progress between conversations | `/tmp` state, TTLs, consume-once, failing test refused | Event log in the home dir; no work expiry; RED resumes | `ship_start` finds open items by worktree and branch | Lease takeover; stale proof refresh | v4's two-session demo | D |
| Incorrect classification | Agent misjudges | Path floor; low-confidence asks; your override | Overrides recorded | Raise mode or risk mid-item | Auth path touched in Routine → raised to Sensitive | D (floor) + I |
| Conflicting edits | Overlapping write sets | Overlap rejection; per-task worktrees; scope check | Diff vs allowed paths | Refuse report; reassign | Two tasks on one file → sequenced | D |
| Too many approval prompts | Approvals on routine work | Approvals only for Standard+ new behaviour designs, Sensitive gates, waivers, harness changes; batched in one decision | Count per item | n/a | Routine item: zero approvals | D |
| Dependency failures (adapters, tools) | Missing binaries; version conflicts (codebase-memory admission) | All adapters optional; time-limited | Health checks; degraded banner | Continue without; say what's missing | Uninstall RTK → runs still work, banner shown | D |
| Windows/WSL issues | Config side, profile, `/mnt/c` | §21 | `ship doctor` | Guided fix | Doctor on fresh WSL lists all checks | D |
| Uncontrolled retries, loops | Agent keeps retrying | Same failure ×3 → decision; 30-invocation breaker where hooks fire; ≤ 2 gap rounds; 1 re-review; 1 role retry; Stop hook honours `continuationActive` [V] | Counters in events | Decision for you | Fixture with an always-failing test stops after 3 attempts | D |

**What still depends on agents:** writing a good design, choosing the right fix, honest reports (mitigated by engine-recorded evidence and scope checks), calling `ship_start` at all (mitigated by the `PreInvocation` reminder where hooks fire and the pre-commit `ship check`), and stopping a stalled subagent (the engine detects it; only the Lead or you can stop it).

## 24. Roadmap

Each milestone leaves a usable workflow.

**Progress:** M0 done 11 Dec 2026 (`docs/history/m0-findings.md`). M1 done 11 Dec 2026 (`docs/history/m1-status.md`).

| Milestone | Deliverable | Exit test |
|---|---|---|
| **M0: Baseline and probes** (needs you, ~1 session) | Inventory old SHIP scripts and the 23 tests; run probes on your machine: MCP side under WSL, hooks firing, `invoke_subagent` and its MCP visibility, tool names, cancel, marker probe, sandbox on WSL, snapshot timing on your biggest repo | A probe report replacing each [A] with a result |
| **M1: Standalone core** | Engine: record, runner, snapshot, gate (basic), handoff; MCP + CLI; `/ship` skill; Answer, Debug, Build (Lead-only); secrets scan; budgets | v4's two-session Debug demo with all adapters off; stale proof rejected; hang tests pass |
| **M2: Guard and review** | Hooks (guard, briefing, Stop), plugin install, role-file generation, Reviewer, citations, disputed findings, risk floor, Design and Review modes | Missed caller caught; timed-out reviewer can't clear; risk raised by path |
| **M3: Team** | Scouts, Builders, waves, overlap rejection, integration worktree, Auditor, adapters (RTK, codebase-memory) | Two independent tasks merged; conflict detected; user edits preserved; integration-only failure caught |
| **M4: Specialists** | UI (Playwright CLI, DESIGN.md checks), Security (semgrep, osv-scanner, threat model), Performance (bench through `ship_run`) | UI fixture catches a mobile or keyboard defect; seeded vulnerability found |
| **M5: Measured improvement** | Failure signatures, Retro, validation, replay set, paired experiments, harness versions, rollback | One useful change adopted with numbers; one harmful change rejected; cost reported |
| **M6: First Keel feature, built with SHIP** | Keel's read-only work-item and handoff view over SHIP's store | A fresh session reads the same nine fields through Keel and acts correctly |
| **M7+: Keel product layers** | Dashboard, SQLite cache, other agents' connectors, git sync, passkeys | Task started in Antigravity continues in Codex with scope, evidence and decisions intact |

Collect the M5 measures from M1 on.

## 25. Acceptance criteria and regression tests

**Engine fixtures (no model):** hang tests (never-ending, stdin wait, child holding stdout, idle silence, output over the limit, git editor prompt, merge conflict); snapshot tests (unchanged pass accepted; tracked edit, untracked input, config edit each make proof stale; intentional RED preserved); zero-tests-selected never counts; scope (path alias via symlink outside the root refused); lease (two sessions, one writer); torn event line recovered; effect intent without done inspected before retry.

**Workflow regressions** (from v4, all kept): new request = new item; hook never fires → proof still recorded, briefing says limited; crashed session with intentional RED resumes; reviewer timeout or bad citation leaves review unresolved; instructions inside a source comment are treated as code; shared code changed after a task passed → integrated checks rerun; repeated completed operation doesn't duplicate its effect; missing patch reported before implementation.

**Added here:** routine fix uses zero subagents and no approvals; sensitive path in a Routine item raises risk; role file never names a tool not reported; subagent stalled on an approval → shown as stalled with the reason; Stop hook never loops with `continuationActive`; `.bashrc` with a themed prompt doesn't affect `ship_run`.

**Skill tests** (addyosmani tiers): structure (CI), trigger routing (sample requests pick `/ship` and the right mode; no collision with Superpowers descriptions), behaviour (replay tasks on demand).

## 26. Migration from SHIP to Keel

1. **M6:** Keel starts as new packages and a dashboard in the same repo, reading SHIP's store and `.ship/` files in place. Nothing is exported.
2. Each Keel product feature lands as a SHIP work item; its handoffs become Keel's test data.
3. When the dashboard exists, approvals move there (verified approvals with passkeys for sensitive gates, architecture.md §6). Chat-recorded approvals stay valid for routine and are labelled guardrail-level.
4. A SQLite cache is added for queries, rebuildable from the event logs; the logs stay the source of truth until Keel's git-ref sync needs its own export.
5. Other agents' connectors reuse the same MCP tools and packets; the Antigravity plugin becomes one connector among several.
6. The binary gains the name `keel`; `ship` stays as an alias. `.ship/` is read as Keel's project directory; renaming is optional and scripted.
7. Retired along the way: guardrail-only approvals for sensitive work, JSONL-only projections, same-machine-only handoff.

No step needs both systems writing the same item, so v4's cutover and reconciliation machinery isn't needed.

## 27. Decisions that need your input

1. **Approve the engine choice:** one Go program `ship`, built now and grown into Keel (this doc), instead of v4's temporary runner and later re-implementation.
2. **Old SHIP files:** where are the old scripts and the 23 tests now (WSL `~/.gemini/config/skills/ship`?). M0 needs read access to port them as fixtures. Nothing will be changed.
3. **Default reviewer count:** this design uses one fresh Reviewer for Standard risk, plus specialists only when triggered. OK? (Your earlier open question.)
4. **ContextShield `ctx`:** is it your own tool? If so, share it in M0; otherwise PDF reading falls back to `pdftotext` through `ship_run` and outlines to codebase-memory.
5. **Antigravity plan:** `/boost` and `/teamwork` need a paid plan, and `/swarm` in the CLI needs business or enterprise. Which do you have?
6. **Improvement budget:** default 2 experiments a week, ≤ 12 task runs each. Too much or too little?
7. **Where the code lives:** a new private GitHub repo `ship` that I create in your account, or one you create.
8. **Sensitive approvals before Keel:** `ship decide` in a terminal for sensitive gates (stronger), or your chat message is enough (faster)?

## Adversarial review of this design

I attacked the draft above; these are the problems found and how the text above was changed.

| Attack | Finding | Change made |
|---|---|---|
| Is there still a circular dependency? | SHIP will be used to build Keel, which is the same engine SHIP runs on. A bad engine change could break the tool making it. | SHIP runs from an installed pinned release, never its own working tree; engine enforcement changes are Sensitive (§6, §8.2). The first engine is built with plain Antigravity + Superpowers, not with the rebuilt SHIP. |
| Is MCP really terminal-free under WSL? | If the App launches MCP on the Windows side, `ship mcp` can't run Linux commands directly. | M0 probe and `wsl.exe -e ship mcp` fallback; CLI fallback stays (§21). |
| Can the engine be fooled? | A Builder can edit files and then report; evidence is engine-made, but an agent could still edit the store as the same OS user. | Stated as a limit (§18); anti-forgery rules where hooks fire; finish gate fails on unrecorded changes to `.ship/`. |
| Hidden dependency on hooks? | Approvals via `force_ask` need hooks. | Chat-recorded and `ship decide` approvals work without hooks (§4.1). |
| Snapshot cost on big repos | `git write-tree` over a temp index touches every untracked file; large untracked binaries could be slow. | Respect `.gitignore`; M0 timing probe; charter can scope evidence to paths (§16.2). |
| JSONL concurrency | Two `ship mcp` processes (main + subagent sessions) appending to one item. | Single writer per item via lease; subagents write through report calls, which append under the lease holder's lock, serialised by a short file lock (§14). |
| Over-engineering risk | 15 MCP tools, 7 roles, 5 adapters, experiments. | M1 ships 8 tools and the Lead alone; roles arrive in M2–M4; experiments in M5 (§24). |
| Reviewer independence assumption | EGM shows host instruction files leak into reviewers. | Rules out of AGENTS.md/GEMINI.md; marker probe (§16.5). |
| Unsupported estimates | "25–40 min" and timeouts are guesses. | Marked proposed defaults in the charter; replaced by measured medians after M1 (§20). |
| Learning from too little data | 8–12 replay tasks give noisy comparisons. | Deterministic outcomes first; raw results and sample sizes shown; mixed results go to you (§19.6–19.7). |
| Native features may change fast | `/swarm` is preview; docs change. | Only `invoke_subagent`, hooks, plugins and MCP are Core; doctor re-probes on Antigravity version change (§12.2). |

## 28. Sources

**Read from source today (fresh clones, default branch, 10 Dec 2026):** google-research/harness2 (code and prompts: `core/recursion.py`, `core/prompts.py`, `core/library.py`, `core/selection.py`, `core/tree.py`), google/elephant-goldfish-model (`docs/harnesses.md`, skills, personas), github/spec-kit (v1.5.0; workflows, converge), affaan-m/ecc (`docs/ANTIGRAVITY-GUIDE.md`, agents, hooks), obra/superpowers (Antigravity mapping), multica-ai/andrej-karpathy-skills, DietrichGebert/ponytail, nykooi1/vibe-wise, mattpocock/skills (`retro`), addyosmani/agent-skills (evals), DeusData/codebase-memory-mcp, rohitg00/agentmemory (v0.9.35), ActiveMemory/ctx, rtk-ai/rtk (v0.49.0; `src/lib.rs`), upstash/context7, ast-grep/ast-grep (0.51.3), d4vinci/Scrapling, Leonxlnx/taste-skill, microsoft/playwright-mcp, microsoft/playwright-cli, meta/astryx, cloudflare/security-audit-skill, semgrep/semgrep and semgrep/mcp (deprecated notice), google/osv-scanner, gitleaks/gitleaks, sickn33/antigravity-awesome-skills, JuliusBrussee/caveman.

**Papers and docs:**
- Harness² paper: https://arxiv.org/abs/2610.14224 (PDF: ablations, cost, failure cases); site: https://harness2.github.io
- Antigravity: subagents https://antigravity.google/docs/subagents.md · hooks https://antigravity.google/docs/hooks?tab=cli · plugins https://antigravity.google/docs/plugins · permissions https://antigravity.google/docs/permissions.md · sandbox https://antigravity.google/docs/sandbox/ · swarm https://antigravity.google/docs/swarm/ · boost https://antigravity.google/docs/boost/ · teamwork https://antigravity.google/docs/teamwork/ · agents command https://antigravity.google/docs/cli/commands/agents
- Antigravity on WSL: https://dev.to/gde/resolving-wsl-friction-with-google-antigravity-the-agy-20-and-agy-ide-edition-59im
- Stuck terminal tasks (macOS): https://discuss.ai.google.dev/t/completed-agent-terminal-tasks-remain-running-and-leave-uncancellable-high-cpu-log-processes/175985
- Playwright CLI: https://playwright.dev/agent-cli/introduction
- DESIGN.md spec: https://raw.githubusercontent.com/google-labs-code/design.md/main/docs/spec.md
- Transitions.dev: https://transitions.dev

**Project documents:** old-ship-expected-working.md, 2026-12-09-ship-design.md (v2), 2026-12-10-ship-team-design.md (v3), v4 by Codex (uploaded 10 Dec), product.md, architecture.md.

**Missing context:** the old SHIP scripts and their 23 tests (on your machine, not attached); your Antigravity version and plan; probe results for every [A] item; the identity of `ctx`.
