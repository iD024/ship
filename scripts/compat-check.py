#!/usr/bin/env python3
"""Mixed-version compatibility check between two SHIP binaries.

    scripts/compat-check.py OLD_BINARY NEW_BINARY

Builds throwaway repositories and a throwaway SHIP_HOME and HOME, then checks:
  1. an item left RED by OLD is resumed, made GREEN and finished by NEW;
  2. NEW runs a standard item over MCP (disclosures, a frozen line read, a failed round
     and a delta round), and OLD's CLI reads every log NEW wrote (rollback);
  3. an OLD-style Reviewer call (pattern search) still works on NEW;
  4. NEW's skill passes its new arguments to an OLD server, which ignores them;
  5. OLD opens a repository whose project.json carries NEW's settings;
  6. OLD reads the log of a part NEW has Builders out for and can't finish it VERIFIED
     without the work in the checkout; an OLD Reviewer reads its packet, and reports without
     acceptance on a build of the Lead's; an OLD server ignores tasks. (NEW >= 0.3.11) a build outside a spec that OLD
     left with a crew out resumes on NEW: every Builder's files reach the checkout and the
     Lead finishes it.
  7. (NEW 0.3.1, review off) OLD reads a CHECKED, NOT REVIEWED log and never calls it
     VERIFIED; NEW's `ship commit` commits it.
  8. (NEW is 0.3.4, spec intake) NEW plans a spec and builds a part to done; OLD reads every
     log (the intake is ANSWERED, no crash) and finishes the next part as a plain build item,
     NEW reads an OLD-made project unchanged, and an OLD server ignores spec/part/replan.
  9. (NEW >= 0.3.5, OLD >= 0.3.4, spec with tasks and design) NEW plans a spec with tasks, a
     design and the one yes and builds P1; OLD reads every log (design/plan events ignored),
     lists the project, resumes the part NEW started (criteria auto-loaded) as a plain build
     item and finishes it; NEW counts it; NEW rejects a charter with "brief": true clearly;
     OLD starts an item under a 0.3.5 charter (team.parallel, ui, spec.pause_between_parts).
 10. (NEW >= 0.3.6, OLD 0.3.5, ship_next) NEW continues a spec run OLD started (a part without a
     Run is its own run) and finishes it SPEC VERIFIED; OLD reads every log of that project
     (spec_run, conduct_step, setup_run, part_summary, branch_commit events ignored, no crash);
     a 0.3.5 charter with team.parallel "on" keeps parallel under NEW's auto rule.
 11. (NEW >= 0.3.9, OLD >= 0.3.6) a Conductor run OLD started with a crew out resumes on NEW:
     the crew integrates, both parts commit on ship/<spec>, the run ends SPEC VERIFIED.
 12. (NEW >= 0.3.10, OLD 0.3.9) a run under the default charter, stopped in the middle of its second part,
     with the first part's commit emptied as a power cut does: NEW repairs the branch, lets the Builder OLD
     started finish that part, gives the next one-task part to the Lead and ends SPEC VERIFIED. OLD reads it.
Needs git and Go on PATH (the fixture is a Go module). Never touches the real HOME.
Exit 0 when every check passes.
"""
import json, os, re, subprocess, sys, tempfile

if len(sys.argv) != 3:
    sys.exit(__doc__)
OLD, NEW = (os.path.abspath(a) for a in sys.argv[1:])
W = tempfile.mkdtemp(prefix="ship-compat.")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome",
           GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")  # ship_next commits to ship/<slug>
os.makedirs(env["HOME"])
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + detail[:600].replace("\n", "\n     "))


def version(b):
    return subprocess.run([b, "version"], capture_output=True, text=True).stdout.split()[-1]


def vtuple(v):
    """(major, minor, patch) of a version string; a pre-release tag (0.3.6-new-system) is ignored."""
    m = re.match(r"(\d+)\.(\d+)\.(\d+)", v)
    return tuple(int(x) for x in m.groups()) if m else (0, 0, 0)


OV, NV = version(OLD), version(NEW)
print(f"old {OV}, new {NV}, workdir {W}")


def repo(name):
    r = os.path.join(W, name)
    os.makedirs(r)
    write(r, "go.mod", "module example.com/calc\n\ngo 1.21\n")
    write(r, "calc.go", "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a - b }\n")
    write(r, "use.go", "package calc\n\nfunc Twice(a int) int { return Add(a, a) }\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r, check=True, capture_output=True)
    return r


def write(r, p, s):
    with open(os.path.join(r, p), "w") as f:
        f.write(s)


def cli(b, r, *a):
    p = subprocess.run([b, *a], capture_output=True, text=True, env=env, cwd=r)
    return p.returncode, p.stdout + p.stderr


def item_of(text):
    m = re.search(r"it_[0-9A-Z]{20}", text)
    return m.group(0) if m else ""


TEST = 'package calc\n\nimport "testing"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal("bad") } }\n'
FIXED = "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a + b }\n"
CRIT = [{"id": "AC1", "expect": "Add(2,3)==5", "check": "go test ./...", "expect_red": True}]

# 1. RED by OLD, finished by NEW, read back by OLD.
r1 = repo("red")
c, o = cli(OLD, r1, "start", "--project", r1, "--mode", "debug", "--risk", "routine", "--reason", "one func", "Fix Add: it subtracts")
it = item_of(o)
cli(OLD, r1, "record", it, "criteria", "--criteria", json.dumps(CRIT))
write(r1, "calc_test.go", TEST)
c, o = cli(OLD, r1, "run", it, "--purpose", "red", "--criterion", "AC1", "--", "go", "test", "./...")
ok("FAIL" in o, f"{OV} records RED")
c, o = cli(NEW, r1, "status", it)
ok("RED ✓" in o and "RED checkpoint for AC1 is in place" in o, f"{NV} resumes the {OV} RED checkpoint")
write(r1, "calc.go", FIXED)
cli(NEW, r1, "run", it, "--criterion", "all")
c, o = cli(NEW, r1, "finish", it, "--summary", "fixed Add")
ok(o.startswith("VERIFIED"), f"{NV} finishes the {OV} item VERIFIED")
for args in (["status", it], ["handoff", it], ["stats", it]):
    c, o = cli(OLD, r1, *args)
    ok(c == 0, f"{OV} `ship {args[0]}` reads it back" + ("" if c == 0 else ": " + o[:300]))


# 2-3. A standard item over MCP on NEW.
class MCP:
    def __init__(self, binary, cwd, *args):
        self.p = subprocess.Popen([binary, "mcp", *args], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, env=env, cwd=cwd)
        self.n = 0
        self.info = self.rpc("initialize", {"protocolVersion": "2025-06-18"})
        self.tools = {t["name"]: t for t in self.rpc("tools/list", {})["tools"]}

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


r2 = repo("review")
lead = MCP(NEW, r2)
ok(lead.info["serverInfo"]["version"] == NV, f"server reports {NV}")
t, _ = lead.call("ship_start", project=r2, request="Fix Add: it subtracts", mode="debug", risk="standard", reason="Add has a caller")
it = item_of(t)
ok("Likely files" in t and "- calc.go" in t, "briefing lists calc.go as a likely file")
lead.call("ship_record", item=it, kind="criteria", criteria=CRIT)
write(r2, "calc_test.go", TEST)
t, _ = lead.call("ship_run", item=it, criterion="all", purpose="red")
ok("fail" in t.lower(), "RED recorded")
write(r2, "calc.go", FIXED)
write(r2, "calc_test.go", TEST.replace("Add(2, 3) != 5", "Add(2, 3) != 5 || Add(0, 0) != 0"))
t, _ = lead.call("ship_run", item=it, criterion="all")
ok("pass" in t, "GREEN recorded")
t, _ = lead.call("ship_review_request", item=it, disclosures="Special cases: none. Tests changed after RED: added a zero case.")
pk = re.search(r"pk_[0-9A-Za-z_]+", t).group(0)
rv = MCP(NEW, r2, "--role", "reviewer")
ok(set(rv.tools) == {"ship_packet", "ship_search", "ship_report"}, "Reviewer server offers its three tools")
p, _ = rv.call("ship_packet", packet=pk)
ok("Tests changed after RED" in p and "calc_test.go" in p, "packet lists tests changed after RED")
ok("The Lead's disclosures" in p, "packet shows the disclosures as a claim")
ok("use.go" in p, "packet references the caller in use.go")
s, e = rv.call("ship_search", packet=pk, path="calc.go", lines={"start": 3, "end": 4})
ok(not e and "4: func Add" in s, "frozen line read")
s, e = rv.call("ship_search", packet=pk, pattern="Add\\(", path=".")
ok(not e and "use.go" in s, f"{OV}-style pattern search still works")
_, e = rv.call("ship_report", packet=pk, verdict="fail", summary="Doc comment is stale.",
               findings=[{"severity": "P1", "title": "doc", "impact": "misleads", "file": "calc.go", "line": 3, "quote": "// Add returns a+b.", "confidence": "high"}])
ok(not e, "fail report accepted")
rv.close()
write(r2, "calc.go", FIXED.replace("returns a+b", "returns the sum a+b"))
t, _ = lead.call("ship_review_request", item=it)
pk2 = re.search(r"pk_[0-9A-Za-z_]+", t).group(0)
rv = MCP(NEW, r2, "--role", "reviewer")
p, _ = rv.call("ship_packet", packet=pk2)
ok("since" in p.lower(), "second packet is a delta")
_, e = rv.call("ship_report", packet=pk2, verdict="pass", summary="Fixed.")
ok(not e, "pass report accepted")
rv.close()
t, _ = lead.call("ship_finish", item=it, summary="Fixed Add", disclosures="Special cases: none.")
ok(t.startswith("VERIFIED"), "standard item VERIFIED after two rounds")
lead.close()
servers = ""
for root, _, files in os.walk(env["SHIP_HOME"]):
    if "servers.jsonl" in files:
        servers += open(os.path.join(root, "servers.jsonl")).read()
ok(f'"version":"{NV}"' in servers and f'"command":"{NEW}"' in servers, "servers.jsonl records version and command")
for args in (["status", it], ["handoff", it], ["stats", it], ["log", it]):
    c, o = cli(OLD, r2, *args)
    ok(c == 0, f"{OV} `ship {args[0]}` reads the {NV} review log" + ("" if c == 0 else ": " + o[:300]))
c, o = cli(OLD, r2, "status", it)
ok("verified" in o, f"{OV} sees the item verified")
c, o = cli(NEW, r2, "stats", it)
ok("1.5 of" in o, f"{NV} stats count the narrow delta round as half")

# 4. NEW's arguments on an OLD server.
old = MCP(OLD, r2)
t, _ = old.call("ship_start", project=r2, request="What does Add do?", mode="answer", risk="routine", reason="question")
t, e = old.call("ship_finish", item=item_of(t), summary="Special cases: none. Add sums.", disclosures="Special cases: none.")
ok(not e and t.startswith("ANSWERED"), f"{OV} server ignores the disclosures argument")
old.close()

# 5. OLD with NEW's project.json settings.
pj = os.path.join(r2, ".ship/project.json")
d = json.load(open(pj))
d["context"], d["meter"] = {"provider": "auto"}, False
json.dump(d, open(pj, "w"))
c, o = cli(OLD, r2, "start", "--project", r2, "--mode", "answer", "--risk", "routine", "--reason", "q", "Where is Add?")
ok(c == 0, f"{OV} starts with {NV} project.json settings" + ("" if c == 0 else ": " + o[:300]))
c, o = cli(NEW, r2, "start", "--project", r2, "--mode", "answer", "--risk", "routine", "--reason", "q", "Where is Add called?")
ok(c == 0 and "Likely files" in o, f"{NV} reads its settings (provider auto falls back to builtin)")

# 6. Builders on a spec part.
SC9 = "#!/bin/sh\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - x\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - x\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n"
crit = [{"id": "AC1", "expect": "alpha", "check": "./check.sh a.txt alpha", "expect_red": True},
        {"id": "AC2", "expect": "beta", "check": "./check.sh b.txt beta", "expect_red": True}]
tasks = [{"id": "t1", "title": "A", "criteria": ["AC1"], "writes": ["a.txt", "c.txt"]},
         {"id": "t2", "title": "B", "criteria": ["AC2"], "writes": ["b.txt", "d.txt"]}]


def crew_repo(name, charter=None):
    r = os.path.join(W, name)
    os.makedirs(r + "/.agents/agents")
    os.makedirs(r + "/docs")
    write(r, "check.sh", SC9)
    os.chmod(os.path.join(r, "check.sh"), 0o755)
    for f in "abcd":
        write(r, f + ".txt", "old\n")
    write(r, "docs/spec.md", "# Pair\n\nIntro.\n\n## Both\n\nBoth files.\n\nAcceptance: a.txt contains the word alpha.\nAcceptance: b.txt contains the word beta.\n")
    write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    if charter:
        os.makedirs(r + "/.ship")
        write(r, ".ship/charter.json", charter)
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r, check=True, capture_output=True)
    return r


def start_crew(r):
    """NEW plans the two tasks as a spec's only part and hands out both Builders."""
    lead = MCP(NEW, r)
    t, _ = lead.call("ship_start", project=r, spec="docs/spec.md")
    intake = item_of(t)
    lead.call("ship_record", item=intake, kind="plan", constraints=["Plain text files"], parts=[
        {"id": "P1", "title": "Both", "goal": "a and b", "sections": ["S2"], "risk": "standard", "accept": ["a.txt contains the word alpha", "b.txt contains the word beta"],
         "tasks": [dict(t, criteria=[{"id": c["id"], "expect": c["expect"], "check": c["check"], "covers": [i + 1]}]) for i, (t, c) in enumerate(zip(tasks, crit))]}])
    lead.call("ship_record", item=intake, kind="design", text="# Design\n\n## Stack\nShell.\n")
    lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes")
    lead.call("ship_finish", item=intake, summary="planned")
    t, _ = lead.call("ship_next", project=r, spec="docs/spec.md")
    pks = {task: pk for pk, task in re.findall(r"SHIP task packet (tk_[0-9A-Z]{20}) for task (\w+)", t)}
    st, _ = lead.call("ship_status", project=r)
    it = next((i for i in re.findall(r"it_[0-9A-Z]{20}", st) if i != intake), "")
    ok(set(pks) == {"t1", "t2"} and it, f"{NV} hands out two Builders for a spec part" + ("" if pks else ": " + t[:300]))
    return lead, it, pks


def work(b, pk, f, c, upto="report"):
    b.call("ship_packet", packet=pk)
    b.call("ship_run", packet=pk, criterion="all", purpose="red")
    b.call("ship_write", packet=pk, path=f, content=c)
    if upto == "report":
        b.call("ship_run", packet=pk, criterion="all")
        b.call("ship_report", packet=pk, summary="done")


r6 = crew_repo("crew", '{"schema":"ship.charter/1","review":"on","team":{"parallel":"on"}}')
lead, it6, pks = start_crew(r6)
b = MCP(NEW, r6, "--role", "builder")
work(b, pks["t1"], "a.txt", "alpha\n")
work(b, pks["t2"], "b.txt", "beta\n")
b.close()
# Mid-crew (reported, not integrated): OLD reads the log and can't finish VERIFIED.
for args in (["status", it6], ["handoff", it6], ["stats", it6], ["log", it6]):
    c, o = cli(OLD, r6, *args)
    ok(c == 0, f"{OV} `ship {args[0]}` reads a {NV} crew log" + ("" if c == 0 else ": " + o[:300]))
lead.close()
cli(OLD, r6, "continue", "--project", r6, "--takeover")
c, o = cli(OLD, r6, "finish", it6, "--summary", "x")
ok(not o.startswith("VERIFIED") and "panic" not in o, f"{OV} finish on an unapplied crew item is not VERIFIED" + ("" if not o.startswith("VERIFIED") else ": " + o[:300]))
# NEW resumes, integrates; an OLD Reviewer reads the crew packet and reports.
lead = MCP(NEW, r6)
lead.call("ship_start", project=r6, item=it6, takeover=True)
t, _ = lead.call("ship_next", project=r6, spec="docs/spec.md")
ok(open(os.path.join(r6, "a.txt")).read() + open(os.path.join(r6, "b.txt")).read() == "alpha\nbeta\n", f"{NV} resumes the crew and applies it: " + t[:300])
pk6 = re.search(r"pk_[0-9A-Za-z_]+", t).group(0)
rv = MCP(OLD, r6, "--role", "reviewer")
p, e = rv.call("ship_packet", packet=pk6)
ok(not e and "a.txt" in p, f"{OV} Reviewer reads a {NV} crew packet")
rv.close()
rv = MCP(NEW, r6, "--role", "reviewer")
rv.call("ship_packet", packet=pk6)
rv.call("ship_report", packet=pk6, verdict="pass", summary="ok")
rv.close()
t, _ = lead.call("ship_next", project=r6, spec="docs/spec.md")
ok("SPEC VERIFIED" in t, f"{NV} finishes the part after the {OV} takeover" + ("" if "SPEC VERIFIED" in t else ": " + t[:300]))
# An OLD Reviewer on a build the Lead did itself.
t, _ = lead.call("ship_start", project=r6, request="one word", mode="build", risk="standard", reason="x")
itr = item_of(t)
lead.call("ship_record", item=itr, kind="criteria", criteria=[dict(crit[0], check="./check.sh c.txt gamma")])
lead.call("ship_run", item=itr, criterion="all", purpose="red")
write(r6, "c.txt", "gamma\n")
lead.call("ship_run", item=itr, criterion="all")
t, _ = lead.call("ship_review_request", item=itr)
pkr = re.search(r"pk_[0-9A-Za-z_]+", t).group(0)
rv = MCP(OLD, r6, "--role", "reviewer")
rv.call("ship_packet", packet=pkr)
t, e = rv.call("ship_report", packet=pkr, verdict="pass", summary="ok")
ok(not e, f"{OV} Reviewer's report without acceptance is accepted", t)
rv.close()
t, _ = lead.call("ship_finish", item=itr, summary="gamma", disclosures="none")
ok(t.startswith("VERIFIED"), f"the item is VERIFIED with an {OV} Reviewer", t[:300])
lead.close()
# NEW's tasks argument on an OLD server.
old = MCP(OLD, r6)
t, _ = old.call("ship_start", project=r6, request="another", mode="build", risk="routine", reason="x")
t, e = old.call("ship_record", item=item_of(t), kind="criteria", criteria=crit[:1], tasks=tasks[:1])
ok(not e, f"{OV} server ignores the tasks argument" + ("" if not e else ": " + t[:300]))
old.close()

# 6b. An OLD Builder server reads a NEW packet that carries the builder brief.
r6b = crew_repo("brief", '{"schema":"ship.charter/1","brief":"on","team":{"parallel":"on"}}')
ob = MCP(OLD, r6b, "--role", "builder")
if "ship_packet" in ob.tools:
    lead, _, pks = start_crew(r6b)
    p, e = ob.call("ship_packet", packet=pks.get("t1", ""))
    ok(not e and "a.txt" in p, f"{OV} Builder server reads a {NV} packet with the brief" + ("" if not e else ": " + p[:300]))
    nb = MCP(NEW, r6b, "--role", "builder")
    p, e = nb.call("ship_packet", packet=pks.get("t2", ""))
    ok(not e and "How to build (SHIP builder brief)" in p, f"{NV} packet carries the builder brief when it is on")
    nb.close()
    lead.close()
ob.close()

# 6c. A build outside a spec that OLD left with a crew out: NEW's Lead takes it over.
if (0, 3, 0) <= vtuple(OV) < (0, 3, 11) <= vtuple(NV):
    r6c = crew_repo("oldcrew")
    lead, b = MCP(OLD, r6c), MCP(OLD, r6c, "--role", "builder")
    t, _ = lead.call("ship_start", project=r6c, request="two parts", mode="build", risk="routine", reason="crew")
    itc = item_of(t)
    lead.call("ship_record", item=itc, kind="criteria", criteria=crit, tasks=tasks)
    t, _ = lead.call("ship_wave", item=itc)
    pks = dict(re.findall(r'- (\w+): "SHIP task packet (tk_[0-9A-Z]{20})', t))
    ok(set(pks) == {"t1", "t2"}, f"{OV} has a crew out on a plain build", t[:300])
    work(b, pks["t1"], "a.txt", "alpha\n")                    # reported
    work(b, pks["t2"], "b.txt", "beta, half\n", upto="write")  # never reported
    b.close()
    lead.close()
    lead = MCP(NEW, r6c)
    t, e = lead.call("ship_start", project=r6c, item=itc, takeover=True)
    ok(not e and "t1's files so far are in your checkout: a.txt" in t and "t2's files so far are in your checkout: b.txt" in t, f"{NV}'s Lead takes the {OV} crew over", t[:1500])
    ok(open(os.path.join(r6c, "a.txt")).read() + open(os.path.join(r6c, "b.txt")).read() == "alpha\nbeta, half\n", "both Builders' files are in the checkout, unreported ones too")
    write(r6c, "b.txt", "beta\n")
    lead.call("ship_run", item=itc, criterion="all")
    t, _ = lead.call("ship_finish", item=itc, summary="x", disclosures="none")
    ok(t.startswith("VERIFIED"), f"{NV} finishes it VERIFIED", t[:300])
    lead.close()
    c, o = cli(OLD, r6c, "status", itc)
    ok(c == 0 and "verified" in o, f"{OV} reads it back", o[:300])

# 7. 0.3.1: the Reviewer off (CHECKED, NOT REVIEWED) and `ship commit`, only when NEW has it.
c, o = cli(NEW, W, "help")
if "ship commit" in o:
    CHK = "#!/bin/sh\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - x\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - x\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n"
    r7 = os.path.join(W, "nocheck")
    os.makedirs(r7)
    write(r7, "check.sh", CHK)
    os.chmod(os.path.join(r7, "check.sh"), 0o755)
    write(r7, "a.txt", "old\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r7, check=True, capture_output=True)
    lead = MCP(NEW, r7)
    t, _ = lead.call("ship_start", project=r7, request="change a", mode="build", risk="standard", reason="x")
    it7 = item_of(t)
    lead.call("ship_record", item=it7, kind="criteria", criteria=[{"id": "AC1", "expect": "alpha", "check": "./check.sh a.txt alpha", "expect_red": True}])
    lead.call("ship_run", item=it7, criterion="all", purpose="red")
    write(r7, "a.txt", "alpha\n")
    lead.call("ship_run", item=it7, criterion="all")
    t, _ = lead.call("ship_finish", item=it7, summary="a changed", disclosures="none")
    ok(t.startswith("CHECKED, NOT REVIEWED"), f"{NV} ends a standard item CHECKED, NOT REVIEWED with the Reviewer off" + ("" if t.startswith("CHECKED") else ": " + t[:300]))
    lead.close()
    for args in (["status", it7], ["handoff", it7], ["stats", it7], ["log", it7]):
        c, o = cli(OLD, r7, *args)
        ok(c == 0 and "panic" not in o, f"{OV} `ship {args[0]}` reads a CHECKED log" + ("" if c == 0 else ": " + o[:300]))
    c, o = cli(NEW, r7, "commit", it7, "--dry-run")
    ok(c == 0 and "a.txt" in o, f"{NV} ship commit --dry-run reads it" + ("" if c == 0 else ": " + o[:300]))
    c, o = cli(OLD, r7, "continue", "--project", r7, "--takeover")
    c, o = cli(OLD, r7, "finish", it7, "--summary", "x")
    ok(not o.startswith("VERIFIED") and "panic" not in o, f"{OV} never reports a CHECKED item as VERIFIED" + ("" if not o.startswith("VERIFIED") else ": " + o[:300]))

# 8. 0.3.4 spec intake, only when NEW is 0.3.4 (0.3.5 changed the intake flow: see section 9).
NVT = vtuple(NV)
OVT = vtuple(OV)
if (0, 3, 4) <= NVT < (0, 3, 5):
    SC = "#!/bin/sh\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - x\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - x\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n"
    SPEC8 = "# Tiny\n\nIntro.\n\n## Alpha\n\na.txt says alpha.\n\n## Beta\n\nb.txt says beta.\n"
    r8 = os.path.join(W, "spec")
    os.makedirs(r8 + "/docs")
    write(r8, "check.sh", SC)
    os.chmod(os.path.join(r8, "check.sh"), 0o755)
    write(r8, "docs/spec.md", SPEC8)
    write(r8, "a.txt", "old\n")
    write(r8, "b.txt", "old\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r8, check=True, capture_output=True)
    # An OLD-made item first; NEW reads it unchanged.
    c, o = cli(OLD, r8, "start", "--project", r8, "--mode", "answer", "--risk", "routine", "--reason", "q", "What is in the spec?")
    old_it = item_of(o)
    cli(OLD, r8, "finish", old_it, "--summary", "Special cases: none. It is a tiny spec.")
    c, o = cli(NEW, r8, "status", "--project", r8)
    ok(c == 0 and old_it in o and "spec " not in o, f"{NV} lists an {OV}-made project unchanged" + ("" if c == 0 else ": " + o[:300]))
    c, o = cli(NEW, r8, "status", old_it)
    ok(c == 0 and "Spec part" not in o and "panic" not in o, f"{NV} briefs an {OV} item without a spec section")
    # NEW: intake, plan, P1 built.
    lead = MCP(NEW, r8)
    t, _ = lead.call("ship_start", project=r8, spec="docs/spec.md")
    intake8 = item_of(t)
    ok("S2  ## Alpha" in t and "S3  ## Beta" in t, f"{NV} intake lists the sections")
    lead.call("ship_record", item=intake8, kind="spec", parts=[
        {"id": "P1", "title": "Alpha", "goal": "a.txt says alpha", "sections": ["S2"]},
        {"id": "P2", "title": "Beta", "goal": "b.txt says beta", "sections": ["S3"], "depends_on": ["P1"]}])
    t, _ = lead.call("ship_finish", item=intake8, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{NV} plans the spec", t[:300])
    t, _ = lead.call("ship_start", project=r8, spec="docs/spec.md")
    p1 = item_of(t)
    lead.call("ship_record", item=p1, kind="criteria", criteria=[{"id": "AC1", "expect": "alpha", "check": "./check.sh a.txt alpha", "expect_red": True}])
    lead.call("ship_run", item=p1, criterion="all", purpose="red")
    write(r8, "a.txt", "alpha\n")
    lead.call("ship_run", item=p1, criterion="all")
    t, _ = lead.call("ship_finish", item=p1, summary="a done", disclosures="none")
    ok(t.startswith("VERIFIED") and "Next part: P2" in t, f"{NV} builds part P1 to VERIFIED", t[:300])
    t, _ = lead.call("ship_start", project=r8, spec="docs/spec.md")
    p2 = item_of(t)
    ok(p2 and p2 not in (p1, intake8), f"{NV} starts P2")
    lead.call("ship_record", item=p2, kind="criteria", criteria=[{"id": "AC1", "expect": "beta", "check": "./check.sh b.txt beta", "expect_red": True}])
    lead.call("ship_run", item=p2, criterion="all", purpose="red")
    lead.close()
    # OLD reads every log.
    for it_ in (intake8, p1, p2):
        for args in (["status", it_], ["handoff", it_], ["stats", it_], ["log", it_]):
            c, o = cli(OLD, r8, *args)
            ok(c == 0 and "panic" not in o, f"{OV} `ship {args[0]}` reads {it_[-4:]} from the spec run" + ("" if c == 0 else ": " + o[:300]))
    c, o = cli(OLD, r8, "status", intake8)
    ok("answered" in o.lower() and "answer / routine" in o, f"{OV} shows the intake as answered")
    c, o = cli(OLD, r8, "status", "--project", r8)
    ok(c == 0 and intake8 in o and p1 in o and p2 in o and "panic" not in o, f"{OV} lists every item of the spec project", o[:300] if c else "")
    # OLD resumes P2 as a plain build item and finishes it.
    c, o = cli(OLD, r8, "continue", "--project", r8, "--takeover")
    ok(c == 0 and p2 in o, f"{OV} resumes the open part item", o[:300])
    write(r8, "b.txt", "beta\n")
    cli(OLD, r8, "run", p2, "--criterion", "all")
    c, o = cli(OLD, r8, "finish", p2, "--summary", "b done")
    ok(o.startswith("VERIFIED"), f"{OV} finishes the part item as a plain build item", o[:300])
    lead = MCP(NEW, r8)
    t, _ = lead.call("ship_status", project=r8)
    ok("spec docs/spec.md: 2/2 parts done" in t, f"{NV} counts the part {OV} finished", t[:400])
    lead.close()
    # An OLD server ignores spec, part and replan: a plain item, no outline, no error.
    old = MCP(OLD, r8)
    t, e = old.call("ship_start", project=r8, spec="docs/spec.md", part="P1", replan=True, request="Answer a question", mode="answer", risk="routine", reason="q")
    ok(not e and "answer / routine" in t and "S2  ## Alpha" not in t and "Spec part" not in t and item_of(t) not in (intake8, p1, p2),
       f"{OV} server ignores spec/part/replan and starts a plain item", t[:300])
    t, e = old.call("ship_start", project=r8, spec="docs/spec.md")
    ok(e and "request is required" in t, f"{OV} server with only spec asks for a request, never an intake", t[:300])
    t, e = old.call("ship_record", item=item_of(t) or old_it, kind="spec", parts=[])
    ok(e and "panic" not in t, f"{OV} server refuses ship_record kind=spec", t[:300])
    old.close()

# 9. 0.3.5 spec with tasks and design, only when NEW is 0.3.5+ and OLD has spec intake.
if NVT >= (0, 3, 5) and OVT >= (0, 3, 4):
    SPEC9 = "# Tiny\n\nIntro.\n\n## Alpha\n\na.txt says alpha.\n\nAcceptance: a.txt contains the word alpha.\n\n## Beta\n\nb.txt says beta.\n\nAcceptance: b.txt contains the word beta.\n"
    r9 = os.path.join(W, "spec35")
    os.makedirs(r9 + "/docs")
    write(r9, "check.sh", SC9)
    os.chmod(os.path.join(r9, "check.sh"), 0o755)
    write(r9, "docs/spec.md", SPEC9)
    write(r9, "a.txt", "old\n")
    write(r9, "b.txt", "old\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r9, check=True, capture_output=True)

    def part9(pid, sec, f, w, dep=None):
        d = {"id": pid, "title": f.split(".")[0].title(), "goal": f"{f} says {w}", "sections": [sec],
             "accept": [f"{f} contains the word {w}"],
             "tasks": [{"id": "T1", "title": f"Write {f}", "writes": [f], "design": ["Data model"],
                        "criteria": [{"id": "AC1", "expect": f"{f} has {w}", "check": f"./check.sh {f} {w}", "covers": [1]}]}]}
        if dep:
            d["depends_on"] = [dep]
        return d

    lead = MCP(NEW, r9)
    t, _ = lead.call("ship_start", project=r9, spec="docs/spec.md")
    intake9 = item_of(t)
    lead.call("ship_record", item=intake9, kind="plan", parts=[part9("P1", "S2", "a.txt", "alpha"), part9("P2", "S3", "b.txt", "beta", "P1")],
              constraints=["Plain text files"])
    lead.call("ship_record", item=intake9, kind="design", text="# Design\n\n## Stack\nShell.\n\n## Data model\nWords, one per line.\n")
    lead.call("ship_record", item=intake9, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=intake9, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{NV} plans a spec with tasks, a design and the yes", t[:300])
    ok(os.path.exists(os.path.join(r9, "docs/ship/spec-design.md")) and os.path.exists(os.path.join(r9, "docs/ship/spec-plan.md")), f"{NV} wrote the design and plan files")
    t, _ = lead.call("ship_start", project=r9, spec="docs/spec.md")
    p91 = item_of(t)
    ok("AC1" in t and "a.txt contains the word alpha" in t, f"{NV} starts P1 with its criteria already loaded", t[:400])
    lead.call("ship_run", item=p91, criterion="all", purpose="red")
    write(r9, "a.txt", "alpha\n")
    lead.call("ship_run", item=p91, criterion="all")
    t, _ = lead.call("ship_finish", item=p91, summary="a done", disclosures="none")
    ok(t.startswith("VERIFIED") or t.startswith("CHECKED"), f"{NV} builds part P1", t[:300])
    t, _ = lead.call("ship_start", project=r9, spec="docs/spec.md")
    p92 = item_of(t)
    ok(p92 and p92 not in (p91, intake9) and "AC1" in t, f"{NV} starts P2 with its criteria auto-loaded", t[:300])
    lead.call("ship_run", item=p92, criterion="all", purpose="red")
    lead.close()
    for it_ in (intake9, p91, p92):
        for args in (["status", it_], ["handoff", it_], ["stats", it_], ["log", it_]):
            c, o = cli(OLD, r9, *args)
            ok(c == 0 and "panic" not in o, f"{OV} `ship {args[0]}` reads {it_[-4:]} from the {NV} spec run" + ("" if c == 0 else ": " + o[:300]))
    c, o = cli(OLD, r9, "status", "--project", r9)
    ok(c == 0 and intake9 in o and p91 in o and p92 in o and "panic" not in o, f"{OV} lists every item of the {NV} spec project", o[:300])
    c, o = cli(OLD, r9, "continue", "--project", r9, "--takeover")
    ok(c == 0 and p92 in o, f"{OV} resumes the part item {NV} started", o[:300])
    write(r9, "b.txt", "beta\n")
    cli(OLD, r9, "run", p92, "--criterion", "all")
    c, o = cli(OLD, r9, "finish", p92, "--summary", "b done")
    ok(o.startswith("VERIFIED") or o.startswith("CHECKED"), f"{OV} finishes the part item as a plain build item", o[:300])
    lead = MCP(NEW, r9)
    t, _ = lead.call("ship_status", project=r9)
    ok("spec docs/spec.md: 2/2 parts done" in t, f"{NV} counts the part {OV} finished", t[:400])
    lead.close()
    # Charters.
    cj = os.path.join(r9, ".ship/charter.json")
    write(r9, ".ship/charter.json", '{"schema":"ship.charter/1","brief":true}')
    c, o = cli(NEW, r9, "start", "--project", r9, "--mode", "answer", "--risk", "routine", "--reason", "q", "Where is a.txt?")
    ok(c != 0 and '"brief" must be the string "on" or "off"' in o, f"{NV} rejects a charter with \"brief\": true clearly", o[:300])
    write(r9, ".ship/charter.json", '{"schema":"ship.charter/1","team":{"parallel":"on"},"ui":["web/**"],"spec":{"pause_between_parts":true}}')
    c, o = cli(OLD, r9, "start", "--project", r9, "--mode", "answer", "--risk", "routine", "--reason", "q", "Where is a.txt?")
    ok(c == 0 and "panic" not in o, f"{OV} starts an item under a {NV} charter (team.parallel, ui, spec.pause_between_parts)", o[:300])
    os.remove(cj)

# 10. 0.3.6 (the Conductor) with a 0.3.5 OLD.
if NVT >= (0, 3, 6) and OVT == (0, 3, 5):
    TK = re.compile(r"tk_[0-9A-Z]{20}")
    SPEC10 = ("# Tiny\n\nIntro.\n\n## Alpha\n\na.txt says alpha.\n\nAcceptance: a.txt contains the word alpha.\n\n"
              "## Beta\n\nb.txt says beta.\n\nAcceptance: b.txt contains the word beta.\n")

    def repo10(name, spec, charter=None, files=("a.txt", "b.txt")):
        r = os.path.join(W, name)
        os.makedirs(r + "/docs")
        os.makedirs(r + "/.agents/agents")
        write(r, "check.sh", SC9)
        os.chmod(os.path.join(r, "check.sh"), 0o755)
        write(r, "docs/spec.md", spec)
        write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
        for f in files:
            write(r, f, "old\n")
        if charter:
            os.makedirs(r + "/.ship", exist_ok=True)
            write(r, ".ship/charter.json", charter)
        for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
            subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r, check=True, capture_output=True)
        return r

    def nxt(lead, r, **kw):
        t, e = lead.call("ship_next", project=r, spec="docs/spec.md", **kw)
        try:
            return json.loads(t)
        except ValueError:
            return {"action": "?", "raw": t[:300]}

    def build10(b, inv, files):
        pk = TK.search(inv["message"]).group(0)
        b.call("ship_packet", packet=pk)
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
        for p_, c_ in files.items():
            b.call("ship_write", packet=pk, path=p_, content=c_)
        b.call("ship_run", packet=pk, criterion="all")
        b.call("ship_report", packet=pk, summary="done")

    def old_reads(r, label):
        c, o = cli(OLD, r, "status", "--project", r)
        ids = sorted(set(re.findall(r"it_[0-9A-Z]{20}", o)))
        ok(c == 0 and ids and "panic" not in o, f"{OV} lists the {label} project", o[:300])
        for it_ in ids:
            bad = [a[0] for a in (["status", it_], ["handoff", it_], ["stats", it_], ["log", it_])
                   if (lambda co: co[0] != 0 or "panic" in co[1])(cli(OLD, r, *a))]
            ok(not bad, f"{OV} reads {it_[-4:]} of the {label} project ({NV} events ignored)", str(bad))

    # 10a. OLD plans a spec and builds P1; NEW's ship_next continues with P2 and ends SPEC VERIFIED.
    r10 = repo10("conduct", SPEC10)
    lead = MCP(OLD, r10)
    t, _ = lead.call("ship_start", project=r10, spec="docs/spec.md")
    i10 = item_of(t)
    lead.call("ship_record", item=i10, kind="plan", parts=[part9("P1", "S2", "a.txt", "alpha"), part9("P2", "S3", "b.txt", "beta", "P1")],
              constraints=["Plain text files"])
    lead.call("ship_record", item=i10, kind="design", text="# Design\n\n## Stack\nShell.\n\n## Data model\nWords, one per line.\n")
    lead.call("ship_record", item=i10, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=i10, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{OV} plans a spec with tasks (the {NV} fixture)", t[:300])
    t, _ = lead.call("ship_start", project=r10, spec="docs/spec.md")
    p10 = item_of(t)
    lead.call("ship_run", item=p10, criterion="all", purpose="red")
    write(r10, "a.txt", "alpha\n")
    lead.call("ship_run", item=p10, criterion="all")
    t, _ = lead.call("ship_finish", item=p10, summary="a done", disclosures="none")
    ok(t.startswith("VERIFIED") or t.startswith("CHECKED"), f"{OV} builds P1", t[:300])
    lead.close()
    lead, b = MCP(NEW, r10), MCP(NEW, r10, "--role", "builder")
    n = nxt(lead, r10)
    byLead = NVT >= (0, 3, 10)  # one task alone is built by the Lead
    ok(n.get("action") == ("do" if byLead else "invoke") and n.get("step", "").startswith("P2"),
       f"{NV} continues the {OV} spec run: P1 counts as done (no Run, its own run), P2 is handed out", str(n)[:400])
    if n.get("action") in ("invoke", "do"):
        if byLead:
            write(r10, "b.txt", "beta\n")
            n = nxt(lead, r10, done="T1")
        else:
            build10(b, n["invoke"][0], {"b.txt": "beta\n"})
            n = nxt(lead, r10)
        ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), f"{NV} ends the {OV}-started run SPEC VERIFIED", str(n)[:400])
    b.close()
    lead.close()
    old_reads(r10, f"{OV}-started {NV}-finished")

    # 10b. A 0.3.5 charter with team.parallel "on" keeps parallel: two tasks of two files (auto would not).
    CH = '{"schema":"ship.charter/1","team":{"parallel":"on"},"ui":["web/**"],"spec":{"pause_between_parts":true}}'
    SPEC10B = "# Pair\n\nIntro.\n\n## Both\n\nBoth files.\n\nAcceptance: a.txt contains the word alpha.\nAcceptance: b.txt contains the word beta.\n"
    r10b = repo10("parallel", SPEC10B, CH)
    tasks = [{"id": "T1", "title": "A", "writes": ["a.txt"], "design": ["Data model"], "criteria": [{"id": "AC1", "expect": "a", "check": "./check.sh a.txt alpha", "covers": [1]}]},
             {"id": "T2", "title": "B", "writes": ["b.txt"], "design": ["Data model"], "criteria": [{"id": "AC2", "expect": "b", "check": "./check.sh b.txt beta", "covers": [2]}]}]
    lead, b = MCP(NEW, r10b), MCP(NEW, r10b, "--role", "builder")
    t, _ = lead.call("ship_start", project=r10b, spec="docs/spec.md")
    i10b = item_of(t)
    lead.call("ship_record", item=i10b, kind="plan", constraints=["Plain text files"], parts=[
        {"id": "P1", "title": "Both", "goal": "a and b", "sections": ["S2"], "accept": ["a.txt contains the word alpha", "b.txt contains the word beta"], "tasks": tasks}])
    lead.call("ship_record", item=i10b, kind="design", text="# Design\n\n## Stack\nShell.\n\n## Data model\nWords, one per line.\n")
    lead.call("ship_record", item=i10b, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=i10b, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{NV} plans a spec under a {OV} charter (team.parallel on, ui, spec.pause_between_parts)", t[:300])
    n = nxt(lead, r10b)
    ok(n.get("action") == "invoke" and len(n.get("invoke", [])) == 2, f"a {OV} charter with team.parallel \"on\" keeps parallel under {NV}", str(n)[:400])
    if n.get("action") == "invoke":
        for inv in n["invoke"]:
            build10(b, inv, {"a.txt": "alpha\n"} if "task T1" in inv["message"] else {"b.txt": "beta\n"})
        n = nxt(lead, r10b)
        ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), f"{NV} finishes the parallel run SPEC VERIFIED", str(n)[:400])
    b.close()
    lead.close()
    old_reads(r10b, f"{NV} conducted")
    c, o = cli(OLD, r10b, "start", "--project", r10b, "--mode", "answer", "--risk", "routine", "--reason", "q", "Where is a.txt?")
    ok(c == 0 and "panic" not in o, f"{OV} still starts an item in the {NV} conducted project", o[:300])

# 11. (NEW >= 0.3.9, OLD >= 0.3.6) a Conductor run OLD started, with a crew out, resumes on NEW.
# Before 0.3.9, OLD's worktrees live under <repo>/.ship/wt; NEW keeps using them for that crew
# (new crews go to the SHIP store) and finishes the run SPEC VERIFIED with one commit per part, no takeover.
if NVT >= (0, 3, 9) and (0, 3, 6) <= OVT < NVT:
    TK11 = re.compile(r"tk_[0-9A-Z]{20}")
    SPEC11 = ("# Tiny\n\nIntro.\n\n## Both\n\nBoth files.\n\nAcceptance: a.txt contains the word alpha.\nAcceptance: b.txt contains the word beta.\n\n"
              "## Next\n\nc.txt says gamma.\n\nAcceptance: c.txt contains the word gamma.\n")
    CH11 = '{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"}}'
    r11 = os.path.join(W, "midrun")
    os.makedirs(r11 + "/docs")
    os.makedirs(r11 + "/.agents/agents")
    os.makedirs(r11 + "/.ship")
    write(r11, "check.sh", SC9)
    os.chmod(os.path.join(r11, "check.sh"), 0o755)
    write(r11, "docs/spec.md", SPEC11)
    write(r11, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    write(r11, ".ship/charter.json", CH11)
    for f in ("a.txt", "b.txt", "c.txt"):
        write(r11, f, "old\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r11, check=True, capture_output=True)
    head11 = subprocess.run(["git", "rev-parse", "HEAD"], cwd=r11, capture_output=True, text=True).stdout.strip()

    def nxt11(lead, **kw):
        t, e = lead.call("ship_next", project=r11, spec="docs/spec.md", **kw)
        try:
            return json.loads(t)
        except ValueError:
            return {"action": "?", "raw": t[:300]}

    def build11(b, inv, files, report=True):
        pk = TK11.search(inv["message"]).group(0)
        b.call("ship_packet", packet=pk)
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
        for p_, c_ in files.items():
            b.call("ship_write", packet=pk, path=p_, content=c_)
        b.call("ship_run", packet=pk, criterion="all")
        if report:
            b.call("ship_report", packet=pk, summary="done")

    tasks11 = [{"id": "T1", "title": "A", "writes": ["a.txt"], "design": ["Data model"], "criteria": [{"id": "AC1", "expect": "a", "check": "./check.sh a.txt alpha", "covers": [1]}]},
               {"id": "T2", "title": "B", "writes": ["b.txt"], "design": ["Data model"], "criteria": [{"id": "AC2", "expect": "b", "check": "./check.sh b.txt beta", "covers": [2]}]}]
    lead, b = MCP(OLD, r11), MCP(OLD, r11, "--role", "builder")
    t, _ = lead.call("ship_start", project=r11, spec="docs/spec.md")
    i11 = item_of(t)
    lead.call("ship_record", item=i11, kind="plan", constraints=["Plain text files"], parts=[
        {"id": "P1", "title": "Both", "goal": "a and b", "sections": ["S2"], "accept": ["a.txt contains the word alpha", "b.txt contains the word beta"], "tasks": tasks11},
        part9("P2", "S3", "c.txt", "gamma", "P1")])
    lead.call("ship_record", item=i11, kind="design", text="# Design\n\n## Stack\nShell.\n\n## Data model\nWords, one per line.\n")
    lead.call("ship_record", item=i11, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=i11, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{OV} plans a two-part spec for a mid-run resume", t[:300])
    n = nxt11(lead)
    ok(n.get("action") == "invoke" and len(n.get("invoke", [])) == 2, f"{OV} hands out two Builders for P1", str(n)[:400])
    wt_old = os.path.join(r11, ".ship", "wt") if OVT < (0, 3, 9) else os.path.join(env["SHIP_HOME"], "wt")
    ok(os.path.isdir(wt_old), f"{OV}'s crew worktrees are under {'.ship/wt' if OVT < (0, 3, 9) else 'the SHIP store'}")
    if n.get("action") == "invoke" and len(n["invoke"]) == 2:
        inv = {("T1" if "task T1" in i["message"] else "T2"): i for i in n["invoke"]}
        build11(b, inv["T1"], {"a.txt": "alpha\n"})        # reported on OLD
        build11(b, inv["T2"], {"b.txt": "beta\n"}, report=False)  # written and green, report still to come
        b.close()
        lead.close()
        lead, b = MCP(NEW, r11), MCP(NEW, r11, "--role", "builder")
        pk2 = TK11.search(inv["T2"]["message"]).group(0)
        rep, e = b.call("ship_report", packet=pk2, summary="done")
        ok(not e, f"{NV}'s Builder server reports the packet {OV} issued", rep[:300])
        n = nxt11(lead)
        ok(n.get("action") == "invoke" and n.get("step", "").startswith("P2") and "committed to ship/spec" in n.get("say", ""),
           f"{NV} integrates the {OV} crew from its worktrees and commits P1 (P2 handed out)", str(n)[:500])
        ok(open(os.path.join(r11, "a.txt")).read() == "alpha\n" and open(os.path.join(r11, "b.txt")).read() == "beta\n", "both Builders' files reached the checkout")
        if n.get("action") == "invoke":
            build11(b, n["invoke"][0], {"c.txt": "gamma\n"})
            n = nxt11(lead)
            ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), f"{NV} ends the {OV}-started crew run SPEC VERIFIED", str(n)[:400])
        cnt = subprocess.run(["git", "rev-list", "--count", f"{head11}..ship/spec"], cwd=r11, capture_output=True, text=True).stdout.strip()
        ok(cnt == "2", "ship/spec has one commit per part", cnt)
        left = [os.path.join(d, x) for d, dirs, _ in os.walk(wt_old) for x in dirs if x in ("T1", "T2")]
        ok(not left, f"{OV}'s crew folders are cleaned up", str(left))
        c, o = cli(NEW, r11, "doctor")
        ok(c == 0 and "panic" not in o, f"{NV} doctor runs on the resumed project", o[:300])
    b.close()
    lead.close()
    old_reads11 = cli(OLD, r11, "status", "--project", r11)
    ok(old_reads11[0] == 0 and "panic" not in old_reads11[1], f"{OV} still reads the resumed project", old_reads11[1][:300])

# 12. (NEW >= 0.3.10, OLD 0.3.9) a run part-way through, after a power cut.
if NVT >= (0, 3, 10) and OVT == (0, 3, 9):
    TK12 = re.compile(r"tk_[0-9A-Z]{20}")
    r12 = os.path.join(W, "partway")
    os.makedirs(r12 + "/docs")
    os.makedirs(r12 + "/.agents/agents")
    write(r12, "check.sh", SC9)
    os.chmod(os.path.join(r12, "check.sh"), 0o755)
    write(r12, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    words = [("P1", "a.txt", "alpha"), ("P2", "b.txt", "beta"), ("P3", "c.txt", "gamma")]
    write(r12, "docs/spec.md", "# Tiny\n\nIntro.\n" + "".join(f"\n## {p}\n\n{f} says {w}.\n\nAcceptance: {f} contains the word {w}.\n" for p, f, w in words))
    for _, f, _ in words:
        write(r12, f, "old\n")
    for args in (["init", "-q"], ["add", "-A"], ["commit", "-qm", "init"]):
        subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *args], cwd=r12, check=True, capture_output=True)

    def git12(*a):
        return subprocess.run(["git", *a], cwd=r12, capture_output=True, text=True).stdout.strip()

    def nxt12(lead, **kw):
        t, e = lead.call("ship_next", project=r12, spec="docs/spec.md", **kw)
        try:
            return json.loads(t)
        except ValueError:
            return {"action": "?", "raw": t[:300]}

    def build12(b, n, f, w, upto="report"):
        pk = TK12.search(n["invoke"][0]["message"]).group(0)
        b.call("ship_packet", packet=pk)
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
        b.call("ship_write", packet=pk, path=f, content=w + "\n")
        if upto == "report":
            b.call("ship_run", packet=pk, criterion="all")
            b.call("ship_report", packet=pk, summary="done")
        return pk

    lead, b = MCP(OLD, r12), MCP(OLD, r12, "--role", "builder")
    t, _ = lead.call("ship_start", project=r12, spec="docs/spec.md")
    i12 = item_of(t)
    lead.call("ship_record", item=i12, kind="plan", constraints=["Plain text files"],
              parts=[part9("P1", "S2", "a.txt", "alpha"), part9("P2", "S3", "b.txt", "beta", "P1"), part9("P3", "S4", "c.txt", "gamma", "P2")])
    lead.call("ship_record", item=i12, kind="design", text="# Design\n\n## Stack\nShell.\n\n## Data model\nWords, one per line.\n")
    lead.call("ship_record", item=i12, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=i12, summary="planned")
    ok(t.startswith("SPEC PLANNED"), f"{OV} plans three parts under the default charter", t[:300])
    n = nxt12(lead)
    ok(n.get("action") == "invoke", f"{OV} starts a Builder for P1", str(n)[:400])
    build12(b, n, "a.txt", "alpha")
    n = nxt12(lead)
    tip = git12("rev-parse", "ship/spec")
    ok(n.get("action") == "invoke" and n.get("step", "").startswith("P2") and tip, f"{OV} commits P1 and starts a Builder for P2", str(n)[:400])
    pk = build12(b, n, "b.txt", "beta", upto="write")
    b.close()
    lead.close()
    obj = os.path.join(r12, ".git", "objects", tip[:2], tip[2:])
    os.chmod(obj, 0o644)
    open(obj, "w").close()
    lead, b = MCP(NEW, r12), MCP(NEW, r12, "--role", "builder")
    t, e = lead.call("ship_start", project=r12, **{"continue": True})
    ok(not e, f"{NV} continues the run after the crash", t[:300])
    b.call("ship_run", packet=pk, criterion="all")
    t, e = b.call("ship_report", packet=pk, summary="done")
    ok(not e, f"{NV}'s Builder server finishes the packet {OV} issued", t[:300])
    n = nxt12(lead)
    ok(n.get("action") == "do" and n.get("step", "").startswith("P3"), f"{NV} finishes P2 with {OV}'s Builder and gives P3 to the Lead", str(n)[:500])
    write(r12, "c.txt", "gamma\n")
    n = nxt12(lead, done="T1")
    ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), f"{NV} ends the run SPEC VERIFIED", str(n)[:400])
    ok(git12("rev-list", "--count", "HEAD..ship/spec") == "3" and git12("for-each-ref", "--format=%(refname:short)", "refs/heads/ship/spec*") == "ship/spec",
       "one commit per part on the same branch, the lost one made again", git12("log", "--oneline", "--all"))
    c, o = cli(NEW, r12, "commit", "--spec", "docs/spec.md", "--dry-run")
    ok(c == 0 and "ship/spec" in o, f"{NV}'s dry run says it can land", o[:300])
    b.close()
    lead.close()
    c, o = cli(OLD, r12, "status", "--project", r12)
    ids = sorted(set(re.findall(r"it_[0-9A-Z]{20}", o)))
    bad = [(i[-4:], a) for i in ids for a in ("status", "handoff", "stats", "log") if (lambda co: co[0] != 0 or "panic" in co[1])(cli(OLD, r12, a, i))]
    ok(c == 0 and len(ids) >= 3 and not bad, f"{OV} still reads every item after {NV} (rollback)", str(bad) + o[:300])

print(f"{len(failed)} failed" if failed else "all checks passed")
sys.exit(1 if failed else 0)
