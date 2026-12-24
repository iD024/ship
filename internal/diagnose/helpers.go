package diagnose

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Small helpers shared by the rules.

func clipStr(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// describe is one line of evidence: local time, what it is, its ids and its Ref.
func describe(in *Input, l Line) string {
	var p []string
	what := l.Kind
	if l.Event != "" {
		what += "/" + l.Event
	}
	p = append(p, what)
	if l.Role != "" {
		p = append(p, l.Role)
	}
	if l.Method != "" {
		p = append(p, l.Method)
	}
	if l.Tool != "" {
		p = append(p, l.Tool)
	}
	for _, kv := range [][2]string{{"item", l.Item}, {"run", l.RunID}, {"packet", l.Packet}, {"task", l.Task}} {
		if kv[1] != "" {
			p = append(p, kv[0]+"="+kv[1])
		}
	}
	if l.PID != 0 {
		p = append(p, fmt.Sprintf("pid=%d", l.PID))
	}
	if l.PGID != 0 {
		p = append(p, fmt.Sprintf("pgid=%d", l.PGID))
	}
	if l.MS != 0 && l.Kind == "call" {
		p = append(p, fmt.Sprintf("%dms", l.MS))
	}
	if l.Text != "" {
		p = append(p, "\""+clipStr(l.Text, 110)+"\"")
	} else if l.AnswerFirst != "" {
		p = append(p, "answer \""+clipStr(l.AnswerFirst, 80)+"\"")
	}
	if l.ErrorText != "" {
		p = append(p, "error \""+clipStr(l.ErrorText, 80)+"\"")
	}
	if l.File != "" {
		p = append(p, "file "+l.File)
	}
	s := tl(in, l.TS) + "  " + strings.Join(p, " ")
	if l.Ref != "" {
		s += "  [" + l.Ref + "]"
	}
	return s
}

func (in *Input) pick(f func(Line) bool) []Line {
	var out []Line
	for _, l := range in.Lines {
		if f(l) {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out
}

func (in *Input) evidence(ls ...Line) []string {
	var out []string
	for _, l := range ls {
		out = append(out, describe(in, l))
	}
	return out
}

// capEvidence keeps at most n lines and says how many were left out.
func capEvidence(ev []string, n int) []string {
	if len(ev) <= n {
		return ev
	}
	out := append([]string{}, ev[:n]...)
	return append(out, fmt.Sprintf("… and %d more", len(ev)-n))
}

func isLeadRole(r string) bool { return r == "" || r == "lead" }

// itemWindow is when an item was alive: created to updated, or to now while open.
func (in *Input) itemWindow(it Item) (time.Time, time.Time) {
	end := it.Updated
	if it.Open && !in.Now.IsZero() {
		end = in.Now
	}
	if end.Before(it.Created) {
		end = it.Created
	}
	return it.Created, end
}

// minRunAge is how old an open item must be before the rules that need time (silent
// gap, turns per task) speak. A young run has not had time to show them: its first
// turns are the Lead reading the spec, before any Builder task exists.
const minRunAge = 15 * time.Minute

// mature reports whether the time rules may judge it: the step has ended, or it has been
// open long enough.
func (in *Input) mature(it Item) bool {
	if !it.Open || in.Now.IsZero() {
		return true
	}
	return in.Now.Sub(it.Created) >= minRunAge
}

func sortedPacketIDs(m map[string]Packet) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := m[ids[i]], m[ids[j]]
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		return ids[i] < ids[j]
	})
	return ids
}

// handout is when a packet was handed to its Builder: the Conductor's packet line, else
// the first step line naming it, else the packet record's creation time.
func (in *Input) handout(p Packet) (time.Time, *Line) {
	for _, l := range in.Lines {
		if l.Kind == "conduct" && l.Event == "packet" && l.Packet == p.ID {
			l := l
			return l.TS, &l
		}
	}
	for _, l := range in.Lines {
		if l.Kind == "conduct" && l.Event == "step" && l.Action == "invoke" && containsID(l.Packet, p.ID) {
			l := l
			return l.TS, &l
		}
	}
	return p.Created, nil
}

func containsID(list, id string) bool {
	for _, s := range strings.Split(list, ",") {
		if strings.TrimSpace(s) == id {
			return true
		}
	}
	return false
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

func evidenceAt(in *Input, t time.Time, text, ref string) string {
	s := tl(in, t) + "  " + text
	if ref != "" {
		s += "  [" + ref + "]"
	}
	return s
}

func partName(part, item string) string {
	if part != "" {
		return part + " (" + item + ")"
	}
	return item
}
