package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
)

const briefTitle = "How to build (SHIP builder brief)"

func TestBriefTextIsSmallAndOnlyNamesBuilderTools(t *testing.T) {
	b := string(assets.Brief)
	if len(b) > 1600 || !strings.HasPrefix(b, briefTitle) {
		t.Fatalf("the brief is %d bytes (limit 1600): %.60q", len(b), b)
	}
	for _, tool := range []string{"ship_start", "ship_record", "ship_wave", "ship_finish", "ship_review_request", "ship_status"} {
		if strings.Contains(b, tool) {
			t.Fatalf("the brief names %s, which a Builder can't call", tool)
		}
	}
	if strings.Contains(string(assets.Skill), briefTitle) {
		t.Fatal("the brief must never be part of the skill")
	}
}

func TestBriefOffByDefaultAndNeverInTheBriefing(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"brief":"off"}`)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria()[:1]})
	if err != nil || strings.Contains(out, briefTitle) {
		t.Fatalf("brief off: %v\n%s", err, out)
	}
	write(t, repo, ".ship/charter.json", `{"brief":"on"}`)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "another", Mode: "build", Risk: "standard", Reason: "r"})
	if err != nil || strings.Contains(b, briefTitle) || strings.Contains(b, "builder brief") {
		t.Fatalf("the briefing must not carry the brief: %v\n%s", err, b)
	}
}

func TestSoloLeadGetsTheBriefOnceForBuildAndDebug(t *testing.T) {
	for _, mode := range []string{"build", "debug"} {
		repo := crewRepoWithRole(t)
		write(t, repo, ".ship/charter.json", `{"brief":"on"}`)
		e := newEngine(t, t.TempDir())
		item := start(t, e, repo, mode, "standard")
		out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria()[:1]})
		if err != nil || strings.Count(out, briefTitle) != 1 {
			t.Fatalf("%s: the first criteria result carries the brief once: %v\n%s", mode, err, out)
		}
		out, err = e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria()[1:]})
		if err != nil || strings.Contains(out, briefTitle) {
			t.Fatalf("%s: a later criteria record doesn't repeat it: %v\n%s", mode, err, out)
		}
	}
}

func TestBriefGoesToBuildersNotToTheCrewLead(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"brief":"on"}`)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria(), Tasks: crewTasks()})
	if err != nil || !strings.Contains(out, "Crew: available.") || strings.Contains(out, briefTitle) {
		t.Fatalf("a crew plan: the Lead doesn't get the brief: %v\n%s", err, out)
	}
	pk := issuePackets(t, e, item)
	b := New(e.Home, ActorBuilder)
	got, err := b.BuilderPacket(ctx, pk["t1"])
	if err != nil || !strings.Contains(got, "## "+briefTitle) || !strings.Contains(got, "the first option that fully works") && !strings.Contains(got, "Take the first option that fully works") {
		t.Fatalf("the Builder's packet carries the brief: %v\n%s", err, got)
	}
}

func TestBuilderPacketWithoutBriefIsUnchanged(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"brief":"off"}`)
	sh(t, repo, "git add -A && git commit -qm briefoff")
	f := newCrew(t, repo, crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	got, err := f.b.BuilderPacket(ctx, pk["t1"])
	if err != nil || strings.Contains(got, briefTitle) {
		t.Fatalf("brief off: %v\n%s", err, got)
	}
}

func TestBriefSettingIsValidated(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"brief":"sometimes"}`)
	e := newEngine(t, t.TempDir())
	if _, err := e.Start(ctx, StartInput{Project: repo, Request: "x", Mode: "build", Risk: "standard", Reason: "r"}); err == nil || !strings.Contains(err.Error(), `"brief"`) {
		t.Fatalf("a bad value is refused: %v", err)
	}
}

func TestManifestDepsAndNewDependencies(t *testing.T) {
	npm := func(deps string) string {
		return `{"name":"x","version":"1.0.0","dependencies":{` + deps + `},"devDependencies":{"jest":"^29"}}`
	}
	if d := manifestDeps("npm", npm(`"left-pad":"1.3.0"`)); !d["left-pad"] || !d["jest"] || d["x"] || d["1.0.0"] {
		t.Fatalf("npm: %v", d)
	}
	gomod := "module m\n\ngo 1.21\n\nrequire (\n\tgithub.com/a/b v1.2.3\n\tgithub.com/c/d v0.1.0 // indirect\n)\nrequire github.com/e/f v2.0.0\n"
	if d := manifestDeps("go", gomod); !d["github.com/a/b"] || !d["github.com/e/f"] || d["github.com/c/d"] {
		t.Fatalf("go: %v", d)
	}
	if d := manifestDeps("pip", "# c\nrequests==2.0\nFlask>=2\n-r other.txt\n"); !d["requests"] || !d["flask"] || len(d) != 2 {
		t.Fatalf("pip: %v", d)
	}
	cargo := "[package]\nname = \"x\"\n\n[dependencies]\nserde = \"1\"\ntokio = { version = \"1\" }\n\n[dependencies.rand]\nversion = \"0.8\"\n"
	if d := manifestDeps("cargo", cargo); !d["serde"] || !d["tokio"] || !d["rand"] || d["name"] || d["version"] {
		t.Fatalf("cargo: %v", d)
	}

	repo := fixture(t)
	write(t, repo, "package.json", npm(``))
	sh(t, repo, "git add -A && git commit -qm pkg")
	head := gitOut(t, repo, "rev-parse", "HEAD")
	write(t, repo, "package.json", npm(`"left-pad":"1.3.0"`))
	write(t, repo, "calc.go", buggy+"\n// edit\n")
	sh(t, repo, "git add -A && git commit -qm dep")
	r := (&handle{st: &State{Root: repo}}).repo()
	got := newDependencies(ctx, r, head, "HEAD")
	if len(got) != 1 || got[0] != "left-pad (package.json)" {
		t.Fatalf("new dependencies: %v", got)
	}
	if got := newDependencies(ctx, r, "HEAD", "HEAD"); len(got) != 0 {
		t.Fatalf("no change, no dependency: %v", got)
	}
}

func TestStatsShowChangeSizeAndNewDependency(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, "package.json", `{"name":"x","dependencies":{}}`)
	sh(t, repo, "git add -A && git commit -qm pkg")
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "a says alpha", Check: "./check.sh a.txt alpha", ExpectRed: true})
	if r := run(t, e, item, "./check.sh a.txt alpha", "red", "AC1"); r.Evidence.Verdict != "fail" {
		t.Fatalf("red: %+v", r.Evidence)
	}
	write(t, repo, "a.txt", "alpha\n")
	write(t, repo, "a.test.js", "test('a', () => {});\nconsole.log(1);\n")
	write(t, repo, "package.json", `{"name":"x","dependencies":{"left-pad":"1.3.0"}}`)
	if r := run(t, e, item, "./check.sh a.txt alpha", "green", "AC1"); r.Evidence.Verdict != "pass" {
		t.Fatalf("green: %+v", r.Evidence)
	}
	r := finish(t, e, item)
	if r.Status != StVerified || !strings.Contains(strings.Join(r.Proof, " "), "New dependency: left-pad (package.json)") {
		t.Fatalf("the finish notes the new dependency: %+v", r)
	}
	out, err := e.Stats(item)
	if err != nil || !strings.Contains(out, "Change: 3 file(s)") || !strings.Contains(out, "tests: 1 file(s), +2/-0 lines") || !strings.Contains(out, "New dependency: left-pad (package.json)") {
		t.Fatalf("stats: %v\n%s", err, out)
	}
}
