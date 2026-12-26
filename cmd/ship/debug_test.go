package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/trace"
)

func TestDebugOnOffAndOwnerGuard(t *testing.T) {
	home := t.TempDir()
	e := engine.New(home, "user")
	if err := cmdDebug(context.Background(), e, []string{"off"}); err != nil {
		t.Fatal(err)
	}
	if !trace.LoadSettings(home).Off {
		t.Fatal("off not saved")
	}
	if err := cmdDebug(context.Background(), e, []string{"on", "--full"}); err != nil {
		t.Fatal(err)
	}
	s := trace.LoadSettings(home)
	if s.Off || !s.Full(time.Now()) || s.Deep(time.Now()) {
		t.Fatalf("settings %+v", s)
	}
	lead := engine.New(home, "lead")
	for _, sub := range []string{"on", "off", "clean", "dump"} {
		if err := cmdDebug(context.Background(), lead, []string{sub}); err == nil || !strings.Contains(err.Error(), "owner") {
			t.Errorf("%s by lead: %v", sub, err)
		}
	}
}

func TestCleanOnlyOld(t *testing.T) {
	home := t.TempDir()
	pdir := filepath.Join(home, "projects", "p1")
	old := time.Now().Add(-30 * 24 * time.Hour)
	mk := func(p string, aged bool) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		if aged {
			os.Chtimes(p, old, old)
		}
	}
	mk(filepath.Join(pdir, "trace.jsonl"), true)
	mk(filepath.Join(pdir, "trace.jsonl.1"), true)
	mk(filepath.Join(pdir, "trace.jsonl.2"), false)
	mk(filepath.Join(pdir, "crash", "a.txt"), true)
	mk(filepath.Join(pdir, "crash", "b.txt"), false)
	mk(filepath.Join(home, "trace-full", "d.jsonl"), true)
	mk(filepath.Join(pdir, "shots", "run_1", "J1-360.jpg"), true)
	mk(filepath.Join(pdir, "shots", "run_2", "J1-360.jpg"), false)
	mk(filepath.Join(pdir, "calls.jsonl"), true)
	mk(filepath.Join(pdir, "meter.jsonl"), true)
	n, _ := cleanOld(home, nil, 14*24*time.Hour, time.Now(), os.Stderr)
	if n != 4 {
		t.Fatalf("removed %d", n)
	}
	for _, keep := range []string{"trace.jsonl", "trace.jsonl.2", "crash/b.txt", "shots/run_2/J1-360.jpg", "calls.jsonl", "meter.jsonl"} {
		if _, err := os.Stat(filepath.Join(pdir, keep)); err != nil {
			t.Errorf("%s removed", keep)
		}
	}
	if d, err := parseAge("14d"); err != nil || d != 14*24*time.Hour {
		t.Errorf("parseAge %v %v", d, err)
	}
	if _, err := parseAge("72h"); err != nil {
		t.Error(err)
	}
}

func TestBundleSizeAndRedaction(t *testing.T) {
	root := t.TempDir()
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Skip("git missing")
	}
	os.MkdirAll(filepath.Join(root, ".ship"), 0o755)
	secret := "ghp_" + strings.Repeat("a1B2c3", 6)
	os.WriteFile(filepath.Join(root, ".ship", "charter.json"), []byte(`{"done_checks":["echo `+secret+`"]}`), 0o644)
	t0 := time.Now().Add(-time.Hour)
	in := &diagnose.Input{Root: root, Scope: "item it_1", Items: []diagnose.Item{{ID: "it_1", Status: "building"}},
		Failures: []diagnose.Failure{{Item: "it_1", Command: "go test", Tail: strings.Repeat("line "+secret+"\n", 200)}}}
	for i := 0; i < 3000; i++ {
		in.Lines = append(in.Lines, diagnose.Line{Line: trace.Line{TS: t0.Add(time.Duration(i) * time.Second), Kind: "call", Tool: "ship_record", Item: "it_1", Text: secret}})
	}
	in.Lines = append(in.Lines, diagnose.Line{Line: trace.Line{TS: t0, Kind: "hook", Role: "host", Event: "note", Text: secret}})
	in.Talk = []diagnose.Said{{TS: t0, Who: "SHIP asked", Text: "Which key?"}, {TS: t0.Add(time.Minute), Who: "you wrote", Text: secret}}
	in.TalkNote, in.Tokens = "no conversation found", "Tokens\n  Lead: 4 million\n"
	p, err := writeBundle(context.Background(), root, in, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if len(b) > bundleMax {
		t.Errorf("bundle %d bytes", len(b))
	}
	if bytes.Contains(b, []byte(secret)) {
		t.Error("secret in bundle")
	}
	if !strings.Contains(string(b), "## Timeline") || !strings.Contains(string(b), "## Charter") {
		t.Error("sections missing")
	}
	for _, want := range []string{"## Questions and replies\n", "SHIP asked: Which key?", "you wrote: ", "no conversation found", "## Tokens\n", "Lead: 4 million"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the bundle lacks %q", want)
		}
	}
	if gi, _ := os.ReadFile(filepath.Join(root, ".ship", "debug", ".gitignore")); string(gi) != "*\n" {
		t.Error("no .gitignore")
	}
}

func TestWatchOneIteration(t *testing.T) {
	e := engine.New(t.TempDir(), "user")
	watchIterations, watchEvery = 1, time.Millisecond
	defer func() { watchIterations, watchEvery = 0, 2*time.Second }()
	// no project in the store: the loader says so; the command must not hang.
	_ = cmdWatch(context.Background(), e, []string{"--project", t.TempDir()})
}

func TestWaitingOn(t *testing.T) {
	now := time.Now()
	in := &diagnose.Input{Items: []diagnose.Item{{ID: "it_1", Open: true}}}
	in.Lines = []diagnose.Line{{Line: trace.Line{TS: now.Add(-3 * time.Minute), Kind: "conduct", Event: "step", Action: "invoke", Packet: "handout:1"}}}
	if got := WaitingOn(in); !strings.HasPrefix(got, "waiting on the Builder for 3m") {
		t.Error(got)
	}
	in.Lines = append(in.Lines, diagnose.Line{Line: trace.Line{TS: now.Add(-41 * time.Second), Kind: "run", Event: "start", RunID: "r", Command: "flutter test x"}})
	if got := WaitingOn(in); !strings.HasPrefix(got, "flutter test running 4") {
		t.Error(got)
	}
}
