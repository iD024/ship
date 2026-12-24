package codemap

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func write(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// todoApp is a small app shaped like the A–E scenario fixture: markup, a UI script that
// queries the markup, a store that persists to localStorage, styles and tests.
func todoApp(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, d, "index.html", `<!doctype html>
<html><body>
<aside class="sidebar">
  <div class="metrics">
    <span class="metric-value" data-testid="total-count">0</span>
    <span class="metric-value" data-testid="active-count">0</span>
  </div>
</aside>
<form id="todo-form"><input id="todo-input"></form>
<ul id="todo-list"></ul>
<script src="src/app.js"></script>
</body></html>
`)
	write(t, d, "src/app.js", `function initApp(doc, storage) {
  const form = doc.querySelector("#todo-form");
  const listEl = doc.querySelector("#todo-list");
  const totalCountEl = doc.querySelector('[data-testid="total-count"]');
  const activeCountEl = doc.querySelector('[data-testid="active-count"]');
  function renderCounts(todos) { totalCountEl.textContent = todos.length; }
  function renderList(todos) { listEl.innerHTML = ""; }
}
`)
	write(t, d, "src/todoStore.js", `const KEY = "todos.v1";
function loadTodos(storage) { return JSON.parse(storage.getItem(KEY) || "[]"); }
function saveTodos(storage, todos) { localStorage.setItem(KEY, JSON.stringify(todos)); }
`)
	var css strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&css, ".rule-%d { color: red; }\n", i)
	}
	css.WriteString(".metrics { display: grid; }\n.metric-value { font-weight: 700; }\n")
	write(t, d, "styles.css", css.String())
	write(t, d, "tests/ui.test.js", `test("counts render", () => { document.querySelector('[data-testid="total-count"]'); });`)
	write(t, d, "README.md", "# Todo app\nA small todo app that stores todos.\n")
	write(t, d, "package-lock.json", `{"todos": true}`)
	write(t, d, "notes/todo-ideas.md", "todo store persist notes")
	git(t, d, "init", "-q")
	git(t, d, "add", "-A")
	git(t, d, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "init")
	return d
}

func paths(r Result) []string {
	var out []string
	for _, c := range r.Candidates {
		out = append(out, c.Path)
	}
	return out
}

func in(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

var scratch = []string{"notes/**", "scratch/**", "**/*.notes.md"}

func TestBuiltinScenarioA(t *testing.T) {
	d := todoApp(t)
	r := Find(ctx, Options{Root: d, Request: "Where do the todos persist between reloads?", Scratch: scratch})
	got := paths(r)
	if r.Source != "builtin" || len(got) == 0 || got[0] != "src/todoStore.js" {
		t.Fatalf("A: store must lead: %v\n%s", got, r.Render())
	}
	if !strings.Contains(r.Candidates[0].Reason, "localStorage") || !strings.Contains(r.Candidates[0].Reason, "name matches") {
		t.Fatalf("reason: %q", r.Candidates[0].Reason)
	}
	for _, p := range got {
		if strings.HasPrefix(p, "notes/") || p == "package-lock.json" {
			t.Fatalf("scratch and lock files are never suggested: %v", got)
		}
	}
}

func TestBuiltinScenarioB(t *testing.T) {
	d := todoApp(t)
	r := Find(ctx, Options{Root: d, Request: "The sidebar total and active counts are missing from the page", Scratch: scratch})
	got := paths(r)
	if !in(got, "index.html") || !in(got, "src/app.js") {
		t.Fatalf("B: markup and its JS consumer must be in the top three: %v\n%s", got, r.Render())
	}
	if len(got) > MaxCandidates {
		t.Fatalf("at most %d: %v", MaxCandidates, got)
	}
}

func TestBuiltinEdgeCases(t *testing.T) {
	d := todoApp(t)
	if r := Find(ctx, Options{Root: d, Request: "the and of"}); len(r.Candidates) != 0 || !strings.Contains(r.Render(), "none matched") {
		t.Fatalf("empty terms: %+v\n%s", r, r.Render())
	}
	if r := Find(ctx, Options{Root: d, Request: "kubernetes helm chart rollout"}); len(r.Candidates) != 0 {
		t.Fatalf("unrelated request must suggest nothing: %v", paths(r))
	}
	if r := Find(ctx, Options{Root: d, Request: "todos", Provider: "off"}); r.Source != "" || r.Render() != "" {
		t.Fatalf("off: %+v", r)
	}
	r := Find(ctx, Options{Root: d, Request: "todos persist", Provider: "magic"})
	if r.Source != "builtin" || !strings.Contains(r.Render(), `"magic" is not supported`) {
		t.Fatalf("unknown provider: %s", r.Render())
	}
	// Changed files rank up; symlinks are never followed.
	write(t, d, "src/todoStore.js", "// edited\nfunction saveTodos() {}\n")
	os.Symlink("/etc/passwd", filepath.Join(d, "src", "todo-link.js"))
	r = Find(ctx, Options{Root: d, Request: "todo", Changed: []string{"src/todoStore.js"}})
	if len(r.Candidates) == 0 || r.Candidates[0].Path != "src/todoStore.js" || !strings.Contains(r.Candidates[0].Reason, "changed") {
		t.Fatalf("changed: %v", r.Candidates)
	}
	for _, c := range r.Candidates {
		if strings.Contains(c.Reason, "root") {
			t.Fatalf("symlink content read: %+v", c)
		}
	}
}

func TestBuiltinLargeRepoIsPartial(t *testing.T) {
	d := t.TempDir()
	for i := 0; i < maxPaths+50; i++ {
		write(t, d, fmt.Sprintf("pkg%d/file%d.txt", i%40, i), "x")
	}
	write(t, d, "zz/todoStore.js", "function saveTodos() {}")
	git(t, d, "init", "-q")
	start := time.Now()
	r := Find(ctx, Options{Root: d, Request: "todo store"})
	if !r.Partial || !strings.Contains(r.Render(), "size cap") {
		t.Fatalf("a capped scan is marked partial: %+v", r)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("too slow: %s", time.Since(start))
	}
}

// graphify was a map source until 0.3.11. A project.json that still names it gets the
// built-in map and one line that says so, even when a graph file is there.
func TestGraphifyFallsBackToBuiltin(t *testing.T) {
	d := todoApp(t)
	write(t, d, "graphify-out/graph.json", `{"nodes":[{"id":"x","label":"saveTodos","source_file":"src/app.js"}]}`)
	r := Find(ctx, Options{Root: d, Request: "where do todos persist", Provider: "graphify"})
	if r.Source != "builtin" || len(r.Candidates) == 0 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], `"graphify" is not supported`) || !strings.Contains(r.Notes[0], "using builtin") {
		t.Fatalf("graphify: %+v", r)
	}
	t.Setenv("PATH", t.TempDir()) // no codebase-memory either
	if r := Find(ctx, Options{Root: d, Request: "where do todos persist", Provider: "auto"}); r.Source != "builtin" || strings.Contains(r.Render(), "graphify") {
		t.Fatalf("auto: %+v", r)
	}
}

// A provider that hangs is cut off and builtin answers.
func TestProviderTimeoutFallsBack(t *testing.T) {
	d := todoApp(t)
	bin := t.TempDir()
	write(t, bin, cbmBinary, "#!/bin/sh\nsleep 5\n")
	os.Chmod(filepath.Join(bin, cbmBinary), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	start := time.Now()
	r := Find(ctx, Options{Root: d, Request: "where do todos persist", Provider: "codebase-memory", Timeout: 300 * time.Millisecond})
	if r.Source != "builtin" || !strings.Contains(r.Render(), "codebase-memory map unavailable") || len(r.Candidates) == 0 {
		t.Fatalf("timeout fallback: %s", r.Render())
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout not enforced: %s", time.Since(start))
	}
}

// A fake codebase-memory CLI with an index for this checkout supplies candidates; its
// paths are checked against the checkout.
func TestCodebaseMemoryProvider(t *testing.T) {
	d := todoApp(t)
	bin := t.TempDir()
	script := `#!/bin/sh
tool="$3"
cat >/dev/null
echo 'level=info msg=noise'
case "$tool" in
index_status) printf '{"content":[{"type":"text","text":"{\\"status\\":\\"ready\\",\\"root_path\\":\\"%s\\"}"}],"isError":false}\n' "$ROOT" ;;
search_graph) printf '{"content":[{"type":"text","text":"total: 2\\nresults: 2  (cols: qn label file lines rank)\\n  p.src.todoStore.saveTodos Function src/todoStore.js 3-3 -10\\n  p.gone.persist Function gone/persist.js 1-2 -9\\nhas_more: false\\n"}],"isError":false}\n' ;;
trace_path) printf '{"content":[{"type":"text","text":"function: saveTodos\\ncallers: 1\\np.src:\\n  initApp 1\\n"}],"isError":false}\n' ;;
esac
`
	write(t, bin, cbmBinary, script)
	os.Chmod(filepath.Join(bin, cbmBinary), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ROOT", d)
	r := Find(ctx, Options{Root: d, Request: "where do todos persist", Provider: "codebase-memory"})
	if r.Source != "codebase-memory" || len(r.Candidates) != 1 || r.Candidates[0].Path != "src/todoStore.js" || r.Dropped != 1 {
		t.Fatalf("cbm: %+v\n%s", r, r.Render())
	}
	sites, err := CBMCallers(ctx, d, "saveTodos", 5)
	if err != nil || len(sites) != 1 || sites[0] != "initApp" {
		t.Fatalf("cbm callers: %v %+v", err, sites)
	}
	// Auto uses codebase-memory when it is there.
	if r := Find(ctx, Options{Root: d, Request: "todos persist", Provider: "auto"}); r.Source != "codebase-memory" {
		t.Fatalf("auto: %+v", r)
	}
	// An index for another path is refused.
	t.Setenv("ROOT", "/somewhere/else")
	if r := Find(ctx, Options{Root: d, Request: "todos persist", Provider: "codebase-memory"}); r.Source != "builtin" || !strings.Contains(r.Render(), "another path") {
		t.Fatalf("wrong index: %s", r.Render())
	}
}

func TestTerms(t *testing.T) {
	got := Terms("Where do the todoItems persist?")
	for _, want := range []string{"todoitems", "todo", "items", "persist", "storage"} {
		if !in(got, want) {
			t.Errorf("terms %v lack %q", got, want)
		}
	}
	if in(got, "the") || in(got, "where") {
		t.Errorf("stopwords kept: %v", got)
	}
}

// A code name that is also a stopword is kept when written as a name.
func TestTermsKeepNamedStopwords(t *testing.T) {
	for req, want := range map[string]string{"Fix Add: it subtracts": "add", "the `Show` helper": "show", "why does get() fail": "get"} {
		if got := Terms(req); !in(got, want) {
			t.Errorf("Terms(%q) = %v, lacks %q", req, got, want)
		}
	}
	for req, drop := range map[string]string{"Fix the total": "fix", "Add a button. Show it": "show", "please add a test": "add"} {
		if got := Terms(req); in(got, drop) {
			t.Errorf("Terms(%q) = %v, keeps %q", req, got, drop)
		}
	}
	d := t.TempDir()
	write(t, d, "calc.go", "package calc\n\nfunc Add(a, b int) int { return a - b }\n")
	write(t, d, "util.go", "package calc\n\nfunc Sub(a, b int) int { return a - b }\n")
	git(t, d, "init", "-q")
	r := Find(ctx, Options{Root: d, Request: "Fix Add: it subtracts", Provider: "builtin"})
	if len(r.Candidates) == 0 || r.Candidates[0].Path != "calc.go" {
		t.Fatalf("calc.go should lead: %+v", r)
	}
}

// Candidates carry their length and the line of each matched name, and a big file
// gets the ranged-read line.
func TestRenderLinesAndAnchors(t *testing.T) {
	d := t.TempDir()
	var big strings.Builder
	for i := 0; i < 200; i++ {
		big.WriteString("// filler\n")
	}
	big.WriteString("function renderCounts() {}\n")
	write(t, d, "src/app.js", big.String())
	write(t, d, "small.js", "function counts() {}\n")
	git(t, d, "init", "-q")
	r := Find(ctx, Options{Root: d, Request: "the counts disappeared", Provider: "builtin"})
	out := r.Render()
	for _, want := range []string{"src/app.js (201 lines)", "`renderCounts` (L201)", "small.js (1 lines)", "Read files over 150 lines in ranges"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	r = Find(ctx, Options{Root: d, Request: "small counts", Provider: "builtin"})
	r.Candidates = r.Candidates[len(r.Candidates)-1:]
	if r.Candidates[0].Lines >= BigFile && strings.Contains(r.Render(), "in ranges") == false {
		t.Fatal("unreachable")
	}
}
