# Changelog

## 0.4.0

SHIP now also runs in Claude Code. It opens the web app a spec build made and clicks through it, and Builders work from a file instead of through tools of their own.

**New**

- **Claude Code.** `ship connect claude` adds SHIP to Claude Code with its Builder, Reviewer and guard, in one folder that `--undo` removes. The command there is `/ship:ship`, because Claude Code has a `/ship` of its own; `--short` turns that one off. Both agents share one record of the work, so you can start in one and continue in the other. The installer connects it with `SHIP_HOST=claude`.
- **Journeys.** For a web spec the plan holds up to five short click-throughs in plain words, such as `click "Add to cart" in "Monstera"`, and you approve them with the plan. SHIP does them in a hidden browser at phone and desktop width once the part is built, and again after every later part. It also reports script errors, missing files, pages that scroll sideways, text too pale to read and buttons without a name. When there is no browser, the plan asks to install one. Without it the build still finishes, and the report says what was not checked.
- **Extras.** Where your spec would leave a user stuck, the plan offers up to three improvements the spec doesn't ask for. A plain yes builds only your spec; "yes, with 1 and 2" adds those, and they are planned and proven like the rest.
- **One page of pictures** comes with the final report. It shows the last page of each journey beside the lines only you can judge.
- `ship debug bundle` shows SHIP's questions and your replies, the tokens used, and failed journeys with their pictures.

**Changed**

- One Builder builds each part, in your checkout. It reads its work from a file in `.ship/runs/` and answers in a file, so it needs only the tools to read and edit. What fails goes back to the same Builder. Your agent builds the part when a Builder can't. The former Builders, which worked in separate git worktrees, are gone.
- Planning takes three SHIP calls where it took eight. The design and the plan are recorded together, and your answers and your yes together.
- After your yes, SHIP always asks once for a new conversation, so the build starts with a short history.
- The agent reads less: shorter tool descriptions, rules shared by a part's tasks once per part, and a failure once.
- A build that an older version left half done goes on with one Builder. An older version can open a 0.4.0 project, but can't do its journeys.

- Before you say yes, SHIP tells you how many acceptance lines a check or a click-through proves, and which ones are left for your eyes.
- The final report shows each acceptance line in the spec's words next to what proves it, without internal run ids, and lists what was decided before the build. The Builders are told those decisions too.
- When the finished work can go onto your branch as it is, the agent asks whether to move it there, and does so after your yes in the chat. `ship commit --spec` in your terminal still does the same.
- The final report says how to open what was built. The plan you approve is shown in a few plain lines, and web pages get design rules, so that they don't end as bare forms. A design can't drop one of those rules; only your spec or you can.
- When you say in the chat that the result looks right, the final report says so. That one answer also moves the work to your branch.
- The final report counts the lines of your spec that checks prove, and the extras apart.
- The plan file stays as you approved it: SHIP no longer ticks tasks in it, which left a change to commit after every build.

**Fixed**

- A wrong check in the plan could need two answers from you, and SHIP blamed the Builder for it. One yes now corrects every such check, SHIP goes on by itself, and the report lists what changed. A check you approved can't be replaced without that yes.
- A plan with `node --test FOLDER` is refused before you see it: Node takes the folder for a file, so that check never passes.
- A spec could end as verified although a check you approved with the plan had never run, for example `node --test` in a project without a `package.json`. The last part now runs every approved check.
- An install in a part's setup ran before the part had written its `package.json`, so the first part of a new project stopped with an error. It now waits for the file, and runs again whenever a Builder changes it.
- A line of the spec that you decided otherwise is marked in the final report with the question that settled it.
- The guard no longer interrupts the agent while it waits for its Builder or Reviewer, or when it stops to ask you a question about the plan.
- A briefing could say "unchanged since earlier in this session" in a conversation that had never seen the rest, because the Antigravity App shares one SHIP server between conversations. Every briefing is now whole.
- The briefing of sensitive work no longer says that reviews are off, and a Reviewer that passes work with caveats is told so.
- With git 2.53, SHIP could not repair a git object that a crash had left empty.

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
