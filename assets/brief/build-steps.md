Steps for Build and Debug (follow them with **Next:**)
1. **Design first (Build).** Read the code it touches. Clear request: say what you'll build, go on. Else a short design in chat; a real choice: two ways, your pick. One ask, then end your turn. Record it: `ship_record(kind=decision, source=user_chat, text=<their words>)`. "Just build it": state assumptions, go on.
   **Debug:** `systematic-debugging`; find the cause before the test.
2. **Criteria in one call:** `ship_record(kind=criteria, criteria=[…], tasks=[…] optional)`. One criterion per observable behaviour, each with its own test; `check` = the narrowest test command; `expect_red: true` for behaviour (Debug: AC1 reproduces). Two or more parts in different files: add `tasks=[{id, title, criteria, writes, depends_on?}]` (each owns its criteria and files); build them in the order the result gives.
3. **RED:** write the failing tests, then `ship_run(criterion="all", purpose="red")`. It must be a parsed test failure.
4. **GREEN:** implement, then `ship_run(criterion="all")`.
5. **UI work** (HTML, CSS, front-end): one criterion loads the real page and runs its script (jsdom or Playwright). Load `taste-skill` first. Before finishing, audit changed UI files against `web-design-guidelines` once and fix findings.
6. **Review (standard+, unless **Next:** says the Reviewer is off):** `ship_review_request`, invoke `ship-reviewer` with exactly the message it returns, then **end your turn**: the subagent's message wakes you. Don't poll or edit files.
7. `ship_finish(summary, disclosures)`. It runs every check with no pass on these files, scans for secrets, reports the review. `disclosures` = your honest account (special cases, skipped checks, stubs or hard-coded values, tests changed after RED; "none" where none); it never blocks.

SHIP's RED → GREEN → `ship_finish` replaces `test-driven-development` and `verification-before-completion`; don't load them.
