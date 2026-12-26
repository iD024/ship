package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

// The schema of ship_record leaves the fields of a spec plan out, so each of them must be
// recordable from a file: all in one, and one alone after the plan.
func TestSpecFieldsGoThroughAFile(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	record := func(kind, file, body string) string {
		t.Helper()
		write(t, repo, file, body)
		out, err := e.Record(ctx, RecordInput{Item: item, Kind: kind, File: file})
		if err != nil || strings.Contains(out, "NOT RECORDED") {
			t.Fatalf("%s: %v\n%s", body, err, out)
		}
		return out
	}
	plan := func() spec.Plan { return stateOf(t, e, item).SpecPlan }

	record("plan", "docs/ship/plan.json", `{"parts":[{"id":"P1","title":"One","goal":"g","sections":["S1"],"accept":["a","b"],"setup":[{"command":"true"}],
		"tasks":[{"id":"T1","title":"t","writes":["a.txt"],"criteria":[{"id":"AC1","expect":"a","check":"true","covers":[1]}]}]}],
		"context":["S1"],"questions":[{"id":"Q1","text":"q?","assume":"x"}],"constraints":["c"],"done_checks":[{"name":"t","command":"true"}],
		"gaps":[{"id":"G1","kind":"state","text":"g","recommended":"r"}],"manual":[2],"extras":[{"id":"E1","text":"x"}]}`)
	p := plan()
	if len(p.Parts) != 1 || len(p.Parts[0].Tasks) != 1 || len(p.Context) != 1 || len(p.Questions) != 1 || len(p.Constraints) != 1 || len(p.DoneChecks) != 1 || len(p.Gaps) != 1 || len(p.Extras) != 1 || !slices.Equal(p.Manual, []int{2}) {
		t.Fatalf("the whole plan in one file: %+v", p)
	}

	record("gap", "docs/ship/gap.json", `{"gaps":[{"id":"G2","kind":"data","text":"one more","recommended":"r","changes_build":true}]}`)
	if p = plan(); len(p.Gaps) != 2 || p.Question("Q902") == nil {
		t.Fatalf("one gap after the plan: %+v", p)
	}
	record("plan", "docs/ship/question.json", `{"questions":[{"id":"Q2","text":"another?","assume":"y"}]}`)
	if p = plan(); p.Question("Q2") == nil || p.Question("Q1") == nil || len(p.Parts) != 1 {
		t.Fatalf("one question after the plan: %+v", p)
	}
	for _, c := range []struct {
		body string
		got  func(spec.Plan) any
		want string
	}{
		{`{"manual":[1]}`, func(p spec.Plan) any { return p.Manual }, `[1]`},
		{`{"constraints":["other"]}`, func(p spec.Plan) any { return p.Constraints }, `["other"]`},
		{`{"done_checks":[{"name":"t","command":"false"}]}`, func(p spec.Plan) any { return p.DoneChecks }, `[{"name":"t","command":"false"}]`},
		{`{"context":["S2"]}`, func(p spec.Plan) any { return p.Context }, `["S2"]`},
	} {
		record("plan", "docs/ship/plan.json", c.body)
		if b, _ := json.Marshal(c.got(plan())); string(b) != c.want {
			t.Errorf("%s alone: got %s, want %s", c.body, b, c.want)
		}
	}
	record("design", "docs/ship/design.json", `{"text":"# Design\n\n## Stack\nText files."}`)
	if d := stateOf(t, e, item).SpecDesign; d == nil || !strings.Contains(d.Text, "## Stack") {
		t.Fatalf("the design from a file: %+v", d)
	}
}

// Whatever SHIP refuses or asks for in an intake, the Lead is sent to the file, not to a
// field the schema no longer shows.
func TestIntakeTextsSendTheLeadToTheFile(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, brief := specIntake(t, e, repo)
	said := map[string]string{"briefing": brief, "gap checklist": gapChecklist(spec.Plan{})}
	refuse := func(name string, in RecordInput) {
		in.Item = item
		out, err := e.Record(ctx, in)
		if err != nil {
			out += err.Error()
		}
		said[name] = out
	}
	refuse("empty plan", RecordInput{Kind: "plan"})
	refuse("empty gap", RecordInput{Kind: "gap"})
	refuse("tasks on an intake", RecordInput{Kind: "plan", Tasks: []Task{{ID: "t"}}})
	refuse("inline parts that arrived broken", RecordInput{Kind: "spec", Parts: json.RawMessage(`[true]`)})
	refuse("inline done checks that arrived broken", RecordInput{Kind: "spec", DoneChecks: json.RawMessage(`[true]`)})
	refuse("bad part", RecordInput{Kind: "spec", Parts: json.RawMessage(`[{"id":"one"}]`)})
	refuse("unknown question", RecordInput{Kind: "decision", Source: "user_chat", Text: "x", Ref: "Q7"})
	write(t, repo, "docs/ship/plan.json", `{"parts": [}`)
	refuse("broken file", RecordInput{Kind: "plan", File: "docs/ship/plan.json"})
	for name, text := range said {
		for _, f := range []string{"parts=", "gaps=", "questions=", "done_checks=", "constraints=", "context=", "manual="} {
			if strings.Contains(text, f) {
				t.Errorf("%s still shows %s inline:\n%s", name, f, text)
			}
		}
		if !strings.Contains(text, "file=") {
			t.Errorf("%s does not name the file:\n%s", name, text)
		}
	}
	if !strings.Contains(said["broken file"], `"parts"`) {
		t.Errorf("the example for an intake's plan shows no parts:\n%s", said["broken file"])
	}
}

// The App keeps one SHIP server for several conversations: the format of the plan file is in
// every briefing of an intake.
func TestEveryIntakeBriefingHasThePlanFormat(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, brief := specIntake(t, e, repo)
	if n := strings.Count(brief, spec.Format); n != 1 {
		t.Fatalf("the intake's briefing has the format %d times:\n%s", n, brief)
	}
	if again, err := e.Start(ctx, StartInput{Project: repo, Item: item}); err != nil || strings.Count(again, spec.Format) != 1 {
		t.Fatalf("resumed on the same server: %v\n%s", err, again)
	}
}
