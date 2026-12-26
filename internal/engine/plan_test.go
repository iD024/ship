package engine

import (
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

func refused(t *testing.T, tasks []Task, cs []Criterion, want string) {
	t.Helper()
	_, err := checkTasks(tasks, cs)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want refusal containing %q, got %v", want, err)
	}
}

func TestPlanRefusesCycles(t *testing.T) {
	t.Parallel()
	cs := crits("AC1", "AC2")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"b"}},
		{ID: "b", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}, DependsOn: []string{"a"}},
	}, cs, "cycle")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"a"}}}, cs, "depends on itself")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}, DependsOn: []string{"zz"}}}, cs, `unknown task "zz"`)
}

func TestPlanRefusesCriterionOwnedTwice(t *testing.T) {
	t.Parallel()
	cs := crits("AC1")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}},
		{ID: "b", Title: "B", Criteria: []string{"AC1"}, Writes: []string{"b.js"}},
	}, cs, "AC1 belongs to both a and b")
	refused(t, []Task{{ID: "a", Title: "A", Criteria: []string{"AC9"}, Writes: []string{"a.js"}}}, cs, `unknown criterion "AC9"`)
}

func TestPlanRefusesBadTasks(t *testing.T) {
	t.Parallel()
	cs := crits("AC1", "AC2")
	one := func(tk Task) []Task { return []Task{tk} }
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}}), cs, "writes")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"../x.js"}}), cs, "inside the repository")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"/etc/x"}}), cs, "inside the repository")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{".ship/charter.json"}}), cs, ".ship/")
	refused(t, one(Task{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{".git/config"}}), cs, ".git/")
	refused(t, one(Task{ID: "a b", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}}), cs, "task id")
	refused(t, one(Task{ID: "a", Criteria: []string{"AC1"}, Writes: []string{"a.js"}}), cs, "title")
	refused(t, one(Task{ID: "a", Title: "A", Writes: []string{"a.js"}}), cs, "criteria")
	refused(t, []Task{
		{ID: "a", Title: "A", Criteria: []string{"AC1"}, Writes: []string{"a.js"}},
		{ID: "a", Title: "B", Criteria: []string{"AC2"}, Writes: []string{"b.js"}},
	}, cs, `task id "a" is used twice`)
}

func TestPlanRefusesSevenTasks(t *testing.T) {
	t.Parallel()
	var tasks []Task
	var ids []string
	for i := 1; i <= 7; i++ {
		id := "AC" + itoa(i)
		ids = append(ids, id)
		tasks = append(tasks, Task{ID: "t" + itoa(i), Title: "T", Criteria: []string{id}, Writes: []string{"f" + itoa(i) + ".js"}})
	}
	refused(t, tasks, crits(ids...), "at most 6 tasks")
	if _, err := checkTasks(tasks[:6], crits(ids[:6]...)); err != nil {
		t.Fatalf("6 tasks are allowed: %v", err)
	}
}
