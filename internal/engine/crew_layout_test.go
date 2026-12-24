package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

// Crew auto, the Builder's model and the Lead takeover.

const autoCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`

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

func TestM36CrewAutoCoupledPartGoesOneAtATime(t *testing.T) {
	t.Parallel()
	// Two tasks, two files: under CrewMinFiles, so auto runs them one at a time, and the
	// Lead builds them.
	f := newConduct(t, autoCharter, true, pairPart())
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Do, "2 files") {
		t.Fatalf("auto on a small part: %+v", r)
	}
}

func TestM36CrewAutoCleanSplitGoesParallel(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, []obj{crewPart()})
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 2 {
		t.Fatalf("auto on a clean 4-file split: %+v", r)
	}
	off := newConduct(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"off"}}`, true, []obj{crewPart()})
	if r := off.next(t, NextInput{}); r.Action != "do" {
		t.Fatalf("off never uses Builders: %+v", r)
	}
}

func TestM36CrewOnStillForcesParallel(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, pairPart())
	if r := f.next(t, NextInput{}); len(r.Invoke) != 2 {
		t.Fatalf("team.parallel on keeps parallel even for 2 files: %+v", r)
	}
}

func TestM36ParallelPartRule(t *testing.T) {
	t.Parallel()
	two := PlanLayout{Waves: [][]string{{"T1", "T2"}}, Files: 4}
	tasks := []Task{{ID: "T1", Produces: []string{"A"}}, {ID: "T2", Consumes: []string{"A"}}}
	if ok, _ := ParallelPart(two, tasks, "auto", nil); !ok {
		t.Error("clean split should be parallel")
	}
	if ok, why := ParallelPart(two, []Task{{ID: "T1"}, {ID: "T2", Consumes: []string{"Z"}}}, "auto", nil); ok || !strings.Contains(why, "Z") {
		t.Errorf("unowned interface: %v %q", ok, why)
	}
	if ok, why := ParallelPart(PlanLayout{Waves: [][]string{{"T1"}, {"T2"}}, Files: 9}, tasks, "auto", nil); ok || !strings.Contains(why, "two tasks") {
		t.Errorf("no 2-task wave: %v %q", ok, why)
	}
	if ok, why := ParallelPart(PlanLayout{Waves: two.Waves, Files: 3}, tasks, "auto", nil); ok || !strings.Contains(why, "3 files") {
		t.Errorf("few files: %v %q", ok, why)
	}
	if ok, _ := ParallelPart(PlanLayout{Waves: two.Waves, Files: 1}, tasks, "on", nil); !ok {
		t.Error("on forces")
	}
	if ok, _ := ParallelPart(two, tasks, "off", nil); ok {
		t.Error("off never")
	}
}

func TestM36CharterBuilderModel(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"auto", "inherit", "flash"} {
		if _, err := policy.Parse([]byte(`{"schema":"ship.charter/1","team":{"builder_model":"` + v + `"}}`)); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	if _, err := policy.Parse([]byte(`{"schema":"ship.charter/1","team":{"builder_model":"gpt"}}`)); err == nil {
		t.Error("unknown builder_model must be refused")
	}
}

func liteFx(t *testing.T, charter string, parts []obj) *conductFx {
	t.Helper()
	f := newConduct(t, charter, true, parts)
	write(t, f.repo, ".agents/agents/ship-builder-lite.md", "name: ship-builder-lite\n")
	sh(t, f.repo, "git add -A && git commit -qm lite")
	return f
}

func TestM36SmallTaskUsesLiteAndEscalatesOnce(t *testing.T) {
	t.Parallel()
	f := liteFx(t, parallelCharter, twoParts()[:1])
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 1 || r.Invoke[0].Agent != "ship-builder-lite" {
		t.Fatalf("small task: %+v", r)
	}
	// The lite Builder misses its deadline: one extra attempt on ship-builder.
	f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	f.e.Now = func() time.Time { return time.Now().Add(30 * time.Minute) }
	defer func() { f.e.Now = time.Now }()
	r2 := f.next(t, NextInput{})
	if r2.Action != "invoke" || len(r2.Invoke) != 1 || r2.Invoke[0].Agent != "ship-builder" {
		t.Fatalf("escalation: %+v", r2)
	}
	c := partStateOf(t, f).Crew
	if len(c.Attempts) != 2 || c.Attempts[1].Reason != "escalate" || c.Attempts[0].Agent != "ship-builder-lite" || c.Attempts[1].Agent != "ship-builder" {
		t.Fatalf("attempts: %+v", c.Attempts)
	}
	if c.retriesLeft("T1") != leadRetries {
		t.Fatal("the escalation must not use the Lead's retry")
	}
	// Missing the deadline again is a normal retry, and stays on ship-builder.
	f.b.BuilderPacket(ctx, reTk.FindString(r2.Invoke[0].Message))
	f.e.Now = func() time.Time { return time.Now().Add(90 * time.Minute) }
	r3 := f.next(t, NextInput{})
	c = partStateOf(t, f).Crew
	if r3.Action != "invoke" || r3.Invoke[0].Agent != "ship-builder" || len(c.Attempts) != 3 || c.Attempts[2].Reason != "retry" {
		t.Fatalf("retry: %+v %+v", r3, c.Attempts)
	}
}

func TestM36LiteNeedsItsRoleAndSmallSafeTask(t *testing.T) {
	t.Parallel()
	// No lite role installed: the Builder.
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	if r := f.next(t, NextInput{}); r.Invoke[0].Agent != "ship-builder" {
		t.Fatalf("no lite role: %+v", r)
	}
	// A UI path: the Builder.
	ui := twoParts()[:1]
	ui[0]["tasks"] = []obj{ptask("T1", "Page", []string{"web/index.html"}, ac("AC1", "./check.sh web/index.html alpha", 1))}
	g := liteFx(t, parallelCharter, ui)
	if r := g.next(t, NextInput{}); r.Invoke[0].Agent != "ship-builder" {
		t.Fatalf("UI task: %+v", r)
	}
	// builder_model inherit: the Builder even for a small task.
	h := liteFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on","builder_model":"inherit"}}`, twoParts()[:1])
	if r := h.next(t, NextInput{}); r.Invoke[0].Agent != "ship-builder" {
		t.Fatalf("inherit: %+v", r)
	}
	// flash: lite even for a UI task.
	k := liteFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on","builder_model":"flash"}}`, ui)
	if r := k.next(t, NextInput{}); r.Invoke[0].Agent != "ship-builder-lite" {
		t.Fatalf("flash: %+v", r)
	}
}

func TestM36LeadTakeoverIsRecorded(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	write(t, f.repo, "a.txt", "the owner's own edit\n") // the Lead (or owner) edits an in-flight task's file
	a := f.next(t, NextInput{})
	tk := partStateOf(t, f).Takeovers
	if len(tk) != 1 || tk[0].Task != "T1" || len(tk[0].Files) != 1 || tk[0].Files[0] != "a.txt" {
		t.Fatalf("takeovers: %+v (result %+v)", tk, a)
	}
	if !strings.Contains(a.Say, "T1") || !strings.Contains(a.Say, "a.txt") {
		t.Fatalf("say: %q", a.Say)
	}
	f.next(t, NextInput{})
	if n := len(partStateOf(t, f).Takeovers); n != 1 {
		t.Fatalf("a repeat call must not record again: %d", n)
	}
	if read(t, f.repo, "a.txt") != "the owner's own edit\n" {
		t.Fatal("the checkout edit must survive")
	}
}
