"""Shared by the end-to-end scripts: no reply of SHIP may suggest a `ship decide` command that
has a placeholder in it or that SHIP would refuse at that moment (0.3.10).

    offers = Offers(BIN, env, ok)
    offers.see(reply_text, cwd)      # after every tool reply and CLI output

Each new suggestion is run against a copy of the SHIP store, so the real run never sees it.
"""
import os, re, shutil, subprocess, tempfile

DECIDE = re.compile(r"ship decide ([^\s`]+) ([a-z-]+)([^`\n]*)")
# Commands that also change the project folder: only their text is checked.
WRITES = {"apply-integration", "go-solo"}


class Offers:
    def __init__(self, binary, env, ok):
        self.bin, self.env, self.ok, self.seen, self.bad = binary, env, ok, set(), []

    def see(self, text, cwd):
        for m in DECIDE.finditer(text or ""):
            item, action, rest = m.groups()
            rest = re.sub(r"\(.*$", "", rest).rstrip(" .,;:)")
            cmd = f"ship decide {item} {action}{rest}"
            args = rest.replace('--reason "…"', "").split()
            if not re.fullmatch(r"it_[0-9A-Z]{20}", item) or any(c in "".join(args) for c in "<>…|") or "ITEM" in cmd:
                self.fail(cmd, "it has a placeholder")
                continue
            if action in WRITES:
                continue
            size = self.size(item)
            if (cmd, size) in self.seen:
                continue
            self.seen.add((cmd, size))
            tmp = tempfile.mkdtemp(prefix="ship-e2e-offer.")
            try:
                home = os.path.join(tmp, "home")
                shutil.copytree(self.env["SHIP_HOME"], home, symlinks=True, ignore=shutil.ignore_patterns("wt", "bin", "*.lock"))
                p = subprocess.run([self.bin, "decide", item, action, *[a for a in args if not a.startswith("--")], "--reason", "e2e"],
                                   cwd=cwd, env=dict(self.env, SHIP_HOME=home), capture_output=True, text=True)
                if p.returncode != 0:
                    self.fail(cmd, (p.stdout + p.stderr).strip()[:300])
            finally:
                shutil.rmtree(tmp, ignore_errors=True)

    def size(self, item):
        for d, _, files in os.walk(self.env["SHIP_HOME"]):
            if os.path.basename(d) == item and "events.jsonl" in files:
                return os.path.getsize(os.path.join(d, "events.jsonl"))
        return 0

    def fail(self, cmd, why):
        if cmd not in self.bad:
            self.bad.append(cmd)
            self.ok(False, f"SHIP suggested `{cmd}`", why)

    def done(self):
        self.ok(not self.bad, f"every suggested `ship decide` works as written ({len(self.seen)} tried)", "\n".join(self.bad))
