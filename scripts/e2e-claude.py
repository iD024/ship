#!/usr/bin/env python3
"""End-to-end check of SHIP in the real Claude Code, with a scripted model.

    scripts/e2e-claude.py BINARY [--keep]     needs `claude` on PATH; no sign-in, no model, no cost

Claude Code itself runs: it loads the plugin folder, its hooks, MCP servers and agents, asks for
permissions and starts subagents. Only the model is a stand-in, a local server that answers as a
Lead, a Builder and a Reviewer that follow SHIP's replies would. Uses a throwaway HOME and store.
Checks:
  1. `ship connect claude` is loaded, and /ship:ship starts the skill with the tools it names;
  2. from an empty folder with a spec: one plan, one yes, a new conversation, one Builder per
     part, a failing check back to the same Builder, SPEC VERIFIED with one commit per part;
  3. no permission prompt for SHIP's tools and a Builder's own files, while a file outside the
     part, tests in the terminal and the Lead's use of the review server are refused;
  4. the Reviewer reports through its own server;
  5. tokens and the owner's words are read from Claude Code's files;
  6. --short makes /ship start SHIP, and --undo leaves nothing behind.
Exit 0 when all pass, also without `claude` (said so).
"""
import http.server, json, os, re, shutil, subprocess, sys, tempfile, threading

if len(sys.argv) < 2:
    sys.exit(__doc__)
CLAUDE = shutil.which("claude")
if not CLAUDE:
    sys.exit(print("SKIP: there is no claude command here") or 0)
BIN, W = os.path.abspath(sys.argv[1]), os.path.realpath(tempfile.mkdtemp(prefix="ship-e2e-claude."))
R, HOME = W + "/proj", W + "/home"
failed = []


def ok(cond, msg, detail=""):
    print(("PASS " if cond else "FAIL ") + msg, flush=True)
    if not cond:
        failed.append(msg)
        print("     " + str(detail)[:1200].replace("\n", "\n     "))


def write(p, s, mode=0o644):
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "w") as f:
        f.write(s)
    os.chmod(p, mode)


def read(p):
    with open(p, errors="replace") as f:
        return f.read()


# ---------- the stand-in for the model ----------

def news(msgs):
    """What came since the agent's last answer: Claude Code may add notes of its own."""
    at = max([i for i, m in enumerate(msgs) if m["role"] == "assistant"], default=-1)
    return {"content": [b for m in msgs[at + 1:] for b in (m["content"] if isinstance(m["content"], list) else [{"type": "text", "text": m["content"]}])]}


def text_of(msg):
    c = msg["content"]
    if isinstance(c, str):
        return c
    out = []
    for b in c:
        if b.get("type") == "text":
            out.append(b["text"])
        elif b.get("type") == "tool_result":
            r = b.get("content", "")
            out.append(r if isinstance(r, str) else "".join(x.get("text", json.dumps(x)) for x in r))
    return "\n".join(out)


class Agent:
    """A scripted agent: a generator that gets each new message and yields its next answer."""

    def __init__(self, script):
        self.gen, self.started, self.lock = script, False, threading.Lock()

    def answer(self, msg):
        with self.lock:
            try:
                if self.started:
                    return self.gen.send(msg)
                self.started = True
                return next(self.gen)
            except StopIteration:
                return [{"type": "text", "text": "(the script is over)"}]
            except Exception as e:  # the checks say what is missing
                return [{"type": "text", "text": f"(the script stopped: {e!r})"}]


def use(name, **args):
    return text_of((yield [{"type": "tool_use", "name": name, "input": args}]))


def say(text):
    return text_of((yield [{"type": "text", "text": text}]))


lead, agents, requests = None, {}, []


class API(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def json(self, o):
        b = json.dumps(o).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_GET(self):
        self.json({"data": []})

    def do_HEAD(self):
        self.json({})

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("content-length", 0))) or b"{}")
        if "/v1/messages" not in self.path or "count_tokens" in self.path:
            return self.json({"input_tokens": 100})
        system, msgs = json.dumps(body.get("system", "")), body["messages"]
        who = "builder" if "You build one part of a software project" in system else "reviewer" if "SHIP's independent Reviewer" in system else "lead"
        if not body.get("tools"):
            who = "aux"
        requests.append({"who": who, "tools": [t["name"] for t in body.get("tools", [])], "size": len(json.dumps(body)), "msgs": msgs, "system": system})
        if who == "aux":
            blocks = [{"type": "text", "text": "ok"}]
        elif who == "lead":
            blocks = lead.answer(news(msgs))
        else:
            key = who + text_of(msgs[0])
            if key not in agents:
                agents[key] = Agent(builder(text_of(msgs[0])) if who == "builder" else reviewer(text_of(msgs[0])))
            blocks = agents[key].answer(news(msgs))
        n = len(requests)
        self.send_response(200)
        self.send_header("content-type", "text/event-stream")
        self.send_header("connection", "close")
        self.end_headers()

        def ev(kind, **d):
            self.wfile.write(f"event: {kind}\ndata: {json.dumps(dict(d, type=kind))}\n\n".encode())
        ev("message_start", message={"id": f"msg_{n}", "type": "message", "role": "assistant", "model": body.get("model"), "content": [], "stop_reason": None, "stop_sequence": None,
                                     "usage": {"input_tokens": 10, "output_tokens": 1, "cache_read_input_tokens": 1000, "cache_creation_input_tokens": 50}})
        for i, b in enumerate(blocks):
            if b["type"] == "text":
                ev("content_block_start", index=i, content_block={"type": "text", "text": ""})
                ev("content_block_delta", index=i, delta={"type": "text_delta", "text": b["text"]})
            else:
                ev("content_block_start", index=i, content_block={"type": "tool_use", "id": f"toolu_{n}_{i}", "name": b["name"], "input": {}})
                ev("content_block_delta", index=i, delta={"type": "input_json_delta", "partial_json": json.dumps(b["input"])})
            ev("content_block_stop", index=i)
        ev("message_delta", delta={"stop_reason": "tool_use" if any(b["type"] == "tool_use" for b in blocks) else "end_turn", "stop_sequence": None}, usage={"output_tokens": 20})
        ev("message_stop")
        self.close_connection = True


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), API)
threading.Thread(target=server.serve_forever, daemon=True).start()
env = {"PATH": os.path.dirname(BIN) + os.pathsep + os.environ["PATH"], "HOME": HOME, "SHIP_HOME": W + "/store", "LANG": "C.UTF-8",
       "ANTHROPIC_BASE_URL": f"http://127.0.0.1:{server.server_port}", "ANTHROPIC_API_KEY": "sk-ant-not-a-key", "NO_PROXY": "127.0.0.1",
       "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1"}


def ship(*a, cwd=None):
    p = subprocess.run([BIN, *a], capture_output=True, text=True, env=env, cwd=cwd or W)
    return p.returncode, p.stdout + p.stderr


def claude(script, prompt, *flags):
    """One `claude -p` run whose Lead follows script; returns its result."""
    global lead
    lead = script if isinstance(script, Agent) else Agent(script)
    p = subprocess.run([CLAUDE, "-p", prompt, "--output-format", "json", *flags], capture_output=True, text=True, env=env, cwd=R, stdin=subprocess.DEVNULL, timeout=180)
    try:
        return json.loads(p.stdout)
    except ValueError:
        return {"result": p.stdout + p.stderr, "session_id": ""}


# ---------- the project ----------

SPEC = """# Words

Two files with words.

## First word

a.txt holds the first word.

Acceptance: a.txt holds alpha.

## Second word

b.txt holds the second word.

Acceptance: b.txt holds beta.
"""


def part(n, word, section, **more):
    f = "ab"[n - 1] + ".txt"
    return dict({"id": f"P{n}", "title": f"Word {n}", "goal": f"The word {word}", "sections": [section], "accept": [f"{f} holds {word}"],
                 "tasks": [{"id": "T1", "title": f, "writes": [f], "criteria": [
                     {"id": "AC1", "expect": f"{f} holds {word}", "check": f"grep -q {word} {f}", "expect_red": True, "covers": [1]}]}]}, **more)


PLAN = {"parts": [part(1, "alpha", "S2"), part(2, "beta", "S3", depends_on=["P1"])], "constraints": ["Plain text"],
        "done_checks": [{"name": "words", "command": "grep -q alpha a.txt && grep -q beta b.txt"}]}
YES = "yes, build it"
seen = {}  # what the scripted agents saw, for the checks at the end


# ---------- the scripts ----------

def tool(name, **args):
    return use("mcp__plugin_ship_ship__" + name, **args)


def load_tools(skill):
    m = re.search(r"select:[\w,]+", skill)
    seen["skill"] = skill
    return (yield from use("ToolSearch", query=m.group(0) if m else "ship", max_results=10))


def skill_text():
    return "\n".join(text_of(m) for m in requests[-1]["msgs"])


def planning():
    seen["search"] = yield from load_tools(skill_text())
    t = yield from tool("ship_start", project=R, spec="docs/spec.md", request="build from docs/spec.md")
    seen["start"] = t
    it = re.search(r"it_[0-9A-Z]{20}", t).group(0)
    yield from use("Write", file_path=R + "/docs/ship/design.md", content="# Design\n\n## Files\nOne text file per word.\n")
    yield from use("Write", file_path=R + "/docs/ship/plan.json", content=json.dumps(PLAN, indent=1))
    seen["plan"] = yield from tool("ship_record", item=it, kind="plan", file="docs/ship/plan.json")
    yield from say("Here is the plan. May I build it?")
    seen["yes"] = yield from tool("ship_record", item=it, kind="decision", ref="yes", source="user_chat", text=YES)
    yield from say("The plan is saved. Send /clear, then /ship:ship continue.")


def building():
    yield from load_tools(skill_text())
    seen["continue"] = yield from tool("ship_start", project=R, **{"continue": True})
    seen["review tool"] = yield from use("ToolSearch", query="select:mcp__plugin_ship_ship_review__ship_packet", max_results=3)
    seen["review by lead"] = yield from use("mcp__plugin_ship_ship_review__ship_packet", packet="pk_0123456789ABCDEFGHJK")
    ids, steps, last = {}, [], {}
    for _ in range(12):
        t = yield from tool("ship_next", project=R, spec="docs/spec.md", **last)
        last = {}
        try:
            n, _ = json.JSONDecoder().raw_decode(t)
        except ValueError:
            n = {"action": "?", "raw": t}
        steps.append(n)
        seen["steps"] = steps
        if n["action"] == "invoke":
            inv = n["invoke"][0]
            p = re.search(r"/(P\d)-", inv["message"]).group(1)
            if "same" in n["next"] and p in ids:
                yield from use("SendMessage", to=ids[p], summary=p, message=inv["message"])
            else:
                t = yield from use("Agent", description="Build " + p, subagent_type=inv["agent"], prompt=inv["message"])
                m = re.search(r"agentId: ?(\w+)", t)
                ids[p] = m.group(1) if m else ""
            if len(steps) == 1:  # an item is open now
                seen["terminal"] = yield from use("Bash", command="sh -c 'grep -q alpha a.txt'", description="run the check")
                seen["look"] = yield from use("Bash", command="ls docs && git status --short | head -5", description="look")
            seen.setdefault("notice", []).append((yield from say("Waiting for " + p + ".")))
            last = {"done": p}
        elif n["action"] != "wait":
            break
    yield from say("Report: " + str(steps[-1].get("report", steps[-1]))[:1500])


def builder(first):
    """Reads its file and builds the part; the first answer to P1 is wrong and touches another file."""
    msg = first
    while True:
        path = re.search(r"`(\.ship/runs/\S+?)`", msg)
        if not path:
            return
        work = yield from use("Read", file_path=os.path.join(R, path.group(1)))
        p = re.search(r"/(P\d)-", path.group(1)).group(1)
        name, word = {"P1": ("a.txt", "alpha"), "P2": ("b.txt", "beta")}[p]
        first_try = p == "P1" and "-fix" not in path.group(1)
        seen.setdefault("built", []).append((path.group(1), work, first))
        seen.setdefault("allowed", []).append((yield from use("Write", file_path=f"{R}/{name}", content=("alhpa" if first_try else word) + "\n")))
        if first_try:
            seen["outside"] = yield from use("Write", file_path=R + "/notes.txt", content="not mine\n")
        seen["allowed"].append((yield from use("Write", file_path=f"{R}/{os.path.dirname(path.group(1))}/{p}-report.md",
                                               content=f"DONE\n\n## Files\n- {name}\n\n## Skipped\nnone\n\n## Risks\nnone\n")))
        msg = yield from say("DONE")


def reviewing():
    yield from load_tools(skill_text())
    t = yield from tool("ship_start", project=R, request="review the last commit", mode="review", risk="standard", reason="asked", base="HEAD~1")
    seen["review start"] = t
    it = re.search(r"it_[0-9A-Z]{20}", t).group(0)
    t = yield from tool("ship_review_request", item=it)
    seen["review request"] = t
    m = re.search(r"Review SHIP packet pk_\w+\.", t)
    yield from use("Agent", description="Review", subagent_type="ship:ship-reviewer", prompt=m.group(0) if m else "?")
    yield from say("Waiting for the review.")
    seen["review end"] = yield from tool("ship_finish", item=it, summary="reviewed")
    yield from say("Reviewed.")


def reviewer(first):
    pk = re.search(r"pk_\w+", first).group(0)
    q = "mcp__plugin_ship_ship_review__"
    seen["packet"] = yield from use(q + "ship_packet", packet=pk)
    seen["report"] = yield from use(q + "ship_report", packet=pk, verdict="pass", summary="Two words, both there.", findings=[])
    yield from say("Done.")


def hello():
    seen["short"] = skill_text()
    yield from say("Hello.")


# ---------- the run ----------

write(R + "/docs/spec.md", SPEC)
write(HOME + "/.claude/settings.json", '{\n  "cleanupPeriodDays": 30\n}\n')
before = read(HOME + "/.claude/settings.json")
c, o = ship("connect", "claude", "--allow-mcp")
ok(c == 0 and "/ship:ship" in o, "ship connect claude", o)

r = claude(planning(), "/ship:ship build from docs/spec.md", "--permission-mode", "acceptEdits")
ok("In Claude Code" in seen.get("skill", "") and "build from docs/spec.md" in seen["skill"], "/ship:ship starts SHIP's skill", r)
ok(seen.get("search", "").count("tool_reference") == 7 or "ship_finish" in seen.get("search", ""), "one ToolSearch loads the tools the skill names", seen.get("search"))
ok(not os.path.exists(R + "/.git") and "plan" in seen.get("plan", "").lower(), "the plan is taken and nothing is set up before the yes", seen.get("plan") or r)
sid = r["session_id"]
r = claude(lead, YES, "--resume", sid)
ok("Open a new conversation" in seen.get("yes", "") and "/ship:ship continue" in seen["yes"], "after the yes SHIP asks for a new conversation, with Claude Code's command", seen.get("yes") or r)
ok(not os.path.exists(R + "/.agents") and not os.path.exists(R + "/.claude"), "the project gets no agent files", os.listdir(R))

r = claude(building(), "/ship:ship continue")
steps = seen.get("steps", [{}])
ok(steps[-1].get("action") == "done" and "SPEC VERIFIED" in steps[-1].get("report", ""), "SPEC VERIFIED", steps[-1:] + [r])
ok([s.get("action") for s in steps] == ["invoke", "invoke", "invoke", "done"], "a Builder for P1, its fix, a Builder for P2, done", steps)
ok([os.path.basename(b[0]) for b in seen.get("built", [])] == ["P1-task.md", "P1-fix1.md", "P2-task.md"] and "P1-task.md" in seen["built"][1][2], "the fix goes to the Builder that knows the part", [b[::2] for b in seen.get("built", [])])
ok(all("successfully" in t for t in seen.get("allowed", ["-"])), "a Builder's own files need no prompt", seen.get("allowed"))
ok("isn't one of this task's files" in seen.get("outside", "") and not os.path.exists(R + "/notes.txt"), "a file outside the part is refused", seen.get("outside"))
ok("ship_run" in seen.get("terminal", ""), "a check in the terminal is refused", seen.get("terminal"))
ok("spec.md" in seen.get("look", ""), "looking around in the terminal works", seen.get("look"))
ok("ship-reviewer" in seen.get("review by lead", ""), "the Lead can't use the review server", seen.get("review by lead"))
b = [q for q in requests if q["who"] == "builder"]
ok(b and set(b[0]["tools"]) == {"Read", "Grep", "Write", "Edit"}, "a Builder has four tools", b and b[0]["tools"])
if b:
    print(f"     a Builder's first request: {b[0]['size']} characters; the Lead's: {next(q['size'] for q in requests if q['who'] == 'lead')}")
log = subprocess.run(["git", "log", "--oneline", "ship/spec"], cwd=R, capture_output=True, text=True, env=env).stdout.splitlines()
ok(len(log) == 3, "the first commit and one per part", log)

c, o = ship("stats", "--spec", "docs/spec.md", cwd=R)
ok(c == 0 and "Claude Code" in o and re.search(r"Lead: +2 conversations", o) and re.search(r"Builder: 2 conversations", o), "ship stats reads the tokens", o)
c, o = ship("debug", "bundle", "--spec", "docs/spec.md", cwd=R)
bundle = "".join(read(os.path.join(d, f)) for d, _, fs in os.walk(R + "/.ship/debug") for f in fs)
ok(YES in bundle and "you wrote" in bundle, "ship debug bundle shows the owner's words", o)

c, o = ship("commit", "--spec", "docs/spec.md", cwd=R)
ok(c == 0, "the owner's one command lands the parts", o)
claude(reviewing(), "/ship:ship review the last commit")
ok("accepted" in seen.get("report", "").lower() or "recorded" in seen.get("report", "").lower(), "the Reviewer reports through its own server", seen.get("report") or seen.get("review request"))
ok("REVIEW" in seen.get("review end", "").upper() and "No review report" not in seen["review end"], "the review ends with its report", seen.get("review end"))
rv = [q for q in requests if q["who"] == "reviewer"]
ok(rv and "Write" not in rv[0]["tools"] and "Bash" not in rv[0]["tools"], "the Reviewer can't write or run", rv and rv[0]["tools"])

c, o = ship("connect", "claude", "--short")
claude(hello(), "/ship hello")
ok(c == 0 and "In Claude Code" in seen.get("short", ""), "with --short, /ship starts SHIP", o + seen.get("short", "")[-1500:])
c, o = ship("connect", "claude", "--undo")
left = [p for p in (HOME + "/.claude/skills/ship", HOME + "/.local/bin/ship", W + "/store/connect-claude.json") if os.path.lexists(p)]
ok(c == 0 and not left and read(HOME + "/.claude/settings.json") == before, "the undo leaves nothing behind", o + str(left))

server.shutdown()
if "--keep" in sys.argv:
    print("kept:", W)
else:
    shutil.rmtree(W, ignore_errors=True)
print("FAILED: %d" % len(failed) if failed else "ALL PASS")
sys.exit(1 if failed else 0)
