package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

const buildCheck = "#!/bin/sh\nif grep -q built built.txt 2>/dev/null && ! grep -q broken built.txt; then printf 'ok 1 - build\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\necho 'build: built.txt is missing or broken'\nfor i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25; do echo \"line $i\"; done\nexit 1\n"

func ratchetParts() []obj {
	var parts []obj
	for i, c := range []string{"alpha", "beta", "gamma", "delta"} {
		id := "P" + string(rune('1'+i))
		f := string(rune('a'+i)) + ".txt"
		p := obj{"id": id, "title": "Part " + id, "goal": "Do " + c, "sections": []string{"S3"}, "accept": []string{c + " works"},
			"tasks": []obj{ptask("T1", c, []string{f, "built.txt"}, ac("AC1", "./check.sh "+f+" "+c, 1))}}
		if i > 0 {
			p["depends_on"] = []string{"P" + string(rune('0'+i))}
		}
		parts = append(parts, p)
	}
	return parts
}

// 0.3.9 A1: a plan done check is advisory until it first passes, then it gates.
func TestM39RunCheckRatchet(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "build.sh", buildCheck)
	os.Chmod(filepath.Join(repo, "build.sh"), 0o755)
	sh(t, repo, "git add -A && git commit -qm build")
	home := t.TempDir()
	e := newEngine(t, home)
	intake, _ := specIntake(t, e, repo)
	in := RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, ratchetParts()), Context: []string{"S2"},
		DoneChecks: rawJSON(t, []obj{{"name": "build", "command": "./build.sh"}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatalf("record plan: %v", err)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P2 builder" {
		t.Fatalf("P1 must finish with the build check advisory: %+v", r)
	}
	p1 := stateOf(t, f.e, partItem(t, f, "P1")).LastFinish
	var adv string
	for _, l := range p1.Proof {
		if strings.HasPrefix(l, "advisory: `./build.sh` fails (expected until it first passes)") {
			adv = l
		}
	}
	if adv == "" || !strings.Contains(adv, "line 19") || strings.Contains(adv, "line 21") {
		t.Fatalf("P1 advisory note should show the first 20 lines once: %q", p1.Proof)
	}
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P3 builder" {
		t.Fatalf("P2 must finish advisory: %+v", r)
	}
	for _, l := range stateOf(t, f.e, partItem(t, f, "P2")).LastFinish.Proof {
		if strings.Contains(l, "advisory:") && strings.Contains(l, "line 1") {
			t.Fatalf("the output is shown once, not on P2: %q", l)
		}
	}
	f.build(t, r.Invoke[0], map[string]string{"c.txt": "gamma\n", "built.txt": "built\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P4 builder" {
		t.Fatalf("P3 makes the build pass: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"d.txt": "delta\n", "built.txt": "built broken\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P4 fix" {
		t.Fatalf("P4 breaks the build and must be refused: %+v", fix)
	}
	f.build(t, fix.Invoke[0], map[string]string{"built.txt": "built\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "done check build: pass on the files of") {
		t.Fatalf("report: %+v", d)
	}
	out, err := f.e.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "done check build: first passed in P3") {
		t.Fatalf("stats: %v\n%s", err, out)
	}
}

// The last part always gates, even when the check never passed before.
func TestM39RunCheckGatesLastPart(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "build.sh", buildCheck)
	os.Chmod(filepath.Join(repo, "build.sh"), 0o755)
	sh(t, repo, "git add -A && git commit -qm build")
	home := t.TempDir()
	e := newEngine(t, home)
	intake, _ := specIntake(t, e, repo)
	in := RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, twoParts()), Context: []string{"S2"},
		DoneChecks: rawJSON(t, []obj{{"name": "build", "command": "./build.sh"}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	designAndYes(t, e, intake)
	if _, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil {
		t.Fatal(err)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
	if fix := f.next(t, NextInput{}); fix.Step != "P2 fix" {
		t.Fatalf("the last part must be refused while the build fails: %+v", fix)
	}
}

func TestM39RunCheckApplies(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dc := func(cmd string) spec.DoneCheck { return spec.DoneCheck{Command: cmd} }
	write(t, root, "package.json", `{"scripts":{"test":"x"}}`)
	for cmd, want := range map[string]bool{
		"npm test": true, "npm run test": true, "npm run build": false, "pnpm run build": false, "yarn build": false,
		"yarn test": true, "npm run test:unit -- --ci": false, "npx vitest": true,
		"node scripts/check.mjs": false, "node -e \"1\"": true, "node --test": true, "npm ci": true, "make x": true,
	} {
		if got := runCheckApplies(root, dc(cmd)); got != want {
			t.Errorf("%q applies=%v, want %v", cmd, got, want)
		}
	}
	write(t, root, "package.json", `{"scripts":{"build":"x","test:unit":"y"}}`)
	write(t, root, "scripts/check.mjs", "")
	for cmd, want := range map[string]bool{"npm run build": true, "pnpm run build": true, "yarn build": true, "npm run test:unit": true, "node scripts/check.mjs": true, "npm test": false} {
		if got := runCheckApplies(root, dc(cmd)); got != want {
			t.Errorf("%q applies=%v, want %v", cmd, got, want)
		}
	}
}

// wholeCheck is a whole-suite check: it fails while b.txt says broken.
const wholeCheck = "#!/bin/sh\nif grep -q broken b.txt 2>/dev/null; then echo 'whole suite: b.txt is broken'; printf 'not ok 1 - whole\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1; fi\nprintf 'ok 1 - whole\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0\n"

// 0.3.7 F6: the approved plan's done checks gate every part of the run, and a failure
// reaches the Builder's fix packet with its output.
func TestM37PlanDoneChecksGateParts(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "whole.sh", wholeCheck)
	os.Chmod(filepath.Join(repo, "whole.sh"), 0o755)
	sh(t, repo, "git add -A && git commit -qm whole")
	home := t.TempDir()
	e := newEngine(t, home)
	intake, _ := specIntake(t, e, repo)
	in := RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, twoParts()), Context: []string{"S2"},
		DoneChecks: rawJSON(t, []obj{{"name": "whole", "command": "./whole.sh"}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatalf("record plan: %v", err)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P2 builder" {
		t.Fatalf("P1 should pass the whole check: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta broken\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P2 fix" {
		t.Fatalf("the run check must fail P2's finish: %+v", fix)
	}
	if _, txt := f.handed(t, fix); !strings.Contains(txt, "done check whole") || !strings.Contains(txt, "b.txt is broken") {
		t.Fatalf("fix file:\n%s", txt)
	}
	f.build(t, fix.Invoke[0], map[string]string{"b.txt": "beta\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("after the fix: %+v", d)
	}
}

func TestM37RunCheckNeedsItsStack(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if runCheckApplies(root, spec.DoneCheck{Command: "flutter test"}) {
		t.Fatal("flutter test applies without pubspec.yaml")
	}
	write(t, root, "pubspec.yaml", "name: x\n")
	if !runCheckApplies(root, spec.DoneCheck{Command: "flutter test"}) {
		t.Fatal("flutter test should apply with pubspec.yaml")
	}
	if !runCheckApplies(root, spec.DoneCheck{Command: "make check"}) {
		t.Fatal("a check with no known marker always applies")
	}
	if runCheckApplies(root, spec.DoneCheck{Command: "./missing.sh"}) {
		t.Fatal("a missing script doesn't apply yet")
	}
}

// The charter's checks run too, and win on the same command.
func TestM37CharterChecksStillRun(t *testing.T) {
	t.Parallel()
	s := &State{Root: t.TempDir(), RunChecks: []spec.DoneCheck{{Name: "a", Command: "make a"}, {Name: "dup", Command: "make b"}}}
	c := policyWithChecks("make b", "make c")
	var labels []string
	for _, ck := range checks(s, c) {
		labels = append(labels, ck.label+"="+ck.criterion.Check)
	}
	if got := strings.Join(labels, ","); got != "done check c0=make b,done check c1=make c,done check a=make a" {
		t.Fatalf("checks: %s", got)
	}
}

func policyWithChecks(cmds ...string) policy.Charter {
	var c policy.Charter
	for i, cmd := range cmds {
		c.DoneChecks = append(c.DoneChecks, policy.Check{Name: "c" + string(rune('0'+i)), Command: cmd})
	}
	return c
}

// `node --test` needs no package.json. SHIP took it for one that waits for it, never ran it
// and said SPEC VERIFIED all the same.
func TestPlanCheckRunsWithoutPackageJSON(t *testing.T) {
	t.Parallel()
	if !runCheckApplies(t.TempDir(), spec.DoneCheck{Command: "node --test"}) {
		t.Fatal("node --test waits for a file it doesn't need")
	}
}

// A plan check whose tool never got its file must stop the last part, not drop out.
func TestLastPartRunsEveryPlanCheck(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	in := RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, ratchetParts()[:2]), Context: []string{"S2"},
		DoneChecks: rawJSON(t, []obj{{"name": "test", "command": "cargo test --offline"}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	f.build(t, f.next(t, NextInput{}).Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r := f.next(t, NextInput{})
	if r.Step != "P2 builder" {
		t.Fatalf("there is no Cargo.toml yet, so P1 is done without the check: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
	if r = f.next(t, NextInput{}); r.Action == "done" || r.Step != "P2 fix" {
		t.Fatalf("the run ended although its approved check never ran: %+v", r)
	}
}
