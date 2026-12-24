#!/usr/bin/env python3
"""End-to-end check of a spec part built by Builders, with a built ship binary.

    scripts/e2e-crew.py BINARY          e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-crew.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repositories (shell checks, no toolchain).
The Lead, the Builders (one shared builder server, as in an App conversation) and the
Reviewer are scripted MCP clients over stdio doing what the agents would. Checks:
  1. two independent tasks merge, apply and finish VERIFIED after an independent review;
     an owner edit made during the wave survives;
  2. a conflict gets one automatic retry, a second raises an owner decision;
  3. an integration-only failure is caught and gets one fix attempt;
  4. outside a spec the Lead builds every task: SHIP offers no Builders, and commits;
  5. the owner's retry and solo, and a write outside the task;
  6. connect --project installs the Builder role pinned to the binary, and undo removes it.
Prints timings. Never touches the real HOME. Exit 0 when every check passes.
"""
import glob, json, os, re, shutil, subprocess, sys, tempfile, time

if len(sys.argv) != 2:
    sys.exit(__doc__)
BIN = os.path.abspath(sys.argv[1])
W = tempfile.mkdtemp(prefix="ship-e2e-crew.")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome")
os.makedirs(env["HOME"])
failed, timings = [], []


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


def read(r, p):
    with open(os.path.join(r, p)) as f:
        return f.read()


def git(r, *a):
    return subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t", *a], cwd=r, check=True, capture_output=True, text=True).stdout


CHECK = """#!/bin/sh
# check.sh FILE WANT: a one-test TAP run (node --test format)
if grep -q "$2" "$1" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' "$1"; exit 0; fi
printf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' "$1"; exit 1
"""
PAIR = """#!/bin/sh
# AC2 on its own passes with beta; merged with t1's alpha it needs beta-with-alpha
ok=0; grep -q beta b.txt && ok=1
if grep -q alpha a.txt && ! grep -q beta-with-alpha b.txt; then ok=0; fi
if [ $ok = 1 ]; then printf 'ok 1 - pair\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi
printf 'not ok 1 - pair\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1
"""


def wtdir(it, task):
    """0.3.9: worktrees live in the SHIP store (SHIP_HOME/wt/<project>/<item>/<task>), not in the repo."""
    hits = glob.glob(os.path.join(env["SHIP_HOME"], "wt", "*", it, task))
    if not hits:
        raise RuntimeError("no worktree for %s/%s under the SHIP store" % (it, task))
    return hits[0]


def repo(name, role=True, pair=False):
    r = os.path.join(W, name)
    os.makedirs(r)
    write(r, "check.sh", CHECK, 0o755)
    if pair:
        write(r, "pair.sh", PAIR, 0o755)
    for f in "abcd":
        write(r, f + ".txt", "old\n")
    if role:
        write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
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
        self.tools = [t["name"] for t in self.rpc("tools/list", {})["tools"]]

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


CRIT = [{"id": "AC1", "expect": "a.txt says alpha", "check": "./check.sh a.txt alpha", "expect_red": True},
        {"id": "AC2", "expect": "b.txt says beta", "check": "./check.sh b.txt beta", "expect_red": True}]
TASKS = [{"id": "t1", "title": "Alpha", "criteria": ["AC1"], "writes": ["a.txt", "c.txt"]},
         {"id": "t2", "title": "Beta", "criteria": ["AC2"], "writes": ["b.txt", "d.txt"]}]
PACKET = re.compile(r"SHIP task packet (tk_[0-9A-Z]{20}) for task (\w+)")
SPEC = "# Shop\n\n## Both\n\nTwo small files.\n\nAcceptance: a.txt says alpha.\nAcceptance: b.txt says beta.\n"


def nxt(lead, **kw):
    t, e = lead.call("ship_next", project=lead.cwd, **kw)
    return {"action": "error", "raw": t} if e else json.loads(t)


def packets(n):
    return {task: pk for pk, task in PACKET.findall(" ".join(i["message"] for i in n.get("invoke", [])))}


def builder(b, pk, files, red=True):
    """One fake Builder: what the ship-builder subagent does with its message."""
    t, e = b.call("ship_packet", packet=pk)
    if e:
        return t
    if red:
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
    for p, c in files.items():
        b.call("ship_write", packet=pk, path=p, content=c)
    b.call("ship_run", packet=pk, criterion="all")
    t, _ = b.call("ship_report", packet=pk, summary="done")
    return t


def lead_item(r, risk, crit=CRIT, tasks=TASKS):
    """A build outside a spec."""
    lead = MCP(r)
    t, _ = lead.call("ship_start", project=r, request="two parts", mode="build", risk=risk, reason="e2e")
    it = re.search(r"it_[0-9A-Z]{20}", t).group(0)
    t, _ = lead.call("ship_record", item=it, kind="criteria", criteria=crit, tasks=tasks)
    return lead, it, t


def crew(name, crit=CRIT, pair=False, **charter):
    """A repository with a planned spec of one part whose two tasks run at once."""
    r = repo(name, pair=pair)
    write(r, "docs/shop.md", SPEC)
    write(r, ".ship/charter.json", json.dumps(dict({"schema": "ship.charter/1", "preset": "none", "done_checks": [], "team": {"parallel": "on"}}, **charter)))
    git(r, "add", "-A")
    git(r, "commit", "-qm", "spec")
    tasks = [dict(t, criteria=[{"id": c["id"], "expect": c["expect"], "check": c["check"], "covers": [i + 1]}]) for i, (t, c) in enumerate(zip(TASKS, crit))]
    lead = MCP(r)
    t, _ = lead.call("ship_start", project=r, spec="docs/shop.md")
    intake = re.search(r"it_[0-9A-Z]{20}", t).group(0)
    lead.call("ship_record", item=intake, kind="plan", constraints=["Plain text files"], parts=[
        {"id": "P1", "title": "Both", "goal": "both files", "sections": ["S2"], "risk": "standard", "accept": [c["expect"] for c in crit], "tasks": tasks}])
    lead.call("ship_record", item=intake, kind="design", text="# Design\n\n## Stack\nShell.\n")
    lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes")
    t, _ = lead.call("ship_finish", item=intake, summary="planned")
    ok(t.startswith("SPEC PLANNED"), name + ": the spec is planned", t)
    n = nxt(lead)
    st, _ = lead.call("ship_status", project=r)
    it = next(i for i in re.findall(r"it_[0-9A-Z]{20}", st) if i != intake)
    return r, lead, it, n


def timed(name, fn):
    t0 = time.time()
    fn()
    timings.append((name, time.time() - t0))


# 1. Two independent tasks, an owner edit during the wave, review, VERIFIED.
def happy():
    r, lead, it, n = crew("happy", review="on")
    pk = packets(n)
    ok(set(pk) == {"t1", "t2"}, "wave 1 starts two Builders", str(n))
    b = MCP(r, "--role", "builder")
    ok(b.tools == ["ship_packet", "ship_write", "ship_edit", "ship_run", "ship_report"], "builder server offers its five tools")
    t = builder(b, pk["t1"], {"a.txt": "alpha\n"})
    ok("Report accepted for t1" in t, "t1 reports", t)
    b.call("ship_packet", packet=pk["t2"])
    n = nxt(lead, wait_s=1)
    ok(n["action"] == "wait" and read(r, "a.txt") == "old\n", "an early ship_next waits and changes nothing", str(n))
    write(r, "README.md", "the owner's note\n")
    builder(b, pk["t2"], {"b.txt": "beta\n", "d.txt": "delta\n"})
    n = nxt(lead)
    ok(read(r, "a.txt") == "alpha\n" and read(r, "b.txt") == "beta\n" and read(r, "README.md") == "the owner's note\n", "checkout has the merged work and the owner's edit", str(n))
    ok(git(r, "diff", "--cached", "--name-only") == "", "nothing staged")
    ok(n["action"] == "invoke" and n["invoke"][0]["agent"] == "ship-reviewer", "ship_next asks for the review", str(n))
    pkr = re.search(r"pk_[0-9A-Z]{20}", n["invoke"][0]["message"]).group(0)
    rv = MCP(r, "--role", "reviewer")
    p, _ = rv.call("ship_packet", packet=pkr)
    ok("## Tasks (built by separate Builders" in p and "[task t1]" in p, "review packet has Tasks and owners", p)
    t, e = rv.call("ship_report", packet=pkr, verdict="pass", summary="parts fit", findings=[], acceptance=[{"criterion": "AC1", "status": "met"}, {"criterion": "AC2", "status": "met"}])
    ok(not e, "Reviewer reports with acceptance", t)
    n = nxt(lead)
    ok(n["action"] == "done" and "SPEC VERIFIED" in n["report"], "the run ends SPEC VERIFIED", str(n))
    files = set(git(r, "show", "--name-only", "--format=", "ship/shop").split())
    ok(files == {"a.txt", "b.txt", "d.txt", "README.md"} and "files outside its tasks: README.md" in n["say"], "the part's commit has the Builders' files, and the owner is told about their own", str(files) + n["say"])
    rc = subprocess.run([BIN, "stats", it], capture_output=True, text=True, env=env, cwd=r)
    ok("Crew: 1 wave(s)" in rc.stdout and "Builder server calls:" in rc.stdout, "stats show the Crew block", rc.stdout)
    rc = subprocess.run([BIN, "clean", it], capture_output=True, text=True, env=env, cwd=r)
    ok(rc.returncode == 0 and git(r, "branch", "--list", "ship/it_*") == "", "no Builder branch is left", rc.stdout + rc.stderr)
    for c in (lead, b, rv):
        c.close()


# 2. Conflict: one automatic retry, then an owner decision.
def conflict():
    r, lead, it, n = crew("conflict")
    pk = packets(n)
    b = MCP(r, "--role", "builder")
    builder(b, pk["t1"], {"a.txt": "alpha\n"})
    builder(b, pk["t2"], {"b.txt": "beta\n"})

    def seed(also_merge=False):
        wt = wtdir(it, "t2")
        write(wt, "a.txt", "zzz\n")
        git(wt, "commit", "-qam", "seed")
        if also_merge:
            m = wtdir(it, "_merge")
            write(m, "a.txt", "yyy\n")
            git(m, "commit", "-qam", "moved")

    seed()
    n = nxt(lead)
    ok(set(packets(n)) == {"t2"}, "a conflict retries the later task once", str(n))
    t, _ = b.call("ship_packet", packet=packets(n)["t2"])
    ok("conflicted with the other tasks' merged work in a.txt" in t, "the retry's packet says what conflicted", t)
    builder(b, packets(n)["t2"], {"b.txt": "beta\n"}, red=False)
    seed(also_merge=True)
    n = nxt(lead)
    ok(n["action"] == "ask" and 'ref="retry t2"' in n["ask"], "a second conflict raises an owner decision", str(n))
    ok(read(r, "a.txt") == "old\n", "conflicts never touch the checkout")
    lead.close()
    b.close()


# 3. An integration-only failure gets one fix attempt.
def integration():
    r, lead, it, n = crew("integration", crit=[CRIT[0], dict(CRIT[1], check="./pair.sh")], pair=True)
    pk = packets(n)
    b = MCP(r, "--role", "builder")
    builder(b, pk["t1"], {"a.txt": "alpha\n"})
    builder(b, pk["t2"], {"b.txt": "beta\n"})
    n = nxt(lead)
    ok(set(packets(n)) == {"t2"} and read(r, "b.txt") == "old\n", "integration catches a failure each part passes alone", str(n))
    t, _ = b.call("ship_packet", packet=packets(n)["t2"])
    ok("passed alone, but at integration" in t, "the fix packet shows it", t)
    builder(b, packets(n)["t2"], {"b.txt": "beta-with-alpha\n"}, red=False)
    n = nxt(lead)
    ok(n["action"] == "done" and read(r, "b.txt") == "beta-with-alpha\n", "the fix integrates, applies and finishes the run", str(n))
    lead.close()
    b.close()


# 3b. Outside a spec the Lead builds the tasks, also where the Builders are installed.
# 0.3.1: the Reviewer is off by default (CHECKED, NOT REVIEWED), and `ship commit`.
def lead_and_commit():
    r = repo("nocheck")
    write(r, "other.txt", "the owner's own uncommitted edit\n")
    lead, it, t = lead_item(r, "standard")
    ok("Build them yourself, in this order:\n1. t1 Alpha\n2. t2 Beta" in t and not re.search("[Cc]rew|ship_wave|ship_next", t), "the plan is the Lead's to build", t)
    t, e = lead.call("ship_wave", item=it)
    ok(e and "unknown tool" in t, "ship_wave is gone", t)
    lead.call("ship_run", item=it, criterion="all", purpose="red")
    for f, c in (("a.txt", "alpha\n"), ("b.txt", "beta\n"), ("d.txt", "delta\n")):
        write(r, f, c)
    lead.call("ship_run", item=it, criterion="all")
    t, _ = lead.call("ship_finish", item=it, summary="two tasks", disclosures="none")
    ok(t.startswith("CHECKED, NOT REVIEWED") and not t.startswith("VERIFIED"), "review off ends CHECKED, NOT REVIEWED, never VERIFIED", t)
    ok("ship commit " + it in t, "the result tells the owner how to commit", t)
    head = git(r, "rev-parse", "HEAD")
    who = dict(env, GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
    rc = subprocess.run([BIN, "commit", it, "--dry-run"], capture_output=True, text=True, env=env, cwd=r)
    ok(rc.returncode == 0 and "a.txt" in rc.stdout and "other.txt" not in rc.stdout and git(r, "rev-parse", "HEAD") == head, "ship commit --dry-run lists the item's files and changes nothing", rc.stdout + rc.stderr)
    rc = subprocess.run([BIN, "commit", it, "--message", "Two tasks"], capture_output=True, text=True, env=who, cwd=r)
    shown = git(r, "show", "--name-only", "--format=%s", "HEAD")
    ok(rc.returncode == 0 and shown.startswith("Two tasks") and "a.txt" in shown and "other.txt" not in shown, "ship commit commits only the item's files", rc.stdout + rc.stderr + shown)
    ok(git(r, "diff", "--name-only").strip() == "" and "other.txt" in git(r, "status", "--porcelain"), "the owner's own edit is left alone")
    rc = subprocess.run([BIN, "commit", it], capture_output=True, text=True, env=who, cwd=r)
    ok(rc.returncode != 0 and "already committed" in rc.stderr, "a second ship commit is refused", rc.stdout + rc.stderr)
    # The Lead's own server has no commit tool.
    ok(not any("commit" in n for n in lead.tools), "the Lead has no commit tool")
    lead.close()


# 3c. 0.3.2: the builder brief goes to Builders and a solo Lead. 0.3.5: on by default
# (no "brief" in the charter); "brief": "off" turns it off.
BRIEF = "How to build (SHIP builder brief)"


def brief():
    for state in ("off", "on"):
        r, lead, it, n = crew("brief-" + state, **({"brief": "off"} if state == "off" else {}))
        ok(BRIEF not in str(n), f"brief {state}: the Lead of a crew doesn't get it", str(n))
        b = MCP(r, "--role", "builder")
        p, _ = b.call("ship_packet", packet=packets(n)["t1"])
        ok((BRIEF in p) == (state == "on"), f"brief {state}: the Builder packet {'carries' if state == 'on' else 'does not carry'} it", p[:300])
        lead.close()
        b.close()
        solo = repo("solo-" + state, role=False)
        if state == "off":
            write(solo, ".ship/charter.json", '{"schema":"ship.charter/1","brief":"off"}')
        lead = MCP(solo)
        t, _ = lead.call("ship_start", project=solo, request="one part", mode="build", risk="standard", reason="e2e")
        it = re.search(r"it_[0-9A-Z]{20}", t).group(0)
        ok(BRIEF not in t, f"brief {state}: the briefing never carries it", t)
        t, _ = lead.call("ship_record", item=it, kind="criteria", criteria=CRIT[:1])
        ok((t.count(BRIEF) == 1) == (state == "on"), f"brief {state}: a solo Lead {'gets' if state == 'on' else 'does not get'} it once", t)
        t, _ = lead.call("ship_record", item=it, kind="criteria", criteria=CRIT[1:])
        ok(BRIEF not in t, f"brief {state}: it isn't repeated", t)
        lead.close()


# 4. The owner's retry and solo, and a write outside the task.
def limits():
    r, lead, it, n = crew("limits")
    pk = packets(n)
    b = MCP(r, "--role", "builder")
    b.call("ship_packet", packet=pk["t1"])
    t, e = b.call("ship_write", packet=pk["t1"], path="b.txt", content="x")
    ok(e and "isn't in this task's files" in t, "a write outside the task is refused", t)
    t, e = b.call("ship_run", packet=pk["t1"], criterion="AC1", command="rm -rf .")
    ok(e, "a Builder can't run a free command", t)
    b.call("ship_write", packet=pk["t1"], path="a.txt", content="alpha, half\n")
    b.call("ship_packet", packet=pk["t2"])
    t, e = lead.call("ship_record", item=it, kind="decision", source="user_chat", ref="retry t2", text="try t2 again")
    ok(not e and "Granted one more attempt at t2. ship_next starts it." in t, "the owner grants a retry", t)
    n = nxt(lead)
    ok(set(packets(n)) == {"t2"} and packets(n)["t2"] != pk["t2"], "ship_next starts it", str(n))
    n = nxt(lead, solo="do the rest yourself")
    ok(n["action"] == "do" and "t1's files so far are in your checkout: a.txt" in n["say"] and read(r, "a.txt") == "alpha, half\n", "solo gives the part and t1's unreported file to the Lead", str(n))
    ok(not os.path.exists(os.path.join(r, ".ship", "wt")) and not glob.glob(os.path.join(env["SHIP_HOME"], "wt", "*", it)), "solo removes the worktrees")
    t, e = b.call("ship_write", packet=pk["t1"], path="a.txt", content="x")
    ok(e, "a Builder can't write after solo", t)
    write(r, "a.txt", "alpha\n")
    n = nxt(lead, done="t1")
    write(r, "b.txt", "beta\n")
    n = nxt(lead, done="t2")
    ok(n["action"] == "done", "the Lead finishes the run", str(n))
    lead.close()
    b.close()


# 5. connect --project installs and undoes the Builder role.
def connect():
    r = repo("connect", role=False)
    rc = subprocess.run([BIN, "connect", "antigravity"], capture_output=True, text=True, env=env)
    ok(rc.returncode == 0, "connect antigravity", rc.stdout + rc.stderr)
    rc = subprocess.run([BIN, "connect", "antigravity", "--project", r], capture_output=True, text=True, env=env)
    role = os.path.join(r, ".agents", "agents", "ship-builder.md")
    ok(rc.returncode == 0 and os.path.exists(role), "connect --project writes the Builder role", rc.stdout + rc.stderr)
    txt = read(r, ".agents/agents/ship-builder.md")
    m = re.search(r'command: "([^"]+)"', txt)
    ok(m and os.access(m.group(1), os.X_OK) and "- builder" in txt and "tools: [read_file]" in txt, "Builder role runs the pinned binary as role builder", txt)
    rc = subprocess.run([BIN, "connect", "antigravity", "--project", r, "--undo"], capture_output=True, text=True, env=env)
    ok(rc.returncode == 0 and not os.path.exists(role), "undo removes the Builder role", rc.stdout + rc.stderr)
    subprocess.run([BIN, "connect", "antigravity", "--undo"], capture_output=True, text=True, env=env)


for name, fn in (("happy path", happy), ("conflict", conflict), ("integration failure", integration), ("Lead builds, commit", lead_and_commit), ("builder brief", brief), ("limits", limits), ("connect", connect)):
    print(f"== {name}")
    timed(name, fn)

offers.done()
print("Timings: " + ", ".join(f"{n} {s:.1f}s" for n, s in timings))
if failed:
    print(f"{len(failed)} FAILED (workdir {W})")
    sys.exit(1)
shutil.rmtree(W, ignore_errors=True)
print("e2e-crew: all checks passed")
