#!/usr/bin/env python3
"""End-to-end check of an M3 crew with a built ship binary.

    scripts/e2e-crew.py BINARY          e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-crew.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repositories (shell checks, no toolchain).
The Lead, the Builders (one shared builder server, as in an App conversation) and the
Reviewer are scripted MCP clients over stdio doing what the agents would. Checks:
  1. two independent tasks merge, apply and finish VERIFIED after an independent review;
     an owner edit made during the wave survives;
  2. a conflict gets one automatic retry, a second raises an owner decision;
  3. an integration-only failure is caught and gets one fix attempt;
  4. solo fallback, the retry cap and a write outside the task;
  5. connect --project installs the Builder role pinned to the binary, and undo removes it.
Prints timings. Never touches the real HOME. Exit 0 when every check passes.
"""
import json, os, re, shutil, subprocess, sys, tempfile, time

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
        return "".join(c.get("text", "") for c in r["content"]), r.get("isError", False)

    def close(self):
        self.p.stdin.close()
        self.p.wait(15)


CRIT = [{"id": "AC1", "expect": "a.txt says alpha", "check": "./check.sh a.txt alpha", "expect_red": True},
        {"id": "AC2", "expect": "b.txt says beta", "check": "./check.sh b.txt beta", "expect_red": True}]
TASKS = [{"id": "t1", "title": "Alpha", "criteria": ["AC1"], "writes": ["a.txt", "c.txt"]},
         {"id": "t2", "title": "Beta", "criteria": ["AC2"], "writes": ["b.txt", "d.txt"]}]
INVOKE = re.compile(r'- (\w+): "SHIP task packet (tk_[0-9A-Z]{20}) for task')


def packets(text):
    return dict(INVOKE.findall(text))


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
    lead = MCP(r)
    t, _ = lead.call("ship_start", project=r, request="two parts", mode="build", risk=risk, reason="e2e")
    it = re.search(r"it_[0-9A-Z]{20}", t).group(0)
    t, _ = lead.call("ship_record", item=it, kind="criteria", criteria=crit, tasks=tasks)
    return lead, it, t


def timed(name, fn):
    t0 = time.time()
    fn()
    timings.append((name, time.time() - t0))


# 1. Two independent tasks, an owner edit during the wave, review, VERIFIED.
def happy():
    r = repo("happy")
    lead, it, t = lead_item(r, "standard")
    ok("Crew: available." in t and "ship_wave" in lead.tools, "plan qualifies; ship_wave is a Lead tool", t)
    t, _ = lead.call("ship_wave", item=it)
    pk = packets(t)
    ok(set(pk) == {"t1", "t2"}, "wave 1 starts two Builders", t)
    b = MCP(r, "--role", "builder")
    ok(b.tools == ["ship_packet", "ship_write", "ship_edit", "ship_run", "ship_report"], "builder server offers its five tools")
    t = builder(b, pk["t1"], {"a.txt": "alpha\n"})
    ok("Report accepted for t1" in t, "t1 reports", t)
    t, _ = lead.call("ship_wave", item=it)
    ok("still running" in t and "- t1: reported" in t, "an early ship_wave reports states", t)
    write(r, "README.md", "the owner's note\n")
    builder(b, pk["t2"], {"b.txt": "beta\n", "d.txt": "delta\n"})
    t, _ = lead.call("ship_wave", item=it)
    ok("Wave 1 integrated" in t and "Applied the crew's work" in t, "wave integrates and applies", t)
    ok(read(r, "a.txt") == "alpha\n" and read(r, "b.txt") == "beta\n" and read(r, "README.md") == "the owner's note\n", "checkout has the merged work and the owner's edit")
    ok(git(r, "diff", "--cached", "--name-only") == "", "nothing staged")
    lead.call("ship_run", item=it, criterion="all")
    t, _ = lead.call("ship_review_request", item=it)
    pkr = re.search(r"pk_[0-9A-Z]{20}", t).group(0)
    rv = MCP(r, "--role", "reviewer")
    p, _ = rv.call("ship_packet", packet=pkr)
    ok("## Tasks (built by separate Builders" in p and "[task t1]" in p, "review packet has Tasks and owners", p)
    t, e = rv.call("ship_report", packet=pkr, verdict="pass", summary="parts fit", findings=[], acceptance=[{"criterion": "AC1", "status": "met"}, {"criterion": "AC2", "status": "met"}])
    ok(not e, "Reviewer reports with acceptance", t)
    t, _ = lead.call("ship_finish", item=it, summary="two parts by a crew", disclosures="none")
    ok(t.startswith("VERIFIED"), "finish VERIFIED", t)
    rc = subprocess.run([BIN, "stats", it], capture_output=True, text=True, env=env, cwd=r)
    ok("Crew: 1 wave(s)" in rc.stdout and "Builder server calls:" in rc.stdout, "stats show the Crew block", rc.stdout)
    rc = subprocess.run([BIN, "clean", it], capture_output=True, text=True, env=env, cwd=r)
    ok(rc.returncode == 0 and git(r, "branch", "--list", "ship/*") == "", "ship clean removes the branches", rc.stdout + rc.stderr)
    for c in (lead, b, rv):
        c.close()


# 2. Conflict: one automatic retry, then an owner decision.
def conflict():
    r = repo("conflict")
    lead, it, _ = lead_item(r, "routine")
    pk = packets(lead.call("ship_wave", item=it)[0])
    b = MCP(r, "--role", "builder")
    builder(b, pk["t1"], {"a.txt": "alpha\n"})
    builder(b, pk["t2"], {"b.txt": "beta\n"})

    def seed(also_merge=False):
        wt = os.path.join(r, ".ship", "wt", it, "t2")
        write(wt, "a.txt", "zzz\n")
        git(wt, "commit", "-qam", "seed")
        if also_merge:
            m = os.path.join(r, ".ship", "wt", it, "_merge")
            write(m, "a.txt", "yyy\n")
            git(m, "commit", "-qam", "moved")

    seed()
    t, _ = lead.call("ship_wave", item=it)
    ok("t2 conflicted in a.txt: an automatic retry" in t, "a conflict retries the later task once", t)
    builder(b, packets(t)["t2"], {"b.txt": "beta\n"}, red=False)
    seed(also_merge=True)
    t, _ = lead.call("ship_wave", item=it)
    ok("Needs the user" in t and "retry-task" in t, "a second conflict raises an owner decision", t)
    ok(read(r, "a.txt") == "old\n", "conflicts never touch the checkout")
    lead.close()
    b.close()


# 3. An integration-only failure gets one fix attempt.
def integration():
    r = repo("integration", pair=True)
    crit = [CRIT[0], dict(CRIT[1], check="./pair.sh")]
    lead, it, _ = lead_item(r, "routine", crit=crit)
    pk = packets(lead.call("ship_wave", item=it)[0])
    b = MCP(r, "--role", "builder")
    builder(b, pk["t1"], {"a.txt": "alpha\n"})
    builder(b, pk["t2"], {"b.txt": "beta\n"})
    t, _ = lead.call("ship_wave", item=it)
    ok("checks fail on the merged code" in t and "t2 gets one fix attempt" in t, "integration catches a failure each part passes alone", t)
    builder(b, packets(t)["t2"], {"b.txt": "beta-with-alpha\n"}, red=False)
    t, _ = lead.call("ship_wave", item=it)
    ok("Applied the crew's work" in t and read(r, "b.txt") == "beta-with-alpha\n", "the fix integrates and applies", t)
    t, _ = lead.call("ship_finish", item=it, summary="x", disclosures="none")
    ok(t.startswith("VERIFIED"), "finish VERIFIED after the fix", t)
    lead.close()
    b.close()


# 3b. 0.3.1: the Reviewer is off by default (CHECKED, NOT REVIEWED), and `ship commit`.
def review_off_and_commit():
    r = repo("nocheck")
    write(r, "other.txt", "the owner's own uncommitted edit\n")
    lead, it, _ = lead_item(r, "standard")
    pk = packets(lead.call("ship_wave", item=it)[0])
    b = MCP(r, "--role", "builder")
    builder(b, pk["t1"], {"a.txt": "alpha\n"})
    builder(b, pk["t2"], {"b.txt": "beta\n", "d.txt": "delta\n"})
    t, _ = lead.call("ship_wave", item=it)
    ok("Applied the crew's work" in t, "crew work applies (review off)", t)
    t, _ = lead.call("ship_finish", item=it, summary="two parts by a crew", disclosures="none")
    ok(t.startswith("CHECKED, NOT REVIEWED") and not t.startswith("VERIFIED"), "review off ends CHECKED, NOT REVIEWED, never VERIFIED", t)
    ok("ship commit " + it in t, "the result tells the owner how to commit", t)
    head = git(r, "rev-parse", "HEAD")
    who = dict(env, GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
    rc = subprocess.run([BIN, "commit", it, "--dry-run"], capture_output=True, text=True, env=env, cwd=r)
    ok(rc.returncode == 0 and "a.txt" in rc.stdout and "other.txt" not in rc.stdout and git(r, "rev-parse", "HEAD") == head, "ship commit --dry-run lists the item's files and changes nothing", rc.stdout + rc.stderr)
    rc = subprocess.run([BIN, "commit", it, "--message", "Two parts by a crew"], capture_output=True, text=True, env=who, cwd=r)
    shown = git(r, "show", "--name-only", "--format=%s", "HEAD")
    ok(rc.returncode == 0 and shown.startswith("Two parts by a crew") and "a.txt" in shown and "other.txt" not in shown, "ship commit commits only the item's files", rc.stdout + rc.stderr + shown)
    ok(git(r, "diff", "--name-only").strip() == "" and "other.txt" in git(r, "status", "--porcelain"), "the owner's own edit is left alone")
    rc = subprocess.run([BIN, "commit", it], capture_output=True, text=True, env=who, cwd=r)
    ok(rc.returncode != 0 and "already committed" in rc.stderr, "a second ship commit is refused", rc.stdout + rc.stderr)
    # The Lead's own server has no commit tool.
    ok(not any("commit" in n for n in lead.tools), "the Lead has no commit tool")
    lead.close()
    b.close()


# 3c. 0.3.2: the builder brief goes to Builders and a solo Lead. 0.3.5: on by default
# (no "brief" in the charter); "brief": "off" turns it off.
BRIEF = "How to build (SHIP builder brief)"


def brief():
    for state in ("off", "on"):
        r = repo("brief-" + state)
        if state == "off":
            write(r, ".ship/charter.json", '{"schema":"ship.charter/1","brief":"off"}')
        lead, it, t = lead_item(r, "standard")
        ok(BRIEF not in t, f"brief {state}: the Lead of a crew doesn't get it in the plan result", t)
        t, _ = lead.call("ship_wave", item=it)
        pk = packets(t)
        b = MCP(r, "--role", "builder")
        p, _ = b.call("ship_packet", packet=pk["t1"])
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


# 4. Solo fallback, the retry cap and a write outside the task.
def limits():
    r = repo("limits")
    lead, it, _ = lead_item(r, "routine")
    pk = packets(lead.call("ship_wave", item=it)[0])
    b = MCP(r, "--role", "builder")
    b.call("ship_packet", packet=pk["t1"])
    t, e = b.call("ship_write", packet=pk["t1"], path="b.txt", content="x")
    ok(e and "isn't in this task's files" in t, "a write outside the task is refused", t)
    t, e = b.call("ship_run", packet=pk["t1"], criterion="AC1", command="rm -rf .")
    ok(e, "a Builder can't run a free command", t)
    t, _ = lead.call("ship_wave", item=it, retry="t2")
    ok("Retry of t2 started" in t, "first retry allowed", t)
    t, e = lead.call("ship_wave", item=it, retry="t2")
    ok(e and "retry-task t2" in t, "second retry needs the owner", t)
    t, _ = lead.call("ship_wave", item=it, solo=True, reason="e2e")
    ok("The crew stopped (e2e)" in t and not os.path.exists(os.path.join(r, ".ship", "wt")), "solo stops the crew and removes worktrees", t)
    t, e = b.call("ship_write", packet=pk["t1"], path="a.txt", content="x")
    ok(e, "a Builder can't write after solo", t)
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


for name, fn in (("happy path", happy), ("conflict", conflict), ("integration failure", integration), ("review off and commit", review_off_and_commit), ("builder brief", brief), ("limits", limits), ("connect", connect)):
    print(f"== {name}")
    timed(name, fn)

print("Timings: " + ", ".join(f"{n} {s:.1f}s" for n, s in timings))
if failed:
    print(f"{len(failed)} FAILED (workdir {W})")
    sys.exit(1)
shutil.rmtree(W, ignore_errors=True)
print("e2e-crew: all checks passed")
