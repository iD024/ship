package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/policy"
)

// Who may decide what, and how. A low-risk decision is recorded from the
// owner's chat reply, in their exact words: ship_record(kind=decision, source=user_chat,
// ref=<the decision, e.g. "waive red:AC1", "go-solo", "cancel">). Everything else about the owner's review and rules stays in
// their terminal, except accepting a review that an independent Reviewer passed (see
// accept_in_chat.go). decisionProblem is the one judge of both: SHIP performs and suggests
// only what it accepts now.

// ownerDecision is a ref that names a decision instead of a question.
type ownerDecision struct {
	action, target string
	chat           bool // the owner's chat reply is enough
}

func (d ownerDecision) ref() string {
	a := d.action
	if a == "retry-task" {
		a = "retry"
	}
	return strings.TrimSpace(a + " " + d.target)
}

func parseDecision(ref string) (ownerDecision, bool) {
	f := strings.Fields(ref)
	if len(f) == 0 {
		return ownerDecision{}, false
	}
	d := ownerDecision{action: strings.ToLower(f[0]), target: strings.Join(f[1:], " ")}
	switch d.action {
	case "retry", "retry-task":
		d.action, d.chat = "retry-task", true
	case "go-solo", "cancel", "restart", "unblock":
		d.chat = true
	case "waive":
		if len(d.target) > 4 && strings.EqualFold(d.target[:4], "red:") {
			d.target, d.chat = "red:"+d.target[4:], true
		}
	case "review-accept", "lower-risk", "approve-charter", "approve-design", "dismiss-finding", "extend-budget",
		"close-with-exception", "apply-integration", "commit":
	default:
		return ownerDecision{}, false
	}
	return d, true
}

// chatCall is how the Lead records the owner's reply for one of refs.
func chatCall(item string, refs ...string) string {
	for i, r := range refs {
		refs[i] = `ref="` + r + `"`
	}
	return fmt.Sprintf("ship_record(item=%s, kind=decision, source=user_chat, %s, text=<their exact words>)", item, strings.Join(refs, " or "))
}

// decisionProblem says why SHIP would refuse an owner decision in the item's present
// state, or "".
func decisionProblem(s *State, c policy.Charter, snap, action, target string) string {
	if action == "restart" {
		switch {
		case s.SpecRole != "part":
			return "only a part of a spec can be restarted; cancel this item and start a new one"
		case finished(s) || s.Status == StReadyForReview:
			return fmt.Sprintf("%s is %s: there is nothing to restart", s.SpecPart, s.Status)
		}
		return ""
	}
	if Terminal(s.Status) {
		return "item is " + s.Status
	}
	crew := s.Crew
	switch action {
	case "approve-charter":
		if _, exists, err := policy.Load(s.Root); err != nil || !exists {
			return "restore a valid .ship/charter.json first"
		}
	case "review-accept":
		if s.Status != StReadyForReview {
			return fmt.Sprintf("item is %s, not ready_for_review", displayedStatus(s, c, snap))
		}
		if p := reviewProblem(s, c, snap); p != "" {
			return fmt.Sprintf("cannot accept: %s. The agent must run ship_finish again; then review the new attempt", p)
		}
	case "waive":
		if id, ok := strings.CutPrefix(target, "red:"); target != "secrets" && target != "review" && !(ok && s.CriterionSeq[id] > 0) {
			return "waive needs a target (secrets | review | red:AC1, a criterion of this item)"
		}
	case "lower-risk":
		if !policy.ValidRisk(target) || !policy.Higher(s.Risk, target) {
			return "lower-risk needs a risk lower than " + s.Risk
		}
	case "dismiss-finding":
		if s.reviewFinding(target) == nil && (s.requestByPacket(target) == nil || s.reportFor(target) == nil) {
			return "use an unambiguous finding or submitted packet id from ship_status"
		}
	case "approve-design":
		if s.Mode != "design" {
			return "the item is not in design mode"
		}
	case "unblock":
		open := s.OpenBlockers()
		if len(open) == 0 {
			return "there is no open blocker"
		}
		if !slices.ContainsFunc(open, func(b Note) bool { return b.Ref != "max_runs" }) {
			return "the run budget is used up: extend-budget lifts that"
		}
	case "retry-task":
		switch {
		case crew == nil || len(crew.Waves) == 0:
			return "this item has no crew"
		case s.SpecRole != "part":
			return "Builders work only on a spec's parts: the Lead builds this item"
		case crew.Solo != "":
			return fmt.Sprintf("the crew already stopped (%s)", crew.Solo)
		case !slices.ContainsFunc(s.Tasks, func(t Task) bool { return t.ID == target }):
			var ids []string
			for _, t := range s.Tasks {
				ids = append(ids, t.ID)
			}
			return fmt.Sprintf("retry-task needs a task of the plan (%s)", strings.Join(ids, ", "))
		case s.leadTask(target):
			return target + " is built by the Lead: there is no Builder to start again"
		case integratedTasks(crew)[target]:
			return target + "'s work is already merged: there is nothing to retry"
		}
	case "go-solo":
		if s.SpecRole != "part" && (crew == nil || len(crew.Waves) == 0) {
			return "this item has no crew"
		}
	case "apply-integration":
		if crew == nil || crew.Apply == nil || crew.Apply.Applied {
			return "no crew work is held: nothing to apply"
		}
	case "extend-budget", "cancel", "close-with-exception":
	default:
		return fmt.Sprintf("unknown action %q (review-accept, approve-charter, approve-design, dismiss-finding, waive, lower-risk, extend-budget, unblock, cancel, close-with-exception, retry-task, go-solo, apply-integration)", action)
	}
	return ""
}

// offer is the terminal command for an owner decision, or "" when SHIP would refuse it now.
func offer(s *State, c policy.Charter, snap, action, target string) string {
	if decisionProblem(s, c, snap, action, target) != "" {
		return ""
	}
	cmd := "ship decide " + s.Item + " " + action
	if target != "" {
		cmd += " " + target
	}
	switch action {
	case "approve-charter", "approve-design", "dismiss-finding", "waive", "close-with-exception", "lower-risk", "extend-budget":
		cmd += ` --reason "…"`
	}
	return "`" + cmd + "`"
}

// dismissOffer is how the owner dismisses what a review found.
func dismissOffer(s *State, r reviewState) string {
	var ids []string
	for _, f := range r.Blocking {
		ids = append(ids, f.ID)
	}
	if len(ids) == 0 && r.Request != nil {
		ids = append(ids, r.Request.Packet)
	}
	for i, id := range ids {
		if cmd := offer(s, policy.Charter{}, "", "dismiss-finding", id); cmd != "" {
			if rest := ids[i+1:]; len(rest) > 0 {
				cmd += " (the same for " + strings.Join(rest, ", ") + ")"
			}
			return cmd
		}
	}
	return "`ship status " + s.Item + "` lists them"
}

// reviewOffer is the command that accepts item's pending review, or why it can't be
// accepted now.
func (e *Engine) reviewOffer(ctx context.Context, item string) (cmd, why string) {
	h, err := e.open(item, false, false)
	if err != nil {
		return "", err.Error()
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err.Error()
	}
	if p := decisionProblem(h.st, h.charter, snap.ID, "review-accept", ""); p != "" {
		if rp := reviewProblem(h.st, h.charter, snap.ID); rp != "" {
			p = rp
		}
		return "", p
	}
	return offer(h.st, h.charter, snap.ID, "review-accept", ""), ""
}

// decideInChat performs a decision the Lead recorded from the owner's chat reply.
func (e *Engine) decideInChat(ctx context.Context, h *handle, d ownerDecision, source, words string) (string, error) {
	if d.action == "review-accept" && source == "user_chat" {
		return e.acceptInChat(ctx, h, d, words)
	}
	s := h.st
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	if id, ok := strings.CutPrefix(d.target, "red:"); ok { // "ac1" is AC1
		for _, c := range s.Criteria {
			if strings.EqualFold(c.ID, id) {
				d.target = "red:" + c.ID
			}
		}
	}
	p := decisionProblem(s, h.charter, snap.ID, d.action, d.target)
	if !d.chat {
		msg := fmt.Sprintf("decision: %s is made by the owner in their terminal, not from a chat reply", d.ref())
		switch {
		case d.action == "commit":
			return "", fmt.Errorf("%s (`ship commit %s`)", msg, s.Item)
		case d.action == "approve-design" && s.Mode == "design" && s.Risk != "sensitive":
			return "", errors.New("decision: record the owner's approval of a design with ship_record(kind=design_approval, source=user_chat, text=<their exact words>)")
		case p != "":
			return "", fmt.Errorf("%s; and SHIP would refuse it now: %s", msg, p)
		}
		return "", fmt.Errorf("%s: %s", msg, offer(s, h.charter, snap.ID, d.action, d.target))
	}
	if source != "user_chat" {
		return "", fmt.Errorf("decision: ref=%q is the owner's call: source must be user_chat, with their exact words in text. Ask them", d.ref())
	}
	if p != "" {
		return "", fmt.Errorf("decision: %s: %s", d.ref(), p)
	}
	if d.action == "restart" {
		if cur := e.specViewOf(s.Project, s.Spec).parts[s.SpecPart]; cur != nil && cur.Item != s.Item {
			return "", fmt.Errorf("decision: %s was started again already (item %s)", s.SpecPart, cur.Item)
		}
	}
	if err := h.append("decision", snap.ID, map[string]string{"text": words, "source": "user_chat", "ref": d.ref()}); err != nil {
		return "", err
	}
	next := "Call ship_next(project=" + s.Root + ", spec=" + s.Spec + ")"
	if s.SpecRole != "part" {
		next = ""
	}
	cancel := func() error {
		return h.append("status", snap.ID, map[string]string{"status": StCancelled, "summary": "cancelled by the owner in chat: " + words, "source": "user_chat"})
	}
	switch d.action {
	case "waive":
		return "Waived " + d.target + ".", h.append("waiver", snap.ID, map[string]string{"text": words, "source": "user_chat", "ref": d.target})
	case "unblock":
		return "Unblocked.", h.append("unblocked", snap.ID, map[string]string{"text": words, "source": "user_chat"})
	case "cancel":
		return "Cancelled.", cancel()
	case "restart":
		if !Terminal(s.Status) {
			if err := cancel(); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("%s starts again as a new item; files already in the checkout stay. %s.", s.SpecPart, next), nil
	case "retry-task":
		if err := h.append("crew_grant", "", map[string]string{"task": d.target, "source": "user_chat", "reason": words}); err != nil {
			return "", err
		}
		return grantedText(d.target), nil
	case "go-solo":
		return h.goSolo(ctx, "the owner said: "+clip(words, 200))
	}
	return "", fmt.Errorf("unknown decision %q", d.ref())
}

func grantedText(task string) string {
	return fmt.Sprintf("Granted one more attempt at %s. ship_next starts it.", task)
}

// restarted reports whether the owner asked for this part to be started again: the item
// no longer stands for its part.
func (s *State) restarted() bool {
	return Terminal(s.Status) && !finished(s) && slices.ContainsFunc(s.Notes, func(n Note) bool {
		return n.Kind == "decision" && n.Ref == "restart" && n.Source == "user_chat"
	})
}

// chatLines are the decisions of this item that came from the owner's chat replies.
func chatLines(s *State) []string {
	var out []string
	add := func(what, words string) {
		out = append(out, strings.TrimSpace(s.SpecPart+" "+what)+" (\""+clip(normSpace(words), 160)+"\")")
	}
	if s.Accepted.inChat() && finished(s) {
		out = append(out, strings.TrimSpace(s.SpecPart+" "+s.Accepted.String()))
	}
	for _, t := range s.Takeovers {
		if t.Reason == reasonOwnerSolo {
			add("solo for the rest of the run", t.Words)
		}
	}
	for _, n := range s.Notes {
		if n.Kind != "decision" || n.Source != "user_chat" {
			continue
		}
		if d, ok := parseDecision(n.Ref); ok && d.chat {
			add(n.Ref, n.Text)
		}
	}
	return out
}

// chatDecisions are the chat decisions of every item of a run, oldest item first.
func (v *specView) chatDecisions(run string) []string {
	var out []string
	for i := len(v.all) - 1; i >= 0; i-- {
		if st := v.all[i]; st.SpecRole == "part" && st.run() == run {
			out = append(out, chatLines(st)...)
		}
	}
	return out
}

// reviewAsks tells the owner how to close each part that waits for their review.
func (v *specView) reviewAsks(parts []string) string {
	var out []string
	for _, id := range parts {
		item := v.status(id).Item
		cmd, why := v.e.reviewOffer(context.Background(), item)
		if cmd == "" {
			cmd = fmt.Sprintf("not yet: %s; call ship_finish(item=%s) again", why, item)
		}
		out = append(out, id+" ("+cmd+")")
	}
	return strings.Join(out, "; ")
}

// retryAsk are the owner's choices when a Builder can't get a task done.
func (h *handle) retryAsk(ids []string) string {
	var refs []string
	for _, id := range ids {
		refs = append(refs, "retry "+id)
	}
	return fmt.Sprintf("Ask them: one more attempt, or should you build the rest yourself? Then %s, and call ship_next. Don't choose for them.", chatCall(h.st.Item, append(refs, "go-solo")...))
}

// Grant is the owner's newest "try again" for a task.
type Grant struct {
	Seq   int
	Words string
}

// honourGrant starts the attempt the owner granted task id, if its latest attempt is older.
func (h *handle) honourGrant(ctx context.Context, w *WaveState, id string) (bool, error) {
	c := h.st.Crew
	g, a := c.Granted[id], c.Latest(id)
	if g.Seq == 0 || a == nil || a.Seq > g.Seq || a.Report != nil && !h.heldTask(id) {
		return false, nil
	}
	err := h.retryTask(ctx, w, id, cmp.Or("the owner asked for one more attempt: "+g.Words, "the owner asked for one more attempt"))
	return err == nil, err
}

// acceptText is reviewOffer for a sentence.
func (e *Engine) acceptText(ctx context.Context, item string) string {
	cmd, why := e.reviewOffer(ctx, item)
	if cmd == "" {
		return "not possible now: " + why
	}
	return cmd
}

// clipText is clip for a sentence that may hold a command: it never cuts one in half.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if i := strings.LastIndex(s[:n], "`ship "); i > 0 && !strings.Contains(s[i+1:n], "`") {
		return strings.TrimRight(s[:i], " (") + " …"
	}
	return clip(s, n)
}
