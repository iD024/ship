How to plan (SHIP planning steps)
The spec is the request. Read it and the repo before you ask anything.
- **Questions:** ask only what changes what gets built, all at once, the most important first. Name the choices, what each costs and your pick; "just build it" accepts your picks. At most 2 rounds.
- **What the spec leaves out:** its silence doesn't allow a crash. Name up to five inputs or failures a user will meet that it never mentions (empty, malformed, very long, done twice, offline). Give each its expected result, in a criterion of the task that owns the code.
- **Files first:** decide which files exist and what each is for, the way the repo already does it. Files that change together belong to one task.
- **Task size:** a task is the smallest piece with its own tests that could be rejected while the others are kept. Setup, config and docs go into the task that needs them. Independent pieces with real work in each are separate tasks without `depends_on`, so that they can be built at the same time. A few small functions, or the same edit in several files, are one task: every extra task costs turns.
- **What a task says:** only the decisions its builder can't make alone. Exact names and signatures in `produces` and `consumes`, the spec's exact values in `expect`. No function bodies, and no line that decides nothing ("handle edge cases").
- **Constraints:** the rules for every task (versions, allowed packages, wording, formats), copied from the spec with their exact values.
- **Checks:** a check runs the code and looks at what it does. A line that only eyes can judge (looks tidy, reads well) goes in `manual`, never behind a test that searches the source for a CSS rule.
- **Before you record it:** every requirement has a task, a name is spelled the same in every task, and no two lines contradict each other. A plan several times longer than the spec is writing the code: cut it.
