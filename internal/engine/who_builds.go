package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Who builds a spec part is one recorded setting. It is decided when the
// part starts and read by ship_next, ship_finish, `ship decide` and the status;
// the Builder file appearing or going away mid-part changes the next part only. Going
// solo changes it in any state.

const (
	byLead    = "lead"
	byBuilder = "builder"  // one Builder for the whole part, from a task file
	oldCrew   = "builders" // several at once, in an older version: decided anew

	whyNoBuilders = "Builders can't be used here"
	whyOff        = "team.parallel is off"
	whyCharter    = "the charter's spec.runner is \"lead\""
	whySoloRun    = "the owner switched this run to solo"
	whySoloPart   = "the owner switched this part to solo"
	whyNotSeen    = "the Builders SHIP installed don't start in this conversation"
	whyIdle       = "its Builder was started twice and changed nothing"
	whyStuck      = "its Builder stayed blocked"
	whyStrict     = "integrity is strict, and a Builder can't show its failing tests"
	whyOldAgent   = "the ship-builder file here is an older version's (`ship connect antigravity --project .` updates it)"
)

// PartBuilder is the event part_builder: who builds this part from here on, and why.
type PartBuilder struct {
	Who string `json:"who"` // lead | builder
	Why string `json:"why,omitempty"`
	// Waves are the tasks of each file the Builder gets, fixed when the part started.
	Waves []PartWave `json:"waves,omitempty"`

	Session string    `json:"-"`
	TS      time.Time `json:"-"`
}

// leadBuilds reports whether the Lead builds this part's tasks in the checkout.
func (s *State) leadBuilds() bool { return s.PartBuilder != nil && s.PartBuilder.Who == byLead }

// oneBuilder reports whether one Builder builds the part in the checkout, from a task file.
func (s *State) oneBuilder() bool { return s.PartBuilder != nil && s.PartBuilder.Who == byBuilder }

// byOwner reports whether the owner chose the setting.
func (b PartBuilder) byOwner() bool { return b.Why == whySoloRun || b.Why == whySoloPart }

// whoBuilds is the recorded setting, or what it is to be for a part that has none: one
// that starts now, or one an older version left part-way, whose log says who was at work.
func (h *handle) whoBuilds() PartBuilder {
	if h.st.PartBuilder != nil {
		return *h.st.PartBuilder
	}
	all := h.e.projectStates(h.pid)
	handed := slices.ContainsFunc(h.st.Tasks, func(t Task) bool { return h.st.Issued["do:"+t.ID] })
	role, roleErr := os.ReadFile(h.e.rolePath(h.st.Root, agentBuilder))
	switch {
	case ownerSolo(all, h.st.run()) != "":
		return PartBuilder{Who: byLead, Why: whySoloRun}
	case h.st.Crew != nil && h.st.Crew.Solo != "":
		return PartBuilder{Who: byLead, Why: whySoloPart}
	case h.charter.SpecRunner() == "lead":
		return PartBuilder{Who: byLead, Why: whyCharter}
	case handed, roleErr != nil:
		return PartBuilder{Who: byLead, Why: whyNoBuilders}
	case slices.ContainsFunc(all, func(st *State) bool {
		return st.SpecRole == "part" && st.run() == h.st.run() && st.PartBuilder != nil && (st.PartBuilder.Why == whyNotSeen || st.PartBuilder.Why == whyIdle) && h.e.sameConversation(st.PartBuilder.Session, st.PartBuilder.TS)
	}):
		return PartBuilder{Who: byLead, Why: whyNotSeen}
	case h.charter.Strict():
		return PartBuilder{Who: byLead, Why: whyStrict}
	case strings.Contains(string(role), "ship_build"):
		return PartBuilder{Who: byLead, Why: whyOldAgent}
	case h.charter.Team.Off():
		return PartBuilder{Who: byLead, Why: whyOff}
	}
	if id := h.needsInstall(h.st.Tasks); id != "" {
		return PartBuilder{Who: byLead, Why: id + " changes the list of packages, and the plan has no command that installs them"}
	}
	return PartBuilder{Who: byBuilder}
}

// setBuilder records who builds the part and in which files its tasks go to the Builder,
// once the tasks are known. A plan that is replaced before anyone started on it is laid out
// again.
func (h *handle) setBuilder() error {
	st := h.st
	if st.SpecRole != "part" || len(st.Tasks) == 0 {
		return nil
	}
	if pb := st.PartBuilder; pb != nil && pb.Who != oldCrew {
		if pb.byOwner() || len(st.Handouts) > 0 || len(pb.Waves) == 0 || pb.covers(st.Tasks) {
			return nil
		}
	}
	st.PartBuilder = nil
	pb := h.whoBuilds()
	groups, err := workFiles(st.Tasks)
	if err != nil {
		return err
	}
	for _, g := range groups {
		pb.Waves = append(pb.Waves, PartWave{Tasks: g})
	}
	return h.append("part_builder", "", pb)
}

// covers reports whether the setting is about exactly these tasks.
func (b *PartBuilder) covers(tasks []Task) bool {
	var ids []string
	for _, w := range b.Waves {
		ids = append(ids, w.Tasks...)
	}
	return len(ids) == len(tasks) && !slices.ContainsFunc(tasks, func(t Task) bool { return !slices.Contains(ids, t.ID) })
}

// leadTakesPart gives the part to the Lead from here on, for the owner's reason why.
func (h *handle) leadTakesPart(why string) error {
	if h.st.leadBuilds() && h.st.PartBuilder.byOwner() {
		return nil
	}
	return h.append("part_builder", "", PartBuilder{Who: byLead, Why: why})
}

// PartWave is a group of tasks that share one task file.
type PartWave struct {
	Tasks []string `json:"tasks"`
}

// goSolo is the owner's "build it yourself" for this part.
func (h *handle) goSolo() (string, error) {
	stop := ""
	if h.st.builderOut() {
		stop = "Tell " + h.st.SpecPart + "'s Builder to stop, before you edit anything. "
	}
	if err := h.leadTakesPart(whySoloPart); err != nil {
		return "", err
	}
	return fmt.Sprintf("%sThe Lead builds what is left of %s in the checkout; its files so far stay. This is that part's setting only.\nNext: %s", stop, h.st.SpecPart, NextAction(h.st, h.charter, "")), nil
}

// agentsInstalledHere reports whether this run's yes installed the agent files. The App
// reads them, and the hooks, when a message starts a turn; the turn of the yes is already
// running by then.
func (n *conductor) agentsInstalledHere() bool {
	return slices.ContainsFunc(n.e.projectStates(n.pid), func(st *State) bool {
		return st.run() == n.run && st.SpecReady != nil && st.SpecReady.Agents
	})
}

// goOwnerSolo records the owner's solo for the run and switches the open part to it.
func (n *conductor) goOwnerSolo(words string) error {
	h := n.h
	out := h.st.builderOut()
	if err := h.append("lead_takeover", "", Takeover{Reason: reasonOwnerSolo, Words: clip(words, 300)}); err != nil {
		return err
	}
	if err := h.leadTakesPart(whySoloRun); err != nil {
		return err
	}
	n.solo = true
	if out {
		n.said = append(n.said, "Tell "+n.part.ID+"'s Builder to stop, before you edit anything.")
	}
	n.said = append(n.said, fmt.Sprintf("The owner switched the rest of this run to solo: you build each part yourself in the checkout, and SHIP still finishes and commits each part (%s).", clip(words, 120)))
	return nil
}

// 0.3.9 A4: a run that goes solo is the owner's call, and it is recorded. The Lead
// never offers or takes solo on its own: the owner's words go in ship_next(solo=...),
// once per run, and the engine records them as a lead_takeover (reason owner_solo).

const reasonOwnerSolo = "owner_solo"

// ownerSolo returns the owner's words when this run was switched to solo ("" if not).
func ownerSolo(all []*State, run string) string {
	for _, st := range all {
		if st.SpecRole != "part" || st.run() != run {
			continue
		}
		for _, t := range st.Takeovers {
			if t.Reason == reasonOwnerSolo {
				return t.Words
			}
		}
	}
	return ""
}

// soloNote is the line the handoff shows on a part the owner switched to solo.
func soloNote(s *State) string {
	for _, t := range s.Takeovers {
		if t.Reason == reasonOwnerSolo {
			return fmt.Sprintf("Solo: the owner switched this run to the Lead building each part itself (%s).\n", clip(t.Words, 200))
		}
	}
	return ""
}

// conductorPartGate refuses a Lead's ship_finish on a spec part when the checkout holds
// product edits the part's tasks may not write, or while its Builder is still out. The Conductor finishes parts itself and does not pass through here.
func (e *Engine) conductorPartGate(ctx context.Context, h *handle) string {
	s := h.st
	if !conductorDriven(s) || Terminal(s.Status) || len(s.Tasks) == 0 || s.BaseTree == "" {
		return ""
	}
	if h.whoBuilds().byOwner() {
		return ""
	}
	if s.builderOut() {
		return fmt.Sprintf("Refused: %s's Builder has work it hasn't answered. Wait for its answer, then call ship_next, which checks and finishes the part.", s.SpecPart)
	}
	cannot := func(err error) string {
		return fmt.Sprintf("Refused: SHIP can't tell what changed in the checkout (git: %s), so it can't judge %s. Call ship_next: it repairs what it can, or says what the owner must do.", clip(err.Error(), 200), s.SpecPart)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return cannot(err)
	}
	paths, err := h.repo().ChangedPaths(ctx, s.BaseTree, snap.Tree)
	if err != nil {
		return cannot(err)
	}
	var files []string
	for _, p := range paths {
		if !strings.HasPrefix(p, ".ship/") && !e.tickedPlan(s, p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return ""
	}
	var outside []string
	for _, f := range files {
		if writerOf(s.Tasks, f) == "" {
			outside = append(outside, f)
		}
	}
	if len(outside) == 0 {
		return ""
	}
	return fmt.Sprintf("Refused: %s's tasks may not write %s. Put those files back. ship_next tells you what the part needs; if Builders can't do it, ask the owner.", s.SpecPart, listFiles(outside, 6))
}

// tickedPlan reports whether file f is the spec's plan file as SHIP wrote and ticked it.
func (e *Engine) tickedPlan(s *State, f string) bool {
	in := e.specViewOf(s.Project, s.Spec).planned
	if in == nil || in.SpecFiles == nil || in.SpecFiles.Plan.Path != f {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(f)))
	return err == nil && planHash(b) == in.SpecFiles.Plan.SHA
}

// conductorDriven: a spec part item that ship_next has already stepped (it has conduct steps).
func conductorDriven(s *State) bool { return s.SpecRole == "part" && s.LastStep != nil }

// workFiles divides the tasks, in their order, into the files one Builder gets one after
// the other. A task waits for the next file when SHIP must run a command first: an earlier
// task's run command that it needs, or its own pre command on what an earlier task wrote.
func workFiles(tasks []Task) ([][]string, error) {
	order, err := inOrder(tasks)
	if err != nil {
		return nil, err
	}
	byID := map[string]Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	var needs func(id, on string) bool
	needs = func(id, on string) bool {
		return slices.ContainsFunc(byID[id].DependsOn, func(d string) bool { return d == on || needs(d, on) })
	}
	out := [][]string{nil}
	for _, id := range order {
		cur := out[len(out)-1]
		if slices.ContainsFunc(cur, func(o string) bool {
			return needs(id, o) && (len(byID[o].Run) > 0 || len(byID[id].Pre) > 0)
		}) {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], id)
	}
	return out, nil
}

// needsInstall is a task that changes the list of packages where no command of the plan
// could install them: a Builder has no terminal. "" when there is none.
func (h *handle) needsInstall(tasks []Task) string {
	if _, plan, ok := h.e.specViewOf(h.st.Project, h.st.Spec).planFor(h.st); ok {
		if p := plan.Part(h.st.SpecPart); p != nil && len(p.Setup) > 0 {
			return ""
		}
	}
	for _, t := range tasks {
		if len(t.Run) == 0 && slices.ContainsFunc(t.Writes, isManifest) {
			return t.ID
		}
	}
	return ""
}

// builtBy says who builds the part, for the status and the handoff.
func (s *State) builtBy() string {
	switch {
	case s.leadBuilds() && len(s.Handouts) > 0:
		return "one Builder at first, then the Lead (" + s.PartBuilder.Why + ")"
	case s.leadBuilds():
		return "the Lead (" + s.PartBuilder.Why + ")"
	case s.oneBuilder():
		return "one Builder, from a task file"
	}
	return ""
}
