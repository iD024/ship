package engine

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.6 section 3.2. Setup (a part's) and pre (a task's) commands are shown in the plan
// summary, so the owner's one yes approves them; this is what they may not do.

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
			return fmt.Sprintf("%s is not allowed in setup, pre or run commands", d.Name)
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
			return fmt.Sprintf("%q is outside the repo (it may only write inside it)", tok)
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
		if why := lockedInstall(x); why != "" {
			out = append(out, why)
		}
		for _, t := range x.Tasks {
			check("part "+x.ID+" task "+t.ID+" pre", t.Pre)
			for _, c := range t.Run {
				if why := commandProblem(root, c); why != "" {
					out = append(out, fmt.Sprintf("part %s task %s run command %q: %s", x.ID, t.ID, clip(c.Command, 60), why))
				}
			}
		}
	}
	if p.App != nil && p.App.Start != "" {
		if why := startProblem(root, p.App.Start); why != "" {
			out = append(out, fmt.Sprintf("app start command %q: %s", clip(p.App.Start, 60), why))
		}
	}
	return out
}

// startProblem says why the command that opens the app is refused, or "". It is the one
// command that may run for as long as the journeys need it.
func startProblem(root, cmd string) string {
	if why := setupProblem(root, spec.SetupCmd{Command: strings.ReplaceAll(cmd, "$PORT", "8080")}); why != "" {
		return why
	}
	if class, why := policy.ClassifyCommand(cmd); class != policy.Allowed && class != policy.LongRunning {
		return why
	}
	return ""
}

// SetupFailure is a setup or pre command that did not pass (Task is empty for setup).
type SetupFailure struct {
	Part, Task, Kind, Command, Verdict, Tail string
}

func (f *SetupFailure) Error() string {
	where := "setup"
	if f.Task != "" {
		where = "task " + f.Task + " " + cmp.Or(f.Kind, "pre")
	}
	return fmt.Sprintf("part %s %s command `%s` failed (%s). Last output:\n%s", f.Part, where, f.Command, f.Verdict, f.Tail)
}

// beforeChecks says the failure to whoever builds the part.
func (f *SetupFailure) beforeChecks() string {
	return fmt.Sprintf("SHIP ran `%s` before the checks and it failed (%s); the checks did not run. Last output:\n%s", f.Command, f.Verdict, indent(tailOf(f.Tail, 1500)))
}

// runSetupCmd runs one command in root inside an effect and records its evidence (check,
// key "setup:...") and a setup_run event. A command that doesn't pass is a *SetupFailure.
func runSetupCmd(ctx context.Context, h *handle, root string, r SetupRun, c spec.SetupCmd) error {
	var fail *SetupFailure
	_, err := h.effect("setup", map[string]string{"part": r.Part, "task": r.Task, "index": strconv.Itoa(r.Index), "command": c.Command}, func() (map[string]string, error) {
		rec, tail, err := runCriterionIn(ctx, h.e, h.runCharter(ctx), h.pid, root, h.st.Item, Criterion{Check: c.Command, Cwd: c.Cwd}, "check", c.TimeoutS)
		if err != nil {
			return nil, err
		}
		rec.CommandKey = "setup:" + rec.CommandKey
		ok := rec.Verdict == evidence.Pass
		if !ok {
			ls := strings.Split(strings.TrimSpace(cmp.Or(h.e.output(h.pid, rec), tail)), "\n")
			fail = &SetupFailure{r.Part, r.Task, r.Kind, c.Command, rec.Verdict, strings.Join(ls[max(0, len(ls)-40):], "\n")}
		}
		if err := h.append("run_finished", rec.Snapshot, map[string]any{"run_id": ids.New("run"), "evidence": rec}); err != nil {
			return nil, err
		}
		r.Command, r.OK = c.Command, ok
		if list := packageList(c); ok && list != "" {
			r.Manifest = fileHash(root, list)
		}
		return nil, h.append("setup_run", "", r)
	})
	if err == nil && fail != nil {
		err = fail
	}
	return err
}

// runPartSetup runs the part's setup in the checkout, skipping what already ran green. An
// install waits, with the commands after it, while the package list it reads isn't there:
// the part writes it. built says that files came in since: then nothing waits, and an
// install whose package list changed runs again.
func runPartSetup(ctx context.Context, h *handle, part spec.Part, built bool) error {
	for i, c := range part.Setup {
		list := packageList(c)
		done := h.st.setupDone(part.ID, "", i)
		if list != "" {
			now := fileHash(h.st.Root, list)
			if now == "" && !built {
				return nil
			}
			done = done && (!built || now == h.st.installedFrom(part.ID, i))
		}
		if done {
			continue
		}
		if err := runSetupCmd(ctx, h, h.st.Root, SetupRun{Part: part.ID, Index: i}, c); err != nil {
			return err
		}
	}
	return nil
}

// packageList is the file that lists the packages install command c installs, or "" when c
// isn't an install or reads none.
func packageList(c spec.SetupCmd) string {
	if at := reInstaller.FindStringIndex(c.Command); at == nil || at[0] != 0 {
		return ""
	}
	f, name := strings.Fields(c.Command), ""
	switch f[0] {
	case "npm", "pnpm", "bun", "yarn":
		name = "package.json"
	case "go":
		name = "go.mod"
	case "cargo":
		name = "Cargo.toml"
	case "uv":
		name = "pyproject.toml"
	}
	if i := slices.Index(f, "-r"); i > 0 && i < len(f)-1 { // pip install -r requirements.txt
		name = f[i+1]
	}
	if name == "" {
		return ""
	}
	return path.Join(c.Cwd, name)
}

// fileHash is the hash of the file rel in root, or "" when it isn't there.
func fileHash(root, rel string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return shaHex(b)
}

var reLockedInstall = regexp.MustCompile(`^npm ci\b|--frozen-lockfile\b|--immutable\b`)

// lockedInstall refuses a part that writes a package list and installs only what the
// lockfile has: nothing in the part could bring the lockfile up to date.
func lockedInstall(x spec.Part) string {
	for _, c := range x.Setup {
		list := packageList(c)
		if list != "" && reLockedInstall.MatchString(c.Command) && slices.ContainsFunc(x.Tasks, func(t spec.Task) bool { return slices.Contains(t.Writes, list) }) {
			return fmt.Sprintf("part %s setup command %q installs only what the lockfile has, and this part writes %s: use a plain install, which updates the lockfile", x.ID, clip(c.Command, 60), list)
		}
	}
	return ""
}
