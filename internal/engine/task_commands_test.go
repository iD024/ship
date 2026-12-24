package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

// SHIP runs a task's scripts. Study site T6 had to run its generators to make
// images and JSON; a Builder writes text files and can't run a command, so the task never
// passed until the Lead took it over.

const (
	genScript = "mkdir -p public/img data\nfor i in 1 2 3; do printf '\\211PNG\\r\\n\\032\\n\\000%s' $i > public/img/$i.png; done\necho '{\"images\":3}' > data/index.json\n"
	genPNG    = "\x89PNG\r\n\x1a\n\x001"
)

func genTask() obj {
	t := ptask("T6", "Images", []string{"tools/gen.sh", "public/img/*.png", "data/index.json"},
		ac("AC8", "test $(ls public/img/*.png | wc -l) -eq 3", 1), ac("AC9", "grep -q '\"images\":3' data/index.json", 1))
	t["run"] = []obj{{"command": "sh tools/gen.sh"}}
	return t
}

func genPart() []obj {
	return []obj{{"id": "P1", "title": "Assets", "goal": "Make the images", "sections": []string{"S3"}, "accept": []string{"Items can be added"}, "tasks": []obj{genTask()}}}
}

// builderAt starts P1 and claims its one task as a Builder.
func (f *conductFx) builderAt(t *testing.T) (packet, text string) {
	t.Helper()
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 1 {
		t.Fatalf("%+v", r)
	}
	packet = reTk.FindString(r.Invoke[0].Message)
	text, err := f.b.BuilderPacket(ctx, packet)
	if err != nil {
		t.Fatal(err)
	}
	return packet, text
}

func (f *conductFx) writeAs(t *testing.T, packet, path, content string) {
	t.Helper()
	if _, err := f.b.BuilderWrite(ctx, packet, path, content); err != nil {
		t.Fatal(err)
	}
}

func TestM310BuilderTaskWithAGeneratorNeedsNoHelp(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, genPart())
	pk, text := f.builderAt(t)
	if !strings.Contains(text, "SHIP runs for you") || !strings.Contains(text, "`sh tools/gen.sh`") {
		t.Fatalf("the packet names the commands:\n%s", text)
	}
	f.writeAs(t, pk, "tools/gen.sh", genScript)
	out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"})
	if err != nil || strings.Count(out, "GREEN") != 2 || !strings.Contains(out, "sh tools/gen.sh") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", d)
	}
	if got := read(t, f.repo, "public/img/1.png"); got != genPNG {
		t.Fatalf("image in the checkout: %q", got)
	}
	names := strings.Join(treeNames(t, f.repo, "ship/shop"), " ")
	for _, want := range []string{"public/img/1.png", "public/img/3.png", "data/index.json", "tools/gen.sh"} {
		if !strings.Contains(names, want) {
			t.Fatalf("the part commit lacks %s: %s", want, names)
		}
	}
	noWaivers(t, f)
}

// A Builder that reports straight away, or after another edit, still gets its outputs made
// from the files as they are now.
func TestM310ReportRunsTheCommandsOnTheFinalFiles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, genPart())
	pk, _ := f.builderAt(t)
	f.writeAs(t, pk, "tools/gen.sh", genScript)
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || strings.Count(out, "GREEN") != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
	f.writeAs(t, pk, "tools/gen.sh", strings.Replace(genScript, "\"images\":3", "\"images\":3,\"v\":2", 1))
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("%+v", d)
	}
	if got := read(t, f.repo, "data/index.json"); !strings.Contains(got, `"v":2`) {
		t.Fatalf("stale output: %s", got)
	}
}

func TestM310AFailingCommandGoesBackToTheBuilder(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, genPart())
	pk, _ := f.builderAt(t)
	f.writeAs(t, pk, "tools/gen.sh", "echo 'boom: no palette'\nexit 3\n")
	out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"})
	if err != nil || !strings.Contains(out, "boom: no palette") || !strings.Contains(out, "sh tools/gen.sh") || strings.Contains(out, "GREEN") || strings.Contains(out, "AC8 `") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "boom: no palette") {
		t.Fatalf("report: %v", err)
	}
	f.writeAs(t, pk, "tools/gen.sh", genScript)
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("%+v", d)
	}
}

func TestM310OutputsOutsideTheTasksFilesArePutBack(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, genPart())
	before := read(t, f.repo, "check.sh")
	pk, _ := f.builderAt(t)
	f.writeAs(t, pk, "tools/gen.sh", genScript+"mkdir -p cache/x\necho x > cache/x/stray.txt\necho '# changed' >> check.sh\nrm lint.sh\n")
	out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"})
	if err != nil || strings.Count(out, "GREEN") != 2 || !strings.Contains(out, "cache/x/stray.txt") || !strings.Contains(out, "check.sh") || !strings.Contains(out, "lint.sh") {
		t.Fatalf("the Builder is told what was left out: %v\n%s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("%+v", d)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "cache")); err == nil || read(t, f.repo, "check.sh") != before || read(t, f.repo, "lint.sh") == "" {
		t.Fatal("files outside the task reached the checkout")
	}
	if names := strings.Join(treeNames(t, f.repo, "ship/shop"), " "); strings.Contains(names, "stray") {
		t.Fatalf("committed: %s", names)
	}
}

func TestM310LeadTaskRunsItsCommandsInTheCheckout(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, genPart())
	r := f.next(t, NextInput{})
	if r.Action != "do" || !strings.Contains(r.Do, "`sh tools/gen.sh`") || !strings.Contains(r.Do, "SHIP runs") {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "tools/gen.sh", "echo 'boom: no palette'\nexit 3\n")
	r = f.next(t, NextInput{Done: "T6"})
	if r.Action != "do" || !strings.Contains(r.Do, "boom: no palette") {
		t.Fatalf("the Lead gets the failure: %+v", r)
	}
	write(t, f.repo, "tools/gen.sh", genScript)
	d := f.next(t, NextInput{Done: "T6"})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || read(t, f.repo, "public/img/1.png") != genPNG {
		t.Fatalf("%+v", d)
	}
	noWaivers(t, f)
}

func TestM310RunCommandsAreInThePlanTheOwnerApproves(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	parts := genPart()
	parts[0]["setup"] = []obj{{"command": "npm ci"}}
	intake := bareIntake(t, e, repo, parts...)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	if ask := intakeNext(stateOf(t, e, intake)); !strings.Contains(ask, "`sh tools/gen.sh` (P1/T6)") || !strings.Contains(ask, "`npm ci` (P1)") {
		t.Fatalf("the message to the owner names the commands:\n%s", ask)
	}
	yes(t, e, intake)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("%v %+v", err, r)
	}
	if out := RenderFinish(r, handoff); !strings.Contains(out, "Run P1/T6 (") || !strings.Contains(out, "`sh tools/gen.sh`") {
		t.Fatalf("summary:\n%s", out)
	}
	if md := read(t, repo, "docs/ship/shop-plan.md"); !strings.Contains(md, "- SHIP runs after the files are written: `sh tools/gen.sh`") {
		t.Fatalf("plan file:\n%s", md)
	}
}

func TestM310RunCommandsFollowTheRules(t *testing.T) {
	t.Parallel()
	for cmd, why := range map[string]string{
		"sudo make": "sudo", "npm install sharp": "setup", "npm run dev": "dev server", "git push": "push", "node gen.mjs > /etc/x": "outside the repo", "sh tools/gen.sh": "",
	} {
		task := spec.Task{ID: "T1", Writes: []string{"a.txt"}, Run: []spec.SetupCmd{{Command: cmd}}}
		got := strings.Join(setupPlanProblems(t.TempDir(), spec.Plan{Parts: []spec.Part{{ID: "P1", Tasks: []spec.Task{task}}}}), "\n")
		if why == "" && got != "" || why != "" && (!strings.Contains(got, why) || !strings.Contains(got, "T1 run")) {
			t.Errorf("%q: want %q, got %q", cmd, why, got)
		}
	}
	if m := missingCommands(spec.Plan{Parts: []spec.Part{{ID: "P1", Tasks: []spec.Task{{Run: []spec.SetupCmd{{Command: "no-such-tool-9 x"}}}}}}}); len(m) != 1 {
		t.Fatalf("missing commands: %v", m)
	}
}

func TestM310IntakeRefusesWhatABuilderCannotMake(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	write(t, repo, "public/old.png", "x")
	crit := func(cmd string) []spec.TaskCriterion {
		return []spec.TaskCriterion{{ID: "AC1", Expect: "x", Check: cmd}}
	}
	run := []spec.SetupCmd{{Command: "sh tools/gen.sh"}}
	for name, c := range map[string]struct {
		task   spec.Task
		setup  []spec.SetupCmd
		refuse string // part of the refusal, or "" for none
		flag   string // part of the note, or "" for none
	}{
		"binary output":            {task: spec.Task{Writes: []string{"public/logo.png"}, Criteria: crit("true")}, refuse: "public/logo.png"},
		"binary glob":              {task: spec.Task{Writes: []string{"tools/gen.sh", "public/img/*.webp"}, Criteria: crit("true")}, refuse: "public/img/*.webp"},
		"check on a binary":        {task: spec.Task{Writes: []string{"tools/gen.sh", "public/**"}, Criteria: crit("test -s public/logo.png")}, refuse: "public/logo.png"},
		"with run":                 {task: spec.Task{Writes: []string{"public/logo.png"}, Run: run, Criteria: crit("test -s public/logo.png")}},
		"with pre":                 {task: spec.Task{Writes: []string{"public/logo.png"}, Pre: run, Criteria: crit("true")}, flag: "public/logo.png"},
		"with part setup":          {task: spec.Task{Writes: []string{"public/logo.png"}, Criteria: crit("true")}, setup: run, flag: "public/logo.png"},
		"already there":            {task: spec.Task{Writes: []string{"public/old.png"}, Criteria: crit("true")}, flag: "public/old.png"},
		"text only":                {task: spec.Task{Writes: []string{"src/a.ts", "public/logo.svg"}, Criteria: crit("grep -q x src/a.ts")}},
		"a script and a folder":    {task: spec.Task{Writes: []string{"scripts/gen.mjs", "public/img/**"}, Criteria: crit("node scripts/count.mjs public/img 12")}, flag: "public/img/**"},
		"check on an unknown file": {task: spec.Task{Writes: []string{"src/a.ts"}, Criteria: crit("grep -q 3 data/index.json")}, flag: "data/index.json"},
		"check on its own file":    {task: spec.Task{Writes: []string{"data/index.json"}, Criteria: crit("grep -q 3 data/index.json")}},
	} {
		c.task.ID, c.task.Title = "T1", "X"
		plan := spec.Plan{Parts: []spec.Part{{ID: "P1", Setup: c.setup, Tasks: []spec.Task{c.task}}}}
		probs, notes := outputProblems(repo, plan)
		p, n := strings.Join(probs, "\n"), strings.Join(notes, "\n")
		if (c.refuse != "") != (p != "") || !strings.Contains(p, c.refuse) || (c.flag != "") != (n != "") || !strings.Contains(n, c.flag) {
			t.Errorf("%s: refused %q, noted %q", name, p, n)
		}
		if p != "" && (!strings.Contains(p, `"run":[{"command":"`) || !strings.Contains(p, "P1") || !strings.Contains(p, "T1")) {
			t.Errorf("%s: no corrected example: %s", name, p)
		}
	}
	// A file another task makes is that task's business.
	plan := spec.Plan{Parts: []spec.Part{{ID: "P1", Tasks: []spec.Task{{ID: "T1", Writes: []string{"public/logo.png"}, Run: run}, {ID: "T2", Writes: []string{"a.ts"}, Criteria: crit("test -s public/logo.png")}}}}}
	if probs, notes := outputProblems(repo, plan); len(probs)+len(notes) != 0 {
		t.Fatalf("%v %v", probs, notes)
	}
}

func TestM310IntakeSaysSoWhenThePlanIsRecorded(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	parts := genPart()
	delete(parts[0]["tasks"].([]obj)[0], "run")
	out, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, parts), Context: []string{"S2"}})
	if err != nil || !strings.Contains(out, "Still needed before ship_finish") || !strings.Contains(out, `"run":[{"command":`) {
		t.Fatalf("%v\n%s", err, out)
	}
	designAndYes(t, e, intake)
	r, _, err := e.Finish(ctx, FinishInput{Item: intake})
	if err != nil || r.Status == StAnswered || !strings.Contains(strings.Join(r.Missing, "\n"), "public/img/*.png") {
		t.Fatalf("%v %+v", err, r)
	}
	parts[0]["tasks"].([]obj)[0]["writes"] = []string{"tools/gen.sh", "public/img/**", "data/index.json"}
	parts[0]["tasks"].([]obj)[0]["criteria"] = []obj{ac("AC8", "sh tools/count.sh public/img 3", 1)}
	out, err = e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, parts)})
	if err != nil || strings.Contains(out, "Still needed") || !strings.Contains(out, "public/img/**") {
		t.Fatalf("an unclear case is a note, not a refusal: %v\n%s", err, out)
	}
}

// In the checkout SHIP can't tell the command's stray files from the owner's own edits, so
// it leaves them and says so.
func TestM310LeadCommandsNeverUndoFilesInTheCheckout(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, genPart())
	f.next(t, NextInput{})
	write(t, f.repo, "tools/gen.sh", genScript+"echo x > stray.txt\n")
	d := f.next(t, NextInput{Done: "T6"})
	if d.Action != "done" || !strings.Contains(d.Say, "T6's commands also changed stray.txt") || read(t, f.repo, "stray.txt") != "x\n" {
		t.Fatalf("%+v", d)
	}
}
