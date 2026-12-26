"""The Builder's side of an end-to-end script: its message names a file to read, and its answer
is a file too."""
import os, re

NAMED = re.compile(r"Read `(\.ship/runs/it_[0-9A-Z]{20}/(P\d+)-(?:task|fix)\d*\.md)` and do it\.$")


def _put(repo, name, text):
    path = os.path.join(repo, name)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(text)


def work_file(repo, inv):
    """What the Builder is given to read."""
    with open(os.path.join(repo, NAMED.match(inv["message"]).group(1))) as f:
        return f.read()


def builds(repo, inv, files, report=True):
    """Writes files (name to text) as the Builder of inv would, and reports them."""
    m = NAMED.match(inv["message"])
    for name, text in files.items():
        _put(repo, name, text)
    if report:
        _put(repo, os.path.join(os.path.dirname(m.group(1)), m.group(2) + "-report.md"),
             "DONE\n\n## Files\n" + "".join(f"- {f}\n" for f in files))
