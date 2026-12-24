# M2 host probes

Probe kit: `docs/history/probes/m2/` (`setup.sh` builds a disposable workspace with workspace-level `.agents/hooks.json`, probe subagents and markers; `summarize.sh` reads the hook log; `global-marker.sh` adds and removes the temporary global-rules marker with a backup). Nothing else under `~/.gemini` is changed.

## Headless CLI (11 Dec 2026, `agy` 1.5.29, gemini-4-hydrogen-medium, workspace `~/Projects/ship-probe-m2`)

| Probe | Result |
|---|---|
| P1 events | All six events fire from the **workspace** `.agents/hooks.json`, including inside subagents. Every input carries `conversationId`, `rootConversationId` (the parent's id inside a subagent), `cwd`, `workspacePaths`, `hookEventName`, `lastUserInput`, `transcriptPath`. `PostToolUse` also has `result` and `error`. Tool names seen: `read_file`, `run_command` (args `CommandLine`, `WaitMsBeforeAsync`), `call_mcp_tool` (every MCP call, lazily loaded), `invoke_subagent` (args `TypeName`, `Prompt`, `Role`; returns at once, the subagent reports back with `send_message`), `send_message`. |
| P2 deny | `{"decision":"deny","reason":…}` blocks; the agent sees `tool call denied by pre-tool hook: <reason>`. |
| P2 fail-open | A hook that exits 3 with non-JSON output, and one that outlives its 3 s timeout, both let the command run. Hooks are a guard, never the authority. |
| P3 Stop | `{"decision":"continue","reason":…}` continues once; the next Stop has `continuationActive: true` and `executionNum: 1`. `fullyIdle` is false while subagents still run. |
| P4 subagent MCP | Subagents reach `ship_*` through `call_mcp_tool` and share the parent's `ship mcp` process (same SHIP session id), so the engine cannot tell a reviewer's call from the Lead's by session. Hook inputs can (conversation vs root conversation). |
| P6 isolation | Default custom subagent: sees global `GEMINI.md`, workspace `AGENTS.md` and workspace rules; not the parent conversation. `rules: [...]` **adds** a rule, it does not replace inheritance. `excludeDefaultComponents: true`: isolated, but loses all MCP servers (`mcpServers` in frontmatter did not restore `ship`). **`inheritCustomizations: false` + `inheritMcp: true`: sees only its own body, its named rule and the packet, and still has `ship_*`.** This is the Reviewer configuration. |
| P7 commands | With `commandExecutionPolicy: "off"` and `tools: [read_file]` no subagent had a command tool; nothing waited on a prompt. Every subagent also gets `send_message`, `call_mcp_tool`, `list_resources`, `read_resource`, `manage_task`. `grep_search`, `find_by_name` and `list_dir` in `tools` were silently dropped, so a Reviewer has no built-in search: SHIP provides `ship_search` over the reviewed snapshot. |

Rechecked after the App run: the `inheritCustomizations: false` subagent (`p6c`) produced **no hook events at all**, while default subagents did. Workspace hooks are a customization that this setting turns off.

## Windows App (11 Dec 2026, Antigravity App on Windows with the WSL workspace, gemini-4-hydrogen-xhigh)

The owner ran `PROMPTS.md` steps 1 to 7; notes in the probe workspace's `PRESULTS.md`, hook log in `.probe/events.jsonl`, transcripts under `~/.gemini/antigravity/brain/<conversation>/`.

| Probe | Result |
|---|---|
| P1 events | Same as the CLI. The App runs workspace hooks **inside WSL** (Linux paths for `cwd`, `transcriptPath`, the hook command), so `ship hook` runs as a Linux binary. Inputs add `artifactDirectoryPath` and `modelName`; Pre/PostInvocation add `invocationNum` and `initialNumSteps`. |
| P2 deny | Works; the App shows the tool as failed with `tool call denied by pre-tool hook: <reason>` and the agent quotes it. |
| P2 force_ask | The command ran after the owner's approval ("works"). Whether "always allow" is offered was not noted. |
| P2 fail-open | Crashing and slow hooks let both commands run. |
| P3 Stop | FIRST, then CONTINUED, then stop; the second Stop had `continuationActive: true`. |
| P6 isolation | Same as the CLI. Default subagent: AGENTS.md and workspace-rule markers. `inheritCustomizations: false` + `inheritMcp: true`: only its body, its named rule and the packet, **with** `ship_*`, and again **no hooks fired in it**. `excludeDefaultComponents`: isolated, no `ship`. No subagent saw the parent marker. `inheritMcp: true` hands the Reviewer *every* MCP server (github with merge and push, agentmemory, …); see P8 for the fix. The isolated probe also tried `ship_run` on its own (it failed for lack of an item): a Reviewer shares the Lead's SHIP session, so its instructions and the engine's rules, not the session, keep it read-only. |
| P5 cancel | Not exercised: the slow subagent ran all 40 passes before a cancel was tried. Not needed by the design: a cancelled or silent Reviewer simply misses its 15-minute deadline. |
| /ship in the App | `/ship` with a plain task ran the full M1 flow on the live 0.1.0-m1 install (answer item, `ship_run` for the command instead of the terminal). Owner's note: it costs too much time and tokens for small tasks (here it read every `ship_*` tool schema before starting); plain prompts for small work, `/ship` for real work. |

| P8 reviewer MCP limit | `inheritCustomizations: false` + `inheritMcp: false` + `mcpServers: [ship]` (a bare name): the subagent is **not available** ("not found or not allowed to be invoked"). With a full definition (`name`, `command`, `args`): isolated (only its body and the packet), **only** the `ship` tools, its own `ship mcp` process with its own SHIP session, no command tool, no hooks. |

### Consequences for M2

- The `ship-reviewer` role file declares its own server: `ship_review` = the pinned binary with `mcp --role reviewer --home <store>`, `inheritMcp: false` (P8). That server offers only `ship_packet`, `ship_search` and `ship_report`, and in an opted-in repository the engine rejects reports from any other server. The Reviewer no longer sees github or any other MCP server.
- The guard also denies `ship_report` and any call to the `ship_review` server in every hooked conversation (the Lead, default subagents).
- The guard also refuses `ship decide` and `ship connect` in agent terminals: they are owner commands.
- Hooks cannot watch the Reviewer, so the Reviewer's limits come from its role file (`tools: [read_file]`, commands off) and from the engine.

## Remaining Windows App checks

The disposable CLI and MCP run in [M2 status](m2-status.md) used scripted hook inputs. Verify these behaviours in a fresh App conversation with an owner-selected candidate.

1. Inspect the active global rules for legacy GEMINI.md preflight, postflight, terminal and tool-guard instructions. These can trigger unrelated commands and extra reads before SHIP starts. Record conflicts separately. This hardening leaves global instructions untouched.
2. Verify that the rendered role with a quoted command and block-style arguments loads. Confirm the reviewer sees only the three review MCP tools and its permitted file reader. Check permissions, fresh context, cancellation and whether a missing report stays pending until timeout.
3. Capture only sanitized tool names and argument keys for writes and edits. Check that a read-only conversation is denied an edit, another conversation can edit ordinary files, and listing a protected directory works. Verify PreInvocation displays once and observe Stop reasons and continuation behaviour.
4. Ask for a Review of M2 against the M1 commit in a disposable checkout. Confirm the Lead starts directly, uses no terminal or legacy scripts and limits reads to the briefing and relevant paths. Have the reviewer check callers and tests through frozen search. Make a separate edit after start. Expect the original verdict, a drift warning and no new .ship files. Record actual reads and hook decisions.
5. Run a standard Build with a deliberately missed caller. Confirm the P1 blocks finish until repaired and reviewed again. Check that the App displays the cited findings and the final engine outcome.
