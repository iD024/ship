#!/usr/bin/env python3
"""End-to-end check in the shape of 0.3.10's first real run, a plant shop (23 Dec 2026).

    scripts/e2e-shop.py BINARY     e.g. go build -o bin/ship ./cmd/ship && scripts/e2e-shop.py bin/ship

One folder without git whose parent holds an empty .git folder, one spec, a scripted Lead,
scripted Builders and a scripted Reviewer (MCP servers with their own role), and the App's
PreToolUse hook with a transcript of what the user typed. Each step went wrong in the real run:
  1. the empty .git in the parent doesn't stop the start;
  2. "5 categories" with a 6-row table: one recorded gap settles it;
  3. the gap recorded again after the yes, in other words, keeps the yes;
  4. the Lead's draft JSON files are gone after the yes;
  5. independent tasks that read an earlier part's file run at once, as many as the charter allows
     (two), and the one that is left is the Lead's;
  6. a check whose script is still to come says "not built yet";
  7. the part with the CI file waits for the owner: the finish shows what they accept, once;
  8. `ship commit --spec` tried too early names that part and changes nothing;
  9. a read-only run before the accept leaves the review standing;
 10. old words, a subagent's call and the plan's yes don't accept it; the user's reply does;
 11. the report says so, and `ship commit --spec` lands the branch.
And in the second one, the same day:
 12. the first step that needs a Builder comes in the conversation of the yes: SHIP asks for a new
     one, and /ship continue there goes on, with the App's same server;
 13. the spec names source/ and source/photos/ inside it, .gitignore says node_modules without a
     slash: both Builders of a wave hand in, and no shared folder is in a commit;
 14. a hand-in that fails in git is said at once with git's error, and goes through once that is
     put right; no Builder is started again for it;
 15. the App is closed while one of two Builders is at work: /ship continue goes on;
 16. that Builder is started again, and go solo brings back what the first one had written.
And in the third one, the next day:
 17. the plan's offer says which parts get a review;
 18. two criteria with one check: the report proves both, and quotes the part finished last;
 19. a line that needs a person's eyes is listed for them, not called proven;
 20. a lesson kept after the end doesn't show up in git status.
It prints how many checks ran, and how many of them repeated a command on unchanged files. Exit 0 when all pass.
"""
import json, os, re, shutil, subprocess, sys, tempfile, time

if len(sys.argv) != 2:
    sys.exit(__doc__)
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from e2e_offers import Offers

BIN = os.path.abspath(sys.argv[1])
W = os.path.realpath(tempfile.mkdtemp(prefix="ship-e2e-shop."))
R = W + "/Projects/shop"
env = dict(os.environ, SHIP_HOME=W + "/home", HOME=W + "/userhome", XDG_CONFIG_HOME=W + "/userhome/.config",
           GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
for k in ("GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"):
    env.pop(k, None)
os.makedirs(env["HOME"])
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        failed.append(msg)
        if detail:
            print("     " + str(detail)[:3000].replace("\n", "\n     "))


offers = Offers(BIN, env, ok)


def write(p, s):
    path = os.path.join(R, p)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(s)


def there(p):
    return os.path.exists(os.path.join(R, p))


def git(*a, check=True):
    return subprocess.run(["git", *a], cwd=R, check=check, capture_output=True, text=True, env=env).stdout.strip()


def cli(*a, stdin=None):
    p = subprocess.run([BIN, *a], capture_output=True, text=True, env=env, cwd=R, input=stdin)
    offers.see(p.stdout + p.stderr, R)
    return p.returncode, p.stdout + p.stderr


class MCP:
    def __init__(self, *args):
        self.p = subprocess.Popen([BIN, "mcp", *args], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, env=env, cwd=R)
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
        offers.see(t, R)
        return t, r.get("isError", False)

    def close(self):
        self.p.stdin.close()
        self.p.wait(15)

    def kill(self):
        """The App is closed: its servers go at once."""
        self.p.kill()
        self.p.wait(15)


ITEM, TK, PK = (re.compile(p + r"_[0-9A-Z]{20}") for p in ("it", "tk", "pk"))
SPECPATH = "docs/spec.md"
KINDS = ["herbs", "indoor", "flowering", "succulents", "bonsai", "outdoor"]
SPEC = """# Plant shop

A small shop. The plants come from source/plants.csv, their photos from source/photos/.

## Data

The shop sorts its plants into 5 categories. src/data.js holds them.

Acceptance: src/data.js holds every category.

## Categories

| Category | Shown as |
|---|---|
""" + "".join(f"| {k} | {k.capitalize()} |\n" for k in KINDS) + """
## Pages

Three pages that read src/data.js: the list, the basket and the search.

Acceptance: the list page exists.
Acceptance: the basket page exists.
Acceptance: the search page exists.
Acceptance: the list page looks tidy on a phone.
Acceptance: the basket page has its name.

## Extras

Two more pages, each on its own: about the shop, and how to reach it.

Acceptance: the about page exists.
Acceptance: the contact page exists.

## Checks

A CI file runs the checks of the shop.

Acceptance: the CI file runs the typecheck.
"""
DESIGN = "# Design\n\n## Stack\nnpm scripts in plain shell, no packages.\n\n## Data model\nsrc/data.js holds the categories.\n"
CHECK = """#!/bin/sh
# check.sh FILE WORD: one TAP test
if grep -q "$2" "$1" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' "$1"; exit 0; fi
printf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' "$1"; exit 1
"""
FILES = {
    "package.json": json.dumps({"name": "shop", "private": True, "scripts": {"typecheck": "sh tools/typecheck.sh", "check:data": "sh tools/check-data.sh"}}, indent=2) + "\n",
    ".gitignore": "node_modules\n", "tools/check.sh": CHECK, "tools/typecheck.sh": "test -f src/data.js && echo types ok\n",
    "src/data.js": "module.exports = '" + " ".join(KINDS) + "'\n",
    "src/list.js": "module.exports = 'list'\n", "src/list.css": "l {}\n", "src/basket.js": "module.exports = 'basket'\n", "src/basket.css": "b {}\n",
    "src/search.js": "module.exports = 'search'\n", "src/search.css": "s {}\n",
    "src/about.js": "module.exports = 'about'\n", "src/about.css": "a {}\n", "src/contact.js": "module.exports = 'contact'\n", "src/contact.css": "c {}\n",
    "tools/check-data.sh": "grep -q outdoor src/data.js && echo data ok\n",
    ".github/workflows/ci.yml": "on: push\njobs:\n  check:\n    steps:\n      - run: npm run typecheck\n"}
SH = "sh tools/check.sh "


def page(tid, f, cover, also=0):
    return {"id": tid, "title": f"{f} page", "writes": [f"src/{f}.js", f"src/{f}.css"], "consumes": ["src/data.js"],
            "criteria": [{"id": i, "expect": e, "check": SH + f"src/{f}.js {f}", "expect_red": True, "covers": [c]}  # one test file for both
                         for i, e, c in ((f"AC{tid[1:]}", f"the {f} page exists", cover), (f"AC{tid[1:]}b", f"the {f} page has its name", also or cover))]}


PARTS = [
    {"id": "P1", "title": "Data", "goal": "The scaffold and the categories", "sections": ["S2", "S3"], "accept": ["src/data.js holds every category"],
     "tasks": [{"id": "T1", "title": "scaffold", "writes": ["package.json", ".gitignore", "tools/check.sh", "tools/typecheck.sh", "src/data.js"], "produces": ["src/data.js"],
                "criteria": [{"id": "AC1", "expect": "all six categories", "check": SH + "src/data.js 'bonsai outdoor'", "expect_red": True, "covers": [1]},
                             {"id": "AC2", "expect": "the types hold", "check": "npm run typecheck", "covers": [1]}]}]},
    {"id": "P2", "title": "Pages", "goal": "Three pages", "sections": ["S4"], "depends_on": ["P1"],
     "accept": ["the list page exists", "the basket page exists", "the search page exists", "the list page looks tidy on a phone",
                "the basket page has its name"],
     "tasks": [page("T1", "list", 1, 4), page("T2", "basket", 2, 5), page("T3", "search", 3)]},
    {"id": "P3", "title": "Extras", "goal": "Two more pages", "sections": ["S5"], "depends_on": ["P2"],
     "accept": ["the about page exists", "the contact page exists"], "tasks": [page("T1", "about", 1), page("T2", "contact", 2)]},
    {"id": "P4", "title": "Checks", "goal": "The CI file", "risk": "sensitive", "sections": ["S6"], "depends_on": ["P3"], "accept": ["the CI file runs the typecheck"],
     "tasks": [{"id": "T1", "title": "CI file", "writes": [".github/workflows/ci.yml", "tools/check-data.sh"],
                "criteria": [{"id": "AC1", "expect": "CI runs the typecheck", "check": SH + ".github/workflows/ci.yml typecheck", "expect_red": True, "covers": [1]},
                             {"id": "AC2", "expect": "the types hold", "check": "npm run typecheck", "covers": [1]}]}]},
]
DONE = [{"name": "types", "command": "npm run typecheck"}, {"name": "data", "command": "npm run check:data"}]
WRITES = {("P1", "T1"): PARTS[0]["tasks"][0]["writes"], ("P2", "T1"): ["src/list.js", "src/list.css"], ("P2", "T2"): ["src/basket.js", "src/basket.css"],
          ("P2", "T3"): ["src/search.js", "src/search.css"], ("P3", "T1"): ["src/about.js", "src/about.css"], ("P3", "T2"): ["src/contact.js", "src/contact.css"],
          ("P4", "T1"): PARTS[3]["tasks"][0]["writes"]}

if shutil.which("npm") is None:  # `npm run X` for machines without npm
    os.makedirs(W + "/bin")
    with open(W + "/bin/npm", "w") as f:
        f.write("#!/bin/sh\nfor a; do :; done\nexec sh tools/$(echo $a | tr : -).sh\n")
    os.chmod(W + "/bin/npm", 0o755)
    env["PATH"] = W + "/bin" + os.pathsep + env["PATH"]


class Chat:
    """What the user types, as the App writes it down and as its hook reports it."""

    def __init__(self):
        self.log, self.last = W + "/brain/conv-1/transcript_full.jsonl", ""
        os.makedirs(os.path.dirname(self.log))

    def user(self, words):
        self.last = words
        with open(self.log, "a") as f:
            f.write(json.dumps({"source": "USER_EXPLICIT", "type": "USER_INPUT", "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                                "content": f"<USER_REQUEST>\n{words}\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nx\n</ADDITIONAL_METADATA>"}) + "\n")

    def record(self, lead, conv="conv-1", **args):
        """The App's hook, then the Lead's ship_record, as one tool call."""
        inp = {"conversationId": conv, "rootConversationId": "conv-1", "cwd": R, "hookEventName": "PreToolUse", "lastUserInput": self.last,
               "transcriptPath": os.path.dirname(self.log) + "/transcript.jsonl",
               "toolCall": {"id": "c", "name": "call_mcp_tool", "args": {"ServerName": "ship", "ToolName": "ship_record", "Arguments": args}}}
        _, o = cli("hook", "PreToolUse", stdin=json.dumps(inp))
        if json.loads(o)["decision"] == "deny":
            return "DENIED " + o, True
        return lead.call("ship_record", **args)


def nxt(lead, **kw):
    t, _ = lead.call("ship_next", project=R, spec=SPECPATH, **kw)
    try:
        return json.loads(t)
    except ValueError:
        return {"action": "?", "raw": t}


def events(item):
    for d, _, fs in os.walk(env["SHIP_HOME"]):
        if os.path.basename(d) == item and "events.jsonl" in fs:
            with open(os.path.join(d, "events.jsonl")) as f:
                return [json.loads(l) for l in f]
    return []


def item_of(inv):
    pk = TK.search(inv["message"]).group(0)
    for d, _, fs in os.walk(env["SHIP_HOME"]):
        if pk + ".json" in fs:
            with open(os.path.join(d, pk + ".json")) as f:
                return json.load(f)["item_id"]


def worktree(item, task):
    return next(ev["payload"]["worktree"] for ev in events(item) if ev["kind"] == "task_packet" and ev["payload"]["task"] == task and ev["payload"]["wave"] > 0)


def builder(b, inv, part, files=9):
    """A Builder's work up to its report; files says how many of its files it gets to write."""
    pk = TK.search(inv["message"]).group(0)
    task = re.search(r"for task (T\d+)", inv["message"]).group(1)
    b.call("ship_packet", packet=pk)
    b.call("ship_run", packet=pk, criterion="all", purpose="red")
    for f in WRITES[(part, task)][:files]:
        b.call("ship_write", packet=pk, path=f, content=FILES[f])
    if files > 1:
        b.call("ship_run", packet=pk, criterion="all")
    return task, pk


def count_runs():
    """Every command SHIP ran for proof, and those that repeated one on the same files. A run
    before the work (red) is never proof of the work, so it counts apart."""
    n, seen, by = 0, {}, {}
    for d, _, fs in os.walk(env["SHIP_HOME"] + "/projects"):
        if "events.jsonl" not in fs:
            continue
        for ev in events(os.path.basename(d)):
            r = (ev.get("payload") or {})
            r = r.get("evidence") or r if isinstance(r, dict) else {}
            if ev["kind"] not in ("run_finished", "task_run") or r.get("reused"):
                continue
            n += 1
            key = (r.get("command_key"), r.get("snapshot"), r.get("purpose") == "red")
            seen[key] = seen.get(key, 0) + 1
            by[r.get("purpose")] = by.get(r.get("purpose"), 0) + 1
    print(f"check runs: {n} ({', '.join(f'{k} {v}' for k, v in sorted(by.items(), key=str))}), repeated: {sum(v - 1 for v in seen.values())}")


def main():
    os.makedirs(R)
    os.mkdir(W + "/Projects/.git")
    write(SPECPATH, SPEC)
    write("source/plants.csv", "name,category\nbasil,herbs\n")
    write("source/photos/basil.png", "png")
    write("node_modules/dep/index.js", "x")
    subprocess.run([BIN, "connect", "antigravity"], capture_output=True, env=env, cwd=W)
    chat, lead = Chat(), MCP()

    # 1 to 4: the plan and the one yes
    chat.user("/ship build from docs/spec.md")
    t, e = lead.call("ship_start", project=R, spec=SPECPATH)
    ok(not e, "the empty .git in the parent doesn't stop the start", t)
    it = ITEM.search(t).group(0)
    gap = {"id": "G1", "line": 7, "kind": "contradiction", "text": "Line 7 says 5 categories, but the Categories table has 6 rows.", "recommended": "Support all 6 categories", "changes_build": False}
    write("docs/ship/gaps.json", json.dumps({"gaps": [gap]}))
    write("docs/ship/plan.json", json.dumps({"parts": PARTS, "constraints": ["Plain shell"], "done_checks": DONE}))
    t, e = lead.call("ship_record", item=it, kind="plan", file="docs/ship/plan.json")
    ok(not e and "NOT RECORDED" not in t, "the plan is taken from its file", t)
    t, e = lead.call("ship_record", item=it, kind="gap", file="docs/ship/gaps.json")
    ok(not e and "NOT RECORDED" not in t, "the gap is taken from its file", t)
    offer, e = lead.call("ship_record", item=it, kind="design", text=DESIGN)
    ok("git init" in offer and offer.count("new conversation") == 1, "the one message says what the yes sets up, and that the agents need a new conversation", offer)
    ok("The Builders and the Reviewer can start only after that" in offer, "it names the Builders too", offer)
    ok("tasks are built one after another" not in offer, "no part is announced as one task at a time", offer)
    ok(re.search(r"[Rr]eview", offer) and "P4" in offer, "it says which parts get a review", offer)
    chat.user("yes")
    lead.call("ship_record", item=it, kind="decision", source="user_chat", text="yes")
    gap["text"] = "Line 7 says 5 categories, but the \"Categories\" table has 6 rows. The owner agreed to all 6."
    write("docs/ship/gaps.json", json.dumps({"gaps": [gap]}))
    t, e = lead.call("ship_record", item=it, kind="gap", file="docs/ship/gaps.json")
    ok(not e and "NOT RECORDED" not in t, "the gap is recorded a second time, after the yes", t)
    t, e = lead.call("ship_finish", item=it, summary="planned")
    ok("SPEC PLANNED" in t, "the yes still stands and the count is settled", t)
    ok("the Builders and the Reviewer were installed just now" in t, "the notice comes again right after the yes", t)
    ok(not there("docs/ship/gaps.json") and not there("docs/ship/plan.json") and there("docs/ship/spec-plan.md"), "the drafts are gone, SHIP's plan is there", os.listdir(R + "/docs/ship"))
    ok(git("rev-parse", "--show-toplevel") == R and os.listdir(W + "/Projects/.git") == [], "the repository is the project's own")

    # 5 and 6: the build
    n = nxt(lead)
    ok(n["action"] == "do" and n["step"] == "P1 build T1", "the Lead builds P1", n)
    write("tools/check.sh", CHECK)
    write("package.json", FILES["package.json"])
    lead.call("ship_run", item=ITEM.search(n["do"]).group(0), criterion="all", purpose="red")
    for f in WRITES[("P1", "T1")]:
        write(f, FILES[f])
    n = nxt(lead, done="T1")
    ok(n["action"] == "ask" and "new conversation" in n["ask"] and "/ship continue" in n["ask"], "the first Builders wait for a new conversation", n)
    lead.call("ship_start", project=R, **{"continue": True})
    n = nxt(lead)
    ok(n["action"] == "invoke" and len(n["invoke"]) == 2, "there, two Builders start at once on P2", n)
    p2 = item_of(n["invoke"][0])
    t, _ = lead.call("ship_status", item=[i for i in ITEM.findall(lead.call("ship_status", project=R)[0]) if i != it][-1], full=True)
    ok("not built yet" in t and "check-data.sh" in t, "a check whose script is still to come says so", t)

    # 13 and 14: the hand-in
    b = MCP("--role", "builder")
    packets = {}
    for inv in n["invoke"]:
        task, pk = builder(b, inv, "P2")
        packets[task] = pk
        wt = worktree(p2, task)
        ok(os.path.exists(wt + "/source/photos/basil.png") and os.path.exists(wt + "/node_modules/dep/index.js"), f"the Builder of {task} sees the shared folders", wt)
        if task == "T2":
            lock = subprocess.run(["git", "rev-parse", "--absolute-git-dir"], cwd=wt, check=True, capture_output=True, text=True, env=env).stdout.strip() + "/index.lock"
            open(lock, "w").close()
        t, e = b.call("ship_report", packet=pk, summary="done")
        ok(e == (task == "T2"), f"the Builder of {task} reports" + (", and git is locked" if e else ""), t)
    ok("index.lock" in t and "not your work" in t, "the Builder hears what failed and that it is done", t)
    at = time.time()
    n = nxt(lead)
    ok(n["action"] == "ask" and "index.lock" in n["ask"] and "deadline" not in json.dumps(n) and time.time() - at < 10, "SHIP says at once why T2's files didn't come in", n)
    os.remove(lock)
    n = nxt(lead)
    ok(n["action"] == "do" and n["step"] == "P2 build T3", "it hands them in itself, and the third page is the Lead's", n)
    evs = events(p2)
    ok(sum(ev["kind"] == "task_packet" and ev["payload"]["wave"] > 0 for ev in evs) == 2 and any(ev["kind"] == "task_report_failed" for ev in evs), "no Builder was started again", [ev["kind"] for ev in evs])
    names = [git("ls-tree", "-r", "--name-only", ev["payload"]["commit"]) for ev in evs if ev["kind"] == "task_reported"]
    ok(len(names) == 2 and not any("source" in x or "node_modules" in x for x in names), "no shared folder is in a Builder's commit", names)
    lead.call("ship_run", item=ITEM.search(n["do"]).group(0), criterion="all", purpose="red")
    for f in WRITES[("P2", "T3")]:
        write(f, FILES[f])
    n = nxt(lead, done="T3")
    ok(n["action"] == "invoke" and len(n["invoke"]) == 2 and n["step"] == "P3 wave 1", "P2 is done and two Builders start on P3", n)

    # 15 and 16: the App is closed, a Builder is started again, the owner takes the part
    p3 = item_of(n["invoke"][0])
    task, pk = builder(b, n["invoke"][0], "P3")
    t, e = b.call("ship_report", packet=pk, summary="done")
    ok(task == "T1" and not e, "the Builder of P3's T1 reports", t)
    builder(b, n["invoke"][1], "P3", files=1)
    lead.kill()
    b.kill()
    lead, b = MCP(), MCP("--role", "builder")
    t, e = lead.call("ship_start", project=R, **{"continue": True})
    ok(not e and p3 in t, "/ship continue finds P3 after the App was closed", t)
    n = nxt(lead, wait_s=1)
    ok(n["action"] == "wait", "SHIP can't know yet that T2's Builder is gone", n)
    chat.user("the app was closed, start T2 again")
    t, e = chat.record(lead, item=p3, kind="decision", source="user_chat", ref="retry T2", text="the app was closed, start T2 again")
    ok(not e, "the owner has it started again", t)
    n = nxt(lead)
    ok(n["action"] == "invoke" and len(n["invoke"]) == 1 and "task T2" in n["invoke"][0]["message"], "only T2 is started again", n)
    ok("src/contact.js" in n.get("say", ""), "SHIP says where the first one's file is", n)
    b.call("ship_packet", packet=TK.search(n["invoke"][0]["message"]).group(0))
    chat.user("no, build the rest of P3 yourself")
    t, e = chat.record(lead, item=p3, kind="decision", source="user_chat", ref="go-solo", text="no, build the rest of P3 yourself")
    ok(not e, "the owner has the Lead build the rest", t)
    n = nxt(lead)
    ok(n["action"] == "do" and there("src/about.css") and there("src/contact.js") and not there("src/contact.css"), "both Builders' files are in the checkout", n)
    for task in ("T1", "T2"):
        if n["step"] == "P3 build " + task:
            for f in WRITES[("P3", task)]:
                write(f, FILES[f])
            n = nxt(lead, done=task)
    ok(n["action"] == "do" and n["step"] == "P4 build T1", "P3 is done and the Lead builds P4", n)
    p4 = ITEM.search(n["do"]).group(0)
    lead.call("ship_run", item=p4, criterion="all", purpose="red")
    for f in WRITES[("P4", "T1")]:
        write(f, FILES[f])
    n = nxt(lead, done="T1")
    ok(n["action"] == "invoke" and n["invoke"][0]["agent"] == "ship-reviewer", "the CI file goes to the Reviewer", n)
    c, o = cli("commit", "--spec", SPECPATH)
    ok(c != 0 and "P4 is not finished" in o and "files back" not in o, "ship commit before the review names P4", o)

    # 7 to 10: the review and the accept
    rv, pk = MCP("--role", "reviewer"), PK.search(n["invoke"][0]["message"]).group(0)
    rv.call("ship_packet", packet=pk)
    for _ in range(2):
        n = nxt(lead, wait_s=1)
        ok(n["action"] == "wait", "ship_next waits while the Reviewer reads", n)
    t, e = rv.call("ship_report", packet=pk, verdict="pass_with_caveats", summary="The CI file runs the typecheck.", findings=[
        {"severity": "P3", "title": "No Node version is pinned", "impact": "CI may change under you", "file": ".github/workflows/ci.yml", "line": 1, "quote": "on: push"}])
    ok(not e, "the Reviewer reports", t)
    before = git("rev-parse", "HEAD")
    chat.user("accept P4")  # too early: nothing was shown yet
    time.sleep(1.1)
    n = nxt(lead)
    ask = n.get("ask", "")
    ok(n["action"] == "ask" and all(w in ask for w in (".github/workflows/ci.yml", "pass_with_caveats", "No Node version", "Do you accept P4")) and ask.count("?") == 1,
       "the owner sees the files, the review, the caveat and one question", n)
    ok('ref="review-accept"' in n.get("next", ""), "the Lead is told how to pass the reply on", n)
    c, o = cli("commit", "--spec", SPECPATH)
    ok(c != 0 and "P4 waits for your review" in o and "files back" not in o and git("rev-parse", "HEAD") == before, "ship commit before the accept names P4 and changes nothing", o)
    t, e = lead.call("ship_run", item=p4, purpose="explore", command="ls src")
    t2, _ = lead.call("ship_status", item=p4)
    ok(not e and "ready_for_review" in t2, "a read-only run leaves the review standing", t2)

    def accept(words, **kw):
        return chat.record(lead, item=p4, kind="decision", source="user_chat", ref="review-accept", text=words, **kw)

    t, e = accept("accept P4")
    ok(e and "before READY FOR REVIEW" in t, "words from before the review don't count", t)
    t, e = accept("yes")
    ok(e, "the plan's yes doesn't count", t)
    t, e = accept("looks good, ship it")
    ok(e and "no such message" in t, "words the user never wrote don't count", t)
    time.sleep(1.1)
    chat.user("ok, accept P4 with that caveat")
    t, e = accept("ok, accept P4 with that caveat", conv="conv-2")
    ok(e, "a subagent can't pass them on", t)
    t, e = b.call("ship_record", item=p4, kind="decision", source="user_chat", ref="review-accept", text="ok, accept P4 with that caveat")
    ok(e, "a Builder can't either", t)
    t, e = accept("ok, accept P4 with that caveat")
    ok(not e and "accepted in chat" in t and "checked against the conversation" in t, "the user's reply accepts P4", t)

    # 11: the end
    n = nxt(lead)
    rep = n.get("report", "")
    ok(n["action"] == "done" and "SPEC VERIFIED" in rep, "SPEC VERIFIED", n)
    ok("P4 accepted in chat" in rep and "ok, accept P4 with that caveat" in rep, "the report has the owner's words", rep)
    # 18 to 20
    ok("NOT PROVEN" not in rep and rep.count(" ← ") == 9, "every acceptance line has its proof", rep)
    ok("on the files of P4, the part finished last" in rep, "the done checks are those of the part finished last", rep)
    eyes = rep.partition("Needs your eyes")[2]
    ok("P2 #4: the list page looks tidy on a phone" in eyes and "#4 ← needs your eyes" in rep, "the line for the owner's eyes is listed", rep)
    t, e = lead.call("ship_record", item=it, kind="lesson", text="cue: plant categories\nlesson: count the rows of the table")
    ok(not e and there(".ship/memory/lessons.jsonl"), "a lesson is kept", t)
    c, o = cli("stats", p4)
    ok("accepted in chat" in o and "with that caveat" in o, "so has ship stats", o)
    c, o = cli("commit", "--spec", SPECPATH)
    ok(c == 0 and git("rev-parse", "HEAD") == git("rev-parse", "ship/spec") and git("rev-list", "--count", "HEAD") == "5", "ship commit lands the first commit and four parts", o)
    ok(git("status", "--porcelain") in ("", "?? source/"), "nothing is left over", git("status", "--porcelain"))
    landed = 0
    for d, _, fs in os.walk(W + "/home"):
        for f in fs:
            if "trace" in f or "trace" in d:
                with open(os.path.join(d, f), errors="replace") as fh:
                    landed += sum('"landed"' in l for l in fh)
    ok(landed == 1, "the landing is in the trace", landed)
    for s in (lead, b, rv):
        s.close()
    count_runs()


try:
    main()
except Exception as ex:
    ok(False, "the script ran to its end", repr(ex))
    if os.environ.get("E2E_DEBUG"):
        raise
offers.done()
print(f"{len(failed)} failed (workdir {W})" if failed else "all checks passed")
if not failed:
    shutil.rmtree(W, ignore_errors=True)
sys.exit(1 if failed else 0)
