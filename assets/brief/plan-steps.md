How to plan (SHIP planning steps)
The spec is the request.
- **Questions:** ask only what changes what gets built, all at once. Name the choices, what each costs and your pick; "just build it" accepts your picks. At most 2 rounds.
- **What the spec leaves out:** its silence doesn't allow a crash. Give up to five inputs or failures it never mentions (empty, malformed, very long, done twice, offline) an expected result that never silently loses saved data, in a criterion of the task that owns the code.
- **Extras:** picture using it on day one and a month later. Where the spec leaves its user stuck, or a line of it would work badly, offer up to three improvements in `extras`, a plain line each. The owner picks; don't plan one before. What any good version has (a hint on an empty screen, an error at its field) is no extra: design it.
- **Files first:** decide which files exist and what each is for, the way the repo already does it.
- **Task size:** a task is the smallest piece with its own tests that could be rejected while the others are kept. Setup, config and docs go into the task that needs them. A few small functions are one task: every extra task costs turns.
- **What a task says:** only the decisions its builder can't make alone. Exact names and signatures in `produces` and `consumes`, the spec's exact values in `expect`. No function bodies, and no line that decides nothing ("handle edge cases").
- **Constraints:** the rules for every task (versions, allowed packages, wording, formats), copied exactly from the spec. A quoted text fixes the words, not their look.
- **Web pages:** what a person does on a page is proven by a journey, in the page's own words. No criterion for that, and no jsdom or render test: criteria are for the logic behind the page. Write one journey for each main flow, and let one end on every page the owner must judge: its picture goes in their report. Say in the design how it looks: colours, type, spacing, states.
- **Checks:** a check runs the code and looks at what it does. A line that only eyes can judge (looks tidy) goes in `manual`, never behind a test that searches the source for a CSS rule.
- **Before you record it:** a name is spelled the same in every task, and no two lines contradict each other. A plan several times longer than the spec is writing the code: cut it.
