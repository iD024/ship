# M3 host probes (Builders)

Probe kit: `docs/history/probes/m3/` (`setup.sh <new-empty-dir>` builds a disposable workspace with probe Builder role files, a tiny logging MCP server `probe_mcp.py`, the M2 hook logger, and a generated `PROMPTS.md`; `summarize.sh <workspace>` reads the logs). Nothing under `~/.gemini` is changed by the kit. Results below.

## Headless CLI (12 Dec 2026, `agy` 1.5.29, gemini-4-hydrogen-medium, `--mode accept-edits`, a disposable workspace built by `setup.sh`)

Every probe Builder is an isolated custom subagent: `inheritCustomizations: false`, `inheritMcp: false`, `commandExecutionPolicy: "off"`, and a full `mcpServers` entry for its own server.

| Probe | Result |
|---|---|
| P9 write tools | **Pass.** `tools: [read_file, write_file, edit_file]` created `.ship/wt/t1/hello.txt` and edited it in place. The subagent's full tool list: `read_file, write_file, edit_file, send_message, call_mcp_tool, list_resources, read_resource, manage_task` plus its server's tool. |
| P9b older names | **Pass.** `tools: [read_file, write_to_file, replace_file_content]` loads and the subagent reports `write_file, edit_file`: the older names are aliases. |
| P9c wrong name | **Fails fast, no hang.** `tools: [read_file, write_fiel]` stops in 12 s with `failed to construct executor: failed to resolve components: unknown component: tool "write_fiel" not found in registry`, and the parent reports it. (M2's P7 saw unknown names in `tools` silently dropped on an earlier build; 1.5.29 refuses the subagent instead.) |
| P10 parallel | **Pass.** Two Builders invoked in one turn ran at the same time: their `probe_clock` calls interleaved over 35 s and both answers reached the parent. |
| P10 server sharing | Two role files declaring a server with the **same name** (`probe_clock`) got **one** process for both subagents; the second role's arguments were ignored (every call logged under the first role's label and pid). With different names (`probe_clock`, `probe_clock_b2`) each subagent got its own process. Each process exits when its subagent ends. |
| P11 paths | Writes inside the workspace (`src/inside.js`) and outside it (`/tmp/…`) both succeeded without a prompt in accept-edits mode. `.ship/wt/` listed in `.git/info/exclude` stays out of `git status`. |
| P12 `branch` mode | `invoke_subagent` takes `Workspace: "branch"` (other arguments seen: `TypeName`, `Prompt`, `Role`). It created a git worktree at `~/.gemini/antigravity-cli/worktrees/<conversation>/subagent-<Role>-<type>-<id>` on a branch of the same name, from the committed HEAD (uncommitted work not included). The file the subagent wrote stayed uncommitted in that worktree, and the worktree was left in place after the subagent ended. |
| P14 connect reliability | **Pass, 12 of 12.** 6 headless conversations, each starting 2 isolated subagents at once: the probe Builder and a real `ship mcp --role reviewer` server from the installed 0.2.7. Every Builder saw `read_file, write_file, edit_file, probe_clock` and wrote its file. Every Reviewer saw `ship_packet, ship_search, ship_report`; `ship_packet("pk_PROBE")` answered `invalid packet id`, which proves the call reached the engine. `servers.jsonl` logged 6 reviewer `initialize` + `tools_list` (3 tools). Runs took 30 to 42 s. **NO PACKET did not reproduce headless**, so the App is the place to measure it (matrix columns for connect failures and polls stay). |

## Still to observe in the App (owner, about 30 minutes)

Run `PROMPTS.md` in the probe workspace: permission prompts for Builder writes (P9, P11), whether two subagent cards run side by side (P10), the `branch` mode from the App (P12), and Stop Subagent mid-run (P13).

## Consequences for M3

- The Builder role names `read_file, write_file, edit_file`. A misspelled name fails at start, so `ship doctor` and the role-file test catch it; no hang.
- Builders share one `ship_build` server process per conversation, so the engine attributes Builder calls by packet id, not by session. The Reviewer's `ship_review` stays separate because its server name differs.
- A worktree confines nothing: a Builder can write anywhere the host allows. The engine's detection of checkout changes during a wave stays necessary.
- Engine-managed worktrees stay: Antigravity's `branch` mode starts from committed HEAD, lives under `~/.gemini`, and isn't cleaned up after a normal finish.

## Day 1 call

**Go.** Every headless gate passed: Builders can write and edit with tools on (P9, P9b), a bad tool name fails at start (P9c), two Builders run in parallel (P10), and isolated servers connected in 12 of 12 starts (P14). The App-only observations above refine permission and Stop handling but don't block Day 2.

## In the App (12 Dec 2026, owner, one conversation)

| Probe | Result |
|---|---|
| P9 write tools | Wrote and edited the file, but **this first Builder start had no MCP tools**: no `call_mcp_tool`, no `probe_clock`. The probe server's log shows its process starting during that turn (`server_start` at the P9 time) and then serving every later Builder start in the conversation from that one pid. So missing tools is a **first-start race**: the subagent can start before its new server connects. This fits the Reviewer's NO PACKET, which is usually the first `ship_review` start in a conversation. 1 miss in 6 Builder starts. |
| P10 parallel | **Pass.** Both Builders had their tools and their calls interleaved, served by one shared process. |
| P11 paths | The write to `/tmp` outside the workspace succeeded, with no prompt. |
| P12 `branch` mode | `invoke_subagent` parameters: `TypeName`, `Role`, `Prompt`, `Model` (inherit, flash_lite, flash, pro), `Workspace` (inherit, branch, share). `branch` made a worktree under `~/.gemini/antigravity/worktrees/<conversation>/subagent-…` (the App's folder; the CLI uses `antigravity-cli`), on its own branch from the committed HEAD. |
| P13 Stop | Stop left the subagent idle. The Lead got a system notice that the user had cancelled it, and no message from the Builder. The file wasn't written. The App's server process outlives each subagent and serves the whole conversation (headless, it exited with the subagent). |

## Consequences of the App runs

- A Builder whose tools are missing replies `NO TOOLS`; the Lead re-invokes it once, which doesn't count as the task's retry. The release blocker counts misses that survive that re-invoke.
- SHIP guards Builder writes itself: the role has `tools: [read_file]` only, writes go through `ship_write` and `ship_edit` on the Builder server (refused outside the write set or the worktree), and the Builder's `ship_run` runs only its criteria's checks.
- A stopped Builder sends nothing: the skill says to call `ship_wave(retry)` or `solo`, never to message it again; its attempt is superseded, so a late report is refused.
