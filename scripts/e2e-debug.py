#!/usr/bin/env python3
"""End-to-end check of the 0.3.8 debug trace with a built ship binary.

    scripts/e2e-debug.py BINARY       e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-debug.py bin/ship

Uses a throwaway SHIP_HOME, HOME and fixture repository. Fault fixtures, each through the real
binary:
  - kill the server mid-call: `ship mcp` is killed with SIGKILL while a command runs; a second
    server starts later. `ship diagnose` reports the killed server (rule 2) and the process group
    still alive (rule 3); the timeline marks the run.
  - SHIP_TRACE=off: a session writes no trace at all.
  - the trace lines carry the ids (item, server pid, version) and never the file contents.
Exit 0 when every check passes.
"""
import json, os, signal, subprocess, sys, tempfile, time

if len(sys.argv) != 2:
    sys.exit(__doc__)
BIN = os.path.abspath(sys.argv[1])
W = tempfile.mkdtemp(prefix="ship-e2e-debug.")
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome",
           GIT_AUTHOR_NAME="t", GIT_AUTHOR_EMAIL="t@t", GIT_COMMITTER_NAME="t", GIT_COMMITTER_EMAIL="t@t")
env.pop("SHIP_TRACE", None)
os.makedirs(env["HOME"])
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + str(detail)[:2000].replace("\n", "\n     "))


sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from e2e_offers import Offers  # every suggested `ship decide` must work as written (0.3.10)

offers = Offers(BIN, env, ok)


def repo(name):
    r = os.path.join(W, name)
    os.makedirs(r)
    for c in (["git", "init", "-q"], ["git", "config", "user.email", "t@t"], ["git", "config", "user.name", "t"]):
        subprocess.run(c, cwd=r, check=True)
    with open(os.path.join(r, "a.txt"), "w") as f:
        f.write("SECRET-FILE-CONTENT-123\n")
    subprocess.run(["git", "add", "-A"], cwd=r, check=True)
    subprocess.run(["git", "commit", "-qm", "init"], cwd=r, check=True)
    return r


class Server:
    def __init__(self, e=env, role="lead"):
        self.env = e
        args = [BIN, "mcp"] + (["--role", role] if role != "lead" else [])
        self.p = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=e, text=True, bufsize=1)
        self.id = 0

    def call(self, method, params):
        self.id += 1
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.id, "method": method, "params": params}) + "\n")
        self.p.stdin.flush()
        while True:
            line = self.p.stdout.readline()
            if not line:
                raise RuntimeError("server closed")
            m = json.loads(line)
            if m.get("id") == self.id:
                return m

    def tool(self, name, args):
        t = self.call("tools/call", {"name": name, "arguments": args})["result"]["content"][0]["text"]
        if self.env is env:
            offers.see(t, W)
        return t

    def close(self):
        self.p.stdin.close()
        self.p.wait(timeout=15)


def ship(*args, e=env):
    p = subprocess.run([BIN, *args], env=e, capture_output=True, text=True, timeout=60)
    if e is env:
        offers.see(p.stdout + p.stderr, W)
    return p


def traces(home):
    out = []
    for d, _, fs in os.walk(home):
        for f in fs:
            if f == "trace.jsonl":
                with open(os.path.join(d, f)) as fh:
                    out += [json.loads(l) for l in fh if l.strip()]
    return out


# ---- kill the server mid-call ----
r = repo("killed")
s1 = Server()
s1.call("initialize", {})
s1.call("tools/list", {})
start = s1.tool("ship_start", {"project": r, "request": "debug fixture", "mode": "build", "risk": "routine", "reason": "e2e"})
import re
item = re.search(r"it_[0-9A-Z]{20}", start).group(0)
s1.tool("ship_status", {"item": item})
out = s1.tool("ship_run", {"item": item, "command": "sleep 600", "purpose": "explore", "wait_s": 1})
ok("Still running" in out, "a long command is still running", out)
s1.p.kill()  # the host kills the server (no SIGTERM, no exit line)
s1.p.wait()
time.sleep(1.2)
s2 = Server()
s2.call("initialize", {})
s2.close()

lines = traces(env["SHIP_HOME"])
calls = [l for l in lines if l.get("kind") == "call" and l.get("gen_ai.tool.name")]
ok(any(l.get("item") == item and l.get("server.pid") == s1.p.pid and l.get("ship.version") for l in calls),
   "call lines carry the item, the server pid and the version", calls[:3])
ok(not any("SECRET-FILE-CONTENT-123" in json.dumps(l) for l in lines), "no file contents in the trace")
starts = [l for l in lines if l.get("kind") == "server" and l.get("event") == "start"]
exits = [l for l in lines if l.get("kind") == "server" and l.get("event") == "exit"]
ok(len(starts) == 2 and len(exits) == 1 and exits[0]["server.pid"] == s2.p.pid, "two server starts, one exit (the killed one has none)", starts + exits)
ok(any(l.get("kind") == "run" and l.get("event") == "start" and l.get("pgid") for l in lines), "the run start line has its process group")

d = ship("diagnose", "--last", "--project", r, "--json")
ok(d.returncode == 0, "ship diagnose --last --json runs", d.stderr)
try:
    found = json.loads(d.stdout) or []
except ValueError:
    found = []
rules = {f.get("rule") for f in found}
ok(2 in rules, "diagnose: the killed server (rule 2)", d.stdout)
ok(3 in rules, "diagnose: the run's process group is still alive (rule 3)", d.stdout)
txt = ship("diagnose", "--last", "--project", r)
ok(txt.returncode == 0 and "#2" in txt.stdout and "Next" in txt.stdout, "diagnose text names the finding and a next step", txt.stdout)
tl = ship("timeline", "--last", "--project", r)
ok(tl.returncode == 0 and "sleep 600" in tl.stdout and "⚠" in tl.stdout, "the timeline shows the run and marks an anomaly", tl.stdout[-1500:])
html = os.path.join(W, "t.html")
th = ship("timeline", "--last", "--project", r, "--html", html)
ok(th.returncode == 0 and os.path.exists(html) and "<html" in open(html).read().lower(), "timeline --html writes a page", th.stderr)

# clean up the orphaned group
for l in lines:
    if l.get("kind") == "run" and l.get("event") == "start" and l.get("pgid"):
        try:
            os.killpg(l["pgid"], signal.SIGKILL)
        except ProcessLookupError:
            pass

# ---- SHIP_TRACE=off ----
off = dict(env, SHIP_HOME=W + "/home-off", SHIP_TRACE="off")
r2 = repo("off")
s3 = Server(off)
s3.call("initialize", {})
s3.tool("ship_start", {"project": r2, "request": "x", "mode": "build", "risk": "routine", "reason": "e2e"})
s3.close()
ok(traces(off["SHIP_HOME"]) == [], "SHIP_TRACE=off writes no trace")

# ---- owner-only debug commands ----
agent = dict(env, ANTIGRAVITY_AGENT="1")
dn = ship("debug", "on", "--full", e=agent)
ok(dn.returncode != 0, "an agent's terminal cannot run ship debug on", dn.stdout + dn.stderr)
dn = ship("debug", "on", "--full")
ok(dn.returncode == 0 and os.path.exists(os.path.join(env["SHIP_HOME"], "debug.json")), "the owner can", dn.stderr)
ship("debug", "off")

offers.done()
print("\n%d check(s) failed" % len(failed) if failed else "\nall checks passed")
sys.exit(1 if failed else 0)
