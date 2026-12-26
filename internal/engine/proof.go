package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/iD024/ship/internal/evidence"
)

// M2.5: bring every criterion's proof up to date in one call.

// AllCriteria is the criterion value that asks ship_run to run every criterion check
// that needs it, instead of one command.
const AllCriteria = "all"

// refreshProof runs criterion checks through the same authorization and budget path as
// ship_run. With red it runs each check still waiting for its intentional failing run;
// otherwise it runs each check without current proof (purpose green). A command shared by
// several criteria runs once: its result is recorded for each of them. It returns one line
// per criterion and the criteria that are still not proven.
func (h *handle) refreshProof(ctx context.Context, snap string, red bool) (lines, unproven []string, err error) {
	handed := h.handedCriteria()
	ran := map[string]*RunOutput{}
	for i := range h.st.Criteria {
		c := h.st.Criteria[i]
		if handed != nil && !handed[c.ID] {
			continue // its task isn't started
		}
		st := statusOf(h.st, c, snap, h.charter.EnvKeys)
		if st.err != nil {
			return lines, append(unproven, c.ID), st.err
		}
		needsRed := st.needsRed(h.st, c)
		switch {
		case red && !needsRed:
			lines = append(lines, fmt.Sprintf("%s: no RED needed (already recorded or not expected).", c.ID))
			continue
		case !red && needsRed && !derives(h.st, h.charter, c):
			lines = append(lines, fmt.Sprintf("%s: still needs its RED. Write the failing test and run ship_run(purpose=red, criterion=%s) first.", c.ID, c.ID))
			unproven = append(unproven, c.ID)
			continue
		case !red && unseen(st.current):
			lines = append(lines, c.ID+": "+notSeen+".")
			continue
		case !red && st.current != nil:
			lines = append(lines, fmt.Sprintf("%s: already proven on this snapshot (%s).", c.ID, st.current.ID))
			continue
		}
		in := RunInput{Item: h.st.Item, Command: c.Check, Cwd: c.Cwd, Criterion: c.ID, Purpose: "green"}
		if red {
			in.Purpose = "red"
		}
		out, err := h.checkOnce(ctx, st.dir, st.rel, in, &c, ran, nil)
		if err != nil {
			return lines, append(unproven, c.ID), err
		}
		if out.Refused != "" {
			lines = append(lines, fmt.Sprintf("%s: refused: %s", c.ID, out.Refused))
			unproven = append(unproven, c.ID)
			continue
		}
		ev := out.Evidence
		ok := evidence.IsPass(ev)
		if red {
			ok = evidence.IsValidRed(ev)
		}
		line := fmt.Sprintf("%s `%s`: %s (%s, %s)", c.ID, c.Check, ev.Verdict, ev.ID, testCount(ev.Tests))
		if !ok {
			unproven = append(unproven, c.ID)
			if red {
				line += ": not a valid RED (it must be a parsed test failure)"
			} else if t := strings.TrimSpace(tailOf(out.Tail, 1200)); t != "" {
				line += "\n" + indent(t)
			}
		}
		lines = append(lines, line)
	}
	return lines, unproven, nil
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}

// RunCriteria is ship_run with criterion=all: one call that runs every criterion check
// that needs it. purpose red records the RED of every criterion still waiting for one;
// any other purpose proves every criterion that lacks current proof.
func (e *Engine) RunCriteria(ctx context.Context, item, purpose string) (string, error) {
	release, err := e.begin(item, "a running command")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(item, true, false)
	if err != nil {
		return "", err
	}
	switch {
	case Terminal(h.st.Status):
		return "", fmt.Errorf("item is %s; start a new item", h.st.Status)
	case readOnly(h.st.Mode):
		return "", errors.New(h.st.Mode + " items have no acceptance criteria to run")
	case len(h.st.Criteria) == 0:
		return "", errors.New("no acceptance criteria yet: pass them to ship_start or record them with ship_record(kind=criteria)")
	case h.policyPending:
		return policyMessage(h.st), nil
	case len(h.st.Open) > 0:
		return "", errors.New("a command is still running; wait for it first")
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	lines, unproven, err := h.refreshProof(ctx, snap.ID, purpose == "red")
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	if err != nil {
		return b.String(), err
	}
	switch {
	case purpose == "red" && len(unproven) == 0:
		b.WriteString("Every criterion that needs one has a valid RED.\n")
	case purpose != "red" && len(unproven) == 0:
		b.WriteString("Every criterion has current proof.\n")
	}
	b.WriteString("Next: " + NextAction(h.st, h.charter, "") + h.warning())
	return b.String(), nil
}
