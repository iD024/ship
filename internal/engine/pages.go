package engine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/worktree"
)

// The page of pictures that comes with the final report: what every journey saw last, on a
// phone and on a desktop, beside the lines only the owner can judge. It is one file that
// needs nothing else, in the folder git ignores. The agent gets its path and no more.

//go:embed pages.html
var pagesHTML string

var pagesTemplate = template.Must(template.New("pages").Parse(pagesHTML))

type journeyPage struct {
	Name                string
	Steps, Judge, Notes []string
	Pictures            []picture
}

type picture struct {
	Label string
	Data  template.URL
}

// passShots is the folder, under shots, with the pictures of a journey's newest pass.
func passShots(run, journey string) string { return run + "-" + journey }

// writePages writes the page of the finished run and returns the report's line about it, or
// "" when there is no picture to show.
func (h *handle) writePages(ctx context.Context, v *specView, p spec.Plan) string {
	eyes := eyeLines(p)
	judge := func(mine func(part string) bool) (out []string) { // gives each line once
		for _, x := range p.Parts {
			for i, a := range x.Accept {
				if eyes[x.ID][i+1] && mine(x.ID) {
					out = append(out, a)
					delete(eyes[x.ID], i+1)
				}
			}
		}
		return out
	}
	var pages []journeyPage
	notes := 0
	for _, j := range p.Journeys {
		r := v.journeyRun(p, j)
		if r == nil || !evidence.IsPass(*r) {
			continue
		}
		g := journeyPage{Name: j.ID + " " + j.Title, Steps: j.Steps, Pictures: h.pictures(j)}
		if len(g.Pictures) == 0 {
			continue
		}
		for _, l := range strings.Split(h.e.output(h.pid, *r), "\n") {
			if n, ok := strings.CutPrefix(l, "note: "); ok {
				g.Notes = append(g.Notes, n)
				notes++
			}
		}
		g.Judge = judge(func(part string) bool {
			return part == j.After || slices.ContainsFunc(j.Lines(), func(l journey.Line) bool { return l.Part == part })
		})
		pages = append(pages, g)
	}
	if len(pages) == 0 {
		return ""
	}
	unseen := append(judge(func(string) bool { return true }), v.unseenLines(p)...)
	var b bytes.Buffer
	if err := pagesTemplate.Execute(&b, map[string]any{"Spec": specBase(h.st.Spec), "Journeys": pages, "Unseen": unseen}); err != nil {
		return "SHIP couldn't make the page of pictures: " + err.Error()
	}
	file := worktree.RunsExcludeLine + specBase(h.st.Spec) + "-pages.html"
	if err := h.writeWork(ctx, file, b.String()); err != nil {
		return "SHIP couldn't write the page of pictures: " + err.Error()
	}
	noticed := ""
	if notes > 0 {
		noticed = ", with " + counted(notes, "thing") + " SHIP noticed"
	}
	return fmt.Sprintf("Pictures of the pages%s: %s (open it in a browser)", noticed, file)
}

// pictures are those of a journey's newest pass, phone first.
func (h *handle) pictures(j journey.Journey) []picture {
	var out []picture
	for _, w := range j.Widths() {
		b, err := os.ReadFile(filepath.Join(h.e.shotsDir(h.pid, passShots(h.st.run(), j.ID)), fmt.Sprintf("%s-%d.jpg", j.ID, w)))
		if err == nil {
			label := "Phone"
			if w >= 1000 {
				label = "Desktop"
			} else if w >= 600 {
				label = "Tablet"
			}
			out = append(out, picture{fmt.Sprintf("%s, %d px", label, w), template.URL("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b))})
		}
	}
	return out
}
