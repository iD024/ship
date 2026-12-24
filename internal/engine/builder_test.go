package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iD024/ship/internal/snapshot"
)

// crewRepo is a small Node-free project whose checks are shell tests, so Builder runs
// work without a toolchain: AC1 checks a.txt, AC2 checks b.txt.
func crewRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, d, "check.sh", "#!/bin/sh\n# usage: check.sh FILE WANT (prints node --test TAP)\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' \"$1\"; exit 0; fi\nprintf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' \"$1\"; exit 1\n")
	os.Chmod(filepath.Join(d, "check.sh"), 0o755)
	write(t, d, "a.txt", "old\n")
	write(t, d, "b.txt", "old\n")
	write(t, d, "c.txt", "old\n")
	write(t, d, "d.txt", "old\n")
	sh(t, d, "git init -q && git config user.email t@t && git config user.name t && git add -A && git commit -qm init")
	return d
}

func crewCriteria() []Criterion {
	return []Criterion{
		{ID: "AC1", Expect: "a.txt says alpha", Check: "./check.sh a.txt alpha", ExpectRed: true},
		{ID: "AC2", Expect: "b.txt says beta", Check: "./check.sh b.txt beta", ExpectRed: true},
	}
}

func crewTasks() []Task {
	return []Task{
		{ID: "t1", Title: "Alpha", Criteria: []string{"AC1"}, Writes: []string{"a.txt", "c.txt"}},
		{ID: "t2", Title: "Beta", Criteria: []string{"AC2"}, Writes: []string{"b.txt", "d.txt"}},
	}
}

// issuePackets does by hand what ship_next's start of a wave does: a base from the snapshot, a
// worktree and a packet per task.
func issuePackets(t *testing.T, e *Engine, item string) map[string]string {
	t.Helper()
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	r := h.repo()
	if err := r.EnsureExclude(ctx); err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Compute(ctx, h.st.Root, nil, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base, err := r.Base(ctx, snap.Tree, "HEAD", "SHIP base")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.append("wave_started", "", WaveState{N: 1, Base: base, Tasks: []string{"t1", "t2"}}); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, tk := range h.st.Tasks {
		if err := r.Add(ctx, TW(e, h.st.Root, item, tk.ID), taskBranch(item, tk.ID), base, nil); err != nil {
			t.Fatal(err)
		}
		p, err := h.createTaskPacket(tk, 1, 1, base, "", "")
		if err != nil {
			t.Fatal(err)
		}
		out[tk.ID] = p.ID
	}
	return out
}

func crewItem(t *testing.T) (*Engine, *Engine, string, string, map[string]string) {
	t.Helper()
	repo := crewRepo(t)
	home := t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "standard")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria(), Tasks: crewTasks()}); err != nil {
		t.Fatal(err)
	}
	pk := issuePackets(t, e, item)
	return e, New(home, ActorBuilder), item, repo, pk
}

func TestBuilderClaimsPacketOnce(t *testing.T) {
	t.Parallel()
	e, b, item, repo, pk := crewItem(t)
	txt, err := b.BuilderPacket(ctx, pk["t1"])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# SHIP task packet " + pk["t1"], "Worktree: " + TW(e, repo, item, "t1"), "AC1: a.txt says alpha", "a.txt, c.txt", "DATA"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in:\n%s", want, txt)
		}
	}
	// The same server (session) may fetch it again; another may not.
	if _, err := b.BuilderPacket(ctx, pk["t1"]); err != nil {
		t.Fatalf("same session refetch: %v", err)
	}
	other := New(b.Home, ActorBuilder)
	if _, err := other.BuilderPacket(ctx, pk["t1"]); err == nil || !strings.Contains(err.Error(), "already claimed") {
		t.Fatalf("second claim: %v", err)
	}
	// A review packet id and a malformed id are refused.
	if _, err := b.BuilderPacket(ctx, "pk_01J00000000000000000"); err == nil {
		t.Fatal("a review packet isn't a task packet")
	}
}

func TestBuilderWriteGuard(t *testing.T) {
	t.Parallel()
	e, b, item, repo, pk := crewItem(t)
	wt := TW(e, repo, item, "t1")
	if _, err := b.BuilderWrite(ctx, pk["t1"], "a.txt", "alpha\n"); err == nil || !strings.Contains(err.Error(), "ship_packet first") {
		t.Fatalf("writes need a claim: %v", err)
	}
	if _, err := b.BuilderPacket(ctx, pk["t1"]); err != nil {
		t.Fatal(err)
	}
	if out, err := b.BuilderWrite(ctx, pk["t1"], "a.txt", "alpha\n"); err != nil || !strings.Contains(out, "Wrote a.txt") {
		t.Fatalf("%s %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(got) != "alpha\n" {
		t.Fatalf("worktree file %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(got) != "old\n" {
		t.Fatal("the checkout is untouched")
	}
	// An absolute path inside the worktree is fine.
	if _, err := b.BuilderWrite(ctx, pk["t1"], filepath.Join(wt, "c.txt"), "c\n"); err != nil {
		t.Fatal(err)
	}
	refusals := map[string]string{
		"b.txt":                          "isn't in this task's files",
		"../outside.txt":                 "outside your worktree",
		filepath.Join(repo, "a.txt"):     "outside your worktree",
		"/tmp/ship-escape.txt":           "outside your worktree",
		"sub/../../a.txt":                "outside your worktree",
		filepath.Join(wt, "..", "c.txt"): "outside your worktree",
		".ship/charter.json":             "isn't in this task's files",
	}
	for p, want := range refusals {
		if _, err := b.BuilderWrite(ctx, pk["t1"], p, "x"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: want %q, got %v", p, want, err)
		}
	}
	// A symlink in the write set that leads outside is refused.
	os.Remove(filepath.Join(wt, "c.txt"))
	os.Symlink(filepath.Join(repo, "c.txt"), filepath.Join(wt, "c.txt"))
	if _, err := b.BuilderWrite(ctx, pk["t1"], "c.txt", "x"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "c.txt")); string(got) != "old\n" {
		t.Fatal("nothing written through the symlink")
	}
	// Edits replace exactly one occurrence.
	if _, err := b.BuilderEdit(ctx, pk["t1"], "a.txt", "alpha", "alpha!"); err != nil {
		t.Fatal(err)
	}
	b.BuilderWrite(ctx, pk["t1"], "a.txt", "x x\n")
	if _, err := b.BuilderEdit(ctx, pk["t1"], "a.txt", "x", "y"); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("two matches: %v", err)
	}
	if _, err := b.BuilderEdit(ctx, pk["t1"], "a.txt", "zzz", "y"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("no match: %v", err)
	}
}

func TestBuilderRunsOnlyItsCriteria(t *testing.T) {
	t.Parallel()
	e, b, item, _, pk := crewItem(t)
	b.BuilderPacket(ctx, pk["t1"])
	if _, err := b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "AC1", Command: "echo hi > /tmp/x"}); err == nil || !strings.Contains(err.Error(), "only their criteria") {
		t.Fatalf("free command: %v", err)
	}
	if _, err := b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "AC2"}); err == nil || !strings.Contains(err.Error(), "isn't this task's") {
		t.Fatalf("foreign criterion: %v", err)
	}
	out, err := b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "AC1", Purpose: "red"})
	if err != nil || !strings.Contains(out, "valid RED recorded") {
		t.Fatalf("red: %s %v", out, err)
	}
	b.BuilderWrite(ctx, pk["t1"], "a.txt", "alpha\n")
	out, err = b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "all"})
	if err != nil || !strings.Contains(out, "GREEN on your worktree") {
		t.Fatalf("green: %s %v", out, err)
	}
	// The Builder's RED is the criterion's RED for the Lead; its GREEN proves nothing there.
	h, _ := e.open(item, false, false)
	snap, _ := h.snapshot(ctx)
	st := statusOf(h.st, h.st.Criteria[0], snap.ID, nil)
	if st.red == nil || st.current != nil {
		t.Fatalf("red %v current %v", st.red, st.current)
	}
	a := h.st.Crew.Current("t1")
	if len(a.Runs) != 2 || a.Writes != 1 || a.LastSide.IsZero() {
		t.Fatalf("attempt %+v", a)
	}
}

func TestBuilderSupersededAndLate(t *testing.T) {
	t.Parallel()
	e, b, item, _, pk := crewItem(t)
	b.BuilderPacket(ctx, pk["t1"])
	h, _ := e.open(item, true, false)
	tk := h.st.Tasks[0]
	if _, err := h.createTaskPacket(tk, 1, 2, h.st.Crew.Base, "retry", "the first attempt stalled"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.BuilderWrite(ctx, pk["t1"], "a.txt", "x"); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("superseded: %v", err)
	}
	// Past the deadline.
	b.BuilderPacket(ctx, pk["t2"])
	b.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if _, err := b.BuilderPacket(ctx, pk["t2"]); err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("late: %v", err)
	}
}

// Two Builders on one server process run their checks at the same time.
func TestBuildersRunConcurrently(t *testing.T) {
	t.Parallel()
	_, b, _, _, pk := crewItem(t)
	b.BuilderPacket(ctx, pk["t1"])
	b.BuilderPacket(ctx, pk["t2"])
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, tk := range []string{"t1", "t2"} {
		wg.Add(1)
		go func(i int, tk string) {
			defer wg.Done()
			_, errs[i] = b.BuilderRun(ctx, BuilderRunInput{Packet: pk[tk], Criterion: "all", Purpose: "red"})
		}(i, tk)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuilderReportChecks(t *testing.T) {
	t.Parallel()
	e, b, item, repo, pk := crewItem(t)
	p := pk["t1"]
	b.BuilderPacket(ctx, p)
	wt := TW(e, repo, item, "t1")
	// No RED yet, and no GREEN.
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "AC1 has no RED") {
		t.Fatalf("missing RED: %v", err)
	}
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1", Purpose: "red"})
	b.BuilderWrite(ctx, p, "a.txt", "alpha\n")
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "AC1 has no GREEN") {
		t.Fatalf("missing GREEN: %v", err)
	}
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1"})
	// A file outside the write set, changed by other means (a test, a host tool).
	write(t, wt, "b.txt", "sneaky\n")
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "Files outside this task: b.txt") {
		t.Fatalf("outside: %v", err)
	}
	write(t, wt, "b.txt", "old\n")
	// An edit after GREEN makes the report wait for a fresh GREEN.
	b.BuilderWrite(ctx, p, "c.txt", "new\n")
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "no GREEN on your worktree as it is now") {
		t.Fatalf("stale green: %v", err)
	}
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1"})
	// Deleting an allowed file is fine.
	os.Remove(filepath.Join(wt, "c.txt"))
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1"})
	out, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "a.txt says alpha", Risks: "none"})
	if err != nil || !strings.Contains(out, "Report accepted for t1") {
		t.Fatalf("%s %v", out, err)
	}
	h, _ := e.open(item, false, false)
	a := h.st.Crew.Current("t1")
	if a.Report == nil || a.Report.Commit == "" || len(a.Rejections) != 4 || strings.Join(a.Report.Files, ",") != "a.txt,c.txt" {
		t.Fatalf("attempt %+v report %+v", a, a.Report)
	}
	if got := strings.TrimSpace(sh2(t, repo, "git log -1 --format=%an "+a.Report.Commit)); got != "SHIP builder" {
		t.Fatalf("author %q", got)
	}
	// A second report is refused.
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "again"}); err == nil || !strings.Contains(err.Error(), "already reported") {
		t.Fatalf("second report: %v", err)
	}
}

func sh2(t *testing.T, dir, cmd string) string {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v %s", cmd, err, out)
	}
	return string(out)
}
