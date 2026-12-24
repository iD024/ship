# SHIP: how it is built

As of 0.3.11 (24 December 2026). Update this file when the structure or a lasting decision changes; what each version changed belongs in the [changelog](CHANGELOG.md).

## What it is for

A coding agent loses the thread between conversations, and it can call work done after a later edit broke the check it relied on. SHIP keeps both outside the agent: a record of the goal, the decisions and the next action, and evidence tied to the exact files it tested. The measure of success is that a fresh conversation goes on correctly without the owner explaining the task again, and that nothing is called done without current proof.

SHIP runs on Linux and WSL2. Antigravity is the agent host it is made for and tested with. Agents without MCP can use the CLI. A later product, Keel, is meant to be built around the same engine; the [design](docs/ship-final-design.md) describes that intent and is older than the code.

## The parts

| Where | What it does |
|---|---|
| [cmd/ship](cmd/ship) | The command line: one function per command in `commands.go`; timeline, diagnosis and debug bundle |
| [internal/mcp](internal/mcp) | The MCP server and the tool schemas for each role |
| [internal/engine](internal/engine) | Everything that decides: items, checks, finish, reviews, specs, Builders, briefings, handoffs, `ship_next` |
| [internal/record](internal/record) | Each item's hash-chained event log and the lease that allows one writer |
| [internal/runner](internal/runner) | Runs commands with time and output limits and cleans up their processes |
| [internal/snapshot](internal/snapshot), [internal/evidence](internal/evidence) | Which files a result belongs to, and what a test run proved |
| [internal/spec](internal/spec) | Reads a requirements file and checks the plan made from it |
| [internal/worktree](internal/worktree) | The Builders' git worktrees, merging and part commits |
| [internal/policy](internal/policy), [internal/secrets](internal/secrets) | The project's charter, risk, budgets, command rules, secret scan and redaction |
| [internal/codemap](internal/codemap) | The small code map behind "Likely files" and the review packet |
| [internal/connect](internal/connect) | Installs the pinned binary, the skill, the MCP entry and the workspace hooks, with backup and undo; removes old binaries |
| [internal/host](internal/host), [internal/trace](internal/trace), [internal/diagnose](internal/diagnose) | Reads Antigravity's logs, writes the debug trace, finds the cause of a stuck run |
| [assets](assets) | The skill, the agent files, and the texts that a reply gives when they are needed |

## Who may do what

Each agent has its own server and sees only its own tools.

| Role | Tools |
|---|---|
| Lead (the conversation with the user) | `ship_start`, `ship_status`, `ship_record`, `ship_run`, `ship_finish`, `ship_review_request`, `ship_next` |
| Builder | `ship_packet`, `ship_write`, `ship_edit`, `ship_run`, `ship_report` |
| Reviewer | `ship_packet`, `ship_search`, `ship_report` |

The owner decides from the terminal with `ship decide`, or in chat where SHIP asks for it. Commands that change the owner's installation, history or debug settings refuse an agent.

## How work runs

- **Answer, Build, Debug, Design, Review.** One item per request. Outside a spec the Lead does the work itself, in the plan's order.
- **A spec.** `ship_start(spec=PATH)` starts a read-only intake. The Lead writes the design and the plan to files under `docs/ship/`, the owner says yes once, and from then on the Lead calls `ship_next`. The engine sets the project up, hands tasks to Builders or to the Lead, merges, checks, gives one fix step and commits each part to `ship/<spec>`. `ship commit --spec` lands it and is the owner's to run.
- **Reviews.** Off by default for standard work. Sensitive work needs an independent review or the owner's waiver.

## Rules that hold everywhere

- **Proof.** A result counts for one snapshot of the files, one environment and one command. RED is a parsed test failure recorded on purpose, or derived from the files before the part; it stays true after later edits. GREEN must be current at the finish. Timeouts, setup errors and empty test selections prove nothing. What SHIP can't check fails the finish.
- **Records.** The event log is the truth; status, handoff and briefings are computed from it. A torn last line is repaired; damage before it is reported. The store is `$SHIP_HOME`, else `$XDG_DATA_HOME/ship`, else `~/.local/share/ship`.
- **One writer.** A session holds the item's lease. After a takeover the old session's writes are refused.
- **The owner's files.** Builders work in worktrees inside the store. A result that overlaps the owner's edits is held, not merged. What git can't read is rebuilt from the records or named, never deleted.
- **Hooks are a help, not the authority.** They can fail open in the host. The engine enforces its rules on every call it receives.
- **The charter** (`.ship/charter.json`) holds the project's checks and limits. Relaxing it needs the owner's approval.
- **Old binaries stay** until the owner runs `ship clean --old-versions`, because open items and connected projects can still use them.

## What isn't proven

Automated tests and scripted agents cover the engine. Only runs in the App show how the agent reads the skill and the replies, whether hooks fire and whether Builders start. The status notes in [docs/history](docs/history) say for each version what was run there.

## Where to read more

[Design](docs/ship-final-design.md) (intent, December 2026) · [History](docs/history) (plans, probes and status notes per milestone) · [Releasing](docs/RELEASING.md)
