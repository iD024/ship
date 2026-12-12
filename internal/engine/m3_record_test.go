package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/record"
)

// todoRepo is a small web project shaped like the M3 example plan.
func todoRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range []string{"index.html", "styles.css", "src/app.js", "src/todoStore.js", "test/todoStore.test.js"} {
		write(t, d, f, "// "+f+"\n")
	}
	write(t, d, "package.json", "{\"name\":\"todo\"}\n")
	sh(t, d, "git init -q && git config user.email t@t && git config user.name t && git add -A && git commit -qm init")
	return d
}

func exampleRecord(item string) RecordInput {
	tasks, cs, _ := examplePlan()
	for i := range cs {
		cs[i].Check = "node --test test/" + cs[i].ID + ".test.js"
		cs[i].ExpectRed = true
	}
	return RecordInput{Item: item, Kind: "criteria", Criteria: cs, Tasks: tasks}
}

func planEvents(t *testing.T, e *Engine, item string) []record.Event {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	evs, _, err := h.log.Events()
	if err != nil {
		t.Fatal(err)
	}
	var out []record.Event
	for _, ev := range evs {
		if ev.Kind == "plan" {
			out = append(out, ev)
		}
	}
	return out
}

// M3 Day 2: tasks sent with the criteria are validated, laid out in waves and recorded
// on the plan event beside steps derived from them, in the same call.
func TestRecordCriteriaWithTasks(t *testing.T) {
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	out, err := e.Record(ctx, exampleRecord(item))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Recorded criteria.", "Plan: 3 task(s) in 2 wave(s).", "- Wave 1: t1 Due dates and overdue styling; t3 JSON export", "- Wave 2: t2 Tag filter (after t1)", "Crew: unavailable (the Builder role isn't installed for this repository)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	h, _ := e.open(item, false, false)
	if len(h.st.Tasks) != 3 || h.st.Tasks[1].DependsOn[0] != "t1" || len(h.st.Criteria) != 4 {
		t.Fatalf("state: tasks %+v criteria %d", h.st.Tasks, len(h.st.Criteria))
	}
	if len(h.st.Plan) != 3 || h.st.Plan[0].ID != "t1" || h.st.Plan[0].Title != "Due dates and overdue styling" {
		t.Fatalf("steps derived from tasks: %+v", h.st.Plan)
	}
	// An older binary reads "steps" from the same event and ignores "tasks".
	evs := planEvents(t, e, item)
	if len(evs) != 1 {
		t.Fatalf("one plan event, got %d", len(evs))
	}
	var old struct {
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal(evs[0].Payload, &old); err != nil || len(old.Steps) != 3 {
		t.Fatalf("older readers see the steps: %v %+v", err, old)
	}
}

// With the role installed the example plan qualifies.
func TestRecordTasksCrewAvailableWithRole(t *testing.T) {
	repo := todoRepo(t)
	write(t, repo, ".agents/agents/ship-builder.md", "---\nname: ship-builder\n---\n")
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	out, err := e.Record(ctx, exampleRecord(item))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Crew: available.") {
		t.Fatalf("%s", out)
	}
}

// An invalid plan refuses the whole call: the criteria sent with it aren't recorded.
func TestRecordInvalidTasksRecordsNothing(t *testing.T) {
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	in := exampleRecord(item)
	in.Tasks[0].DependsOn = []string{"t2"} // t1 -> t2 -> t1
	if _, err := e.Record(ctx, in); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("want a cycle refusal, got %v", err)
	}
	h, _ := e.open(item, false, false)
	if len(h.st.Criteria) != 0 || len(h.st.Tasks) != 0 {
		t.Fatalf("nothing recorded: %+v %+v", h.st.Criteria, h.st.Tasks)
	}
}

// kind=plan carries tasks alone, against criteria recorded earlier; a later steps-only
// plan replaces the tasks.
func TestRecordPlanWithTasksThenSteps(t *testing.T) {
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	in := exampleRecord(item)
	tasks := in.Tasks
	in.Tasks = nil
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Recorded plan.") || !strings.Contains(out, "Plan: 3 task(s) in 2 wave(s).") {
		t.Fatalf("%s", out)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Steps: []Step{{Title: "Do it all"}}}); err != nil {
		t.Fatal(err)
	}
	h, _ := e.open(item, false, false)
	if len(h.st.Tasks) != 0 || len(h.st.Plan) != 1 {
		t.Fatalf("a steps-only plan replaces the tasks: %+v %+v", h.st.Tasks, h.st.Plan)
	}
	// Tasks and steps together are ambiguous.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Tasks: tasks, Steps: []Step{{Title: "x"}}}); err == nil || !strings.Contains(err.Error(), "tasks or steps") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

// A task's unknown criterion is refused with the fix.
func TestRecordTasksUnknownCriterion(t *testing.T) {
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	in := exampleRecord(item)
	in.Tasks[2].Criteria = []string{"AC9"}
	if _, err := e.Record(ctx, in); err == nil || !strings.Contains(err.Error(), `unknown criterion "AC9"`) {
		t.Fatalf("got %v", err)
	}
}
