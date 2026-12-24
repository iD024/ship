package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/record"
)

var ctx = context.Background()

const buggy = "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a - b }\n"
const fixed = "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a + b }\n"
const addTest = "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif got := Add(2, 3); got != 5 {\n\t\tt.Fatalf(\"Add(2,3) = %d, want 5\", got)\n\t}\n}\n"

func fixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	d := t.TempDir()
	write(t, d, "go.mod", "module example.com/calc\n\ngo 1.21\n")
	write(t, d, "calc.go", buggy)
	sh(t, d, "git init -q && git config user.email t@t && git config user.name t && git add -A && git commit -qm init")
	return d
}

func write(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sh(t *testing.T, dir, cmd string) {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
}

func newEngine(t *testing.T, home string) *Engine {
	e := New(home, "lead")
	return e
}

var reItem = regexp.MustCompile(`it_[0-9A-Z]{20}`)

func start(t *testing.T, e *Engine, repo, mode, risk string) string {
	t.Helper()
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Fix Add: it subtracts", Mode: mode, Risk: risk, Reason: "one function, existing package"})
	if err != nil {
		t.Fatal(err)
	}
	id := reItem.FindString(b)
	if id == "" {
		t.Fatalf("no item id in briefing:\n%s", b)
	}
	return id
}

const check = "go test -run TestAdd ./..."

func crit(t *testing.T, e *Engine, item string) {
	t.Helper()
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "Add(2,3) == 5", Check: check, ExpectRed: true}}}); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, e *Engine, item, cmd, purpose, c string) *RunOutput {
	t.Helper()
	out, err := e.Run(ctx, RunInput{Item: item, Command: cmd, Purpose: purpose, Criterion: c}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func deadPID(t *testing.T) int {
	c := exec.Command("true")
	c.Run()
	return c.Process.Pid
}

// Acceptance 1 + 3 + 7: a real debug task from RED to verified, with a handoff.
func TestDebugTaskEndToEnd(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	red := run(t, e, item, check, "red", "AC1")
	if red.Evidence.Verdict != evidence.Fail || !evidence.IsValidRed(red.Evidence) {
		t.Fatalf("want valid RED, got %+v\n%s", red.Evidence, red.Tail)
	}
	if !strings.Contains(red.Next, "RED checkpoint for AC1 is in place") {
		t.Fatalf("next = %s", red.Next)
	}
	write(t, repo, "calc.go", fixed)
	green := run(t, e, item, check, "green", "AC1")
	if green.Evidence.Verdict != evidence.Pass {
		t.Fatalf("want pass: %+v\n%s", green.Evidence, green.Tail)
	}
	res, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "Add now adds; regression test added"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StVerified {
		t.Fatalf("status %s missing %v", res.Status, res.Missing)
	}
	// The finish reply carries the next step; the full handoff is one call away.
	if !strings.Contains(handoff, "Next: ") || strings.Contains(handoff, "## 1. Goal") {
		t.Fatalf("short finish reply:\n%s", handoff)
	}
	handoff, _ = e.Handoff(ctx, item)
	for _, h := range []string{"## 1. Goal", "## 2. Mode", "## 3. Plan", "## 4. What changed", "## 5. What has been proven", "## 6. Open questions", "## 7. Lessons", "## 8. Dead ends", "## 9. Recommended next step"} {
		if !strings.Contains(handoff, h) {
			t.Fatalf("handoff missing %q:\n%s", h, handoff)
		}
	}
	if !strings.Contains(handoff, "calc.go") || !strings.Contains(handoff, "RED AC1") || !strings.Contains(handoff, "GREEN AC1") {
		t.Fatalf("handoff lacks progress/evidence:\n%s", handoff)
	}
	// Chat claims don't change state; only Finish did. A second start is a new item.
	if _, err := e.Run(ctx, RunInput{Item: item, Command: "true"}, nil); err == nil {
		t.Fatal("verified item must not accept more runs")
	}
}

func TestFinishRefusesWithoutRed(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	write(t, repo, "calc.go", fixed)
	run(t, e, item, check, "green", "AC1")
	res, _, err := e.Finish(ctx, FinishInput{Item: item})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, "\n"), "no valid RED") {
		t.Fatalf("got %+v", res)
	}
}

// Acceptance 4: stale evidence after a code change is rejected.
func TestStaleEvidenceRejected(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	run(t, e, item, check, "red", "AC1")
	write(t, repo, "calc.go", fixed)
	run(t, e, item, check, "green", "AC1")
	// Change code after GREEN (breaks it again).
	write(t, repo, "calc.go", buggy)
	no := false
	res, _, err := e.Finish(ctx, FinishInput{Item: item, RunChecks: &no})
	if err != nil {
		t.Fatal(err)
	}
	m := strings.Join(res.Missing, "\n")
	if res.Status == StVerified || !strings.Contains(m, "stale proof does not count") {
		t.Fatalf("stale green must not count: %+v", res)
	}
	st, _ := e.Status(ctx, item, "")
	if !strings.Contains(st, "GREEN stale") {
		t.Fatalf("status must show stale:\n%s", st)
	}
	// With reruns, the engine runs the check on the current (broken) tree: still not verified.
	res, ho, _ := e.Finish(ctx, FinishInput{Item: item})
	if res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, "\n"), "is fail on the current snapshot") {
		t.Fatalf("broken tree must not verify: %+v", res)
	}
	// The handoff must describe the tree the finish attempt saw: a regression, not "all proven".
	if !strings.Contains(ho, "GREEN lost") || !strings.Contains(ho, "fails on the current tree") || strings.Contains(ho, "All criteria have current proof") {
		t.Fatalf("handoff after a failed finish must show the regression:\n%s", ho)
	}
	if !strings.Contains(strings.Join(res.Missing, "\n"), "want 5") {
		t.Fatalf("missing line should carry the assertion message: %+v", res.Missing)
	}
	write(t, repo, "calc.go", fixed)
	res, _, _ = e.Finish(ctx, FinishInput{Item: item})
	if res.Status != StVerified {
		t.Fatalf("fixed tree should verify: %+v", res)
	}
	ho, _ = e.Handoff(ctx, item)
	// Restoring the fixed content makes the earlier pass current again (content-addressed).
	if strings.Contains(ho, "GREEN stale") || !strings.Contains(ho, "GREEN ✓ current") {
		t.Fatalf("verified handoff must show current proof:\n%s", ho)
	}
}

// Acceptance 2 + 3: resume an interrupted task in a fresh session; the RED checkpoint survives.
func TestResumeInFreshSessionPreservesRed(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e1 := newEngine(t, home)
	e1.PID = deadPID(t) // the first conversation's MCP process is gone
	item := start(t, e1, repo, "debug", "routine")
	crit(t, e1, item)
	write(t, repo, "calc_test.go", addTest)
	run(t, e1, item, check, "red", "AC1")

	e2 := newEngine(t, home) // new process, new session
	b, err := e2.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b, item) || !strings.Contains(b, "RED ✓") || !strings.Contains(b, "RED checkpoint for AC1 is in place") {
		t.Fatalf("briefing:\n%s", b)
	}
	// Interrupted mid-fix in the next session too: tree changed since the RED.
	write(t, repo, "calc.go", "package calc\n\nfunc Add(a, b int) int { return a + b + 0 }\n")
	e3 := newEngine(t, home)
	e2.PID = deadPID(t)
	// e2's lease names the live test PID; simulate its death by rewriting the lease owner.
	forceLeaseOwner(t, home, item, deadPID(t))
	b, err = e3.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b, "files changed since the last recorded run: calc.go") || !strings.Contains(b, "RED checkpoint for AC1 is preserved") {
		t.Fatalf("briefing after change:\n%s", b)
	}
	out := run(t, e3, item, check, "green", "AC1")
	if out.Evidence.Verdict != evidence.Pass {
		t.Fatalf("%+v", out.Evidence)
	}
	res, _, _ := e3.Finish(ctx, FinishInput{Item: item})
	if res.Status != StVerified {
		t.Fatalf("%+v", res)
	}
}

func forceLeaseOwner(t *testing.T, home, item string, pid int) {
	m, _ := filepath.Glob(filepath.Join(home, "projects", "*", "items", item, "lease.json"))
	if len(m) != 1 {
		t.Fatal("lease not found")
	}
	b, _ := os.ReadFile(m[0])
	s := regexp.MustCompile(`"pid": \d+`).ReplaceAllString(string(b), `"pid": `+itoa(pid))
	os.WriteFile(m[0], []byte(s), 0o600)
}

func itoa(n int) string { return strings.TrimSpace(strings.Repeat(" ", 0) + fmtInt(n)) }
func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func TestLiveLeaseBlocksSecondSessionAndTakeoverFences(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e1 := newEngine(t, home)
	item := start(t, e1, repo, "debug", "routine")
	e2 := newEngine(t, home)
	_, err := e2.Start(ctx, StartInput{Project: repo, Item: item})
	var held *record.LeaseHeldError
	if !errors.As(err, &held) {
		t.Fatalf("want lease held, got %v", err)
	}
	if _, err := e2.Start(ctx, StartInput{Project: repo, Item: item, Takeover: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e1.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "late write"}); err == nil {
		t.Fatal("old session must be fenced after takeover")
	}
}

func TestSameFailureLoopIsStopped(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	for i := 0; i < 3; i++ {
		if out := run(t, e, item, check, "check", ""); out.Refused != "" {
			t.Fatalf("run %d refused early", i)
		}
	}
	out := run(t, e, item, check, "check", "")
	if !strings.Contains(out.Refused, "failed the same way 3 times") {
		t.Fatalf("4th identical failure must be refused: %+v", out)
	}
	e.Record(ctx, RecordInput{Item: item, Kind: "dead_end", Text: "rerunning without changes"})
	if out := run(t, e, item, check, "check", ""); out.Refused != "" {
		t.Fatal("after recording a dead end the run is allowed")
	}
}

func TestCommandPolicyAndHangs(t *testing.T) {
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	if out := run(t, e, item, "git push origin main", "check", ""); !strings.Contains(out.Refused, "Ask the user") {
		t.Fatalf("push must need approval: %+v", out)
	}
	if out := run(t, e, item, "npm run dev", "check", ""); !strings.Contains(out.Refused, "never ends") {
		t.Fatalf("dev server must be refused: %+v", out)
	}
	t0 := time.Now()
	out := run(t, e, item, "echo ok; sleep 600 &", "explore", "")
	if time.Since(t0) > 5*time.Second || out.Evidence.Survivors != 1 {
		t.Fatalf("background child: %+v in %v", out.Evidence, time.Since(t0))
	}
	out, err := e.Run(ctx, RunInput{Item: item, Command: "sleep 600", Purpose: "explore", TimeoutS: 1}, nil)
	if err != nil || out.Evidence.Verdict != evidence.Timeout {
		t.Fatalf("timeout: %+v %v", out, err)
	}
}

func TestAnswerModeReportsWorkspaceDrift(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	b, _ := e.Start(ctx, StartInput{Project: repo, Request: "What does Add do?", Mode: "answer", Risk: "routine", Reason: "question"})
	item := reItem.FindString(b)
	write(t, repo, "notes.txt", "oops")
	res, _, _ := e.Finish(ctx, FinishInput{Item: item})
	if res.Status != StAnswered || !strings.Contains(strings.Join(res.Proof, " "), "notes.txt") {
		t.Fatal("answer did not disclose workspace changes")
	}
	os.Remove(filepath.Join(repo, "notes.txt"))
	res, _, _ = e.Finish(ctx, FinishInput{Item: item, Summary: "explained"})
	if res.Status != StAnswered {
		t.Fatalf("%+v", res)
	}
}

func TestSecretsAndRiskFloorAndReview(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	run(t, e, item, check, "red", "AC1")
	write(t, repo, "calc.go", fixed)
	write(t, repo, "auth/keys.go", "package auth\n\nconst key = \"AKIAABCDEFGHIJKLMNOP\"\n")
	out := run(t, e, item, check, "green", "AC1")
	st, _ := e.Status(ctx, item, "")
	if !strings.Contains(st, "— debug / sensitive —") {
		t.Fatalf("risk must be raised by the auth path:\n%s\n%v", st, out.Notes)
	}
	res, _, _ := e.Finish(ctx, FinishInput{Item: item})
	if res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, "\n"), "aws-access-key") {
		t.Fatalf("secret must block: %+v", res)
	}
	write(t, repo, "auth/keys.go", "package auth\n\n// key comes from the environment\n")
	res, _, _ = e.Finish(ctx, FinishInput{Item: item})
	if res.Status == StReadyForReview || !strings.Contains(strings.Join(res.Missing, "\n"), "independent review") {
		t.Fatalf("sensitive work needs an independent review first: %+v", res)
	}
	user := New(home, "user")
	if _, err := user.Decide(ctx, item, "waive", "review", "no subagents on this surface"); err != nil {
		t.Fatal(err)
	}
	res, _, _ = e.Finish(ctx, FinishInput{Item: item})
	if res.Status != StReadyForReview {
		t.Fatalf("sensitive work with the review waived still needs the owner: %+v", res)
	}
	if _, err := user.Decide(ctx, item, "review-accept", "", "looked at the diff"); err != nil {
		t.Fatal(err)
	}
	h, _ := user.Handoff(ctx, item)
	if !strings.Contains(h, "Status **verified**") {
		t.Fatalf("after review:\n%s", h)
	}
	if _, err := e.Decide(ctx, item, "cancel", "", "x"); err == nil {
		t.Fatal("agents cannot make user decisions")
	}
}

func TestZeroTestsNeverCount(t *testing.T) {
	t.Parallel()
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "x", Check: "go test -run TestNope ./...", ExpectRed: true}}})
	write(t, repo, "calc_test.go", addTest)
	out := run(t, e, item, "go test -run TestNope ./...", "red", "AC1")
	if out.Evidence.Verdict != evidence.NoTests || evidence.IsValidRed(out.Evidence) {
		t.Fatalf("%+v", out.Evidence)
	}
}

// A pass in another environment is stale, and the status says it was the environment, not the code.
func TestEnvironmentChangeMakesProofStale(t *testing.T) {
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "debug", "routine")
	p := filepath.Join(repo, ".ship", "charter.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["env_keys"] = []string{"SHIP_TEST_FLAVOR"}
	b, _ = json.Marshal(m)
	os.WriteFile(p, b, 0o644)
	crit(t, e, item)
	write(t, repo, "calc_test.go", addTest)
	t.Setenv("SHIP_TEST_FLAVOR", "a")
	run(t, e, item, check, "red", "AC1")
	write(t, repo, "calc.go", fixed)
	run(t, e, item, check, "green", "AC1")
	t.Setenv("SHIP_TEST_FLAVOR", "b")
	st, _ := e.Status(ctx, item, "")
	if !strings.Contains(st, "GREEN stale") || !strings.Contains(st, "different environment") || strings.Contains(st, "older tree") {
		t.Fatalf("status must blame the environment:\n%s", st)
	}
}

// TW and MW are the task and merge worktree paths an engine uses for a repository.
func TW(e *Engine, repo, item, task string) string {
	pid, _ := projectIDAt(repo)
	return e.taskWorktree(pid, repo, item, task)
}
func MW(e *Engine, repo, item string) string { return TW(e, repo, item, "_merge") }
