# M0 findings: baseline and environment

Date: 11 Dec 2026 (IST). Machine: the owner's laptop, WSL2 (Arch Linux, kernel 6.18.58.1-microsoft-standard-WSL2), 10 CPUs, 15 GB RAM.
Every item below was checked on this machine; the command or file is named so it can be re-run.

## 1. Backup (done before anything else)

| What | Where |
|---|---|
| Old SHIP repo (`~/Projects/ship-dossier`, incl. uncommitted edits) | `~/ship-backups/ship-pre-m1-20261211_021448-repo.tar.gz` |
| Antigravity config (`~/.gemini/config`: hooks, MCP, skills symlink, agents, plugins) + `~/.claude` settings | `~/ship-backups/ship-pre-m1-20261211_021448-configs.tar.gz` |
| Uncommitted diff of old SHIP (stop guard + preflight edits) | `~/ship-backups/ship-pre-m1-20261211_021448-uncommitted.diff` |

Restore: `tar -xzf <file> -C ~/Projects` (repo) or `-C ~` (configs).

## 2. Existing SHIP install

- `~/.gemini/config/skills/ship` is a **symlink** to `~/Projects/ship-dossier` (git repo, branch `master`, last commit `abf787f`). Older copies: `skills/ship.backup.20260929_194111`, `skills/dossier.backup.20260929_194932`.
- Contents: `SKILL.md` (16.7 KB), 13 Python scripts (preflight, postflight, state machine, classifier, critic, dispatcher, specer, tracer, watchdog, workspace, checkpoint, drill), 5 hooks, 3 drills, 11 test files.
- **Tests: 125 (not 23).** `python3 -m pytest -q tests` → **123 passed, 2 failed** (`test_10_stop_lifecycle_hook`, `test_11_stop_guard_triggers_critic_when_missing`). Both failures come from your *uncommitted* edits that disabled the `fullyIdle` gate and the critic gate in `ship_stop_guard.py`; the tests still expect the old behaviour.
- State lives in `/tmp/ship_state.json` (cleared on WSL restart). Running preflight once (`"test probe query"`) wrote that lockfile and classified the query as `DEV_TDD`, confirming the over-classification you reported. I deleted the probe lockfile.
- `ctx` (design §27 question 4) **is your own tool**: `~/.gemini/config/scripts/ctx.py` (20.6 KB). Kept as is.

## 3. Where Antigravity actually runs (resolves design §21 [A] items)

| Question | Result | Evidence |
|---|---|---|
| Which side runs the agent when the Windows App is attached to WSL? | **WSL.** Conversations, brain and logs of the current App sessions are written to WSL `~/.gemini/antigravity/` (latest 10 Dec 20:27). Windows-side `C:\Users\<user>\.gemini\antigravity` was last used 7 Dec. | `ls -lt ~/.gemini/antigravity/conversations`; `~/.antigravity-ide-server/` is the WSL remote server |
| Which config does it read? | **WSL `~/.gemini/config/`** (`hooks.json`, `mcp_config.json`, `plugins/`). MCP servers in the log (`tavily-remote`, `agentmemory`, `github`, `ast-grep`) are exactly the WSL `mcp_config.json` entries. Windows `mcp_config.json` (agentmemory via `wsl.exe`) is unused. | `~/.gemini/antigravity/log/cli-20261210_202658.log` (`mcp_manager.go`) |
| Do hooks fire? | **Yes**, in both the App (attached to WSL) and the `agy` CLI. | `hooks_manager.go: loaded 4 named hooks from 2 hooks.json file(s)` |
| So: where does `ship mcp` run? | Directly in WSL as a stdio server registered in WSL `~/.gemini/config/mcp_config.json`. No `wsl.exe` bridge needed. | — |
| Antigravity versions | `agy` CLI 1.2.2; model list today: `gemini-4-hydrogen-{low,medium,high,xhigh}`. | `agy --version`, `agy models` |
| Real Antigravity execution from WSL | **Works** non-interactively: `agy -p "…" --model gemini-4-hydrogen-low` returned in 10 s. Used for the M1 acceptance runs. | — |
| `agy` default model | **Broken**: `~/.gemini/antigravity-cli/settings.json` names `Gemini 3.8 Flash (High)`, which no longer exists, so `agy -p` fails without `--model`. | `error: invalid model selection` |

## 4. Hooks: what the logs show

- **Your old SHIP PostToolUse and PostInvocation hooks have never worked in this Antigravity version.** They print `{"decision": "allow", ...}`, which Antigravity rejects: **~11,700 `failed to unmarshal result from hook jsonhook__ship_guard_*` errors** across 118 log files. The verification writer, invocation guard and anything depending on them were silently no-ops.
- The **superpowers plugin's own hooks fail to parse** on every start (`SessionStart[0]: command hook must specify 'command'`).
- `ship_tool_guard.py` reads stdin to EOF: with an open stdin pipe it blocked for **30 s** (until the pipe closed) in my test. It runs on every `view_file`, `read_file`, `run_command` and MCP call. Antigravity's 3 s hook timeout normally kills it, but each such hit costs seconds per tool call.
- PreToolUse responses did not produce parse errors.

M1 consequence: SHIP's backbone is MCP, not hooks (as designed). Hooks are M2. When the new skill is installed, the broken `ship_guard` hook group is disabled; the RTK hook (which works) is kept.

## 5. The terminal hanging and reliability problems: causes found

1. **Commands with no deadline in the agent terminal.** Test runners that never exit (your own notes: unmocked `SharedPreferences` made Flutter router tests hang) hold the agent forever. Nothing in old SHIP ran commands itself with a timeout.
2. **Steps stuck pending.** The App log has `agent executor error: step has unexpected non-terminal status: CORTEX_STEP_STATUS_PENDING` and `Cancel during force stop of conversation: executor is not currently running` (19×): the agent loses track of a step and can't cancel it.
3. **Network stalls inside WSL.** Thousands of `dial tcp: lookup daily-cloudcode-pa.googleapis.com: i/o timeout` (WSL `dnsTunneling=true`, mirrored networking). Model requests stall while DNS times out; `agy models` timed out once today and worked on retry. This is outside SHIP but looks like "hanging".
4. **Stop guard loop**: the `fullyIdle` gate kept blocking Stop (you disabled it locally).
5. **Hook overhead**: stdin-blocking guard on every tool call (§4).
6. **AgentMemory latency**: its health endpoint reports average function latency **16 s** and 136 failures; old preflight/postflight depend on it.

What M1 does about each: (1) every SHIP command runs in its own process group with no stdin, a deadline, an idle limit and group kill; (2) SHIP state lives in the event log, so a stuck step loses nothing and the next conversation resumes; (3) out of SHIP's control, noted; (4)(5) old hooks disabled, no Stop gate in M1; (6) no memory service on the critical path.

## 6. Dependencies and optional integrations

| Tool | State | M1 use |
|---|---|---|
| Go | **Not installed; no sudo.** Installed Go 1.27.5 to `~/.local/sdk/go1.27.5` (checksum verified against go.dev). | Build only; `ship` is a static binary |
| python3 | conda, 3.14 | Old SHIP tests only |
| git | present | Snapshots |
| RTK | 0.48.0 | Optional output compression (off the evidence path) |
| codebase-memory-mcp | 0.10.8, running | Not used in M1 |
| AgentMemory | running on :3111, slow | Not used in M1 |
| gitleaks / osv-scanner | **not installed** | Secrets scan falls back to SHIP's built-in pattern scanner (gitleaks used automatically if installed later) |
| Antigravity `agy` | 1.2.2 | Acceptance runs |

## 7. Security observations (not changed, flagged for you)

- `~/.gemini/config/mcp_config.json` contains a **Tavily API key in plain text inside the server URL**; `agy mcp list` prints it. Consider rotating it and moving it to an env var.
- Antigravity's own logs contain OAuth token fragments in `tokeninfo` URLs (Antigravity's logging, not SHIP's).

## 8. Not probed, and why

- **Subagents, cancellation and permission prompts in the App UI**: the App wasn't running during M0 and these need the UI. They're M2/M3 features (Reviewer, Builders), so M1 doesn't depend on them. Probe list carried to M2.
- **Marker probe** (fresh-context reviewers): M2.
- **Snapshot timing on your biggest repo**: measured in M1 tests on this repo; a probe on a big Flutter repo is in the M1 report.

## 9. Adjustments to the plan

| Design said | Changed to | Why |
|---|---|---|
| `wsl.exe -e ship mcp` fallback | Not needed | Agent and config are on the WSL side |
| Port "the 23 tests" | 125 old tests exist; their *behaviours* worth keeping are covered by new Go tests (hang, resume, stale evidence, classification not keyword-based); Python isn't in the new path | One runtime |
| Charter as `charter.md` | `.ship/charter.json` in M1 (standard library only, no YAML/TOML dependency); free-text rules can still go in `.ship/charter.md` | Zero dependencies |
| gitleaks "core in M1" | Built-in scanner + gitleaks when present | Not installed, no sudo |
| Reviews for Standard risk | M1 has no Reviewer: Standard/Sensitive items finish as **ready for review**, and you close them with `ship decide <item> review-accept` | Honest gate; Reviewer is M2 |
| Session = conversation | Session = one `ship mcp` process; a lease is also released when its owner process is dead (same machine), plus the normal expiry | Antigravity may restart MCP processes per conversation |
| Old hooks | `ship_guard` group disabled at install (it was producing errors only); RTK hook kept | §4 |

## 10. Found during M1

- **Headless `agy -p` soft-denies MCP tools** that aren't listed in `permissions.allow` of `~/.gemini/antigravity-cli/settings.json` (`denied_actions: mcp` in the JSON output). The rule syntax is `mcp(ship/*)`; precedence is Deny > Ask > Allow. `ship connect antigravity` does **not** add it by default: pre-approving tools is your call. `ship connect antigravity --allow-mcp` adds it (backed up and undone like the rest). The App asks per tool in the UI, so this matters mainly for headless runs.
- **Snapshot race (fixed).** Copying the index to a temp file gave it a fresh mtime, which disabled git's racy-entry check: a same-size edit made within the same second as the last `git add` could be missed, so a snapshot could describe stale content. The copy now keeps the original index mtime. Before the fix, 5 of 64 engine test runs saw it; after, 0 of 64.
- **Snapshot cost** on your largest Flutter repo (PersonalOS, 544 files, 9 MB, measured on a clone): 23–38 ms clean, 22 ms after an edit.
