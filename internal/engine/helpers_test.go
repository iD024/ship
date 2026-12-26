package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
)

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func policyOf(t *testing.T, root string) policy.Charter {
	t.Helper()
	c, _, err := policy.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func partStateOf(t *testing.T, f *conductFx) *State {
	t.Helper()
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" {
			return st
		}
	}
	t.Fatal("no part item")
	return nil
}

func after(task obj, deps ...string) obj {
	task["depends_on"] = deps
	return task
}

func (f *conductFx) stats(t *testing.T) string {
	t.Helper()
	out, err := owner(f.e).SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Fatalf("missing %q in:\n%s", w, text)
		}
	}
}

// installedRun is a planned run in a folder without git, whose yes installed the agents.
func installedRun(t *testing.T, parts ...obj) (f *conductFx, offer, planned string) {
	t.Helper()
	repo := bareSpec(t)
	write(t, repo, "check.sh", "#!/bin/sh\ngrep -q \"$2\" \"$1\"\n")
	sh(t, repo, "chmod +x check.sh")
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	intake := bareIntake(t, e, repo, parts...)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	offer = intakeNext(stateOf(t, e, intake))
	yes(t, e, intake)
	_, planned = finishText(t, e, intake)
	return &conductFx{e: e, repo: repo}, offer, planned
}

func partItem(t *testing.T, f *conductFx, part string) string {
	t.Helper()
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" && st.SpecPart == part {
			return st.Item
		}
	}
	t.Fatalf("no item for %s", part)
	return ""
}

func (f *conductFx) charterOf(t *testing.T) policy.Charter {
	t.Helper()
	c, _, err := policy.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *conductFx) goSolo(t *testing.T, item string) string {
	t.Helper()
	out, err := owner(f.e).Decide(ctx, item, "go-solo", "", "I'd rather you did it")
	if err != nil {
		t.Fatalf("go-solo: %v", err)
	}
	return out
}

func (f *conductFx) gate(t *testing.T, item string) (why string) {
	t.Helper()
	withHandle(t, f.e, item, func(h *handle) { why = f.e.conductorPartGate(ctx, h) })
	return why
}

// crewRepo is a small Node-free project whose checks are shell tests, so Builder runs
// work without a toolchain: AC1 checks a.txt, AC2 checks b.txt.
func crewRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, d, "check.sh", "#!/bin/sh\n# usage: check.sh FILE WANT (prints node --test TAP)\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' \"$1\"; exit 0; fi\nprintf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' \"$1\"; exit 1\n")
	os.Chmod(filepath.Join(d, "check.sh"), 0o755)
	write(t, d, "a.txt", "old\n")
	write(t, d, "b.txt", "old\n")
	write(t, d, "c.txt", "old\n")
	write(t, d, "d.txt", "old\n")
	sh(t, d, "git init -q && git config user.email t@t && git config user.name t && git add -A && git commit -qm init")
	return d
}

func crewCriteria() []Criterion {
	return []Criterion{
		{ID: "AC1", Expect: "a.txt says alpha", Check: "./check.sh a.txt alpha", ExpectRed: true},
		{ID: "AC2", Expect: "b.txt says beta", Check: "./check.sh b.txt beta", ExpectRed: true},
	}
}

func crewTasks() []Task {
	return []Task{
		{ID: "t1", Title: "Alpha", Criteria: []string{"AC1"}, Writes: []string{"a.txt", "c.txt"}},
		{ID: "t2", Title: "Beta", Criteria: []string{"AC2"}, Writes: []string{"b.txt", "d.txt"}},
	}
}

func sh2(t *testing.T, dir, cmd string) string {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v %s", cmd, err, out)
	}
	return string(out)
}

const autoCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`

const roleFile = ".agents/agents/ship-builder.md"

// crewRepoWithRole is crewRepo with the Builder's agent file committed.
func crewRepoWithRole(t *testing.T) string {
	t.Helper()
	d := crewRepo(t)
	write(t, d, roleFile, "name: ship-builder\n")
	sh(t, d, "git add -A && git commit -qm role")
	return d
}

// crewFixture is one item in a repository.
type crewFixture struct {
	e          *Engine
	item, repo string
}

func (f *crewFixture) state(t *testing.T) *State { t.Helper(); return stateOf(t, f.e, f.item) }

// mixedPart has three steps: T1, then T2 with T3, then T4.
func mixedPart() []obj {
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"},
		"accept": []string{"Items can be added", "Items can be listed"},
		"tasks": []obj{
			ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1)),
			after(ptask("T2", "Beta", []string{"b.txt"}, ac("AC2", "./check.sh b.txt beta", 1)), "T1"),
			after(ptask("T3", "Gamma", []string{"c.txt"}, ac("AC3", "./check.sh c.txt gamma", 2)), "T1"),
			after(ptask("T4", "Delta", []string{"d.txt"}, ac("AC4", "./check.sh d.txt delta", 2)), "T2", "T3"),
		}}}
}
