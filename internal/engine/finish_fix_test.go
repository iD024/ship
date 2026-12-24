package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// p1Check passes while a.txt says alpha and lib/c.txt (a later part's file) isn't bad.
// Its failure names the test, the file at fault and an earlier part's file.
const p1Check = "#!/bin/sh\nif grep -q alpha a.txt 2>/dev/null && ! grep -q bad lib/c.txt 2>/dev/null; then printf 'ok 1 - p1\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\n" +
	"echo 'FAIL test/p1_test.txt: the app broke in lib/c.txt (started from lib/main.txt)'\nprintf 'not ok 1 - p1\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n"

func regressionParts() []obj {
	p1 := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt", "lib/main.txt"}, ac("AC1", "./p1.sh", 1))}}
	p2 := obj{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "depends_on": []string{"P1"},
		"accept": []string{"Pay by card", "Receipt"},
		"tasks": []obj{
			ptask("T1", "Cee", []string{"lib/c.txt"}, ac("AC1", "./check.sh lib/c.txt cee", 1)),
			after(ptask("T2", "Beta", []string{"b.txt"}, ac("AC2", "./check.sh b.txt beta", 2)), "T1"),
		}}
	return []obj{p1, p2}
}

// 0.3.7 F3: when a part breaks an earlier part's check, the fix packet carries that
// check's output, goes to the task that wrote the file at fault, may write every file
// of the part and the earlier part's named source file, and never the earlier test.
func TestM37FinishFixRegressionPacket(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, parallelCharter, true, regressionParts(), map[string]string{"p1.sh": p1Check})
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n", "lib/main.txt": "main\n"})
	r = f.next(t, NextInput{})
	if r.Step != "P2 wave 1" {
		t.Fatalf("P2 should start: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"lib/c.txt": "cee bad\n"})
	r = f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	fix := f.next(t, NextInput{})
	if fix.Action != "invoke" || fix.Step != "P2 finish fix" || !strings.Contains(fix.Invoke[0].Message, "task T1") {
		t.Fatalf("want a fix for T1 (the writer of lib/c.txt): %+v", fix)
	}
	pk := reTk.FindString(fix.Invoke[0].Message)
	txt, err := f.b.BuilderPacket(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Earlier part P1", "the app broke in lib/c.txt", "lib/main.txt", "b.txt", "Earlier parts' tests are read-only"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("fix packet lacks %q:\n%s", want, txt)
		}
	}
	withHandle(t, f.e, stateItemOf(t, f, "P2"), func(h *handle) {
		a := h.st.Crew.Latest("T1")
		if a == nil || a.Reason != "finish_fix" {
			t.Fatalf("latest T1 attempt: %+v", a)
		}
		ws := strings.Join(packetWrites(t, h, a.Packet), ",")
		for _, want := range []string{"lib/c.txt", "b.txt", "lib/main.txt"} {
			if !strings.Contains(ws, want) {
				t.Fatalf("writes %s lack %s", ws, want)
			}
		}
		if strings.Contains(ws, "test/p1_test.txt") {
			t.Fatalf("an earlier part's test is writable: %s", ws)
		}
	})
	f.build(t, fix.Invoke[0], false, map[string]string{"lib/c.txt": "cee\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("after the fix: %+v", d)
	}
}

func stateItemOf(t *testing.T, f *conductFx, part string) string {
	t.Helper()
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" && st.SpecPart == part {
			return st.Item
		}
	}
	t.Fatalf("no item for %s", part)
	return ""
}

func TestM37NamedFilesResolvesTraceForms(t *testing.T) {
	t.Parallel()
	files := []string{"lib/features/timer/data/repo.dart", "lib/main.dart", "test/core/app_test.dart", "README.md"}
	tail := "#0 Repo.load (package:iron_log/features/timer/data/repo.dart:35:20)\n" +
		"/root/x/test/core/app_test.dart:12: failed\nsee lib/main.dart:3 and main.dart and docs/nowhere.md"
	got := strings.Join(namedFiles(tail, "/root/x", files), ",")
	if got != "lib/features/timer/data/repo.dart,test/core/app_test.dart,lib/main.dart" {
		t.Fatalf("named: %s", got)
	}
}

// packetWrites reads a task packet's writes from the store.
func packetWrites(t *testing.T, h *handle, packet string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.e.projectDir(h.pid), "packets", packet+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var p TaskPacket
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p.Writes
}
