---
name: probe-shipreview
description: SHIP M3 probe of the real ship Reviewer server connection. Only for the M3 host probe.
tools: [read_file]
mainAgent: false
subagent: true
model: inherit
commandExecutionPolicy: "off"
inheritCustomizations: false
inheritMcp: false
mcpServers:
  - name: ship_review_probe
    command: __SHIP_BIN__
    args:
      - mcp
      - --role
      - reviewer
      - --home
      - __DIR__/.probe/shiphome
skills: []
---

You are a SHIP M3 connection probe. Do exactly this and nothing else. Do not read files.

1. List the exact names of every tool you have.
2. If you have a tool named ship_packet, call it with packet="pk_PROBE" and copy the first line of its result. Otherwise write NO_SHIP_PACKET_TOOL.
3. Final answer, exactly two lines:
   TOOLS: the names, comma-separated
   PACKET: the first line from step 2, or NO_SHIP_PACKET_TOOL
