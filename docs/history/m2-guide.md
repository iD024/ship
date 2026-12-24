# Using SHIP 0.2 (M2)

SHIP keeps an agent's work honest: it records what you asked for, runs the checks itself, ties every result to the exact code it ran on, and only says "done" when the proof is current. M2 adds an **independent Reviewer**, **Design** and **Review** modes, and an optional **guard** that stops agents from working around SHIP.

Use `/ship` for real work. For small questions and quick edits, a plain prompt is cheaper.

## 1. Install, upgrade, undo

Run these in a WSL terminal (your own, not an agent's).

```sh
cd ~/Projects/ship
go build -o bin/ship ./cmd/ship        # needs the Go SDK on PATH (see below)
./bin/ship connect antigravity --dry-run
./bin/ship connect antigravity          # installs the pinned binary, MCP server and /ship skill
ship version                            # ship 0.2.0-m2
```

Then start a **new** Antigravity conversation so it loads the MCP server and skill.

- **Upgrade:** build and run `./bin/ship connect antigravity` again. Repositories you opted in are refreshed to the new binary, except ones with open items; for those, finish or cancel the items and rerun `ship connect antigravity --project DIR`.
- **Undo:** `ship connect antigravity --undo` restores your Antigravity config from the backup.
- **PATH:** the MCP server keeps the PATH of the terminal you ran `connect` from, and `ship_run` uses it. If a project needs Go (the ship repo does), run `export PATH=$HOME/.local/sdk/go1.27.5/bin:$PATH` before `connect`, or `go test` fails inside SHIP.

## 2. Turn on the guard and the Reviewer for a repository

The global install gives every repository the engine and the `/ship` skill. The guard hooks and the Reviewer subagent are **per repository**:

```sh
ship connect antigravity --project ~/Projects/myrepo --dry-run
ship connect antigravity --project ~/Projects/myrepo
```

This writes two files into the repository:

| File | What it does |
|---|---|
| `.agents/hooks.json` (group `ship_guard_m2`) | Runs `ship hook …` on tool calls, new turns and stops. Other hook groups are kept. |
| `.agents/agents/ship-reviewer.md` | The isolated Reviewer. It runs its own SHIP server (`ship_review`) with only three tools: read the packet, search the frozen code, submit the report. |

Commit both files, or add them to `.gitignore`, before starting SHIP items. Otherwise they show up as changes. To remove them: `ship connect antigravity --project ~/Projects/myrepo --undo` (it removes only SHIP's group and refuses to delete a role file you edited).

`ship doctor` run inside the repository shows the Guard line.

`~/Projects/ship-probe-m2` is already opted in as a sandbox.

## 3. Starting work

Type your request, then `/ship` (or name a mode: `/ship debug …`). The agent picks:

- a **mode**: answer, build, debug, design or review
- a **risk**: routine, standard or sensitive

It shows you both in one line each. Risk can be raised by the agent or by the engine (for example, when a change touches charter-listed sensitive paths); only you can lower it.

| Mode | Use it for | Ends with |
|---|---|---|
| **Answer** | A question. No edits. | ANSWERED |
| **Debug** | Something is broken. First a failing test (RED), then the fix (GREEN). | VERIFIED, READY FOR REVIEW or NOT DONE |
| **Build** | Agreed new behaviour. One criterion per behaviour, each with its own test. | VERIFIED, READY FOR REVIEW or NOT DONE |
| **Design** | The approach isn't agreed yet. The agent writes a design doc, gets it reviewed and approved, then the same item becomes Build. | DESIGN APPROVED |
| **Review** | Review existing changes against a branch or commit, without editing. | REVIEWED, with the findings |

Example prompts:

- `How does the handoff note get written? /ship`
- `/ship debug the date label shows yesterday for UTC+5:30 users`
- `/ship build add a --json flag to ship status`
- `/ship design a plugin system for adapters`
- `/ship review the changes on this branch against main`

Answer and Review don't create `.ship/` files in a repository that doesn't have them yet. The first Build, Debug or Design item does create `.ship/project.json` and `.ship/charter.json` (the done checks and sensitive paths); commit them.

## 4. The independent review

Routine work doesn't need a review. Standard and sensitive work do:

1. When every criterion has current proof, the agent calls `ship_review_request`. SHIP freezes a **packet**: goal, criteria and proof, the diff, changed symbols and their callers, and your `.ship/standards.md` if it exists.
2. The agent invokes the `ship-reviewer` subagent with only `Review SHIP packet pk_…`. The Reviewer starts fresh: it doesn't see the conversation, your global rules or other MCP servers.
3. The Reviewer reports findings P0 to P3. Each finding must quote the exact line it cites; SHIP checks every quote. A report from anywhere other than the Reviewer's own server is rejected.
4. The agent calls `ship_finish`.

| Result | Meaning |
|---|---|
| Review **pass** (or pass with caveats) | Standard work is VERIFIED. Caveats (P2/P3) are listed in the result and handoff. Sensitive work becomes READY FOR REVIEW: you still accept it. |
| Review **fail** (any P0/P1) | NOT DONE until the agent fixes each finding and passes a new review, or you dismiss the finding. |
| No review (no Reviewer, timed out twice) | Standard work waits for you (READY FOR REVIEW). Sensitive work needs your waiver first. |

A review counts only for the exact code, criteria and plan it saw. Any later edit, or a change to the criteria or plan, means a new review. Each item gets 3 review rounds; `extend-budget` adds 3 more.

## 5. Your decisions (owner only, from your own terminal)

Agents can't run these: the guard refuses `ship decide` and `ship connect` in agent terminals.

Since 0.3.10 the first one, `review-accept`, also works as a chat reply: when the ship-reviewer passed the work, READY FOR REVIEW asks you in chat and the agent passes your message on. SHIP checks it against the conversation where the App lets it, and records how far it could ([details](m310-status.md)).

```sh
ship decide ITEM review-accept --reason "read the diff, looks right"
ship decide ITEM dismiss-finding code-pk_…-R1-F2 --reason "intended behaviour"
ship decide ITEM waive review --reason "no reviewer available"    # sensitive work, this snapshot only
ship decide ITEM approve-design --reason "…"                     # sensitive designs
ship decide ITEM lower-risk routine --reason "…"
ship decide ITEM extend-budget --reason "…"
ship decide ITEM approve-charter --reason "…"                    # after a charter edit weakened the rules
ship decide ITEM unblock|cancel|close-with-exception --reason "…"
```

For a **standard** design, approving in chat is enough: the agent records your exact words.

Item ids and finding ids come from `ship status --project DIR` or `ship status ITEM`.

## 6. The guard

With the hooks installed, the briefing's **Guard** line reads:

| State | Meaning |
|---|---|
| **ON** | Hooks are firing. |
| **INSTALLED** | Hooks are configured but haven't been seen in the last 30 minutes (normal before the first conversation). |
| **DEGRADED** | A hook failed recently. Failed hooks let calls through. |
| **OFF** | This repository isn't opted in. |

While the guard is on:

- **Terminal:** commands are refused while an item is open. Builds and tests go through `ship_run`. A single plain `ship …` CLI command is allowed.
- **Owner commands:** `ship decide` and `ship connect` are refused in agent terminals.
- **Protected files:** writes to `.ship/charter.json`, `.ship/project.json`, `.ship/standards.md`, `.agents/hooks.json`, the reviewer role file and the SHIP store are refused.
- **Read-only items:** recognized file edits are refused in a conversation working on an Answer or Review item.
- **Reviews:** only the Reviewer can submit them. `ship_report` and the `ship_review` server are refused everywhere else.
- **New conversation:** it gets a one-line note when an item is open.
- **Stopping mid-item:** one nudge, at most, to finish or hand off.

Hooks **fail open**: if one crashes or times out, the call goes through. The engine's gates at `ship_finish` are what decide, guard or no guard.

## 7. Resuming, handoffs and drift

- `/ship continue` resumes the latest open item; the briefing's **Next** line says what to do. Use the item id when several are open.
- `ship handoff ITEM` (or `ship_status` with `full: true`) shows the goal, plan, proof, open questions, lessons and the next step.
- If files change during an Answer or Review item (another agent, you, an editor), SHIP doesn't blame the agent. It finishes and lists the changes as drift, "author unknown". A Review covers the code as it was when the item started; start a new Review for later changes.

## 8. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| The agent runs `ship_preflight.py` or `git status` in the terminal first | An old pre-SHIP "Master Protocol" in `~/.gemini/config/GEMINI.md` (removed on 11 Dec 2026), or in a repository's `AGENTS.md` or rules. Remove it there. |
| Guard says INSTALLED in a new repo | No hook has fired yet. Send any message in a new conversation in that repository. |
| `subagent "ship-reviewer" not found` | The repository isn't opted in, or the conversation started before the opt-in. Run `ship connect antigravity --project DIR` and start a new conversation. |
| "report rejected" | The packet was superseded, the 15-minute deadline passed, the code changed, or the report came from outside the Reviewer. `ship_status` shows the reason; request a new review. |
| `go: command not found` inside SHIP | The PATH captured at `connect` lacks Go. See section 1. |
| "busy" | A command or finish for the item is still running. Wait for it, then retry. |

## 9. A first trial

In the App, open `~/Projects/ship-probe-m2` and start a new conversation:

> `/ship build add greet.py with greet(name) returning "Hello, <name>!" and a pytest test. Risk standard.`

You should see:

1. Guard ON in the briefing.
2. A RED, then a GREEN through `ship_run`.
3. A review request, and a `ship-reviewer` subagent that reports back.
4. VERIFIED (or the findings to fix).

Check the result with `ship status --project ~/Projects/ship-probe-m2`.

## Known limits

- The guard and the Reviewer's separation are guardrails against a careless agent, not security against a hostile one. Hooks fail open, and the protected files can still be edited outside Antigravity.
- Not yet proven in the Windows App: the role file loading in the App, the exact names of Antigravity's write and edit tools (the guard recognizes the documented ones), the PreInvocation note, and Stop behaviour other than a normal stop. Section 9 exercises most of these.
- The Reviewer's quality depends on the model; SHIP checks its citations, not its judgement.
