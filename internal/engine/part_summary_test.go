package engine

import (
	"regexp"
	"strings"
	"testing"
)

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
