package engine

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iD024/ship/internal/spec"
)

// 0.3.6 section 3.2. Setup (a part's) and pre (a task's) commands are shown in the plan
// summary, so the owner's one yes approves them; this is what they may not do. Phase 4
// runs them.

// setupDeny is the one deny list: a command matching an entry is refused at plan time.
var setupDeny = []struct {
	Name string
	Re   *regexp.Regexp
}{
	{"sudo", regexp.MustCompile(`\bsudo\b`)},
	{"curl or wget piped to a shell", regexp.MustCompile(`\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(sh|bash)\b`)},
	{"git push", regexp.MustCompile(`\bgit\s+push\b`)},
	{"git reset --hard", regexp.MustCompile(`\bgit\s+reset\s+--hard\b`)},
	{"git checkout", regexp.MustCompile(`\bgit\s+checkout\b`)},
	{"git clean", regexp.MustCompile(`\bgit\s+clean\b`)},
}

var reRedirectOrFlag = regexp.MustCompile(`^[0-9]*>{1,2}|^-[^=]*=`)

var reRmRecursive = regexp.MustCompile(`\brm\s+(-[a-zA-Z]*\s+)*-[a-zA-Z]*[rR]`)

// setupProblem says why a setup or pre command is refused, or "" when it is fine.
func setupProblem(root string, c spec.SetupCmd) string {
	for _, d := range setupDeny {
		if d.Re.MatchString(c.Command) {
			return fmt.Sprintf("%s is not allowed in setup or pre commands", d.Name)
		}
	}
	if c.Cwd != "" && outsideRepo(root, c.Cwd) {
		return fmt.Sprintf("cwd %q is outside the repo", c.Cwd)
	}
	for _, tok := range strings.Fields(c.Command) {
		tok = strings.Trim(tok, `"'`)
		tok = reRedirectOrFlag.ReplaceAllString(tok, "")
		if tok != "" && outsideRepo(root, tok) {
			if reRmRecursive.MatchString(c.Command) {
				return fmt.Sprintf("rm -rf of %q is outside the repo", tok)
			}
			return fmt.Sprintf("%q is outside the repo (setup may only write inside it)", tok)
		}
	}
	return ""
}

// outsideRepo reports whether p is an absolute path outside root, a home or variable
// path, or a relative path that climbs out of root.
func outsideRepo(root, p string) bool {
	switch {
	case p == "/dev/null":
		return false
	case strings.HasPrefix(p, "~"), strings.HasPrefix(p, "$"):
		return true
	case strings.HasPrefix(p, "/"):
		r, err := filepath.Rel(filepath.ToSlash(root), p)
		return err != nil || r == ".." || strings.HasPrefix(r, "../")
	case strings.Contains(p, ".."):
		c := path.Clean(p)
		return c == ".." || strings.HasPrefix(c, "../")
	}
	return false
}

// setupPlanProblems checks every part's setup and every task's pre commands of a plan.
func setupPlanProblems(root string, p spec.Plan) []string {
	var out []string
	check := func(where string, cs []spec.SetupCmd) {
		for _, c := range cs {
			if why := setupProblem(root, c); why != "" {
				out = append(out, fmt.Sprintf("%s command %q: %s", where, clip(c.Command, 60), why))
			}
		}
	}
	for _, x := range p.Parts {
		check("part "+x.ID+" setup", x.Setup)
		for _, t := range x.Tasks {
			check("part "+x.ID+" task "+t.ID+" pre", t.Pre)
		}
	}
	return out
}
