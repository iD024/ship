#!/usr/bin/env python3
"""End-to-end check of 0.3.4 spec intake with a built ship binary.

    scripts/e2e-spec.py BINARY          e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-spec.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repository (shell checks, no toolchain).
A scripted Lead (MCP over stdio) does what the agent would with a 3-part fixture spec that
has one open [NEEDS CLARIFICATION] marker:
  1. ship_start(spec) returns an outline with the sections and the marker;
  2. ship_record(kind=spec) plans P1..P3 (P3 waits on question Q1); ship_finish is refused
     while the marker is uncovered, then ends SPEC PLANNED;
  3. ship_start(spec) starts P1 as a build item whose briefing has the part's read ranges;
     criteria, RED, GREEN and finish VERIFIED;
  4. ship_start(continue=true) in a fresh MCP process (a new session) starts P2 (standard);
  5. P3 is reported blocked on Q1; after the spec changes, ship_start(spec, part=P3) starts
     it with a drift note; criteria are refused until the user's answer is recorded;
  6. the spec is 3/3 done in ship_status and `ship spec`.
Never touches the real HOME. Exit 0 when every check passes.
"""
import json, os, re, subprocess, sys, tempfile

if len(sys.argv) != 2:
    sys.exit(__doc__)
BIN = os.path.abspath(sys.argv[1])
W = tempfile.mkdtemp(prefix="ship-e2e-spec.")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome")
os.makedirs(env["HOME"])
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + detail[:1500].replace("\n", "\n     "))


def write(r, p, s, mode=None):
    path = os.path.join(r, p)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(s)
    if mode:
        os.chmod(path, mode)


def git(r, *a):
    return subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *a], cwd=r, check=True, capture_output=True, text=True).stdout


CHECK = """#!/bin/sh
# check.sh FILE WANT: a one-test TAP run (node --test format)
if grep -q "$2" "$1" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' "$1"; exit 0; fi
printf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' "$1"; exit 1
"""
SPEC = """# Greeter

A tiny project made of three text files.

## Conventions

Each file holds one lowercase word and a newline. Nothing else is written.

## Greeting

The greeting file `hello.txt` says hello.

Acceptance: hello.txt contains the word hello.

## Farewell

The farewell file `bye.txt` says bye.

Acceptance: bye.txt contains the word bye.

## Summary

The summary file `summary.txt` lists the work. [NEEDS CLARIFICATION: should the summary name today's date?]

Acceptance: summary.txt contains the word done.
"""

r = os.path.join(W, "repo")
os.makedirs(r)
write(r, "check.sh", CHECK, 0o755)
write(r, "docs/spec.md", SPEC)
git(r, "init", "-q")
git(r, "add", "-A")
git(r, "commit", "-qm", "init")
SPECPATH = "docs/spec.md"
MARKER_LINE = SPEC.split("\n").index(next(l for l in SPEC.split("\n") if "NEEDS CLARIFICATION" in l)) + 1


class MCP:
    def __init__(self, cwd, *args):
        self.p = subprocess.Popen([BIN, "mcp", *args], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, env=env, cwd=cwd)
        self.n = 0
        self.rpc("initialize", {"protocolVersion": "2025-06-18"})

    def rpc(self, method, params):
        self.n += 1
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.n, "method": method, "params": params}) + "\n")
        self.p.stdin.flush()
        r = json.loads(self.p.stdout.readline())
        if "error" in r:
            raise SystemExit(f"{method}: {r['error']}")
        return r["result"]

    def call(self, name, **args):
        r = self.rpc("tools/call", {"name": name, "arguments": args})
        return "".join(c.get("text", "") for c in r["content"]), r.get("isError", False)

    def close(self):
        self.p.stdin.close()
        self.p.wait(15)


def item_of(t):
    m = re.search(r"it_[0-9A-Z]{20}", t)
    return m.group(0) if m else ""


def crit(f, want):
    return [{"id": "AC1", "expect": f"{f} says {want}", "check": f"./check.sh {f} {want}", "expect_red": True}]


def build(lead, it, f, word, disclosures="none"):
    t, e = lead.call("ship_record", item=it, kind="criteria", criteria=crit(f, word))
    ok(not e, f"criteria recorded for {f}", t)
    t, _ = lead.call("ship_run", item=it, criterion="all", purpose="red")
    ok("fail" in t.lower(), f"RED for {f}", t)
    write(r, f, word + "\n")
    t, _ = lead.call("ship_run", item=it, criterion="all")
    ok("pass" in t.lower(), f"GREEN for {f}", t)
    t, _ = lead.call("ship_finish", item=it, summary=f"wrote {f}", disclosures=disclosures)
    return t


PARTS = [
    {"id": "P1", "title": "Greeting file", "goal": "hello.txt says hello", "sections": ["S3"], "accept": ["hello.txt contains the word hello"]},
    {"id": "P2", "title": "Farewell file", "goal": "bye.txt says bye", "sections": ["S4"], "accept": ["bye.txt contains the word bye"], "risk": "standard"},
    {"id": "P3", "title": "Summary file", "goal": "summary.txt says done", "sections": ["S5"], "accept": ["summary.txt contains the word done"], "depends_on": ["P1", "P2"]},
]

# 1. Intake.
lead = MCP(r)
write(W, "outside.md", "# outside\n")
t, e = lead.call("ship_start", project=r, spec=os.path.join(W, "outside.md"))
ok(e and "outside" in t, "a spec outside the project is refused", t)
t, e = lead.call("ship_start", project=r, spec="check.sh")
ok(e and "Markdown" in t, "a non-.md spec is refused", t)
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
intake = item_of(t)
ok(not e and intake and "answer / routine" in t, "ship_start(spec) opens an intake item", t)
ok(all(s in t for s in ("S3  ## Greeting", "S4  ## Farewell", "S5  ## Summary")), "the outline lists the sections", t)
ok(f"L{MARKER_LINE}:" in t and "NEEDS CLARIFICATION" in t, "the outline lists the marker with its line", t)

# 2. Plan, refused while something is wrong, then SPEC PLANNED.
bad = [dict(x) for x in PARTS]
bad[2]["sections"] = ["S99"]
t, e = lead.call("ship_record", item=intake, kind="spec", parts=bad, context=["S2"])
ok(not e and "Still needed" in t, "record spec lists what is still needed", t)
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(not t.startswith("SPEC PLANNED") and f"line {MARKER_LINE} has an open marker" in t and "S99" in t, "ship_finish is refused: marker uncovered and unknown section", t)
t, e = lead.call("ship_record", item=intake, kind="spec", parts=[{"id": "P1", "title": "Greeting file"}])
ok(e and "Format: parts=[{id:" in t, "a malformed part is refused with the format", t)
t, e = lead.call("ship_record", item=intake, kind="spec", parts=PARTS, questions=[
    {"id": "Q1", "text": "Should the summary name today's date?", "line": MARKER_LINE, "blocks": ["P3"]}])
ok(not e and "Still needed" not in t, "the corrected plan is complete", t)
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(t.startswith("SPEC PLANNED. docs/spec.md: 3 parts, 1 questions.") and "Open questions" in t and "Q1 (blocks P3)" in t, "ship_finish ends SPEC PLANNED with the part table and open question", t)
ok("P3 Summary file" in t and "waits on Q1" in t, "the table shows P3 waiting on Q1", t)

# 3. Part 1.
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
p1 = item_of(t)
ok(not e and p1 and p1 != intake and "build / routine" in t, "ship_start(spec) starts P1 as a build item", t)
ok("Spec part P1 of docs/spec.md (0/3 parts done)" in t, "briefing has the Spec part section", t)
ok(re.search(r"Read only: docs/spec\.md:\d+-\d+ \(S3 Greeting\); shared context: docs/spec\.md:\d+-\d+ \(S2 Conventions\)", t) is not None, "briefing gives the part's and the context's read ranges", t)
ok("hello.txt contains the word hello" in t, "briefing repeats the acceptance line", t)
t = build(lead, p1, "hello.txt", "hello")
ok(t.startswith("VERIFIED") and "Spec progress: 1/3 parts done." in t and "Next part: P2 Farewell file" in t, "P1 finishes VERIFIED and names P2", t)
ok("hello.txt contains the word hello" in t, "the finish result repeats P1's acceptance", t)
lead.close()

# 4. A new session continues with P2.
lead = MCP(r)
t, e = lead.call("ship_start", project=r, **{"continue": True})
p2 = item_of(t)
ok(not e and p2 and p2 not in (p1, intake) and "Spec part P2 of docs/spec.md (1/3 parts done)" in t and "build / standard" in t, "continue=true in a new session starts P2 (standard)", t)
t = build(lead, p2, "bye.txt", "bye", "Special cases: none.")
ok(t.startswith("CHECKED") or t.startswith("VERIFIED") or "READY FOR REVIEW" in t.upper(), "P2 finishes", t)
ok("Spec progress: 2/3 parts done." in t, "progress reads 2/3", t)

# 5. P3 is blocked on Q1; the spec changes; the part starts with a drift note.
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
ok(not e and "Nothing is ready" in t and "P3 waits on Q1" in t and "part=P3" in t, "P3 is reported blocked on Q1", t)
t, e = lead.call("ship_start", project=r, **{"continue": True})
ok(e or "Nothing is ready" in t or "no open item" in t, "continue=true starts nothing while P3 is blocked", t)
write(r, SPECPATH, SPEC.replace("lists the work.", "lists the work, one line per file."))
git(r, "add", "-A")
git(r, "commit", "-qm", "edit spec")
t, e = lead.call("ship_start", project=r, spec=SPECPATH, part="P3")
p3 = item_of(t)
ok(not e and p3 and "Spec part P3 of docs/spec.md (2/3 parts done)" in t, "ship_start(spec, part=P3) starts the blocked part", t)
ok("Q1 OPEN" in t, "the briefing shows Q1 as open", t)
ok("Spec changed since intake: S5 changed." in t, "the briefing carries a drift note for the edited section", t)
t, e = lead.call("ship_record", item=p3, kind="criteria", criteria=crit("summary.txt", "done"))
ok(e and "waits on an answer to Q1" in t, "criteria are refused until Q1 is answered", t)
t, e = lead.call("ship_record", item=p3, kind="decision", source="lead", ref="Q1", text="I assume no date")
ok(e, "the Lead cannot answer Q1 itself", t)
t, e = lead.call("ship_record", item=p3, kind="decision", source="user_chat", ref="Q1", text="No date, just the word done")
ok(not e, "the user's answer is recorded with ref=Q1", t)
t = build(lead, p3, "summary.txt", "done")
ok(t.startswith("VERIFIED") and "The spec is complete: all 3 parts are done" in t, "P3 finishes and the spec is complete", t)

# 6. Status.
t, _ = lead.call("ship_status", project=r)
ok("spec docs/spec.md: 3/3 parts done" in t, "ship_status shows 3/3 parts done", t)
lead.close()
p = subprocess.run([BIN, "spec", SPECPATH, "--project", r], capture_output=True, text=True, env=env, cwd=r)
ok(p.returncode == 0 and "3/3 parts done" in p.stdout and "Q1 answered" in p.stdout, "`ship spec` prints the part table", p.stdout + p.stderr)
for a in (["status", p3], ["handoff", p3]):
    q = subprocess.run([BIN, *a], capture_output=True, text=True, env=env, cwd=r)
    ok(q.returncode == 0, f"`ship {a[0]}` reads the part item", q.stdout + q.stderr)

print(f"{len(failed)} failed" if failed else "all checks passed")
sys.exit(1 if failed else 0)
