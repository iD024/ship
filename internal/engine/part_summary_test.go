package engine

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

func TestM36PartSummaryIsSmallAndGroupsByDirectory(t *testing.T) {
	t.Parallel()
	st := &State{SpecPart: "P1", Criteria: []Criterion{{ID: "AC1", Expect: "items can be added"}, {ID: "AC2", Expect: "items can be listed"}},
		Tasks:     []Task{{ID: "T1", Produces: []string{"Cart.add()"}}},
		SetupRuns: []SetupRun{{Part: "P1", Command: "flutter create .", OK: true}, {Part: "P1", Command: "npm ci", OK: false}},
		Crew:      &Crew{Attempts: []*TaskAttempt{{Task: "T1", Report: &TaskReport{Risks: "the tax rounding is untested"}}}}}
	plan := spec.Plan{Gaps: []spec.Gap{{ID: "G1", Text: "max items", Recommended: "ten"}}}
	few := partSummaryText(st, plan, []string{"lib/cart.dart", "test/cart_test.dart"})
	for _, want := range []string{"P1", "lib/cart.dart", "Cart.add()", "AC1", "flutter create .", "G1", "tax rounding"} {
		if !strings.Contains(few, want) {
			t.Errorf("summary lacks %q:\n%s", want, few)
		}
	}
	if strings.Contains(few, "npm ci") {
		t.Errorf("a failed setup command is not listed:\n%s", few)
	}
	var files []string
	for i := range 40 {
		files = append(files, fmt.Sprintf("lib/%s/f%d.dart", []string{"a", "b"}[i%2], i))
	}
	many := partSummaryText(st, plan, files)
	if !strings.Contains(many, "lib/a/ (20)") || strings.Contains(many, "f3.dart") || len(many) > 1024 {
		t.Fatalf("grouped summary (%d bytes):\n%s", len(many), many)
	}
	st.Crew.Attempts[0].Report.Risks = strings.Repeat("risk ", 400)
	if got := partSummaryText(st, plan, files); len(got) > 1024 {
		t.Fatalf("summary is %d bytes", len(got))
	}
}

func TestM36PacketShowsEarlierPartsCapped(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	if r, out := finishText(t, e, p1); r.Status != StVerified {
		t.Fatalf("p1:\n%s", out)
	}
	withHandle(t, e, p1, func(h *handle) {
		text, err := h.recordPartSummary(ctx)
		if err != nil || !strings.Contains(text, "a.txt") || !strings.Contains(text, "AC1") {
			t.Fatalf("summary: %v\n%s", err, text)
		}
	})
	p2, _ := startPartItem(t, e, repo)
	render := func() string {
		var out string
		withHandle(t, e, p2, func(h *handle) {
			task, _ := h.task("T1")
			p, err := h.createTaskPacket(task, 1, 1, "base", "", "")
			if err != nil {
				t.Fatal(err)
			}
			out = RenderTaskPacket(p)
		})
		return out
	}
	if out := render(); !strings.Contains(out, "## Earlier parts") || !strings.Contains(out, "a.txt") {
		t.Fatalf("packet lacks the earlier part:\n%s", out)
	}
	// Whatever the stored text, the section stays within 2 KB.
	withHandle(t, e, p1, func(h *handle) {
		if err := h.append("part_summary", "", map[string]string{"text": "P1 " + strings.Repeat("long ", 1000)}); err != nil {
			t.Fatal(err)
		}
	})
	out := render()
	sec := out[strings.Index(out, "## Earlier parts"):]
	if i := strings.Index(sec[3:], "\n## "); i >= 0 {
		sec = sec[:i+3]
	}
	if len(sec) > 2048+len("## Earlier parts\n\n") {
		t.Fatalf("section is %d bytes", len(sec))
	}
	// The first part has no earlier parts.
	withHandle(t, e, p1, func(h *handle) {
		if got := h.earlierParts(); got != "" {
			t.Fatalf("P1 earlier parts: %q", got)
		}
	})
}

func TestM36PartSayLine(t *testing.T) {
	t.Parallel()
	e, _, items := chainedSpec(t)
	withHandle(t, e, items[0], func(h *handle) {
		if _, err := h.commitToBranch(ctx, h.shipBranch(ctx), ""); err != nil {
			t.Fatal(err)
		}
		re := regexp.MustCompile(`^P1 (verified|checked): 1 file, \d+ checks?, committed to ship/shop \([0-9a-f]{7}\)(; .*)?$`)
		if got := h.partSay(ctx); !re.MatchString(got) {
			t.Fatalf("say line %q", got)
		}
	})
	withHandle(t, e, items[1], func(h *handle) {
		if got := h.partSay(ctx); strings.Contains(got, "committed") || !strings.HasPrefix(got, "P2 ") {
			t.Fatalf("uncommitted say line %q", got)
		}
	})
}

// The new events are folded for Next; an older binary skips them.
func TestM36ConductEventsFold(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	item, _ := startPartItem(t, e, repo)
	withHandle(t, e, item, func(h *handle) {
		for kind, p := range map[string]any{
			"conduct_step":  ConductStep{Step: 3, Action: "invoke", Packets: []string{"tk_A", "tk_B"}, Task: "T1"},
			"setup_run":     SetupRun{Part: "P1", Index: 0, Command: "x", OK: true},
			"part_summary":  map[string]string{"text": "P1 done"},
			"branch_commit": BranchCommit{Branch: "ship/shop", Commit: "abc", Base: "def", Part: "P1", Run: "it_1"},
		} {
			if err := h.append(kind, "", p); err != nil {
				t.Fatal(err)
			}
		}
	})
	st := stateOf(t, e, item)
	if !st.Issued["tk_A"] || !st.Issued["tk_B"] || st.Issued["tk_C"] || st.LastStep == nil || st.LastStep.Step != 3 ||
		!st.setupDone("P1", "", 0) || st.setupDone("P1", "", 1) || st.PartSummary != "P1 done" || st.BranchCommit == nil || st.BranchCommit.Commit != "abc" {
		t.Fatalf("folded state: %+v", st)
	}
}

func TestM36FinishLockedRunsWithTheLockHeld(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "ok", Check: "true"})
	run(t, e, item, "true", "green", "AC1")
	release, err := e.begin(item, "the conductor")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, _, err := e.Finish(ctx, FinishInput{Item: item}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("Finish should find the item busy: %v", err)
	}
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.log.Release(h.w)
	r, _, err := e.finishLocked(ctx, h, FinishInput{Item: item})
	if err != nil || (r.Status != StVerified && r.Status != StChecked) {
		t.Fatalf("finishLocked: %v %+v", err, r)
	}
}

func TestM36DisclosuresFromTheCrewReports(t *testing.T) {
	t.Parallel()
	c := &Crew{Attempts: []*TaskAttempt{
		{Task: "t1", Packet: "a", Report: &TaskReport{Skipped: "the icons", Risks: "flaky timer"}},
		{Task: "t2", Packet: "b", Report: &TaskReport{Summary: "ok"}},
		{Task: "t3", Packet: "c", Superseded: "retry", Report: &TaskReport{Risks: "old attempt"}},
	}}
	got := crewDisclosures(c)
	if !strings.Contains(got, "t1 skipped: the icons") || !strings.Contains(got, "t1 risks: flaky timer") || strings.Contains(got, "t2") || strings.Contains(got, "old attempt") {
		t.Fatalf("disclosures:\n%s", got)
	}
	if crewDisclosures(nil) != "" || crewDisclosures(&Crew{}) != "" {
		t.Fatal("no crew, no disclosures")
	}
}
