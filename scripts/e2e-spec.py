#!/usr/bin/env python3
"""End-to-end check of 0.3.5 spec intake, crews and committing with a built ship binary.

    scripts/e2e-spec.py BINARY          e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-spec.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repository (shell checks, no toolchain).
A scripted Lead (MCP over stdio) and fake Builders do what the agents would with a chained
3-part fixture spec that has one open [NEEDS CLARIFICATION] marker:
  1. intake: marker becomes Q1; ship_finish is refused until the answer, the design and the
     one yes exist (the refusal names what is missing); a yes goes stale if the plan is
     recorded again; then SPEC PLANNED;
  2. the engine writes docs/ship/<spec>-design.md and -plan.md and they match the ledger;
  3. P1 is built by a crew of 2 in 2 waves (T1, T2 then T3); the Builder packet carries the
     Global constraints, a design line range and the covered accept line; built by hand, the
     part finishes with a short resume pointer and says to call ship_next;
  4. P3 breaks P1's test: refused at finish with "Earlier part P1", then finishes after a fix;
  5. after the last part: SPEC CHECKED, NOT REVIEWED with the accept-line map and the commit line;
  6. `ship commit --spec` makes 3 commits in order, each tree builds, an unrelated edit stays
     untouched, a second run commits nothing;
  7. `ship stats --spec` prints all three parts;
  8. charter spec.pause_between_parts makes a part's finish say "Stop here";
  9. ship_next on a planned spec hands out a Builder invocation, then waits.
(0.3.6: parts finish with "Next: call ship_next", SPEC PLANNED has the health line and gaps; the
full conductor run is scripts/e2e-next.py.)
Never touches the real HOME. Exit 0 when every check passes.
"""
import json, os, re, shutil, subprocess, sys, tempfile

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


sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from e2e_offers import Offers  # every suggested `ship decide` must work as written (0.3.10)

offers = Offers(BIN, env, ok)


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
SPEC = """# Chain

Five small text files built in three chained parts.

## Conventions

Each file holds lowercase words, one per line. Nothing else is written.

## Alpha

Files a.txt, b.txt and c.txt hold the first words.

Acceptance: a.txt contains the word alpha.
Acceptance: b.txt contains the word beta.
Acceptance: c.txt contains the word gamma.

## Delta

The file d.txt holds the fourth word. [NEEDS CLARIFICATION: should d.txt end with a newline?]

Acceptance: d.txt contains the word delta.

## Omega

The file a.txt gets one more line at the end.

Acceptance: a.txt contains the word omega.
"""
DESIGN = """# Design

## Stack
Shell scripts and plain text files; ./check.sh FILE WORD is the test command.

## Data model
Each file holds lowercase words, one per line.

## Decisions
Q1: d.txt ends with a newline (the user's answer).
"""
CONSTRAINTS = ["Plain text files in the repo root", "Test command: ./check.sh FILE WORD"]


def ac(i, f, w, covers):
    return {"id": f"AC{i}", "expect": f"{f} has {w}", "check": f"./check.sh {f} {w}", "covers": [covers]}


PARTS = [
    {"id": "P1", "title": "First words", "goal": "a, b and c hold their words", "sections": ["S3"],
     "accept": ["a.txt contains the word alpha", "b.txt contains the word beta", "c.txt contains the word gamma"],
     "tasks": [
         {"id": "T1", "title": "Alpha file", "writes": ["a.txt", "a2.txt"], "criteria": [ac(1, "a.txt", "alpha", 1)], "design": ["Data model"]},
         {"id": "T2", "title": "Beta file", "writes": ["b.txt", "b2.txt"], "criteria": [ac(2, "b.txt", "beta", 2)], "design": ["Data model"]},
         {"id": "T3", "title": "Gamma file", "writes": ["c.txt", "c2.txt"], "depends_on": ["T1"], "criteria": [ac(3, "c.txt", "gamma", 3)], "design": ["Data model"]}]},
    {"id": "P2", "title": "Fourth word", "goal": "d.txt holds delta", "sections": ["S4"], "depends_on": ["P1"],
     "accept": ["d.txt contains the word delta"],
     "tasks": [{"id": "T1", "title": "Delta file", "writes": ["d.txt"], "criteria": [ac(1, "d.txt", "delta", 1)]}]},
    {"id": "P3", "title": "Last line", "goal": "a.txt gets omega", "sections": ["S5"], "depends_on": ["P2"],
     "accept": ["a.txt contains the word omega"],
     "tasks": [{"id": "T1", "title": "Omega line", "writes": ["a.txt"], "criteria": [ac(1, "a.txt", "omega", 1)]}]},
]


def mkrepo(name, spec, files=(), role=False, charter=None):
    r = os.path.join(W, name)
    os.makedirs(r)
    write(r, "check.sh", CHECK, 0o755)
    write(r, "docs/spec.md", spec)
    write(r, "README.md", "readme\n")
    for f in files:
        write(r, f, "old\n")
    if role:
        write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    if charter:
        write(r, ".ship/charter.json", charter)
    git(r, "init", "-q")
    git(r, "add", "-A")
    git(r, "commit", "-qm", "init")
    return r


class MCP:
    def __init__(self, cwd, *args):
        self.cwd = cwd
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
        t = "".join(c.get("text", "") for c in r["content"])
        offers.see(t, self.cwd)
        return t, r.get("isError", False)

    def close(self):
        self.p.stdin.close()
        self.p.wait(15)


def item_of(t):
    m = re.search(r"it_[0-9A-Z]{20}", t)
    return m.group(0) if m else ""


def cli(r, *a, **kw):
    p = subprocess.run([BIN, *a], capture_output=True, text=True, env=kw.get("env", env), cwd=r)
    offers.see(p.stdout + p.stderr, r)
    return p.returncode, p.stdout + p.stderr


WHO = dict(env, GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
SPECPATH = "docs/spec.md"


def plan_simple(lead, r, parts, extra_yes=True):
    """Plan a spec with no questions: intake, plan, design, yes, finish. Returns the finish text."""
    t, e = lead.call("ship_start", project=r, spec=SPECPATH)
    intake = item_of(t)
    lead.call("ship_record", item=intake, kind="plan", parts=parts, constraints=CONSTRAINTS)
    lead.call("ship_record", item=intake, kind="design", text=DESIGN)
    lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes")
    return lead.call("ship_finish", item=intake, summary="planned")[0]


# ---------------------------------------------------------------- 1. intake
r = mkrepo("repo", SPEC, role=True, charter='{"schema":"ship.charter/1","team":{"parallel":"on"}}')
MARKER_LINE = next(i for i, l in enumerate(SPEC.split("\n"), 1) if "NEEDS CLARIFICATION" in l)
lead = MCP(r)
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
intake = item_of(t)
ok(not e and intake and "answer / routine" in t and "S3  ## Alpha" in t, "ship_start(spec) opens an intake with the outline", t)
ok(f"L{MARKER_LINE}:" in t and "NEEDS CLARIFICATION" in t, "the outline lists the marker with its line", t)
t, e = lead.call("ship_record", item=intake, kind="plan", parts=PARTS, constraints=CONSTRAINTS, context=["S2"],
                 questions=[{"id": "Q1", "text": "Should d.txt end with a newline?", "line": MARKER_LINE, "blocks": ["P2"]}])
ok(not e and "Plan now: 3 parts" in t, "the plan with tasks and Q1 (no assume) is recorded", t)
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(not t.startswith("SPEC PLANNED") and "No design is recorded" in t, "ship_finish is refused and names the missing design", t)
t, e = lead.call("ship_record", item=intake, kind="decision", source="user_chat", ref="Q1", text="Yes, end it with a newline")
ok(not e, "the user's answer to Q1 is recorded (ref=Q1)", t)
t, e = lead.call("ship_record", item=intake, kind="design", text=DESIGN)
ok(not e and "Design:" in t, "the design is recorded", t)
t, e = lead.call("ship_record", item=intake, kind="gap", gaps=[{"id": "G1", "line": 5, "kind": "state", "text": "what if a word file is empty", "recommended": "treat it as missing", "changes_build": False}])
ok(not e, "a gap that does not change the build is recorded (kind=gap)", t)
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(not t.startswith("SPEC PLANNED") and "The one yes is missing" in t and "No design" not in t, "ship_finish is refused and names the missing yes", t)
t, e = lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes, build it")
ok(not e, "the one yes is recorded", t)
changed = dict(PARTS[0], goal=PARTS[0]["goal"] + ", and say so")
t, e = lead.call("ship_record", item=intake, kind="plan", parts=[changed])  # a plan change after the yes
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(not t.startswith("SPEC PLANNED") and "The one yes is missing" in t, "the yes goes stale after the plan is changed", t)
lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes, build it")
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(t.startswith("SPEC PLANNED") and "3 parts" in t, "ship_finish ends SPEC PLANNED after a fresh yes", t)
ok("Spec health:" in t and "1 gaps (0 asked, 1 assumed)" in t, "SPEC PLANNED carries the health line with the gap counted as assumed", t)
ok("Next: call ship_next(" in t, "SPEC PLANNED points at ship_next", t)

# ---------------------------------------------------------------- 2. files
dp, pp = os.path.join(r, "docs/ship/spec-design.md"), os.path.join(r, "docs/ship/spec-plan.md")
ok(os.path.exists(dp) and os.path.exists(pp), "the engine wrote docs/ship/spec-design.md and spec-plan.md")
if os.path.exists(dp) and os.path.exists(pp):
    ok(DESIGN.strip() in open(dp).read(), "the design file holds the recorded design text")
    ptxt = open(pp).read()
    i = ptxt.rfind("```json\n")
    try:
        plan = json.loads(ptxt[i + 8:ptxt.index("\n```", i + 8)])
        got = {p["id"]: [t_["id"] for t_ in p.get("tasks", [])] for p in plan["parts"]}
        want = {p["id"]: [t_["id"] for t_ in p["tasks"]] for p in PARTS}
        ok(got == want and plan.get("constraints") == CONSTRAINTS, "the plan file's json block matches the recorded parts, tasks and constraints", json.dumps(got))
    except Exception as ex:
        ok(False, "the plan file has a parsable json block", str(ex) + ptxt[-500:])
    ok("Assumed by SHIP" in open(dp).read() and "what if a word file is empty" in open(dp).read(), "the design file lists the assumed gap under Assumed by SHIP")
    ok("Global Constraints" in ptxt and "Test command: ./check.sh FILE WORD" in ptxt, "the plan file lists the Global Constraints")

# ---------------------------------------------------------------- 3. P1 by a crew in 2 waves
# The same plan in a repository of its own: ship_next goes straight on to P2, and the parts
# below are built by hand.
INVOKE = re.compile(r"SHIP task packet (tk_[0-9A-Z]{20}) for task (\w+)")


def nxt(lead, r, **kw):
    t, e = lead.call("ship_next", project=r, spec=SPECPATH, **kw)
    return {"action": "error", "raw": t} if e else json.loads(t)


def packets(n):
    return {task: pk for pk, task in INVOKE.findall(" ".join(i["message"] for i in n.get("invoke", [])))}


def fake_builder(b, pk, files):
    packet, e = b.call("ship_packet", packet=pk)
    b.call("ship_run", packet=pk, criterion="all", purpose="red")
    for p, c in files.items():
        b.call("ship_write", packet=pk, path=p, content=c)
    b.call("ship_run", packet=pk, criterion="all")
    rep, _ = b.call("ship_report", packet=pk, summary="done")
    return packet, rep


r3 = mkrepo("crew", SPEC.replace(" [NEEDS CLARIFICATION: should d.txt end with a newline?]", ""), role=True, charter='{"schema":"ship.charter/1","team":{"parallel":"on"}}')
crew = MCP(r3)
t = plan_simple(crew, r3, PARTS)
ok(t.startswith("SPEC PLANNED"), "the plan is accepted in a second repository", t)
n = nxt(crew, r3)
pk = packets(n)
ok(set(pk) == {"T1", "T2"}, "wave 1 starts two Builders (T1 and T2)", str(n))
b = MCP(r3, "--role", "builder")
packet, rep = fake_builder(b, pk["T1"], {"a.txt": "alpha\n", "a2.txt": "alpha two\n"})
ok("## Global constraints" in packet and "Test command: ./check.sh FILE WORD" in packet, "the Builder packet carries the Global constraints", packet)
ok(re.search(r"docs/ship/spec-design\.md:\d+-\d+ \(Data model\)", packet) is not None, "the Builder packet names a design line range", packet)
ok("a.txt contains the word alpha" in packet, "the Builder packet quotes the covered accept line", packet)
ok("Report accepted for T1" in rep, "T1 reports", rep)
fake_builder(b, pk["T2"], {"b.txt": "beta\n", "b2.txt": "beta two\n"})
n = nxt(crew, r3)
pk = packets(n)
ok(set(pk) == {"T3"} and n["step"] == "P1 wave 2", "wave 1 integrates and wave 2 starts T3 (depends on T1)", str(n))
fake_builder(b, pk["T3"], {"c.txt": "gamma\n", "c2.txt": "gamma two\n"})
n = nxt(crew, r3)
ok(open(os.path.join(r3, "a.txt")).read() + open(os.path.join(r3, "c.txt")).read() == "alpha\ngamma\n", "the crew's work is applied", str(n))
ok(re.search(r"P1 (checked|verified): 6 files, 3 checks, committed to ship/spec", n["say"]) and n["step"].startswith("P2"), "P1 is finished and committed, and P2 is next", str(n))
b.close()
crew.close()

# ---------------------------------------------------------------- P1 and P2 by hand
def solo_part(lead, partid, writes, summary):
    t, e = lead.call("ship_start", project=r, **{"continue": True})
    it = item_of(t)
    ok(not e and f"Spec part {partid}" in t, f"continue=true starts {partid}", t)
    t, _ = lead.call("ship_run", item=it, criterion="all", purpose="red")
    ok("fail" in t.lower(), f"{partid} RED", t)
    for f, c in writes.items():
        write(r, f, c)
    t, _ = lead.call("ship_run", item=it, criterion="all")
    ok("pass" in t.lower(), f"{partid} GREEN", t)
    return it


t, e = lead.call("ship_start", project=r, spec=SPECPATH)
p1 = item_of(t)
ok(not e and p1 and p1 != intake and "Spec part P1" in t, "ship_start(spec) starts P1", t)
ok("ship_next" in t and "AC1" in t and "T3" in t, "P1 starts with its criteria and tasks loaded and Next says ship_next", t)
ok(solo_part(lead, "P1", {"a.txt": "alpha\n", "b.txt": "beta\n", "c.txt": "gamma\n"}, "") == p1, "continue=true keeps P1's item")
t, _ = lead.call("ship_finish", item=p1, summary="first words", disclosures="none")
ok(t.startswith("CHECKED") or t.startswith("VERIFIED"), "P1 finishes CHECKED (review off) or VERIFIED", t)
ok("## " not in t and "# Handoff" not in t and "Full handoff: ship_status" in t and len(t) < 1600, "the result is the short resume pointer, not the full handoff", t)
ok("ship_next" in t and "Next part: P2" in t and "ship_start" not in t, "the finish says Next part and ship_next (keep going)", t)
lead.close()

lead = MCP(r)
p2 = solo_part(lead, "P2", {"d.txt": "delta\n"}, "")
t, _ = lead.call("ship_finish", item=p2, summary="delta", disclosures="none")
ok(t.startswith("CHECKED") or t.startswith("VERIFIED"), "P2 finishes", t)
ok("Next part: P3" in t and "ship_next" in t and "Start it now" not in t, "P2's finish names P3 and keeps going with ship_next", t)

# ---------------------------------------------------------------- 4. P3 breaks P1
t, e = lead.call("ship_start", project=r, **{"continue": True})
p3 = item_of(t)
ok(not e and "Spec part P3" in t, "continue=true starts P3", t)
t, _ = lead.call("ship_run", item=p3, criterion="all", purpose="red")
write(r, "a.txt", "omega\n")  # overwrites alpha: breaks P1's AC1
lead.call("ship_run", item=p3, criterion="all")
t, e = lead.call("ship_finish", item=p3, summary="omega", disclosures="none")
ok("Earlier part P1" in t and not t.startswith(("CHECKED", "VERIFIED")), "P3 is refused at finish: it broke Earlier part P1", t)
write(r, "a.txt", "alpha\nomega\n")
lead.call("ship_run", item=p3, criterion="all")
t, e = lead.call("ship_finish", item=p3, summary="omega", disclosures="none")
ok(t.startswith("CHECKED") or t.startswith("VERIFIED") or t.startswith("SPEC"), "P3 finishes after the fix", t)

# ---------------------------------------------------------------- 5. spec audit
ok("SPEC CHECKED, NOT REVIEWED" in t or "SPEC VERIFIED" in t, "the last part ends with the spec audit", t)
ok(all(f"P{n} #1" in t for n in (1, 2, 3)) and "P1 #3" in t and "NOT PROVEN" not in t, "the audit maps every accept line to a proof", t)
ok("ship commit --spec docs/spec.md" in t, "the audit gives the one commit command", t)
lead.close()

# ---------------------------------------------------------------- 6. ship commit --spec
write(r, "README.md", "readme\nowner edit\n")
write(r, "scratch.txt", "owner scratch\n")
head0 = git(r, "rev-parse", "HEAD").strip()
c, o = cli(r, "commit", "--spec", SPECPATH, "--dry-run", env=WHO)
ok(c == 0 and git(r, "rev-parse", "HEAD").strip() == head0, "ship commit --spec --dry-run changes nothing", o)
c, o = cli(r, "commit", "--spec", SPECPATH, env=WHO)
ok(c == 0, "ship commit --spec succeeds", o)
log = git(r, "rev-list", "--reverse", f"{head0}..HEAD").split()
ok(len(log) == 3, "it made 3 commits", o + str(log))
# Each commit's tree builds: every earlier part's checks pass in it.
CHECKS = [[("a.txt", "alpha"), ("b.txt", "beta"), ("c.txt", "gamma")], [("d.txt", "delta")], [("a.txt", "omega")]]
tmp = os.path.join(W, "wt")
for n, sha in enumerate(log):
    if os.path.exists(tmp):
        shutil.rmtree(tmp)
    git(r, "worktree", "add", "--detach", tmp, sha)
    bad = [f"{f}:{w}" for grp in CHECKS[:n + 1] for f, w in grp
           if subprocess.run(["./check.sh", f, w], cwd=tmp, capture_output=True).returncode != 0]
    ok(not bad, f"commit {n + 1} (part P{n + 1}) builds: all checks of parts up to P{n + 1} pass in its tree", str(bad))
    git(r, "worktree", "remove", "--force", tmp)
order = [set(git(r, "show", "--name-only", "--format=", c).split()) for c in log]
ok(len(order) == 3 and {"a.txt", "b.txt", "c.txt"} <= order[0] and "d.txt" in order[1] and order[2] == {"a.txt"}, "commits are in part order (P1, P2, P3)", str(order))
st = git(r, "status", "--porcelain")
ok("M README.md" in st.replace(" M", "M").replace("MM", "M") or " M README.md" in st, "the unrelated tracked edit stays modified and uncommitted", st)
ok("?? scratch.txt" in st and open(os.path.join(r, "README.md")).read() == "readme\nowner edit\n", "the unrelated untracked file stays untouched", st)
ok("a.txt" not in st and "d.txt" not in st, "the committed files show no leftover changes", st)
c, o = cli(r, "commit", "--spec", SPECPATH, env=WHO)
ok(git(r, "rev-list", "--count", f"{head0}..HEAD").strip() == "3", "a second run commits nothing", o)

# ---------------------------------------------------------------- 7. stats
c, o = cli(r, "stats", "--spec", SPECPATH)
ok(c == 0 and all(x in o for x in ("P1", "P2", "P3")), "ship stats --spec prints all three parts", o)

# ---------------------------------------------------------------- 8. pause_between_parts
SPEC8 = "# Pair\n\n## One\n\nFile a.txt.\n\nAcceptance: a.txt contains the word alpha.\n\n## Two\n\nFile b.txt.\n\nAcceptance: b.txt contains the word beta.\n"
r8 = mkrepo("pause", SPEC8, charter='{"schema":"ship.charter/1","spec":{"pause_between_parts":true}}')
parts8 = [
    {"id": "P1", "title": "One", "goal": "a.txt alpha", "sections": ["S2"], "accept": ["a.txt contains the word alpha"],
     "tasks": [{"id": "T1", "title": "A", "writes": ["a.txt"], "criteria": [ac(1, "a.txt", "alpha", 1)]}]},
    {"id": "P2", "title": "Two", "goal": "b.txt beta", "sections": ["S3"], "depends_on": ["P1"], "accept": ["b.txt contains the word beta"],
     "tasks": [{"id": "T1", "title": "B", "writes": ["b.txt"], "criteria": [ac(1, "b.txt", "beta", 1)]}]}]
lead = MCP(r8)
t = plan_simple(lead, r8, parts8)
ok(t.startswith("SPEC PLANNED"), "the small spec is planned", t)
t, _ = lead.call("ship_start", project=r8, spec=SPECPATH)
it = item_of(t)
lead.call("ship_run", item=it, criterion="all", purpose="red")
write(r8, "a.txt", "alpha\n")
lead.call("ship_run", item=it, criterion="all")
t, _ = lead.call("ship_finish", item=it, summary="a", disclosures="none")
ok("Stop here" in t and "Start it now" not in t, "spec.pause_between_parts=true: the part's finish says Stop here", t)
lead.close()

# ---------------------------------------------------------------- 9. ship_next on a planned spec
r9 = mkrepo("next", SPEC8, role=True, charter='{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"}}')
lead = MCP(r9)
t = plan_simple(lead, r9, parts8)
ok(t.startswith("SPEC PLANNED") and "Spec health:" in t, "a second small spec is planned with its health line", t)
t, e = lead.call("ship_next", project=r9, spec=SPECPATH)
try:
    n = json.loads(t)
except ValueError:
    n = {}
ok(not e and n.get("action") == "invoke" and n["invoke"][0]["agent"].startswith("ship-builder") and "P1" in n.get("step", ""), "ship_next hands out P1's Builder invocation", t)
t2, e = lead.call("ship_next", project=r9, spec=SPECPATH, wait_s=1)
ok(not e and '"action":"wait"' in t2.replace(" ", ""), "a second ship_next call waits and starts nothing", t2)
lead.close()

offers.done()
print(f"{len(failed)} failed" if failed else "all checks passed")
if not failed:
    shutil.rmtree(W, ignore_errors=True)
else:
    print("workdir", W)
sys.exit(1 if failed else 0)
