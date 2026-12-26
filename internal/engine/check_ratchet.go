package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.9 A1: a plan done check is advisory until it first passes in the run, then it gates
// every later part, and it always gates the run's last part. Nothing is stored for this:
// "first passed in part X" is derived from the runs the part items already hold, so a log
// written by an older version resumes with the same answer.

// scriptRunners are the package managers whose "run X" needs scripts.X.
var scriptRunners = map[string]bool{"npm": true, "pnpm": true, "yarn": true, "bun": true}

// yarnBuiltins are yarn/pnpm/bun words that are not scripts.
var pmBuiltins = map[string]bool{"install": true, "i": true, "ci": true, "add": true, "remove": true, "exec": true, "dlx": true, "create": true, "init": true, "link": true, "pack": true, "publish": true, "audit": true, "outdated": true, "update": true, "upgrade": true, "x": true, "dev": false}

// checkNeeds reports the file or script a check's command depends on, when the command
// has a recognisable shape: script is the package.json script name, file the project path.
func checkNeeds(command string) (script, file string) {
	fields := strings.Fields(command)
	for len(fields) > 0 && strings.Contains(fields[0], "=") && !strings.ContainsAny(fields[0][:strings.Index(fields[0], "=")], "/.") {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return "", ""
	}
	tool := fields[0]
	args := fields[1:]
	firstArg := func(skip ...string) string {
		for _, a := range args {
			if strings.HasPrefix(a, "-") || slices.Contains(skip, a) {
				continue
			}
			return strings.Trim(a, "\"'")
		}
		return ""
	}
	switch {
	case scriptRunners[tool]:
		if len(args) == 0 {
			return "", ""
		}
		w := firstArg()
		switch w {
		case "run", "run-script":
			return firstArg("run", "run-script"), ""
		case "test", "t", "tst":
			return "test", ""
		case "start":
			return "start", ""
		}
		if tool != "npm" && w != "" && !pmBuiltins[w] {
			return w, ""
		}
	case tool == "node":
		for _, a := range args {
			if a == "-e" || a == "--eval" || a == "-p" || a == "--print" {
				return "", ""
			}
			if !strings.HasPrefix(a, "-") {
				return "", strings.Trim(a, "\"'")
			}
		}
	case tool == "sh" || tool == "bash" || tool == "python" || tool == "python3":
		if a := firstArg(); a != "" && strings.ContainsAny(a, "/.") && !strings.HasPrefix(a, "-") {
			return "", a
		}
	}
	return "", ""
}

// runCheckNeedsMet is the sharper half of runCheckApplies: an npm-style "run X" applies
// once scripts.X exists in package.json, and a script or node file once the file exists.
func runCheckNeedsMet(dir, command string) bool {
	script, file := checkNeeds(command)
	if file != "" {
		_, err := os.Stat(filepath.Join(dir, file))
		return err == nil
	}
	if script == "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return true // unreadable package.json: let the check run and say why it fails
	}
	_, ok := pkg.Scripts[script]
	return ok
}

// ratchetKey is the evidence key of a plan check.
func ratchetKey(root string, dc spec.DoneCheck) (string, bool) {
	_, rel, err := within(root, dc.Cwd)
	if err != nil {
		return "", false
	}
	return evidence.CommandKey(dc.Command, rel), true
}

func passedIn(st *State, key string) bool {
	return slices.ContainsFunc(st.Runs, func(r evidence.Record) bool { return r.CommandKey == key && evidence.IsPass(r) })
}

func ranIn(st *State, key string) bool {
	return slices.ContainsFunc(st.Runs, func(r evidence.Record) bool { return r.CommandKey == key })
}

// isLastPart: every other part of the plan is finished (or cancelled).
func (v *specView) isLastPart(plan spec.Plan, id string) bool {
	for _, p := range plan.Parts {
		if p.ID == id {
			continue
		}
		switch v.status(p.ID).Classify() {
		case spec.Done, spec.Review, spec.Cancelled:
		default:
			return false
		}
	}
	return true
}

// closesRun reports whether this item is the run's last part.
func (h *handle) closesRun() bool {
	if h.st.SpecRole != "part" {
		return false
	}
	v := h.e.specViewOf(h.st.Project, h.st.Spec)
	_, plan, ok := v.planFor(h.st)
	return ok && v.isLastPart(plan, h.st.SpecPart)
}

// markAdvisory flags the plan checks that don't gate this finish yet, and whether this is
// the first time the run sees each (so its output is shown once).
func (h *handle) markAdvisory(all []requiredCheck, last bool) {
	st := h.st
	if st.SpecRole != "part" || !slices.ContainsFunc(all, func(c requiredCheck) bool { return c.plan }) {
		return
	}
	v := h.e.specViewOf(st.Project, st.Spec)
	for i := range all {
		c := &all[i]
		if !c.plan {
			continue
		}
		key, ok := ratchetKey(st.Root, spec.DoneCheck{Command: c.criterion.Check, Cwd: c.criterion.Cwd})
		if !ok {
			continue
		}
		passed, seen := passedIn(st, key), ranIn(st, key)
		for _, p := range v.parts {
			if p.Item == st.Item || p.run() != st.run() || !p.Created.Before(st.Created) {
				continue
			}
			passed = passed || passedIn(p, key)
			seen = seen || ranIn(p, key)
		}
		c.seen = seen
		c.advisory = !last && !passed
	}
}

// notBuiltYet names the script file a check runs when that file isn't there: directly, or
// through the package.json script the check names.
func (h *handle) notBuiltYet(command, cwd string) string {
	dir, _, err := within(h.st.Root, cwd)
	if err != nil {
		return ""
	}
	script, file := checkNeeds(command)
	if script != "" {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		data, err := os.ReadFile(filepath.Join(dir, "package.json"))
		if err != nil || json.Unmarshal(data, &pkg) != nil {
			return ""
		}
		_, file = checkNeeds(pkg.Scripts[script])
	}
	if file == "" || filepath.IsAbs(file) || strings.ContainsAny(file, "$*") {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); !os.IsNotExist(err) {
		return ""
	}
	return file
}

// advisoryLine is the note for an advisory check that failed: the first time the run sees
// it, its first 20 output lines follow.
func (h *handle) advisoryLine(c requiredCheck, rec evidence.Record) string {
	if f := h.notBuiltYet(c.criterion.Check, c.criterion.Cwd); f != "" {
		return fmt.Sprintf("advisory: `%s` is not built yet (%s doesn't exist); it gates nothing until it first passes.", c.criterion.Check, f)
	}
	if c.seen {
		return fmt.Sprintf("advisory: `%s` still fails; it gates nothing until it first passes.", c.criterion.Check)
	}
	line := fmt.Sprintf("advisory: `%s` fails (expected until it first passes). Then it gates every later part and the end.", c.criterion.Check)
	data := h.e.output(h.pid, rec)
	if data == "" {
		return line
	}
	ls := strings.Split(strings.TrimSpace(data), "\n")
	return line + " First lines of its output:\n" + indent(strings.Join(ls[:min(20, len(ls))], "\n"))
}

// CheckFirstPass is the part where a plan check first passed in a run ("" = not yet).
type CheckFirstPass struct {
	Name, Command, Part string
}

// firstPasses lists, per plan done check, the first part (in plan order) whose item holds
// a passing run of it.
func (v *specView) firstPasses(plan spec.Plan, run string) []CheckFirstPass {
	var out []CheckFirstPass
	for _, dc := range plan.DoneChecks {
		fp := CheckFirstPass{Name: dc.Name, Command: dc.Command}
		for _, st := range v.started(plan, run) {
			if key, ok := ratchetKey(st.Root, dc); ok && passedIn(st, key) {
				fp.Part = st.SpecPart
				break
			}
		}
		out = append(out, fp)
	}
	return out
}

func firstPassLines(fps []CheckFirstPass) string {
	var b strings.Builder
	for _, f := range fps {
		if f.Part == "" {
			fmt.Fprintf(&b, "done check %s: has not passed yet in this run\n", f.Name)
		} else {
			fmt.Fprintf(&b, "done check %s: first passed in %s\n", f.Name, f.Part)
		}
	}
	return b.String()
}

// advisoryNotes are the finish's advisory lines, for the part's report.
func advisoryNotes(f *FinishResult) []string {
	if f == nil {
		return nil
	}
	var out []string
	for _, p := range f.Proof {
		if strings.HasPrefix(p, "advisory: ") {
			out = append(out, p)
		}
	}
	return out
}
