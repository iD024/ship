#!/usr/bin/env python3
"""M3 probe MCP server (stdio, stdlib only). One tool, probe_clock, that logs
each call with its process id and time to <log>, so the probe can see whether
two subagents ran their own server processes at the same time.
Usage: probe_mcp.py <log-file> <server-label>"""
import json, os, sys, time

log, label = sys.argv[1], sys.argv[2]

def write(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def record(event, **kw):
    with open(log, "a") as f:
        f.write(json.dumps({"ts": time.time(), "pid": os.getpid(), "label": label, "event": event, **kw}) + "\n")

record("server_start")
for line in sys.stdin:
    try:
        msg = json.loads(line)
    except ValueError:
        continue
    mid, method = msg.get("id"), msg.get("method")
    if method == "initialize":
        write({"jsonrpc": "2.0", "id": mid, "result": {
            "protocolVersion": msg.get("params", {}).get("protocolVersion", "2024-11-05"),
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "probe_clock", "version": "m3-probe"}}})
    elif method == "tools/list":
        write({"jsonrpc": "2.0", "id": mid, "result": {"tools": [{
            "name": "probe_clock",
            "description": "Record a probe step. Pass who you are and the step name (start, wrote, edited, end). Returns the server time and process id.",
            "inputSchema": {"type": "object", "properties": {
                "who": {"type": "string"}, "step": {"type": "string"}},
                "required": ["who", "step"]}}]}})
    elif method == "tools/call":
        args = msg.get("params", {}).get("arguments", {}) or {}
        record("call", who=args.get("who"), step=args.get("step"))
        write({"jsonrpc": "2.0", "id": mid, "result": {"content": [{"type": "text",
            "text": "recorded %s/%s at %.3f by pid %d" % (args.get("who"), args.get("step"), time.time(), os.getpid())}]}})
    elif mid is not None:
        write({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "unknown method"}})
record("server_exit")
