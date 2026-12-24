package diagnose

import (
	"fmt"
	"strings"
	"time"
)

// Rule 16: the owner said go solo and it changed nothing.
func rule16SoloNotHonoured(in *Input) []Finding {
	var out []Finding
	for _, it := range in.Items {
		var refused, ev []string
		named := false
		var from time.Time
		for _, d := range in.Decisions {
			if d.Item != it.ID {
				continue
			}
			if !d.NoEffect {
				if d.What == "go-solo" && from.IsZero() {
					from = d.TS
				}
				continue
			}
			if d.What != "" && d.What != "go-solo" {
				continue
			}
			named = named || d.What != ""
			text := "the owner's command took " + partName(it.Part, it.ID) + " over and recorded nothing"
			if d.What != "" {
				text = "`ship decide " + it.ID + " " + d.What + "` was refused: " + clipStr(d.Why, 200)
			}
			refused = append(refused, evidenceAt(in, d.TS, text, d.Ref))
		}
		what := ""
		if named || len(refused) > 1 {
			ev = refused
			what = fmt.Sprintf("The owner ran %d commands on %s that changed nothing", len(refused), partName(it.Part, it.ID))
			if len(refused) == 1 {
				what = "The owner ran a command on " + partName(it.Part, it.ID) + " that changed nothing"
			}
			if named {
				what += ", go-solo among them."
			} else {
				what += ". Their text wasn't recorded; in a part that waits for Builders it is usually go-solo."
			}
		}
		if !from.IsZero() {
			for _, b := range it.Builds {
				if b.By == "builders" && b.TS.After(from) {
					ev = append(ev, evidenceAt(in, from, "go-solo took effect on "+partName(it.Part, it.ID), ""),
						evidenceAt(in, b.TS, fmt.Sprintf("%s given to a Builder all the same: %s", b.Task, b.Packet), b.Ref))
					what = strings.TrimSpace(what + fmt.Sprintf(" The owner's go-solo on %s took effect, but a Builder was started after it.", partName(it.Part, it.ID)))
					break
				}
			}
		}
		if what == "" {
			continue
		}
		out = append(out, Finding{
			What:     what,
			Evidence: capEvidence(ev, 8),
			Cause:    "SHIP refused the command because the item looked as if it had no crew, or a later step didn't read the setting. The part goes on waiting for Builders.",
			Code:     "internal/engine/decisions.go decisionProblem; internal/engine/solo.go (*handle).goSolo",
			Next:     "Tell the agent \"go solo\" in chat; if the next step still names a Builder, say \"restart\" (the files stay) and report it as a SHIP bug.",
		})
	}
	return out
}
