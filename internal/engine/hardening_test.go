package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/record"
)

func task(t *testing.T, risk, command, charter string) (*Engine, string, string) {
	t.Helper()
	root := t.TempDir()
	write(t, root, "base", "test")
	sh(t, root, "git init -q && git add base")
	// The Reviewer is off by default since 0.3.1; these fixtures exercise the review
	// gate, so they turn it on.
	switch {
	case strings.Contains(charter, `"review"`):
	case strings.TrimSpace(charter) == "", strings.TrimSpace(charter) == "{}":
		charter = `{"review":"on"}`
	default:
		charter = strings.Replace(charter, "{", `{"review":"on",`, 1)
	}
	write(t, root, ".ship/charter.json", charter)
	e := newEngine(t, t.TempDir())
	item := start(t, e, root, "build", risk)
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "fixture", Check: command})
	return e, item, root
}

func setCriterion(t *testing.T, e *Engine, item string, c Criterion) {
	t.Helper()
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: []Criterion{c}}); err != nil {
		t.Fatal(err)
	}
}

func finish(t *testing.T, e *Engine, item string) *FinishResult {
	t.Helper()
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item})
	if err != nil {
		t.Fatal(err)
	}
	checkOffers(t, e, strings.Join(append(append([]string{handoff}, r.Missing...), r.Proof...), "\n"))
	return r
}

func requireMissing(t *testing.T, r *FinishResult, reason string) {
	t.Helper()
	if Terminal(r.Status) || r.Status == StReadyForReview || !strings.Contains(strings.Join(r.Missing, " "), reason) {
		t.Fatalf("expected incomplete (%s), got %+v", reason, r)
	}
}

func TestAutomaticChecksSharePolicyAndBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, command, charter, reason string }{
		{"criterion", "git push -h", "", "Refused"},
		{"done", "true", `{"done_checks":[{"name":"publish","command":"git push -h"}]}`, "Refused"},
		{"budget", "true", `{"done_checks":[{"name":"more","command":"echo test"}],"budgets":{"max_runs":1}}`, "budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, item, _ := task(t, "routine", tc.command, tc.charter)
			requireMissing(t, finish(t, e, item), tc.reason)
			h, err := e.open(item, false, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range h.st.Runs {
				if r.Command != "true" {
					t.Fatalf("unauthorized command ran: %s", r.Command)
				}
			}
		})
	}
	e, item, _ := task(t, "routine", "false", `{"budgets":{"max_same_failure":1}}`)
	run(t, e, item, "false", "check", "")
	requireMissing(t, finish(t, e, item), "failed the same way")
}

func TestReviewRequiresCurrentSuccessfulAttempt(t *testing.T) {
	for _, scenario := range []string{"failed retry", "environment", "edit", "criterion", "new run", "blocker", "policy"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("SHIP_FIXTURE_FLAVOR", "one")
			e, item, root := task(t, "standard", "test -e base", `{"env_keys":["SHIP_FIXTURE_FLAVOR"]}`)
			if r := finish(t, e, item); r.Status != StReadyForReview {
				t.Fatal(r)
			}
			switch scenario {
			case "failed retry":
				if err := os.Remove(filepath.Join(root, "base")); err != nil {
					t.Fatal(err)
				}
				r := finish(t, e, item)
				requireMissing(t, r, "AC1")
				if !strings.HasPrefix(RenderFinish(r, ""), "NOT DONE") {
					t.Fatal(RenderFinish(r, ""))
				}
			case "environment":
				// A new agent session whose environment differs resumes the item.
				t.Setenv("SHIP_FIXTURE_FLAVOR", "two")
				e = New(e.Home, "lead")
				b, err := e.Start(ctx, StartInput{Project: root, Item: item, Takeover: true})
				if err != nil || !strings.Contains(b, "different environment") {
					t.Fatal(b, err)
				}
			case "edit":
				write(t, root, "later", "change")
			case "criterion":
				setCriterion(t, e, item, Criterion{ID: "AC2", Expect: "new", Check: "false"})
			case "new run":
				run(t, e, item, "false", "check", "")
			case "blocker":
				if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "blocker", Text: "pending"}); err != nil {
					t.Fatal(err)
				}
			case "policy":
				write(t, root, ".ship/charter.json", "{}")
			}
			status, err := e.Status(ctx, item, "")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(status, "Waiting for the user's review") {
				t.Error(status)
			}
			user := New(e.Home, "user")
			if _, err := user.Decide(ctx, item, "review-accept", "", ""); err == nil {
				t.Fatal("accepted stale review")
			}
		})
	}
}

func TestReviewRetryAndHistory(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "standard", "test -f target", "")
	write(t, root, "target", "yes")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatal(r)
	}
	if err := os.Remove(filepath.Join(root, "target")); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "AC1")
	write(t, root, "target", "yes")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatal(r)
	}
	if _, err := New(e.Home, "user").Decide(ctx, item, "review-accept", "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestIntentionalRedAndRequirementRevisions(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "true", "")
	c := Criterion{ID: "AC1", Check: "ship_missing_fixture_executable", Expect: "first", ExpectRed: true}
	setCriterion(t, e, item, c)
	if r := run(t, e, item, c.Check, "red", "AC1"); evidence.IsValidRed(r.Evidence) {
		t.Error("missing executable accepted")
	}
	requireMissing(t, finish(t, e, item), "no valid RED")
	c.Check = "printf 'Tests: 1 failed, 1 total\\n'; exit 1"
	setCriterion(t, e, item, c)
	run(t, e, item, c.Check, "explore", "")
	requireMissing(t, finish(t, e, item), "no valid RED")
	run(t, e, item, c.Check, "red", "AC1")
	second := c
	second.ID = "AC2"
	setCriterion(t, e, item, second)
	requireMissing(t, finish(t, e, item), "AC2 has no valid RED")
	c.Expect = "different requirement"
	setCriterion(t, e, item, c)
	requireMissing(t, finish(t, e, item), "AC1 has no valid RED")
}

func TestNewFailureSupersedesCurrentPass(t *testing.T) {
	t.Parallel()
	cmd := "test -e .git/flag"
	e, item, root := task(t, "routine", cmd, "")
	write(t, root, ".git/flag", "yes")
	run(t, e, item, cmd, "green", "AC1")
	if err := os.Remove(filepath.Join(root, ".git/flag")); err != nil {
		t.Fatal(err)
	}
	run(t, e, item, cmd, "check", "")
	status, err := e.Status(ctx, item, "")
	if err != nil || !strings.Contains(status, "GREEN lost") || strings.Contains(status, "All criteria have current proof") {
		t.Errorf("%s %v", status, err)
	}
	handoff, err := e.Handoff(ctx, item)
	if err != nil || !strings.Contains(handoff, "GREEN lost") {
		t.Errorf("%s %v", handoff, err)
	}
	no := false
	result, _, err := e.Finish(ctx, FinishInput{Item: item, RunChecks: &no})
	if err != nil {
		t.Fatal(err)
	}
	requireMissing(t, result, "AC1")
}

func TestPolicyChangeNeedsOwner(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", "")
	write(t, root, "auth/login.go", "package auth")
	write(t, root, ".ship/charter.json", `{"sensitive":[]}`)
	requireMissing(t, finish(t, e, item), "charter")
	if _, err := e.Decide(ctx, item, "approve-charter", "", "update"); err == nil {
		t.Fatal("lead approved charter")
	}
	if _, err := New(e.Home, "user").Decide(ctx, item, "approve-charter", "", "update"); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "independent review")
	if _, err := New(e.Home, "user").Decide(ctx, item, "waive", "review", "fixture"); err != nil {
		t.Fatal(err)
	}
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatal(r)
	}
}

func TestScopedWaivers(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", "")
	user := New(e.Home, "user")
	c := Criterion{ID: "AC1", Expect: "first", Check: "true", ExpectRed: true}
	setCriterion(t, e, item, c)
	if _, err := user.Decide(ctx, item, "waive", "red:AC1", "fixture"); err != nil {
		t.Fatal(err)
	}
	write(t, root, "sample", "AKIAABCDEFGHIJKLMNOP")
	requireMissing(t, finish(t, e, item), "aws-access-key")
	if _, err := user.Decide(ctx, item, "waive", "secrets", "fixture"); err != nil {
		t.Fatal(err)
	}
	write(t, root, "sample", "AKIAABCDEFGHIJKLMNOP\nAKIAQRSTUVWXYZABCDEF")
	requireMissing(t, finish(t, e, item), "aws-access-key")
	c.Expect = "replacement"
	setCriterion(t, e, item, c)
	requireMissing(t, finish(t, e, item), "no valid RED")
}

func TestShellTextPreserved(t *testing.T) {
	t.Parallel()
	cmd := "printf 'two  spaces'\nprintf ' remain'"
	e, item, _ := task(t, "routine", cmd, "")
	r := run(t, e, item, cmd, "green", "AC1")
	if r.Tail != "two  spaces remain" || r.Evidence.Command != cmd {
		t.Fatal(r)
	}
}

func TestFreshDoneChecks(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", `{"done_checks":[{"name":"flag","command":"test -f .git/flag"}]}`)
	write(t, root, ".git/flag", "ok")
	run(t, e, item, "test -f .git/flag", "check", "")
	if err := os.Remove(filepath.Join(root, ".git/flag")); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "flag")
}

func TestEvidenceAndHandoffWriteFailure(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "true", "")
	pid, dir, err := e.findItem(item)
	if err != nil {
		t.Fatal(err)
	}
	// A directory in place of the empty output's blob makes atomic rename fail.
	blob := filepath.Join(e.projectDir(pid), "blobs", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	if err := os.MkdirAll(blob, 0o700); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "evidence")
	if err := os.Remove(blob); err != nil {
		t.Fatal(err)
	}
	// A persistent handoff.md failure is reported but never loses or blocks the event.
	path := filepath.Join(dir, "handoff.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, path, "obstacle", "x")
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "durable"})
	if err != nil || !strings.Contains(out, "Warning") || !strings.Contains(out, "handoff.md") {
		t.Fatal(out, err)
	}
	r := run(t, e, item, "true", "check", "")
	if !strings.Contains(strings.Join(r.Notes, " "), "handoff.md") || r.Evidence.Verdict != evidence.Pass {
		t.Fatal(r)
	}
	h, err := e.open(item, false, false)
	if err != nil || len(h.st.Open) != 0 || len(h.st.NotesOf("note")) != 1 {
		t.Fatalf("event lost or run left open: %v %+v", err, h.st.Open)
	}
	if live, err := e.Handoff(ctx, item); err != nil || !strings.Contains(live, "# Handoff") {
		t.Fatal(live, err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatal(r)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "verified") {
		t.Fatalf("handoff not rebuilt: %v", err)
	}
}

func TestLegacyCharterBaseline(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", "")
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "it_LEGACY"
	log, err := record.Open(e.itemDir(h.pid, legacy), legacy)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := log.Acquire(e.Session, e.Actor, e.PID, e.LeaseTTL, false)
	if err != nil {
		t.Fatal(err)
	}
	start := map[string]any{"root": root, "project": h.pid, "mode": "build", "risk": "routine", "base_tree": h.st.BaseTree, "snapshot": h.st.StartSnapshot}
	if _, err := log.Append(w, "item_started", h.st.StartSnapshot, start); err != nil {
		t.Fatal(err)
	}
	setCriterion(t, e, legacy, Criterion{ID: "AC1", Check: "true", Expect: "ok"})
	run(t, e, legacy, "true", "check", "")
	write(t, root, ".ship/charter.json", `{"sensitive":[]}`)
	requireMissing(t, finish(t, e, legacy), "charter")
}

// Acceptance is bound to the attempt's evidence, not re-selected in the accepting
// terminal's environment: proof from another environment is never substituted, and a
// terminal whose PATH differs from the agent's can still accept.
func TestReviewBindsSpecificEvidence(t *testing.T) {
	t.Setenv("SHIP_FIXTURE_FLAVOR", "old")
	e, item, _ := task(t, "standard", "true", `{"env_keys":["SHIP_FIXTURE_FLAVOR"]}`)
	stale := run(t, e, item, "true", "check", "").Evidence.ID
	t.Setenv("SHIP_FIXTURE_FLAVOR", "new")
	r := finish(t, e, item)
	if r.Status != StReadyForReview || len(r.EvidenceIDs) != 1 || r.EvidenceIDs[0] == stale {
		t.Fatal(r)
	}
	t.Setenv("SHIP_FIXTURE_FLAVOR", "old")
	t.Setenv("PATH", t.TempDir()+":"+os.Getenv("PATH"))
	out, err := New(e.Home, "user").Decide(ctx, item, "review-accept", "", "looks right")
	if err != nil || !strings.Contains(out, r.EvidenceIDs[0]) || strings.Contains(out, stale) {
		t.Fatal(out, err)
	}
}

func TestApprovalRechecksEvidenceBlobs(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "standard", "true", "")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatal(r)
	}
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	write(t, e.projectDir(h.pid), filepath.Join("blobs", h.st.Runs[0].OutputBlob), "corrupt")
	if _, err := New(e.Home, "user").Decide(ctx, item, "review-accept", "", ""); err == nil {
		t.Fatal("accepted damaged evidence")
	}
}

func TestBudgetRecoveryPreservesUnrelatedBlocker(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "true", `{"budgets":{"max_runs":1}}`)
	run(t, e, item, "true", "check", "")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "blocker", Text: "waiting for input"}); err != nil {
		t.Fatal(err)
	}
	if out := run(t, e, item, "true", "check", ""); out.Refused == "" {
		t.Fatal("budget exceeded")
	}
	user := New(e.Home, "user")
	if _, err := user.Decide(ctx, item, "extend-budget", "", ""); err != nil {
		t.Fatal(err)
	}
	if out := run(t, e, item, "true", "check", ""); out.Refused != "" {
		t.Fatal(out)
	}
	requireMissing(t, finish(t, e, item), "waiting for input")
	if out := run(t, e, item, "true", "check", ""); out.Refused == "" {
		t.Fatal("extension was unlimited")
	}
}

func TestMandatoryGitFailures(t *testing.T) {
	for _, op := range []string{"write-tree", "diff-tree"} {
		t.Run(op, func(t *testing.T) {
			e, item, root := task(t, "routine", "touch .git/fail", "")
			shim := t.TempDir()
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("FIXTURE_GIT", git)
			t.Setenv("PATH", shim+":"+os.Getenv("PATH"))
			write(t, shim, "git", `#!/bin/sh
for a; do if [ "$a" = "`+op+`" ] && [ -f .git/fail ]; then exit 12; fi; done
exec "$FIXTURE_GIT" "$@"
`)
			if err := os.Chmod(filepath.Join(shim, "git"), 0700); err != nil {
				t.Fatal(err)
			}
			if op == "diff-tree" {
				write(t, root, "auth/login", "change")
				write(t, root, ".git/fail", "")
				requireMissing(t, finish(t, e, item), "risk assessment")
			} else {
				requireMissing(t, finish(t, e, item), "Final snapshot failed")
			}
		})
	}
}

func TestOptionalScanner(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	write(t, bin, "gitleaks", `#!/bin/sh
[ "$1" = stdin ] || exit 8
read -r value
[ "$value" = "example" ] || exit 9
echo hidden-diagnostic >&2
exit "$SHIP_SCANNER_RESULT"
`)
	if err := os.Chmod(filepath.Join(bin, "gitleaks"), 0700); err != nil {
		t.Fatal(err)
	}
	e, item, root := task(t, "routine", "true", "")
	write(t, root, "file", "example")
	for code, want := range map[string]string{"42": "detected", "3": "scan failed"} {
		t.Setenv("SHIP_SCANNER_RESULT", code)
		r := finish(t, e, item)
		requireMissing(t, r, want)
		if strings.Contains(RenderFinish(r, ""), "hidden-diagnostic") {
			t.Fatal("scanner output leaked")
		}
	}
	t.Setenv("SHIP_SCANNER_RESULT", "0")
	if r := finish(t, e, item); r.Status != StVerified || !strings.Contains(strings.Join(r.Proof, " "), "gitleaks") {
		t.Fatal(r)
	}
}

func TestPendingReviewHandoffReadsCurrentFiles(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "standard", "true", "")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatal(r)
	}
	write(t, root, "change", "pending")
	h, err := e.Handoff(ctx, item)
	if err != nil || strings.Contains(h, "Waiting for the user's review") || !strings.Contains(h, "GREEN stale") {
		t.Fatal(h, err)
	}
}

// The approved charter is a project baseline kept outside the repository: a weakened
// charter left behind by one item does not become the next item's baseline.
func TestCharterBaselineAcrossItems(t *testing.T) {
	t.Parallel()
	e, first, root := task(t, "routine", "true", "")
	write(t, root, ".ship/charter.json", `{"sensitive":[]}`)
	requireMissing(t, finish(t, e, first), "charter")
	b, err := e.Start(ctx, StartInput{Project: root, Request: "auth change", Mode: "build", Risk: "routine", Reason: "fixture"})
	if err != nil || !strings.Contains(b, "approve-charter") {
		t.Fatal(b, err)
	}
	second := reItem.FindString(b)
	setCriterion(t, e, second, Criterion{ID: "AC1", Expect: "ok", Check: "true"})
	write(t, root, "auth/login.go", "package auth")
	if out := run(t, e, second, "true", "check", ""); !strings.Contains(out.Refused, "approve-charter") {
		t.Fatal(out)
	}
	requireMissing(t, finish(t, e, second), "charter")
	if _, err := New(e.Home, "user").Decide(ctx, second, "approve-charter", "", "deliberate"); err != nil {
		t.Fatal(err)
	}
	// After the owner's explicit decision the approved rules apply (here: no sensitive globs).
	if r := finish(t, e, second); r.Status != StVerified {
		t.Fatal(r)
	}
	// The approval became the project baseline; strengthening needs no approval.
	write(t, root, ".ship/charter.json", `{"sensitive":["**/billing/**"],"done_checks":[{"name":"extra","command":"true"}],"budgets":{"max_runs":10}}`)
	b, err = e.Start(ctx, StartInput{Project: root, Request: "next", Mode: "build", Risk: "routine", Reason: "fixture"})
	if err != nil || strings.Contains(b, "approve-charter") {
		t.Fatal(b, err)
	}
	third := reItem.FindString(b)
	write(t, root, ".ship/charter.json", `{"sensitive":[],"done_checks":[{"name":"extra","command":"true"}],"budgets":{"max_runs":200}}`)
	if s, err := e.Status(ctx, third, ""); err != nil || !strings.Contains(s, "approve-charter") {
		t.Fatal("raising a budget must need approval:", s, err)
	}
}

// A check refused or failed while finishing is reported once, with its reason.
func TestFinishReportsEachProblemOnce(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"git push -h", "false"} {
		e, item, _ := task(t, "routine", cmd, "")
		r := finish(t, e, item)
		n := 0
		for _, m := range r.Missing {
			if strings.HasPrefix(m, "AC1") {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s: %q", cmd, r.Missing)
		}
	}
}

func TestCancelledFinishIsRecordedCleanly(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "sleep 5", "")
	c, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	r, _, err := e.Finish(c, FinishInput{Item: item})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(r.Missing, " / ")
	if !strings.Contains(joined, "cancelled") || strings.Contains(joined, "Final snapshot") || Terminal(r.Status) {
		t.Fatal(joined)
	}
	if r := run(t, e, item, "true", "check", ""); r.Refused != "" {
		t.Fatal("item unusable after a cancelled finish", r)
	}
}

func TestUnparsedAndForeignFailuresAreNotRed(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "true", "")
	jest := "printf 'Tests: 1 failed, 1 total\\n'; exit 1"
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "first", Check: "exit 1", ExpectRed: true})
	setCriterion(t, e, item, Criterion{ID: "AC2", Expect: "second", Check: jest, ExpectRed: true})
	if r := run(t, e, item, "exit 1", "red", "AC1"); evidence.IsValidRed(r.Evidence) || !strings.Contains(strings.Join(r.Notes, " "), "parsed failing test") {
		t.Fatal("unparsed failure accepted as RED", r.Notes)
	}
	// A valid RED recorded for AC2 never counts for another criterion.
	setCriterion(t, e, item, Criterion{ID: "AC3", Expect: "third", Check: jest, ExpectRed: true})
	run(t, e, item, jest, "red", "AC2")
	r := finish(t, e, item)
	missing := strings.Join(r.Missing, " ")
	if !strings.Contains(missing, "AC1 has no valid RED") || !strings.Contains(missing, "AC3 has no valid RED") || strings.Contains(missing, "AC2 has no valid RED") {
		t.Fatal(missing)
	}
}

// Logs written before M1 hardening stay readable: a parsed RED keeps counting, and a
// review attempt without evidence binding must be finished again before acceptance.
func TestLegacyLogCompatibility(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", "")
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "it_LEGACYREVIEW"
	lg, err := record.Open(e.itemDir(h.pid, legacy), legacy)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := lg.Acquire("ses_old", "lead", 1, e.LeaseTTL, false)
	if err != nil {
		t.Fatal(err)
	}
	snap, tree := h.st.StartSnapshot, h.st.BaseTree
	check := "python3 -m pytest -q tests/test_x.py"
	red := evidence.Record{Schema: evidence.Schema, ID: "ev_OLDRED", Item: legacy, Command: check, CommandKey: evidence.CommandKey(check, "."), Cwd: ".",
		Snapshot: snap, Tree: tree, Env: "en_old", Purpose: "red", Criterion: "AC1", Exit: 1, Verdict: evidence.Fail,
		Tests: evidence.Tests{Runner: "pytest", Parsed: true, Selected: 1, Failed: 1}, Source: "engine"}
	green := red
	green.ID, green.Purpose, green.Exit, green.Verdict, green.Tests = "ev_OLDGREEN", "green", 0, evidence.Pass, evidence.Tests{Runner: "pytest", Parsed: true, Selected: 1, Passed: 1}
	for _, ev := range []struct {
		kind    string
		payload any
	}{
		{"item_started", map[string]any{"root": root, "project": h.pid, "mode": "debug", "risk": "standard", "base_tree": tree, "snapshot": snap, "request": "old"}},
		{"criteria", map[string]any{"criteria": []Criterion{{ID: "AC1", Expect: "fixed", Check: check, Cwd: ".", ExpectRed: true}}}},
		{"run_finished", map[string]any{"run_id": "run_a", "evidence": red}},
		{"run_finished", map[string]any{"run_id": "run_b", "evidence": green}},
		{"finish_attempt", map[string]any{"status": StReadyForReview, "snapshot": snap, "tree": tree}},
		{"status", map[string]any{"status": StReadyForReview}},
	} {
		if _, err := lg.Append(w, ev.kind, snap, ev.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := lg.Release(w); err != nil {
		t.Fatal(err)
	}
	status, err := e.Status(ctx, legacy, "")
	if err != nil || !strings.Contains(status, "RED ✓") || !strings.Contains(status, "— active") || !strings.Contains(status, "older SHIP version") {
		t.Fatal(status, err)
	}
	if _, err := New(e.Home, "user").Decide(ctx, legacy, "review-accept", "", ""); err == nil || !strings.Contains(err.Error(), "older SHIP version") {
		t.Fatal("accepted a review without evidence binding:", err)
	}
}
