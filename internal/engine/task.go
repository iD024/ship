package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/spec"
)

// taskText is what is said about a task to whoever builds it.
type taskText struct {
	Criteria                []Criterion
	Writes                  []string
	Likely                  []string // files to start with
	Weak                    []string // check criteria that already passed before the work
	Run                     []string // commands SHIP runs after the files are written
	Derived                 bool     // SHIP shows by itself that the tests fail without the code
	Consumes, Produces      []string
	DesignRanges, SpecLines []string // "docs/ship/x-design.md:12-30 (Data model)"

	// The same for every task of the part.
	Constraints    []string
	Journeys       []string // how SHIP clicks through the part's pages
	Earlier        string
	Standards      string
	Brief, UIBrief bool
}

// taskContent is what the builder of task t needs to know, whoever builds it.
func (h *handle) taskContent(t Task) *taskText {
	p := &taskText{Writes: t.Writes, Brief: h.charter.BriefOn(), Consumes: t.Consumes, Produces: t.Produces}
	p.Constraints, p.DesignRanges, p.SpecLines = h.packetSpecContext(t)
	p.Earlier = h.earlierParts()
	p.Weak = h.weakChecks(t)
	for _, c := range t.Run {
		p.Run = append(p.Run, commandList([]spec.SetupCmd{c}))
	}
	for _, w := range t.Writes {
		if isUIPath(w, h.charter.UI) {
			p.UIBrief = true
		}
	}
	if p.UIBrief {
		p.Journeys = h.journeyLines()
	}
	for _, id := range t.Criteria {
		for _, c := range h.st.Criteria {
			if c.ID == id {
				p.Criteria = append(p.Criteria, c)
			}
		}
	}
	for _, w := range t.Writes {
		if !isGlob(w) {
			if _, err := os.Stat(filepath.Join(h.st.Root, w)); err == nil {
				p.Likely = append(p.Likely, w)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(h.st.Root, ".ship", "standards.md")); err == nil {
		p.Standards = clip(string(b), 2000)
	}
	return p
}

// own is what is only about this task.
func (p *taskText) own() string {
	var s strings.Builder
	s.WriteString("## Criteria you prove\n")
	for _, c := range p.Criteria {
		red := ""
		if p.Derived { // SHIP shows it by itself; the steps say to write tests first
		} else if c.ExpectRed && c.Class == "check" {
			red = " SHIP already ran this check before your work; you don't record a RED for it."
			if slices.Contains(p.Weak, c.ID) {
				red = " " + c.ID + " already passes: it can't prove this task. Still do the work the criterion describes."
			}
		} else if c.ExpectRed {
			red = " Record its RED first: write the test, then ship_run(purpose=red)."
		}
		cwd := ""
		if c.Cwd != "" && c.Cwd != "." {
			cwd = " in " + c.Cwd
		}
		fmt.Fprintf(&s, "- %s: %s. Check `%s`%s.%s\n", c.ID, c.Expect, c.Check, cwd, red)
	}
	fmt.Fprintf(&s, "\n## Files you may write\n%s\n", strings.Join(p.Writes, ", "))
	if len(p.Run) > 0 {
		fmt.Fprintf(&s, "\n## SHIP runs for you\nOnce your files are written and before the checks, SHIP runs these commands. Write what they need, not the files they make:\n- %s\n", strings.Join(p.Run, "\n- "))
	}
	if len(p.Likely) > 0 {
		fmt.Fprintf(&s, "\n## Start with\n%s\n", strings.Join(p.Likely, ", "))
	}
	if len(p.Consumes) > 0 {
		fmt.Fprintf(&s, "\n## Consumes (from earlier tasks)\n- %s\n", strings.Join(p.Consumes, "\n- "))
	}
	if len(p.Produces) > 0 {
		fmt.Fprintf(&s, "\n## Produces (for later tasks)\n- %s\n", strings.Join(p.Produces, "\n- "))
	}
	if len(p.DesignRanges) > 0 {
		fmt.Fprintf(&s, "\n## Read only these design lines\n- %s\n", strings.Join(p.DesignRanges, "\n- "))
	}
	if len(p.SpecLines) > 0 {
		fmt.Fprintf(&s, "\n## Spec lines your criteria cover\n- %s\n", strings.Join(p.SpecLines, "\n- "))
	}
	return s.String()
}

// shared is what is the same for every task of the part.
func (p *taskText) shared() string {
	var s strings.Builder
	if len(p.Constraints) > 0 {
		fmt.Fprintf(&s, "\n## Global constraints\n- %s\n", strings.Join(p.Constraints, "\n- "))
	}
	if len(p.Journeys) > 0 {
		fmt.Fprintf(&s, "\n## SHIP clicks through this when the part is done\nIt is the test of what the page shows and does: write no page test for it. Use the same names for buttons and fields, and the same texts. You can't change the steps.\n- %s\n", strings.Join(p.Journeys, "\n- "))
	}
	if p.Earlier != "" {
		fmt.Fprintf(&s, "\n## Earlier parts\n%s\n", p.Earlier)
	}
	if p.Brief {
		s.WriteString("\n## " + strings.TrimRight(string(assets.Brief), "\n") + "\n")
	}
	if p.UIBrief {
		s.WriteString("\n## " + strings.TrimRight(string(assets.UIBrief), "\n") + "\n")
	}
	if p.Standards != "" {
		fmt.Fprintf(&s, "\n## Project standards\n%s\n", p.Standards)
	}
	return s.String()
}
