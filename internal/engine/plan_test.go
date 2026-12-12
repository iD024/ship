package engine

import (
	"reflect"
	"strings"
	"testing"
)

func crits(ids ...string) []Criterion {
	var out []Criterion
	for _, id := range ids {
		out = append(out, Criterion{ID: id, Expect: id + " holds", Check: "true"})
	}
	return out
}

// The example from the M3 plan: t2 depends on t1 and both write index.html.
func examplePlan() ([]Task, []Criterion, []string) {
	tasks := []Task{
		{ID: "t1", Title: "Due dates and overdue styling", Criteria: []string{"AC1", "AC2"}, Writes: []string{"src/todoStore.js", "src/app.js", "index.html", "styles.css", "test/todoStore.test.js", "test/page.test.js"}},
		{ID: "t2", Title: "Tag filter", Criteria: []string{"AC3"}, Writes: []string{"src/filters.js", "index.html", "test/filters.test.js"}, DependsOn: []string{"t1"}},
		{ID: "t3", Title: "JSON export", Criteria: []string{"AC4"}, Writes: []string{"src/export.js", "test/export.test.js"}},
	}
	files := []string{"index.html", "styles.css", "src/app.js", "src/todoStore.js", "package.json", "test/todoStore.test.js"}
	return tasks, crits("AC1", "AC2", "AC3", "AC4"), files
}

func mustLayout(t *testing.T, tasks []Task, cs []Criterion, files []string) PlanLayout {
	t.Helper()
	l, _, err := LayoutPlan(tasks, cs, files, 2)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func refused(t *testing.T, tasks []Task, cs []Criterion, files []string, want string) {
	t.Helper()
	_, _, err := LayoutPlan(tasks, cs, files, 2)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want refusal containing %q, got %v", want, err)
	}
}

func TestPlanExampleWaves(t *testing.T) {
	tasks, cs, files := examplePlan()
	l := mustLayout(t, tasks, cs, files)
	if want := [][]string{{"t1", "t3"}, {"t2"}}; !reflect.DeepEqual(l.Waves, want) {
		t.Fatalf("waves %v, want %v", l.Waves, want)
	}
	if !strings.Contains(l.Why["t2"], "after t1") {
		t.Fatalf("t2's reason: %q", l.Why["t2"])
	}
	if ok, why := Qualify(l, "auto", true); !ok {
		t.Fatalf("the example qualifies: %s", why)
	}
}

func TestPlanRefusesCycles(t *testing.T) {
	cs := crits("AC1", "AC2")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"b"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}, DependsOn: []string{"a"}},
	}, cs, nil, "cycle")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"a"}}}, cs, nil, "depends on itself")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"zz"}}}, cs, nil, `unknown task "zz"`)
}

func TestPlanRefusesCriterionOwnedTwice(t *testing.T) {
	cs := crits("AC1")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}},
		{ID: "b", Title: "B", Criteria: []string{"AC1"}, Writes: []string{"b.js"}},
	}, cs, nil, "AC1 belongs to both a and b")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC9"}, Writes: []string{"a.js"}}}, cs, nil, `unknown criterion "AC9"`)
}

func TestPlanRefusesBadTasks(t *testing.T) {
	cs := crits("AC1", "AC2")
	one := func(tk Task) []Task { return []Task{tk} }
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}}), cs, nil, "writes")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"../x.js"}}), cs, nil, "inside the repository")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"/etc/x"}}), cs, nil, "inside the repository")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{".ship/charter.json"}}), cs, nil, ".ship/")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{".git/config"}}), cs, nil, ".git/")
	refused(t, one(Task{ID: "a b", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}}), cs, nil, "task id")
	refused(t, one(Task{ID: "a", Criteria: []string{"AC1"}, Writes: []string{"a.js"}}), cs, nil, "title")
	refused(t, one(Task{ID: "a", Title: "A", Writes: []string{"a.js"}}), cs, nil, "criteria")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}},
		{ID: "a", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
	}, cs, nil, `task id "a" is used twice`)
}

func TestPlanRefusesSevenTasks(t *testing.T) {
	var tasks []Task
	var ids []string
	for i := 1; i <= 7; i++ {
		id := "AC" + itoa(i)
		ids = append(ids, id)
		tasks = append(tasks, Task{ID: "t" + itoa(i), Title: "T", Criteria: []string{id}, Writes: []string{"f" + itoa(i) + ".js"}})
	}
	refused(t, tasks, crits(ids...), nil, "at most 6 tasks")
	if _, _, err := LayoutPlan(tasks[:6], crits(ids[:6]...), nil, 2); err != nil {
		t.Fatalf("6 tasks are allowed: %v", err)
	}
}

func TestPlanSequencesOverlappingGlobs(t *testing.T) {
	files := []string{"src/a.js", "src/export.js", "lib/x.js"}
	tasks := []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"src/**"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"src/export.js"}},
	}
	l := mustLayout(t, tasks, crits("AC1", "AC2"), files)
	if want := [][]string{{"a"}, {"b"}}; !reflect.DeepEqual(l.Waves, want) {
		t.Fatalf("waves %v, want %v", l.Waves, want)
	}
	if !strings.Contains(l.Why["b"], "src/export.js") || !strings.Contains(l.Why["b"], "a") {
		t.Fatalf("b's reason names the shared path: %q", l.Why["b"])
	}
	// A glob also overlaps a path that doesn't exist yet but could match it.
	tasks[1].Writes = []string{"src/new/thing.js"}
	if l = mustLayout(t, tasks, crits("AC1", "AC2"), files); len(l.Waves) != 2 {
		t.Fatalf("a glob and a new path it could match are sequenced: %v", l.Waves)
	}
	// Two globs whose literal prefixes nest are treated as overlapping.
	tasks[1].Writes = []string{"src/lib/*.ts"}
	if l = mustLayout(t, tasks, crits("AC1", "AC2"), files); len(l.Waves) != 2 {
		t.Fatalf("nested glob prefixes are sequenced: %v", l.Waves)
	}
	// Disjoint globs share a wave.
	tasks[1].Writes = []string{"lib/**"}
	if l = mustLayout(t, tasks, crits("AC1", "AC2"), files); len(l.Waves) != 1 {
		t.Fatalf("disjoint globs share a wave: %v", l.Waves)
	}
}

func TestPlanSequencesSameNewFile(t *testing.T) {
	tasks := []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"src/util.js", "a.js"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js", "src/util.js"}},
	}
	l := mustLayout(t, tasks, crits("AC1", "AC2"), nil)
	if len(l.Waves) != 2 || !strings.Contains(l.Why["b"], "src/util.js") {
		t.Fatalf("two tasks creating the same file are sequenced: %v %v", l.Waves, l.Why)
	}
}

func TestPlanManifestTaskIsLeadFirst(t *testing.T) {
	tasks := []Task{
		{ID: "deps", Title: "Add the date library", Writes: []string{"package.json", "package-lock.json"}},
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"deps"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
	}
	l, norm, err := LayoutPlan(tasks, crits("AC1", "AC2"), []string{"package.json"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.LeadFirst, []string{"deps"}) || !norm[0].LeadFirst {
		t.Fatalf("lead-first %v, task %+v", l.LeadFirst, norm[0])
	}
	if want := [][]string{{"a", "b"}}; !reflect.DeepEqual(l.Waves, want) {
		t.Fatalf("a dependency on a lead-first task is met before wave 1: %v", l.Waves)
	}
	// Nested manifests and requirements files count too; a glob matching an existing manifest does.
	for _, w := range []string{"web/package.json", "go.sum", "requirements-dev.txt", "Cargo.toml", "pyproject.toml"} {
		_, n, err := LayoutPlan([]Task{{ID: "x", Title: "X", Criteria: []string{"AC1"}, Writes: []string{w}}}, crits("AC1"), nil, 2)
		if err != nil || !n[0].LeadFirst {
			t.Fatalf("%s should make the task lead-first: %v %+v", w, err, n)
		}
	}
	_, n, _ := LayoutPlan([]Task{{ID: "x", Title: "X", Criteria: []string{"AC1"}, Writes: []string{"*.json"}}}, crits("AC1"), []string{"package.json"}, 2)
	if !n[0].LeadFirst {
		t.Fatal("a glob matching package.json makes the task lead-first")
	}
}

func TestPlanThirdParallelTaskSpills(t *testing.T) {
	tasks := []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
		{ID: "c", Title: "C", Criteria: []string{"AC3"}, Writes: []string{"c.js"}},
	}
	l := mustLayout(t, tasks, crits("AC1", "AC2", "AC3"), nil)
	if want := [][]string{{"a", "b"}, {"c"}}; !reflect.DeepEqual(l.Waves, want) {
		t.Fatalf("waves %v, want %v", l.Waves, want)
	}
	if !strings.Contains(l.Why["c"], "2 Builders") {
		t.Fatalf("c's reason: %q", l.Why["c"])
	}
}

func TestPlanSerialTaskRunsAlone(t *testing.T) {
	tasks := []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, Serial: true},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
	}
	l := mustLayout(t, tasks, crits("AC1", "AC2"), nil)
	if len(l.Waves) != 2 || !strings.Contains(l.Why["b"], "serial") {
		t.Fatalf("a serial task never shares a wave: %v %v", l.Waves, l.Why)
	}
}

func TestPlanIntegrationCriteria(t *testing.T) {
	tasks, _, files := examplePlan()
	l := mustLayout(t, tasks, crits("AC1", "AC2", "AC3", "AC4", "AC5"), files)
	if !reflect.DeepEqual(l.Integration, []string{"AC5"}) {
		t.Fatalf("a criterion no task owns is an integration criterion: %v", l.Integration)
	}
}

func TestPlanQualification(t *testing.T) {
	// Three files in total: no crew.
	small := []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js", "a.test.js"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
	}
	l := mustLayout(t, small, crits("AC1", "AC2"), nil)
	if ok, why := Qualify(l, "auto", true); ok || !strings.Contains(why, "3 files") {
		t.Fatalf("a 3-file plan doesn't qualify: %v %q", ok, why)
	}
	// One task: no crew.
	one := []Task{{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js", "b.js", "c.js", "d.js", "e.js"}}}
	l = mustLayout(t, one, crits("AC1"), nil)
	if ok, why := Qualify(l, "auto", true); ok || !strings.Contains(why, "no wave has two tasks") {
		t.Fatalf("a one-task plan doesn't qualify: %v %q", ok, why)
	}
	tasks, cs, files := examplePlan()
	l = mustLayout(t, tasks, cs, files)
	if ok, why := Qualify(l, "off", true); ok || !strings.Contains(why, "parallel is off") {
		t.Fatalf("parallel off: %v %q", ok, why)
	}
	if ok, why := Qualify(l, "auto", false); ok || !strings.Contains(why, "Builder role") {
		t.Fatalf("role missing: %v %q", ok, why)
	}
}
