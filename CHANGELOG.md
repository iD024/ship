# Changelog

## 0.3.12

Plans cover more of what a spec leaves out, and planning no longer starts with two long skill files.

**Changed**

- A spec is planned with SHIP's own short steps. SHIP used to have the agent read the Superpowers skills `brainstorming` and `writing-plans`, about 28 KB that stayed in the conversation. A spec intake now gets SHIP's own planning steps, about 2 KB. A Build no longer reads `brainstorming` either: its design step is in the Build steps. Design mode still uses both skills, and Debug still uses `systematic-debugging`.
- The planning steps say how big a task should be: independent pieces with real work become separate tasks, small ones stay together.
- A plan now gives the inputs that the spec never mentions, such as empty or malformed ones, an expected result and a check.
- Agents are told not to prove behaviour with a test that only searches the source text. Lines only a person can judge go to "Needs your eyes".
- The Reviewer judges what the spec leaves out by what a reasonable user expects, and reports a defect even when the plan asks for it.

**Fixed**

- A line marked for your eyes keeps its mark when the agent sends a part of the plan again or you edit the plan file. Before, the mark could move to another line. An empty list now clears the marks.

## 0.3.11

The first public version since 0.3.7. It contains 0.3.8 to 0.3.10, which were not published on their own, and a cleanup. Your items, specs and project files keep working.

**Since 0.3.7, from 0.3.8 to 0.3.10**

- A spec build can start in an empty folder. SHIP sets up git and its agent files after your yes.
- You can answer SHIP's questions and accept a reviewed part in the chat.
- A part is committed in the step that finishes it, and a commit lost in a crash is rebuilt from SHIP's records.
- Builders are used when two or more tasks can run at once, and their working copies live outside your repository.
- `ship timeline`, `ship watch`, `ship diagnose` and `ship debug bundle` show what happened in a run.

**New in 0.3.11**

- `ship clean --old-versions` removes the SHIP binaries that nothing uses any more and says what it keeps and why. Add `--dry-run` to only look. It keeps the current version, the two newest others, and any that a connected project, an open item, a running process or Antigravity's configuration still uses. An agent can't run it.

**Changed in 0.3.11**

- Outside a spec, your agent now always builds the work itself, in the plan's order. Builders work only in spec builds, where `ship_next` hands out their tasks. If an older version left such an item with Builders still out, its work is brought into your checkout when you resume it.
- The agent reads less. Its tool list is a fifth smaller and the skill a quarter smaller. The steps for Build and Debug and the format of a spec plan now come in the reply that needs them.
- A spec's design and plan go through files in `docs/ship/`. The plan's fields are no longer listed in the `ship_record` tool, but are still accepted.

**Removed in 0.3.11**

- `ship conduct`, `ship workflow` and `ship doctor --runner`, the ways to run a spec without a chat. Each now answers with one line that points to `/ship` in Antigravity.
- The `ship_wave` tool. `ship_next` does its work.
- The graphify map source. A project that names it gets the built-in map and a note.

**After updating**

- Start a new Antigravity conversation, so that it loads the new skill and tools.
- Connected projects without open items are updated for you. For the others, run `ship connect antigravity --project .` once their items are finished.

## Earlier versions

0.3.7 and older are described on the [Releases](https://github.com/iD024/ship/releases) page. 0.3.8, 0.3.9 and 0.3.10 were not published on their own; this version contains them. Their notes: [0.3.8](docs/history/m38-status.md), [0.3.9](docs/history/m39-status.md), [0.3.10](docs/history/m310-status.md).
