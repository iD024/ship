package diagnose

import (
	"fmt"
	"sort"
	"time"
)

// Rule 19: the machine stopped hard while SHIP was writing.
func rule19Crash(in *Input) []Finding {
	repairs := in.pick(func(l Line) bool { return l.Kind == "git" && (l.Event == "repaired" || l.Event == "healed") })
	ds := append([]Damage(nil), in.Damage...)
	since := map[string]bool{} // logs written to again after the damage
	for i := range ds {
		if ds[i].After.IsZero() {
			ds[i].After = in.To
		} else {
			since[ds[i].File] = true
		}
	}
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].After.Before(ds[j].After) })
	var out []Finding
	add := func(f Finding) {
		f.Cause = "Windows, WSL or the machine stopped (a sleep, an update, `wsl --shutdown`, a power cut) while SHIP and git still had writes in memory."
		f.Code = "internal/fsx/fsx.go (GitDurable, AppendSync); internal/engine/protect.go"
		f.Next = "Check that the run's branch is whole (`ship diagnose` lists what git can't read) and say continue. Keep WSL from being stopped while a run is going."
		out = append(out, f)
	}
	for len(ds) > 0 {
		// Damages whose windows overlap are one crash: it came after the last line before
		// any of them, and before the first line after.
		from, to := ds[0].Before, ds[0].After
		var same, rest []Damage
		for i, d := range ds {
			if i > 0 && (d.Before.After(to) || d.After.Before(from)) {
				rest = append(rest, d)
				continue
			}
			same = append(same, d)
			if d.Before.After(from) {
				from = d.Before
			}
			if d.After.Before(to) {
				to = d.After
			}
		}
		ds = rest
		f := Finding{What: fmt.Sprintf("The machine stopped hard after %s; the next line SHIP wrote is from %s. What was written just before is damaged or gone in %d log(s).", tl(in, from), tl(in, to), len(same))}
		for _, d := range same {
			next := "nothing since"
			if since[d.File] {
				next = "then " + tl(in, d.After)
			}
			f.Evidence = append(f.Evidence, evidenceAt(in, d.Before, fmt.Sprintf("last whole line of %s, then %d NUL bytes, %s", d.File, d.Bytes, next), ""))
		}
		for _, it := range in.Items {
			if it.Commit != "" && !it.Committed.After(to) && from.Sub(it.Committed) < 5*time.Minute {
				f.Evidence = append(f.Evidence, evidenceAt(in, it.Committed, fmt.Sprintf("%s was committed as %.8s shortly before: check it", it.Part, it.Commit), it.ID+"/events.jsonl"))
			}
		}
		for _, l := range repairs {
			if !l.TS.Before(to) {
				f.Evidence = append(f.Evidence, describe(in, l))
			}
		}
		f.Evidence = capEvidence(f.Evidence, 12)
		add(f)
	}
	if len(out) == 0 && len(repairs) > 0 {
		add(Finding{What: fmt.Sprintf("SHIP found and repaired damaged git objects %s: a crash had taken them.", times(len(repairs))), Evidence: capEvidence(in.evidence(repairs...), 12)})
	}
	return out
}
