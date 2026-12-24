#!/usr/bin/env python3
"""End-to-end check of a 0.3.9 npm-shaped spec run with a built ship binary.

    scripts/e2e-npm.py BINARY       e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-npm.py bin/ship

A scripted Lead only calls ship_next; scripted Builders (MCP --role builder) do what the agents would.
The fixture is an npm-shaped project with plain-shell package.json scripts (no packages are
installed; a tiny npm shim is used when npm is missing) and 3 parts:
  P1  src/a.js and public/a.txt, copied from an untracked, spec-named assets/raw/ folder;
  P2  src/b.js and public/b.txt, same;  P3  src/c.js and public/c.txt: now build and test can pass.
The plan's done checks are `npm run build` and `npm test`. Checks: the run goes start to finish
through ship_next with no lead_takeover; 3 commits on ship/spec; Builders read the asset through
their worktree and can't write it, and it stays out of the commits; criteria that are not tests
need no Builder RED; build and test are advisory until they first pass, then gate; while a crew
is out the main checkout shows no worktree files. Exit 0 when every check passes.
"""
import glob, json, os, re, shutil, subprocess, sys, tempfile

HAVE_NODE = shutil.which("node") is not None
if len(sys.argv) != 2:
    sys.exit(__doc__)
BIN = os.path.abspath(sys.argv[1])
W = tempfile.mkdtemp(prefix="ship-e2e-npm.")
SHIMS = os.path.join(W, "bin")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome",
           GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
os.makedirs(env["HOME"])
failed = []

# A minimal npm for machines without one: `npm run X`, `npm test`, `npm run X --silent`.
NPM_SHIM = """#!/usr/bin/env python3
import json, subprocess, sys
a = [x for x in sys.argv[1:] if not x.startswith("-")]
name = a[1] if a and a[0] in ("run", "run-script") and len(a) > 1 else (a[0] if a and a[0] in ("test", "t") else None)
name = "test" if name == "t" else name
try:
    cmd = json.load(open("package.json"))["scripts"][name]
except Exception:
    sys.stderr.write("npm error Missing script: %s\\n" % name); sys.exit(1)
sys.exit(subprocess.call(["sh", "-c", cmd]))
"""
if shutil.which("npm") is None:
    os.makedirs(SHIMS)
    with open(os.path.join(SHIMS, "npm"), "w") as f:
        f.write(NPM_SHIM)
    os.chmod(os.path.join(SHIMS, "npm"), 0o755)
    env["PATH"] = SHIMS + os.pathsep + env["PATH"]


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + str(detail)[:1500].replace("\n", "\n     "))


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


WORDS = ["alpha", "beta", "gamma"]
RAW = "assets/raw/words.dat"
RAWDATA = "".join(f"raw-{w}\n" for w in WORDS)
PKG = json.dumps({"name": "words", "version": "1.0.0", "private": True,
                  "scripts": {"build": "sh scripts/build.sh", "test": "sh scripts/test.sh"}}, indent=2) + "\n"
BUILD = """#!/bin/sh
# the build needs all three modules
for f in a b c; do [ -f src/$f.js ] || { echo "build: src/$f.js is missing"; exit 1; }; done
echo "build ok"
"""
TEST = """#!/bin/sh
# the tests need every public file to carry its raw word, and any broken marker fails
for f in a b c; do
  [ -f public/$f.txt ] || { echo "test: public/$f.txt is missing"; exit 1; }
  grep -q '^raw-' public/$f.txt || { echo "test: public/$f.txt has no raw word"; exit 1; }
done
if grep -rq BROKEN src public 2>/dev/null; then echo "test: broken marker"; exit 1; fi
echo "tests ok"
"""
SPEC = """# Words site

A small npm project built in three parts. The raw words live in assets/raw/words.dat, a local
folder that git doesn't track. Each module's public file copies one line of it.

## Alpha

Module src/a.js and public/a.txt hold the first word, line 1 of assets/raw/words.dat.

Acceptance: public/a.txt exists and holds the raw word of line 1.

## Beta

Module src/b.js and public/b.txt hold line 2 of assets/raw/words.dat.

Acceptance: public/b.txt holds the raw word of line 2.

## Gamma

Module src/c.js and public/c.txt hold line 3 of assets/raw/words.dat. After this part the build and
the tests pass.

Acceptance: public/c.txt holds the raw word of line 3.
"""
DESIGN = """# Design

## Stack
npm scripts written in plain shell: npm run build, npm test. No packages.

## Data model
public/X.txt holds a line of assets/raw/words.dat; src/X.js exports the word.
"""
CONSTRAINTS = ["npm scripts in plain shell, no packages", "Read assets/raw/words.dat, never write it"]


def has(f, text):
    if HAVE_NODE:
        return f"node -e \"process.exit(require('fs').readFileSync('{f}','utf8').includes('{text}')?0:1)\""
    return f"grep -q {text} {f}"


def part(i):
    w, f = WORDS[i], "abc"[i]
    return {"id": f"P{i + 1}", "title": w.capitalize(), "goal": f"public/{f}.txt holds raw-{w}", "sections": [f"S{i + 2}"],
            "accept": [f"public/{f}.txt exists and holds the raw word of line {i + 1}" if i == 0 else f"public/{f}.txt holds the raw word of line {i + 1}"],
            **({"depends_on": [f"P{i}"]} if i else {}),
            "tasks": [{"id": "T1", "title": f"{w} module", "writes": [f"src/{f}.js", f"public/{f}.txt"],
                       "criteria": [{"id": "AC1", "expect": f"public/{f}.txt exists", "check": f"test -f public/{f}.txt", "covers": [1]},
                                    {"id": "AC2", "expect": f"public/{f}.txt holds raw-{w}", "check": has(f"public/{f}.txt", f"raw-{w}"), "covers": [1]}]}]}


PARTS = [part(i) for i in range(3)]
DONE = [{"name": "build", "command": "npm run build"}, {"name": "test", "command": "npm test"}]


def mkrepo(name):
    r = os.path.join(W, name)
    os.makedirs(r)
    write(r, "package.json", PKG)
    write(r, "scripts/build.sh", BUILD)
    write(r, "scripts/test.sh", TEST)
    write(r, "docs/spec.md", SPEC)
    write(r, "README.md", "readme\n")
    write(r, ".agents/agents/ship-builder.md", "name: ship-builder\n")
    write(r, ".ship/charter.json", '{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"}}')
    git(r, "init", "-q")
    git(r, "add", "-A")
    git(r, "commit", "-qm", "init")
    write(r, RAW, RAWDATA)  # untracked after the commit: git doesn't hold it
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


TK = re.compile(r"tk_[0-9A-Z]{20}")
SPECPATH = "docs/spec.md"


def nxt(lead, r, **kw):
    t, e = lead.call("ship_next", project=r, spec=SPECPATH, **kw)
    try:
        return json.loads(t), e
    except ValueError:
        return {"action": "?", "raw": t}, True


def build(b, inv, files, red=True):
    """A scripted Builder: packet, RED, write, GREEN, report."""
    pk = TK.search(inv["message"]).group(0)
    b.call("ship_packet", packet=pk)
    if red:
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
    for p, c in files.items():
        b.call("ship_write", packet=pk, path=p, content=c)
    g, _ = b.call("ship_run", packet=pk, criterion="all")
    rep, _ = b.call("ship_report", packet=pk, summary="done")
    return g, rep




def cli(r, *a, **kw):
    p = subprocess.run([BIN, *a], capture_output=True, text=True, env=kw.get("env", env), cwd=r)
    offers.see(p.stdout + p.stderr, r)
    return p.returncode, p.stdout + p.stderr


def item_of(t):
    m = re.search(r"it_[0-9A-Z]{20}", t)
    return m.group(0) if m else ""


TK = re.compile(r"tk_[0-9A-Z]{20}")
SPECPATH = "docs/spec.md"


def nxt(lead, r, **kw):
    t, e = lead.call("ship_next", project=r, spec=SPECPATH, **kw)
    try:
        return json.loads(t), e
    except ValueError:
        return {"action": "?", "raw": t}, True


def mainscan(r):
    """Every untracked path and every file of the main checkout, outside .git."""
    un = git(r, "ls-files", "--others").split("\n")
    allf = subprocess.run(["find", ".", "-path", "./.git", "-prune", "-o", "-type", "f", "-print"], cwd=r, capture_output=True, text=True).stdout.split("\n")
    return [x for x in un + allf if x]


def wtpath(task="T1"):
    hits = sorted(glob.glob(os.path.join(env["SHIP_HOME"], "wt", "*", "*", task)), key=os.path.getmtime)
    return hits[-1] if hits else ""


def build(b, inv, i, red=False):
    """A scripted Builder: reads the asset through its worktree, copies its line, reports."""
    pk = TK.search(inv["message"]).group(0)
    b.call("ship_packet", packet=pk)
    wt = wtpath()
    seen = os.path.join(wt, RAW)
    line = open(seen).read().split("\n")[i] if os.path.exists(seen) else "MISSING"
    f = "abc"[i]
    ok(line == f"raw-{WORDS[i]}", f"the P{i + 1} Builder reads the asset line through its worktree", line)
    if i == 0:
        t, e = b.call("ship_write", packet=pk, path=RAW, content="changed\n")
        ok(e, "a write into assets/raw/ is refused", t)
    if red:
        b.call("ship_run", packet=pk, criterion="all", purpose="red")
    b.call("ship_write", packet=pk, path=f"public/{f}.txt", content=line + "\n")
    b.call("ship_write", packet=pk, path=f"src/{f}.js", content=f"module.exports = '{WORDS[i]}'\n")
    g, _ = b.call("ship_run", packet=pk, criterion="all")
    rep, e = b.call("ship_report", packet=pk, summary="done")
    if os.environ.get("E2E_DEBUG"):
        print("     builder run:", g[:600], "\n     report:", rep[:400])
    return g, rep


r = mkrepo("repo")
head0 = git(r, "rev-parse", "HEAD").strip()
lead = MCP(r)
b = MCP(r, "--role", "builder")

# ---------------------------------------------------------------- planning
t, e = lead.call("ship_start", project=r, spec=SPECPATH)
intake = item_of(t)
t, e = lead.call("ship_record", item=intake, kind="plan", parts=PARTS, constraints=CONSTRAINTS, done_checks=DONE)
lead.call("ship_record", item=intake, kind="design", text=DESIGN)
lead.call("ship_record", item=intake, kind="decision", source="user_chat", text="yes, build it")
t, e = lead.call("ship_finish", item=intake, summary="planned")
ok(t.startswith("SPEC PLANNED") and "ship_next" in t, "the spec is planned and points at ship_next", t)
ok("assets/raw" in t, "intake names the untracked assets folder the spec mentions", t)
ok("solo" not in t.lower(), "no text offers solo", t)

# ---------------------------------------------------------------- P1
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and len(n["invoke"]) == 1 and n["step"].startswith("P1"), "ship_next starts P1: one Builder invocation", n)
wt = wtpath()
ok(bool(wt) and not wt.startswith(r + os.sep), "the Builder's worktree is outside the repository", wt)
ok(os.path.isfile(os.path.join(wt, RAW)), "the asset is visible in the worktree")
scan = mainscan(r)
ok(all("/wt/" not in x and ".ship/wt" not in x for x in scan) and scan.count("./" + RAW) == 1 and "assets/raw/words.dat" in git(r, "ls-files", "--others"),
   "while the crew is out the main checkout shows no worktree files", "\n".join(scan))
ok(not any(x.endswith("a.txt") for x in scan), "the Builder's unreported work is not in the main checkout", "\n".join(scan))
build(b, n["invoke"][0], 0)
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and n["step"].startswith("P2") and "committed to ship/spec" in n.get("say", ""), "P1 is finished and committed by the engine; P2 is handed out", n)
ok("advisory" in n.get("say", "") and "npm run build" in n.get("say", ""), "P1 finished with the failing build advisory, not a refusal", n.get("say"))
ok("raw-alpha" in open(os.path.join(r, "public/a.txt")).read(), "P1's file reached the checkout")

# ---------------------------------------------------------------- P2
scan = mainscan(r)
ok(all("/wt/" not in x for x in scan), "P2's crew is out: still no worktree files in the checkout", "\n".join(scan))
build(b, n["invoke"][0], 1)
n, e = nxt(lead, r)
ok(n.get("action") == "invoke" and n["step"].startswith("P3") and "committed to ship/spec" in n.get("say", ""), "P2 is finished and committed; P3 is handed out", n)
ok("advisory" in n.get("say", ""), "P2 finished with build and test still advisory", n.get("say"))

# ---------------------------------------------------------------- P3: build and test pass, the end
build(b, n["invoke"][0], 2)
n, e = nxt(lead, r)
ok(n.get("action") == "done" and "SPEC VERIFIED" in n.get("report", ""), "the last call ends with SPEC VERIFIED", n)
ok("advisory" not in n.get("report", "") or "passes" in n.get("report", ""), "the final report carries no failing advisory", n.get("report", "")[-600:])
b.close()
for cmd in (["npm", "run", "build"], ["npm", "test"]):
    p = subprocess.run(cmd, cwd=r, capture_output=True, text=True, env=env)
    ok(p.returncode == 0, "`" + " ".join(cmd) + "` passes in the main checkout at the end", p.stdout + p.stderr)

# ---------------------------------------------------------------- commits
log = git(r, "rev-list", "--reverse", f"{head0}..ship/spec").split()
ok(len(log) == 3, "ship/spec has 3 commits, one per part", str(log))
ok(git(r, "rev-parse", "HEAD").strip() == head0, "HEAD did not move")
ok(all(RAW not in git(r, "show", "--name-only", "--format=", s) and "assets/" not in git(r, "show", "--name-only", "--format=", s) for s in log),
   "no part commit holds the asset folder")
ok(subprocess.run(["git", "cat-file", "-e", f"ship/spec:{RAW}"], cwd=r, capture_output=True).returncode != 0, "ship/spec's tree has no assets/raw")
want = [["public/a.txt", "src/a.js"], ["public/b.txt", "src/b.js"], ["public/c.txt", "src/c.js"]]
for k, sha in enumerate(log):
    files = sorted(x for x in git(r, "show", "--name-only", "--format=", sha).split("\n") if x)
    ok(files == want[k], f"commit {k + 1} holds exactly part P{k + 1}'s files", str(files))
ok(not any(x.startswith("wt/") or "/wt/" in x for x in git(r, "ls-tree", "-r", "--name-only", "ship/spec").split("\n")), "no worktree path in ship/spec's tree")
n2, e = nxt(lead, r)
ok(n2.get("action") == "done" and git(r, "rev-list", "--count", f"{head0}..ship/spec").strip() == "3", "a call after done commits nothing more", n2)

# ---------------------------------------------------------------- no takeover, stats
logs = ""
for p in glob.glob(os.path.join(env["SHIP_HOME"], "**", "*.jsonl"), recursive=True):
    logs += open(p, errors="replace").read()
ok("lead_takeover" not in logs, "no lead_takeover event in any log")
c, o = cli(r, "stats", "--spec", SPECPATH)
ok(c == 0 and all(x in o for x in ("P1", "P2", "P3")) and "takeovers 0" in o and "done check build: first passed in P3" in o and "done check test: first passed in P3" in o, "ship stats --spec prints three parts, takeovers 0 and where build and test first passed", o)
ok(not glob.glob(os.path.join(env["SHIP_HOME"], "wt", "*", "*", "*")), "no worktree is left in the SHIP store")
ok(not os.path.exists(os.path.join(r, ".ship", "wt")), "no .ship/wt folder in the repo")
lead.close()

offers.done()
print(f"{len(failed)} failed" if failed else "all checks passed")
if not failed:
    shutil.rmtree(W, ignore_errors=True)
else:
    print("workdir", W)
sys.exit(1 if failed else 0)
