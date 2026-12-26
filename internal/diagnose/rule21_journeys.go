package diagnose

import (
	"fmt"
	"strings"
)

// Rule 21: a journey (a click-through of the finished app) that failed or that no browser
// could do: at which step and width, where the pictures are, and whether it passed later.
func rule21Journeys(in *Input) []Finding {
	var out []Finding
	at := map[string]int{} // item and command -> its finding
	n := map[string]int{}
	for _, f := range in.Failures {
		if !strings.HasPrefix(f.Command, "ship journey J") {
			continue
		}
		lines := strings.Split(f.Tail, "\n")
		first, unseen := strings.CutPrefix(lines[0], "NOT CHECKED ")
		key := f.Item + f.Command
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Finding{Code: "internal/engine/journeys.go (*handle).doJourney; internal/journey/run.go Run"})
		}
		x := &out[i]
		n[key]++
		part := f.Item
		for _, it := range in.Items {
			if it.ID == f.Item {
				part = partName(it.Part, it.ID)
			}
		}
		if unseen {
			x.Title = "Journey not checked in a browser"
			x.What = fmt.Sprintf("%s: %s was not checked in a browser.", part, first)
			x.Cause = "SHIP had no working browser on this machine. That says nothing about the app."
			x.Next = "Go through these steps by hand once, or make a browser available and run the part's checks again."
		} else {
			x.Title = "Journey failed"
			x.What = fmt.Sprintf("%s: %s failed %s.%s", part, orStr(strings.TrimPrefix(first, "FAIL "), f.Criterion), times(n[key]), passedLater(in, f))
			x.Cause = "The app didn't do what the step says, or the step names something that is called differently on the page."
			x.Next = "Look at the pictures (the last page at each width, when the journey stopped). If the page is right, the step is wrong."
		}
		x.Evidence = append(x.Evidence, evidenceAt(in, f.TS, "run "+f.RunID, f.Ref))
		for _, l := range lines[1:] {
			if strings.HasPrefix(l, "- ") {
				x.Evidence = append(x.Evidence, "  "+clipStr(l[2:], 300))
			}
		}
		for _, p := range f.Shots {
			x.Evidence = append(x.Evidence, "  picture: "+p)
		}
	}
	return out
}

func passedLater(in *Input, f Failure) string {
	for _, l := range in.Lines {
		if l.Kind == "run" && l.Event == "end" && l.Item == f.Item && l.Command == f.Command && strings.HasPrefix(l.Text, "pass") && l.TS.After(f.TS) {
			return " It passed later, at " + tl(in, l.TS) + "."
		}
	}
	return " It didn't pass after that."
}
