# M3.4 test prompts (0.3.4, spec intake)

Run these in the Antigravity App after installing 0.3.4 ([status](m34-status.md)). First a small fixture spec in a scratch repository, then your own project. After each part run `ship stats ITEM` and keep the output.

## Setup

```sh
cd ~/Projects/ship && git switch m34 && go build -o bin/ship ./cmd/ship && ./bin/ship version   # ship 0.3.4
./bin/ship connect antigravity
mkdir -p ~/Projects/ship-spec-bench/docs && cd ~/Projects/ship-spec-bench && git init -q
ship connect antigravity --project ~/Projects/ship-spec-bench
```

Restart the App. Create `docs/spec.md` with this content, plus a `package.json` with `"scripts": {"test": "node --test"}`, then `git add -A && git commit -qm base`:

````md
# Word tools

Small JavaScript modules, each with `node --test` tests, no dependencies.

## Conventions

CommonJS modules in `src/`, tests in `test/`. Functions are pure and never throw on empty input.

## Word count

`src/wordCount.js` exports `wordCount(text)`.

Acceptance: `wordCount("a b  c")` is 3. `wordCount("")` is 0.

## Title case

`src/titleCase.js` exports `titleCase(text)`.

Acceptance: `titleCase("hello big world")` is "Hello Big World". [NEEDS CLARIFICATION: should small words such as "of" stay lowercase?]

## Report

`src/report.js` exports `report(text)`, which uses both modules above and returns `{words, title}`.

Acceptance: `report("a b")` returns `{words: 2, title: "A B"}`.
````

Reset between runs with `git reset --hard HEAD && git clean -fd -e .ship`, and remove the project's SHIP data if you want a clean slate.

## 1. Intake

```
/ship build this project from docs/spec.md
```

**Expected**

- The Lead calls `ship_start` with `spec=docs/spec.md`. The briefing is **answer / routine**, "spec intake", and lists sections `S1`... with line ranges plus one open marker (the "small words" line). It does not contain the spec text.
- The Lead reads the file once (it is small), then records three parts (word count, title case, report; report depends on the other two), `context` naming the Conventions section, and a question Q1 for the marker.
- It shows you the part table and Q1 once and ends its turn. Reply "keep small words lowercase" or "just build it" (then it must record an assumption instead).
- `ship_finish` ends **SPEC PLANNED** with the table. If it is refused, the refusal names exactly what is missing; that is also fine, as long as the Lead fixes it.

## 2. Part 1

Continue in the same conversation, or say "go".

**Expected**

- A new item, **build / routine**, "spec part P1". Its briefing has a **Spec part P1** section: goal, the acceptance lines verbatim, `Read only: docs/spec.md:A-B (...)` for its sections and the Conventions ranges. The Lead reads those ranges, not the whole file.
- Criteria quote the acceptance lines, RED, then GREEN, then `VERIFIED` (or `CHECKED, NOT REVIEWED`). The finish result repeats the acceptance lines, says `Spec progress: 1/3 parts done` and names the next part.

## 3. Resume in a new conversation

Open a new conversation (or restart the App) and type `/ship continue`.

**Expected**

- `ship_start(continue=true)` starts the next ready part by itself (P2) with no re-explaining. The briefing says `1/3 parts done`.
- `ship status --project ~/Projects/ship-spec-bench` shows `spec docs/spec.md: 1/3 parts done; next P2`. `ship spec docs/spec.md --project ~/Projects/ship-spec-bench` prints the table.

## 4. A blocking question

Reset to just after intake, with Q1 left unanswered (answer "decide later" to the question, so the Lead records no assumption). Then `/ship continue` until only the part behind Q1 is left.

**Expected**

- `ship_start` reports `Nothing is ready: P2 waits on Q1` and tells the Lead to ask you and to start it with `part=P2`.
- With `part=P2` the part starts, but recording criteria is refused (`waits on an answer to Q1`) until you answer in chat and the Lead records it with `ref=Q1`. The Lead cannot answer for you.

## 5. Drift

Between parts, edit `docs/spec.md` (change a sentence in the Report section, or delete a section) and `/ship continue`.

**Expected**

- The next part's briefing says `Spec changed since intake: S4 changed.` (or `removed`) with the current line ranges. A part already done is not reopened. For a bigger change, `/ship replan the spec` opens a new intake that shows the old plan and keeps finished parts.

## 6. Your own project

Put the spec in the repository (it must be a `.md` file inside it, 512 KB at most). Then:

```
/ship build this project from docs/spec.md
```

Tips for the spec:

- **One heading per feature or component**, in build order where you can. Parts are made from headings; a heading with a short, whole story splits cleanly.
- **Acceptance lines** under each feature ("Acceptance: ..."). They travel with the part and become the criteria, so write what you would check by hand.
- Put stack, conventions and non-functional rules in one short early section; it is shared by every part (keep it under a quarter of the file).
- Mark what you don't know with `[NEEDS CLARIFICATION: ...]`. Each marker becomes a question you are asked once. `TBD`, `TODO`, `???` and `(?)` count too, so delete them from finished text.
- Say what each feature needs from earlier ones ("uses the auth module") so the dependencies come out right.
- Keep ids stable: don't renumber headings between parts; edit them in place.
- A spec over about 40 KB is read section by section: that is fine. Start a fresh conversation every three parts with `/ship continue`.

**Record** per part: outcome, `ship stats ITEM`, how many files the Lead read for the part, whether the parts it chose matched yours, and whether any question was asked that you did not expect (or one you expected was missed).
