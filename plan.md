# M2 hardening plan

Starting point: branch `m2-guard-review`, commit `3ae344b` plus the in-progress dedicated reviewer server and workspace changes. Preserve the existing work, local project files and test notes. Use the supplied plans as design context and the probe transcripts as observations. Keep live installation, global instructions, real work items, commits and App operations under owner control.

## Implementation sequence

1. Trace review, design, risk, guard and installation paths against the current source and tests. Reproduce failures in disposable repositories before correcting them. Keep the three-tool reviewer server isolated from Lead operations.
2. Scope findings and owner dismissals to a target and packet. Replay historical short IDs against the review that existed when the event was recorded. Bind review requests, reports, retry selection, waivers and design approvals to the relevant requirements and plan. Reject stale work and preserve verification gates for mutable items.
3. Evaluate Review risk against its requested base. Respect owner risk reductions for the approved change while detecting subsequent sensitive edits. Use the engine clock in status and handoff, distinguish expired requests and display nonblocking caveats with their citations in finish, briefing and handoff.
4. Restrict hook path inspection to explicit file mutations and path parameters, including nested arguments and symlinks. Allow read/list operations. Deny writes for read-only conversations where observable. Count denials and bound stored metadata and notification history. Keep unproven host assumptions explicit.
5. Keep first-use Answer, Review and status identity in the store, preserve existing project configuration and reuse identity on later writable starts. Report concurrent worktree drift without guessing authorship. Freeze standalone Review at its starting snapshot, including diff, search and citation validation. Keep current-tree checks for Build, Debug and Design. Test resume and legacy items.
6. Merge and undo only SHIP's workspace hook group. Preserve other groups across retries and upgrades. Defer automatic refresh in repositories with open items. Exercise recovery with temporary homes.
7. Clean up redundant report flags and reference scanning, correct packet provenance and align the skill and role with observed capabilities. Document legacy preflight conflicts, read scope, remaining App probes and safe upgrade behavior. Update M2 status and project context.
8. Run focused regressions, full uncached Go tests, race tests, repeated affected tests, vet, formatting and diff checks, and build the local CLI. Exercise the binary through disposable CLI, hook and MCP sessions including an M2 branch review, frozen review drift, restricted reviewer tools, and workspace undo. Record what passed and what still needs the actual Windows App.

## Acceptance

A dismissal never clears another review. Requirements changes invalidate old decisions. A missed caller, bad citation, timeout or stale mutable review cannot clear the gate. Independent review remains attributable. A read-only session leaves a fresh repository free of SHIP configuration and describes drift precisely. User hook groups survive reinstall and undo. Protected writes are blocked without treating search text as a path. Automated fixtures stay separate from real App acceptance.

## Additional checks from implementation

The dedicated reviewer runs in a separate process. Exercise simultaneous submissions and a report arriving during finish, and enforce the event sequence at the log lock before accepting a verdict. Bind packet search to the item's actual checkout when multiple clones share a project ID. Verify disabled hooks and distinguish observed server identity from an inference based on missing hook events.
