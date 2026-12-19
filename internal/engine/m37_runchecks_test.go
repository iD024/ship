package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// wholeCheck is a whole-suite check: it fails while b.txt says broken.
const wholeCheck = "#!/bin/sh\nif grep -q broken b.txt 2>/dev/null; then echo 'whole suite: b.txt is broken'; printf 'not ok 1 - whole\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1; fi\nprintf 'ok 1 - whole\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0\n"

// 0.3.7 F6: the approved plan's done checks gate every part of the run, and a failure
// reaches the Builder's fix packet with its output.
func TestM37PlanDoneChecksGateParts(t *testing.T) {
	repo := partsRepo(t, partsCharter, true)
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
	f := &conductFx{e: e, b: New(home, ActorBuilder), repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P2 wave 1" {
		t.Fatalf("P1 should pass the whole check: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta broken\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P2 finish fix" {
		t.Fatalf("the run check must fail P2's finish: %+v", fix)
	}
	txt, err := f.b.BuilderPacket(ctx, reTk.FindString(fix.Invoke[0].Message))
	if err != nil || !strings.Contains(txt, "done check whole") || !strings.Contains(txt, "b.txt is broken") {
		t.Fatalf("fix packet: %v\n%s", err, txt)
	}
	f.build(t, fix.Invoke[0], false, map[string]string{"b.txt": "beta\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("after the fix: %+v", d)
	}
}

func TestM37RunCheckNeedsItsStack(t *testing.T) {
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
