## In Claude Code

This page is shared with another agent host. Here:

- **Tools.** Load SHIP's tools first, all in one ToolSearch call: `select:mcp__plugin_ship_ship__ship_start,mcp__plugin_ship_ship__ship_record,mcp__plugin_ship_ship__ship_run,mcp__plugin_ship_ship__ship_review_request,mcp__plugin_ship_ship__ship_next,mcp__plugin_ship_ship__ship_finish,mcp__plugin_ship_ship__ship_status`. `write_file`, `edit_file` and `read_file` are Write, Edit and Read; to delete or move a file use `ship_run(purpose=setup)`.
- **Agents.** Start `ship-builder` and `ship-reviewer` with the Agent tool (`subagent_type`). The prompt is SHIP's message and nothing else. Work for "the same Builder" goes to it with SendMessage, by its agent id. They run in the background: end your turn, their answer starts the next one.
- **Terminal.** While an item is open, Bash is only for looking around (`ls`, `grep`, `git diff`). Everything that builds, tests, installs or changes files goes through `ship_run` or the file tools.
- **Asking the owner.** Write the question in chat and end your turn. No AskUserQuestion, no plan mode: SHIP needs the owner's own words.
- **Other skills.** SHIP has its own steps for brainstorming, planning, tests and reviews. Load none for them, except the files a SHIP reply names.
