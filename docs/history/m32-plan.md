# SHIP 0.3.2 plan: coding skills for the Builder

Written 17 December 2026. Approved by the owner on 17 December; to be built after 0.3.1. Branch: `m32`, from 0.3.1.

## Recommendation in one paragraph

Don't install any of the skill packs. Each one is either always-on text the Builder pays for on every turn, or overlaps what the SHIP engine already enforces (RED before GREEN, scope, criteria). Instead, SHIP ships its own **builder brief**: about 365 tokens (1,463 bytes), built from the parts with evidence behind them (Ponytail's "smallest complete change" ladder, Karpathy's "surgical changes", Matt Pocock's test anti-patterns). The engine puts it in the task packet, so only a Builder pays for it, once per task, and the size is tested. Then we A/B it on ship-bench before it becomes the default, because the independent evidence says skills often cost more than they save.

## What the evidence says

- **Skills hurt on average when injected blindly.** A 2026 benchmark of 31 public web-dev skills (Addy Osmani's among them) found that adding the matched skill *lowered* pass rates for all four models (−1.3 to −4.2 points) and raised tokens 72–91%. For Claude Sonnet most of the loss came from prompt length alone. Anti-pattern rules were the most reliable help; example code hurt the strongest model (−15 points). ([arXiv 2608.23067](https://arxiv.org/pdf/2608.23067))
- **Always-on context files cost about 20% more** and barely move success (ETH/ICLR 2026, Claude Code, Codex, Qwen). Repo overviews didn't help; short, specific conventions did. ([arXiv 2602.11988](https://arxiv.org/html/2602.11988))
- **Ponytail has the best numbers of any candidate, but they are the author's own:** Opus 5.5 in Claude Code, 39 tasks × 5 runs: −53% lines, −45% output tokens, −26% cost, hidden checks level (87/90 vs 86/90), tests where logic needs them 98% vs 68%. Two catches. Its cost win reversed on OpenAI reasoning models (gpt-5.5: +39% cost) and is **untested on Gemini**. And where a test exists, its tests catch fewer injected bugs (69% vs 77%), which is why the brief adds test-quality rules. An outside critic showed a 7-word "YAGNI" prompt matched its *original* benchmark. ([repo benchmarks](https://github.com/DietrichGebert/ponytail), [InfoQ](https://infoq.com/news/2026/08/ponytail-agent-skill-benchmark))
- **Terse-output skills save almost nothing on agent runs.** Caveman's own honest-numbers page: the voice is 3% shorter than "answer concisely", costs ~1,160 input tokens, and across 662 real sessions output was 0.3% of all tokens. The bill is input and cache re-reads. ([caveman HONEST-NUMBERS](https://github.com/JuliusBrussee/caveman/blob/main/docs/HONEST-NUMBERS.md))

## Candidates

| Candidate | Size (always-on cost if installed) | Evidence | Verdict for the Builder |
|---|---|---|---|
| **Ponytail** (DietrichGebert, v5, MIT) | 3.5 KB core skill, ~900 tokens; plugin adds hooks, a status band and 6 more skills (~26 KB) | Strong but self-run; Claude only | **Take the ladder and the "never cut" list**, condensed. Don't install the plugin. |
| **Karpathy guidelines** (multica-ai) | 2.5 KB | None measured | **Take "surgical changes"** (don't tidy nearby code; remove only your own orphans). Drop "ask if unclear": a Builder can't ask. |
| **Matt Pocock `tdd`** (MIT) | 3.9 KB + 2 refs | None measured; matches the anti-pattern finding above | **Take the three test anti-patterns** (tautological, mock drift, implementation-coupled). Drop "confirm seams with the user". |
| **Superpowers TDD** | 9.6 KB + 8.3 KB | Process skill; worked well in old /ship | **Not in the Builder.** The engine already refuses a report without RED and GREEN, so the Iron Law prose is paid for twice. |
| **Caveman** voice | 4.7 KB, ~1,160 tokens | Its own data: net ~0 on agent runs | **Reject.** Its small `lean-build`/`surgical-patch` skills (~700 B) say what the brief says. |
| **addyosmani/agent-skills** | 8–22 KB each | Benchmarked above: net negative on average | **Reject** for the Builder. Keep only the eval-tier idea (already in the design). |
| **taste-skill** | 31 KB + ~300 KB refs | UI only | **Not now.** Candidate for the M4 UI pack, loaded only for UI tasks. |
| **ast-grep** agent skill | 16 KB skill; `outline` skill 4 KB | Tool, not a prompt | **Not as a skill.** Its `ast-grep outline` (structure with line numbers before reading a file) is a good engine tool for 0.3.3 (below). |
| Serena (LSP symbol tools) | MCP server + language servers | Vendor claims | **Reject:** overlaps codebase-memory, heavy install. |

## How it loads: Builders only, no always-on cost

Three ways were possible:

1. **Install skills globally** (`~/.gemini/config/skills`): every agent in every session sees the descriptions, and the Lead might load the body. Rejected.
2. **`skills:` in the Builder role file** (Antigravity subagent frontmatter supports it): Builder-only, but we don't know whether Antigravity loads the whole body or just the description, it's outside SHIP's size test, and a role-file change needs `ship connect --project` again in every repository. Not used; probed only (0.3.3).
3. **In the task packet (chosen).** `ship_packet` already gives the Builder its goal, criteria, files, callers and lessons. A "How to build" section is added there. The engine embeds the text, so it's versioned with the binary, size-tested, and only a Builder pays for it, once per task. No role-file change and no reinstall.

**The catch:** a Builder only starts for 2+ tasks writing 4+ files. Most items are built by the Lead alone and would never see the brief. So the plan also returns the same brief once in the Lead's plan result when a Build or Debug item will be built solo (not in the /ship skill, which stays under 7,577 bytes). **Decided 17 December: Builders and the solo Lead both get it.**

## The brief (draft, 1,463 bytes)

```
How to build (SHIP builder brief)
Before you write: read the code the task touches. The packet lists callers; your change must reach every caller, test and fixture it breaks.
Take the first option that fully works:
1. Not needed for a criterion? Don't build it. Name it under skipped.
2. Already in this codebase (helper, component, pattern)? Use it the way nearby code does.
3. Standard library or platform feature? Use it, unless the project has its own.
4. An installed dependency? Use it. Never add a dependency for a few lines.
5. Otherwise: the minimum code that works, in the structure the codebase already has.
- No abstraction, option, config or wrapper nobody asked for. Deletion beats addition.
- Touch only what the task needs: don't reformat, rename or tidy nearby code. Remove only the imports and helpers your change left unused.
- Fix a bug at its root, once, in the shared code.
- Moved or merged code keeps its validation and error handling.
- A known shortcut gets a comment: `shortcut: <limit>, <when to upgrade>`.
Never cut: validation at trust boundaries, error handling that prevents data loss, security, accessibility, anything a criterion needs.
Tests: test behaviour through the public interface. Expected values come from the criterion or a worked example, never recomputed the way the code does. A mock returns only what the real dependency can return.
Report: put what you skipped and any risk in the report's fields. No other prose.
```

Credits (MIT): Ponytail (ladder, never-cut list, shortcut comment), Matt Pocock skills (test anti-patterns), Karpathy guidelines (surgical changes). Kept in a comment beside the embedded file.

## Work

1. **Brief text.** Embedded in the engine (`go:embed`), recorded in the harness version. Test: ≤ 1,600 bytes, no tool names the Builder can't call.
2. **Builder packet.** `ship_packet` adds a "How to build" section after the criteria. An old Builder role reads it as plain text (compat-check row).
3. **Solo Lead** (decided). The plan result for a solo Build or Debug item includes the brief once. Never on Answer or Design items, never in the briefing or the skill.
4. **Setting.** Charter `"brief": "on" | "off"`. Off until the A/B below passes; then the default follows the result.
5. **Free check (no tokens).** A task or item whose diff adds a dependency to a manifest gets a note in its result and in `ship stats` ("new dependency: …"). A note, not a block.
6. **Stats for the A/B.** `ship stats ITEM` adds lines added/removed per item and per Builder, tests added, and new dependencies.

## A/B before it's the default

On ship-bench from the same baseline each time: C (solo build), E (solo debug) and F (crew), brief off vs on, 2 runs each: 12 App runs. Compare with `ship stats --compare`.

Keep it on if lines added drop by 20% or more, total calls (Lead + Builder) don't rise more than 10%, and no criterion, finish or integration result gets worse. If it fails, it stays off and we try the test-quality lines alone. This matters most because Ponytail's savings are unmeasured on Gemini and reversed on another vendor's reasoning model. Note which model you run in Antigravity; the result holds for that model.

## Release checks

`go vet`, `go test -count=1 ./...`, `go test -race ./...`, the budget test (skill ≤ 7,577 bytes, brief ≤ 1,600), `scripts/e2e-crew.py` with brief on and off, `scripts/compat-check.py` against 0.3.1 and 0.3.0, `scripts/smoke-install.sh`. Blocker: the brief appearing anywhere outside a Builder packet or a solo Build/Debug plan result.

## Found here, belongs in 0.3.3 (speed and hardening)

- **Shape `ship_run` output for agents** (failures first, capped, full log readable by range), if it doesn't already. The bill is mostly input: tool output re-read every turn.
- **Builder `ship_outline` tool** backed by `ast-grep outline` (structure with line numbers), falling back to the builtin map, so Builders read files in stages instead of whole. Only if stats show Builder reads dominate.
- **Reviewer packet size** (52 KB in F) for when review is on.
- **Probe:** does a role file's `skills:` load the body or just the description; is there a shared ~20k-token budget across skills, subagents and MCP tools.
- Builder `NO TOOLS` re-invoke rate, once 0.3.1's counter exists.
