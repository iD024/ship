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
Tests: test behaviour through the public interface. Expected values come from the criterion or a worked example, never recomputed the way the code does. A mock returns only what the real dependency can return. Never prove behaviour by searching source text (a CSS rule, a function name): run it.
Report: put what you skipped and any risk in the report's fields. No other prose.
