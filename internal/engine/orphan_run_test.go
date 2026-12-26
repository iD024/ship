package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
)

// 0.3.7 F2: a run whose SHIP server died is reported as cut off (not "unresolved") and
// is closed by the next finish without a manual resume.
func TestM37DeadServerRunReapedOnFinish(t *testing.T) {
	t.Parallel()
	repo := fixture(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	pid := deadPID(t)
	expire(t, e, item)
	gone := New(e.Home, "lead") // another server's session, which then dies
	withHandle(t, gone, item, func(h *handle) {
		if err := h.append("run_started", "", OpenRun{RunID: "run_01ZZZZZZZZZZZZZZZZZZZZ", Command: "flutter doctor -v", PID: pid, PGID: pid, ServerPID: pid, ServerStart: "1"}); err != nil {
			t.Fatal(err)
		}
	})
	st := stateOf(t, e, item)
	if len(st.Open) != 1 {
		t.Fatalf("open runs: %+v", st.Open)
	}
	c, _, err := policy.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if na := NextAction(st, c, ""); !strings.Contains(na, "cut off when its SHIP server stopped") {
		t.Fatalf("next action: %s", na)
	}
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "ok", Check: "true"})
	run(t, e, item, "true", "green", "AC1")
	r := finish(t, e, item)
	for _, m := range r.Missing {
		if strings.Contains(m, "Unfinished command") {
			t.Fatalf("the cut-off run still blocks the finish: %+v", r)
		}
	}
	if st := stateOf(t, e, item); len(st.Open) != 0 {
		t.Fatalf("still open: %+v", st.Open)
	}
}
