#!/usr/bin/env python3
"""End-to-end check of the 0.3.6 Conductor (ship_next) with a built ship binary.

    scripts/e2e-next.py BINARY       e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-next.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repository (shell checks, no toolchain). A scripted
Lead only calls ship_next; a scripted Builder does what the agent would.
A 3-part fixture spec:
  P1  one setup command and one task with a pre command (its file reaches the checkout);
  P2  two tasks, four files, with one seeded failing check: SHIP hands out exactly one fix;
  P3  a coupled part (T2 depends on T1): still one Builder and one file.
Checks: ship_next is idempotent, each part is one commit on ship/spec, HEAD, the index and the
owner's edits are untouched, the final report says SPEC VERIFIED, and a call after done commits
nothing more. Exit 0 when every check passes.
"""
import json, os, re, shutil, subprocess, sys, tempfile

if len(sys.argv) != 2:
    sys.exit(__doc__)
BIN = os.path.abspath(sys.argv[1])
W = tempfile.mkdtemp(prefix="ship-e2e-next.")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome",
           GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
os.makedirs(env["HOME"])
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + str(detail)[:1500].replace("\n", "\n     "))


sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from e2e_builder import builds, work_file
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
# pair.sh: c.txt says gamma, and once b.txt exists it must say gamma-after-beta.
PAIR = """#!/bin/sh
if grep -q gamma c.txt 2>/dev/null && { [ ! -f b.txt ] || grep -q gamma-after-beta c.txt; }; then
  printf 'ok 1 - pair\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi
printf 'not ok 1 - pair\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1
"""
SPEC = """# Words

Small text files built in three parts.

## Conventions

Each file holds lowercase words, one per line.

## Alpha

File a.txt holds the first word. The environment file env.txt is made by setup.

Acceptance: a.txt contains the word alpha.

## Split

Files b.txt and c.txt hold the next two words.

Acceptance: b.txt contains the word beta.
Acceptance: c.txt contains the word gamma and follows b.txt.

## Chain

File d.txt first, then e.txt built on it.

Acceptance: d.txt contains the word delta.
Acceptance: e.txt contains the word epsilon.
"""
DESIGN = """# Design

## Stack
Shell scripts and plain text files; ./check.sh FILE WORD is the test command.

## Data model
Each file holds lowercase words, one per line.
"""
CONSTRAINTS = ["Plain text files in the repo root", "Test command: ./check.sh FILE WORD"]


def ac(i, f, w, covers):
    return {"id": f"AC{i}", "expect": f"{f} has {w}", "check": f"./check.sh {f} {w}", "covers": [covers]}


PARTS = [
    {"id": "P1", "title": "Alpha", "goal": "a.txt holds alpha", "sections": ["S3"], "accept": ["a.txt contains the word alpha"],
     "setup": [{"command": "echo ready > env.txt"}],
     "tasks": [{"id": "T1", "title": "Alpha file", "writes": ["a.txt"], "pre": [{"command": "echo base > pre.txt"}],
                "criteria": [ac(1, "a.txt", "alpha", 1)], "design": ["Data model"]}]},
    {"id": "P2", "title": "Split", "goal": "b and c hold their words", "sections": ["S4"], "depends_on": ["P1"],
     "accept": ["b.txt contains the word beta", "c.txt contains the word gamma and follows b.txt"],
     "tasks": [
         {"id": "T1", "title": "Beta file", "writes": ["b.txt", "b2.txt"], "criteria": [ac(1, "b.txt", "beta", 1)]},
         {"id": "T2", "title": "Gamma file", "writes": ["c.txt", "c2.txt"],
          "criteria": [{"id": "AC2", "expect": "c.txt has gamma and follows b.txt", "check": "./pair.sh", "covers": [2]}]}]},
    {"id": "P3", "title": "Chain", "goal": "d then e", "sections": ["S5"], "depends_on": ["P2"],
     "accept": ["d.txt contains the word delta", "e.txt contains the word epsilon"],
     "tasks": [
         {"id": "T1", "title": "Delta file", "writes": ["d.txt"], "criteria": [ac(1, "d.txt", "delta", 1)]},
         {"id": "T2", "title": "Epsilon file", "writes": ["e.txt"], "depends_on": ["T1"], "criteria": [ac(2, "e.txt", "epsilon", 2)]}]},
]


def mkrepo(name):
    r = os.path.join(W, name)
    os.makedirs(r)
    write(r, "check.sh", CHECK, 0o755)
    write(r, "pair.sh", PAIR, 0o755)
    write(r, "docs/spec.md", SPEC)
    write(r, "README.md", "readme\n")
    write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    write(r, ".ship/charter.json", '{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"}}')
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


def cli(r, *a, **kw):
    p = subprocess.run([BIN, *a], capture_output=True, text=True, env=kw.get("env", env), cwd=r)
    offers.see(p.stdout + p.stderr, r)
    return p.returncode, p.stdout + p.stderr


def item_of(t):
    m = re.search(r"it_[0-9A-Z]{20}", t)
    return m.group(0) if m else ""


SPECPATH = "docs/spec.md"


def nxt(lead, r, **kw):
    t, e = lead.call("ship_next", project=r, spec=SPECPATH, **kw)
    if "Open a new conversation" in t:  # the one stop after the yes; e2e-fresh.py checks it
        return nxt(lead, r, **kw)
    try:
        return json.loads(t), e
    except ValueError:
        return {"action": "?", "raw": t}, True


r = mkrepo("repo")
write(r, "README.md", "readme\nowner edit\n")  # an unrelated, uncommitted owner edit
head0 = git(r, "rev-parse", "HEAD").strip()
lead = MCP(r)

# ---------------------------------------------------------------- planning
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
intake = item_of(t)
lead.call("ship_record", item=intake, kind="plan", parts=PARTS, constraints=CONSTRAINTS)
lead.call("ship_record", item=intake, kind="design", text=DESIGN)
lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes, build it")
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(t.startswith("SPEC PLANNED") and "ship_next" in t, "the spec is planned and points at ship_next", t)

# ---------------------------------------------------------------- P1: setup, pre, one Builder
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and len(n["invoke"]) == 1 and n["invoke"][0]["agent"] == "ship-builder" and n["step"].startswith("P1"), "ship_next starts P1: one Builder", n)
ok(os.path.exists(os.path.join(r, "env.txt")) and os.path.exists(os.path.join(r, "pre.txt")), "the part's setup command and the task's pre command ran before the Builder started")
w, _ = nxt(lead, r, wait_s=1)
ok(w.get("action") == "wait" and not w.get("invoke"), "the same call again waits and starts nothing", w)
builds(r, n["invoke"][0], {"a.txt": "alpha\n"})
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and n["step"].startswith("P2") and "committed to ship/spec" in n.get("say", ""), "P1 is finished and committed by the engine; P2 is handed out", n)
work = work_file(r, n["invoke"][0]) if n.get("invoke") else ""
ok(len(n.get("invoke", [])) == 1 and all(f in work for f in ("b.txt", "b2.txt", "c.txt", "c2.txt")), "one Builder gets both tasks of P2 in one file", work)

# ---------------------------------------------------------------- P2: a seeded failure, one fix
builds(r, n["invoke"][0], {"b.txt": "beta\n", "b2.txt": "beta two\n", "c.txt": "gamma\n", "c2.txt": "gamma two\n"})
n, e = nxt(lead, r)
fix = work_file(r, n["invoke"][0]) if n.get("invoke") else ""
ok(n.get("action") == "invoke" and n["step"] == "P2 fix" and "./pair.sh" in fix, "the pair check fails: one fix, which names it", n)
w, _ = nxt(lead, r, wait_s=1)
ok(w.get("action") == "wait" and not w.get("invoke"), "the fix is out: ship_next waits", w)
builds(r, n["invoke"][0], {"c.txt": "gamma-after-beta\n"})
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and n["step"].startswith("P3") and len(n["invoke"]) == 1, "after the fix P2 is committed and P3 starts", n)

# ---------------------------------------------------------------- P3: tasks that depend on each other
work = work_file(r, n["invoke"][0])
ok(0 < work.find("Delta file") < work.find("Epsilon file"), "its one file has T1 before T2, which needs it", work)
builds(r, n["invoke"][0], {"d.txt": "delta\n", "e.txt": "epsilon\n"})
n, e = nxt(lead, r)
ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), "the last call ends with SPEC VERIFIED", n)
ok("ship commit --spec docs/spec.md" in n.get("report", "") and "git merge" not in n.get("report", ""), "the report gives the ship commit --spec command for ship/spec", n)

# ---------------------------------------------------------------- commits and the owner's checkout
log = git(r, "rev-list", "--reverse", f"{head0}..ship/spec").split()
ok(len(log) == 3, "ship/spec has 3 commits, one per part", str(log))
ok(git(r, "rev-parse", "HEAD").strip() == head0, "HEAD did not move")
st = git(r, "status", "--porcelain")
ok(" M README.md" in st and open(os.path.join(r, "README.md")).read() == "readme\nowner edit\n", "the owner's uncommitted edit is untouched", st)
CHECKS = [[("a.txt", "alpha")], [("b.txt", "beta"), ("c.txt", "gamma-after-beta")], [("d.txt", "delta"), ("e.txt", "epsilon")]]
tmp = os.path.join(W, "wt")
for k, sha in enumerate(log):
    if os.path.exists(tmp):
        shutil.rmtree(tmp)
    git(r, "worktree", "add", "--detach", tmp, sha)
    bad = [f"{f}:{w_}" for grp in CHECKS[:k + 1] for f, w_ in grp
           if subprocess.run(["./check.sh", f, w_], cwd=tmp, capture_output=True).returncode != 0]
    ok(not bad, f"commit {k + 1} (part P{k + 1}) builds: the checks of parts up to P{k + 1} pass in its tree", str(bad))
    git(r, "worktree", "remove", "--force", tmp)
n2, e = nxt(lead, r)
ok(n2.get("action") == "done" and git(r, "rev-list", "--count", f"{head0}..ship/spec").strip() == "3", "a call after done commits nothing more", n2)
c, o = cli(r, "stats", "--spec", SPECPATH)
ok(c == 0 and all(x in o for x in ("P1", "P2", "P3")), "ship stats --spec prints all three parts", o)
lead.close()

offers.done()
print(f"{len(failed)} failed" if failed else "all checks passed")
if not failed:
    shutil.rmtree(W, ignore_errors=True)
else:
    print("workdir", W)
sys.exit(1 if failed else 0)
