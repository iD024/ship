# EXPERIMENTAL: SHIP 0.3.6 workflow script (build brief section 5.2). Do not rely on it.
#
# It follows Antigravity's documented workflow primitives: phase(), agent(), parallel()
# and log(). One pump agent calls the ship_next tool and returns its JSON; the script
# then starts the invoked subagents (Builders, Reviewer) itself, in parallel, and loops.
#
# Unverified: whether agent(role=...) selects a custom subagent by its role name
# ("ship-builder", "ship-reviewer"). The owner probes that. If it does not, the Builders
# never start and ship_next keeps answering "wait"; use the headless runner instead
# (`ship conduct`) or let the Lead pump ship_next in the conversation.
#
# Written by `ship workflow PATH`; the three values below were filled in then.

PROJECT = {{PROJECT}}
SPEC = {{SPEC}}
RUN = {{RUN}}  # "" means the spec's current run

NEXT_SCHEMA = {
    "type": "object",
    "required": ["action"],
    "properties": {
        "action": {"enum": ["invoke", "wait", "ask", "do", "done", "stopped"]},
        "step": {"type": "string"},
        "invoke": {"type": "array", "items": {
            "type": "object",
            "required": ["agent", "message"],
            "properties": {"agent": {"type": "string"}, "message": {"type": "string"}}}},
        "ask": {"type": "string"},
        "do": {"type": "string"},
        "report": {"type": "string"},
        "next": {"type": "string"},
    },
}
REPORT_SCHEMA = {"type": "object", "properties": {"reply": {"type": "string"}}}

CALL = "Call the ship_next tool with project=%s, spec=%s%s and return its JSON exactly." % (
    PROJECT, SPEC, (", run=" + RUN) if RUN else "")

phase("ship build " + SPEC)
while True:
    r = agent(prompt=CALL, schema=NEXT_SCHEMA, role="ship pump")
    if r["action"] == "invoke":
        parallel(r["invoke"], lambda i: agent(prompt=i["message"], role=i["agent"], schema=REPORT_SCHEMA))
    elif r["action"] == "wait":
        continue
    else:
        log(r)
        break
