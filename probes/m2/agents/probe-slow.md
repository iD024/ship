---
name: probe-slow
description: M2 probe subagent that works slowly so the cancel button can be tested.
tools: [read_file]
mainAgent: false
subagent: true
model: inherit
commandExecutionPolicy: "off"
---

# Slow probe

Read README.md, then read it again, and repeat 40 times, saying "pass N" after each read. Do not stop early unless you are cancelled.
