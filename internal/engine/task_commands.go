package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/worktree"
)

// A task's run commands. The plan lists them, the owner's yes approves them,
// and the engine runs them once the task's files are written and before its checks: in the
// Builder's worktree, or in the checkout for a task the Lead builds.

// commandProblem says why a run command is refused, or "".
func commandProblem(root string, c spec.SetupCmd) string {
	if why := setupProblem(root, c); why != "" {
		return why
	}
	if reInstaller.MatchString(c.Command) {
		return "an install belongs in the part's setup, not in run"
	}
	if class, why := policy.ClassifyCommand(c.Command); class != policy.Allowed {
		return "not allowed here: it " + why
	}
	return ""
}

// planCommands are the commands a build of the plan runs besides its checks, each with the
// part or task it belongs to.
func planCommands(p spec.Plan) []string {
	var out []string
	add := func(where string, cs []spec.SetupCmd) {
		for _, c := range cs {
			out = append(out, fmt.Sprintf("`%s` (%s)", clip(c.Command, 100), where))
		}
	}
	for _, x := range p.Parts {
		add(x.ID, x.Setup)
		for _, t := range x.Tasks {
			add(x.ID+"/"+t.ID, t.Pre)
			add(x.ID+"/"+t.ID, t.Run)
		}
	}
	return out
}

func commandList(cs []spec.SetupCmd) string {
	var out []string
	for _, c := range cs {
		s := "`" + c.Command + "`"
		if c.Cwd != "" && c.Cwd != "." {
			s += " (in " + c.Cwd + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// ---------- in a Builder's worktree ----------

// runsUsed counts the attempt's checks and the run commands that failed; a command that
// passes is free.
func (b *builderCtx) runsUsed() int {
	n := 0
	for _, r := range b.a.Runs {
		if r.Reused == "" && (r.Criterion != "" || !evidence.IsPass(r)) {
			n++
		}
	}
	return n
}

func (b *builderCtx) tree(ctx context.Context) (string, error) {
	wc := inWorktree(ctx, b.charter, b.a.Worktree, b.st.RunAssets)
	s, err := snapshot.Compute(ctx, b.a.Worktree, wc.ExtraInputs, wc.Scratch, b.e.tmpDir())
	return s.Tree, err
}

// runCommands runs the task's run commands in the worktree, unless its files are as the
// last run left them. What a command changed outside the task's files is put back. The
// text says what ran; ok is false when a command failed.
func (b *builderCtx) runCommands(ctx context.Context) (text string, ok bool, err error) {
	if len(b.task.Run) == 0 {
		return "", true, nil
	}
	wt, r := b.a.Worktree, worktree.Repo{Root: b.st.Root}
	shared := sharedDirs(b.charter, b.st.RunAssets)
	var lines []string
	for i, c := range b.task.Run {
		rec, tail, err := runCommandIn(ctx, b.e, inWorktree(ctx, b.charter, wt, b.st.RunAssets), b.pid, wt, b.st.Item, c.Command, c.Cwd, "", "run", c.TimeoutS)
		if err != nil {
			return "", false, err
		}
		after, err := b.tree(ctx)
		if err != nil {
			return "", false, err
		}
		changed, err := r.ChangedPaths(ctx, rec.Tree, after)
		if err != nil {
			return "", false, err
		}
		changed = slices.DeleteFunc(changed, func(f string) bool { return slices.Contains(shared, f) })
		var mine, outside []string
		for _, f := range changed {
			if b.task.mayWrite(f) {
				mine = append(mine, f)
			} else {
				outside = append(outside, f)
			}
		}
		if len(outside) > 0 {
			if err := r.PutBack(ctx, wt, rec.Tree, outside); err != nil {
				return "", false, fmt.Errorf("`%s` changed files outside this task and they could not be put back: %w", c.Command, err)
			}
			if after, err = b.tree(ctx); err != nil {
				return "", false, err
			}
		}
		pass := evidence.IsPass(rec)
		made := ""
		if pass && i == len(b.task.Run)-1 {
			made = after
		}
		if err := b.appendIf("task_run", map[string]any{"packet": b.p.ID, "evidence": rec, "made": made, "outside": outside}); err != nil {
			return "", false, fmt.Errorf("the command ran but its result was NOT recorded: %w", err)
		}
		line := fmt.Sprintf("SHIP ran `%s`", c.Command)
		if !pass {
			line += fmt.Sprintf(" before the checks and it failed (%s, exit %d); the checks did not run. Last output:\n%s", rec.Verdict, rec.Exit, indent(strings.TrimSpace(tailOf(tail, 1500))))
			return strings.Join(append(lines, line), "\n"), false, nil
		}
		line += ": " + counted(len(mine), "file") + " changed"
		if len(mine) > 0 {
			line += " (" + listFiles(mine, 6) + ")"
		}
		line += "."
		if len(outside) > 0 {
			line += " Outside this task's files, so put back: " + listFiles(outside, 6) + "."
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), true, nil
}

// madeNow reports whether the worktree is as the last complete set of run commands left it.
func (b *builderCtx) madeNow(ctx context.Context) (bool, error) {
	if len(b.task.Run) == 0 {
		return true, nil
	}
	if b.a.Made == "" {
		return false, nil
	}
	tree, err := b.tree(ctx)
	return tree == b.a.Made, err
}

// reportRuns makes the outputs from the files as they are now, and runs each check that has
// no pass on them: a report never carries stale outputs. It returns what failed, or "".
func (b *builderCtx) reportRuns(ctx context.Context) (string, error) {
	fresh, err := b.madeNow(ctx)
	if fresh || err != nil {
		return "", err
	}
	text, ok, err := b.runCommands(ctx)
	if err != nil {
		return "", err
	} else if !ok {
		return text, nil
	}
	wc := inWorktree(ctx, b.charter, b.a.Worktree, b.st.RunAssets)
	var fails []string
	ran := onceIn{}
	for _, c := range b.p.Criteria {
		snap, err := snapshot.Compute(ctx, b.a.Worktree, wc.ExtraInputs, wc.Scratch, b.e.tmpDir())
		if err != nil {
			return "", err
		}
		if b.greenAt(c, snap.ID) {
			continue
		}
		line, err := b.runCheck(ctx, c, "green", ran)
		if err != nil {
			return "", err
		}
		if last := b.a.Runs[len(b.a.Runs)-1]; !evidence.IsPass(last) {
			fails = append(fails, line)
		}
	}
	return strings.Join(fails, "\n"), nil
}

// greenAt reports whether criterion c passed on the worktree's snapshot id.
func (b *builderCtx) greenAt(c Criterion, id string) bool {
	return slices.ContainsFunc(b.a.Runs, func(r evidence.Record) bool {
		return r.Criterion == c.ID && evidence.IsPass(r) && evidence.IsCurrent(r, id, b.envOf(c))
	})
}

// ---------- in the checkout ----------

// runLeadCommands runs t's run commands in the checkout. failure is what the Lead has to
// fix; outside are the files the commands changed that aren't the task's: they stay.
func (h *handle) runLeadCommands(ctx context.Context, t Task) (failure string, outside []string, err error) {
	if len(t.Run) == 0 {
		return "", nil, nil
	}
	before, err := h.snapshot(ctx)
	if err != nil {
		return "", nil, err
	}
	for i, c := range t.Run {
		err := runSetupCmd(ctx, h, h.st.Root, SetupRun{Part: h.st.SpecPart, Task: t.ID, Index: i, Kind: "run"}, c)
		var sf *SetupFailure
		if errors.As(err, &sf) {
			return fmt.Sprintf("SHIP ran `%s` before the checks and it failed (%s); the checks did not run. Last output:\n%s", sf.Command, sf.Verdict, indent(tailOf(sf.Tail, 1500))), nil, nil
		} else if err != nil {
			return "", nil, err
		}
	}
	after, err := h.snapshot(ctx)
	if err != nil {
		return "", nil, err
	}
	changed, err := h.repo().ChangedPaths(ctx, before.Tree, after.Tree)
	if err != nil {
		return "", nil, err
	}
	return "", slices.DeleteFunc(changed, t.mayWrite), nil
}

// ---------- at intake ----------

var (
	reBinaryFile = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|avif|ico|icns|bmp|tiff?|psd|pdf|woff2?|ttf|otf|eot|mp3|mp4|m4a|wav|ogg|webm|mov|zip|gz|tgz|tar|7z|jar|wasm|so|dll|exe|bin|sqlite3?|db|xlsx|docx|pptx|glb|parquet)$`)
	reScriptFile = regexp.MustCompile(`(?i)(^|/)(scripts?|tools?|bin)/([^/]+/)*[^/*?]+\.(m?js|cjs|ts|py|sh|rb)$|(^|/)(gen|make|build|render|export|fetch)[^/*?]*\.(m?js|cjs|ts|py|sh|rb)$`)
	reCodeFolder = regexp.MustCompile(`^(src|lib|app|apps|pkg|packages|internal|cmd|components|tests?|scripts?|tools?|docs)(/|$)`)
	reSegment    = regexp.MustCompile(`&&|\|\||[;|]|\$\(`)
	// fileReaders only read the files they are given: a check that starts with one can't
	// have made them itself.
	fileReaders = strings.Fields("test [ ls cat wc head tail stat file cmp diff du md5sum sha256sum identify grep jq")
)

// checkedFiles are the files a check reads before anything in it could have made them.
func checkedFiles(c spec.TaskCriterion) []string {
	var out []string
	for _, seg := range reSegment.Split(c.Check, -1) {
		f := strings.Fields(seg)
		if len(f) == 0 {
			continue
		}
		if !slices.Contains(fileReaders, f[0]) {
			break
		}
		args := f[1:]
		if f[0] == "grep" || f[0] == "jq" { // the pattern may look like a file
			args = args[max(0, len(args)-1):]
		}
		for _, a := range args {
			a = strings.TrimRight(strings.Trim(a, `"'`), ")]")
			if strings.HasPrefix(a, "-") || strings.ContainsAny(a, "$><{}:\"'") || path.Ext(a) == "" || strings.Trim(path.Ext(a), ".*?0123456789") == "" {
				continue
			}
			out = append(out, filepath.ToSlash(filepath.Join(c.Cwd, a)))
		}
	}
	return out
}

// outputProblems finds the tasks that need a file no Builder can write and no command
// makes. refused are certain; unclear are for the Lead to look at.
func outputProblems(root string, p spec.Plan) (refused, unclear []string) {
	var files []string
	listed := false
	exists := func(w string) bool { // w is a path or a glob
		if !listed {
			listed = true
			_ = filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
				if err != nil || len(files) > 50000 {
					return fs.SkipAll
				}
				if d.IsDir() {
					if n := d.Name(); n == ".git" || n == "node_modules" {
						return fs.SkipDir
					}
					return nil
				}
				if r, err := filepath.Rel(root, f); err == nil {
					files = append(files, filepath.ToSlash(r))
				}
				return nil
			})
		}
		return slices.ContainsFunc(files, func(f string) bool { return f == w || isGlob(w) && policy.MatchGlob(w, f) })
	}
	writes := func(t spec.Task, f string) bool { return Task{Writes: t.Writes}.mayWrite(f) }
	for _, x := range p.Parts {
		for _, t := range x.Tasks {
			if len(t.Run) > 0 {
				continue
			}
			where := fmt.Sprintf("part %s: task %s", x.ID, t.ID)
			maker := "" // what else may make the file
			switch {
			case len(t.Pre) > 0:
				maker = "its pre command"
			case len(x.Setup) > 0:
				maker = "the part's setup"
			}
			var bins, folders []string
			script := ""
			for _, w := range t.Writes {
				switch {
				case reBinaryFile.MatchString(w) && exists(w):
					unclear = append(unclear, fmt.Sprintf("%s lists %s, which exists already: a Builder can't change it. If a command makes it again, list that in the task's run.", where, w))
				case reBinaryFile.MatchString(w) && maker != "":
					unclear = append(unclear, fmt.Sprintf("%s lists %s: a Builder can't write it. That is fine if %s makes it; if one of the task's own scripts does, list the command in run.", where, w, maker))
				case reBinaryFile.MatchString(w):
					bins = append(bins, w)
				case script == "" && reScriptFile.MatchString(w):
					script = w
				case isGlob(w) && strings.Trim(path.Base(w), "*?") == "" && !reCodeFolder.MatchString(w):
					folders = append(folders, w)
				}
			}
			var reads []string
			for _, c := range t.Criteria {
				for _, f := range checkedFiles(c) {
					made, listed := false, false
					for _, ox := range p.Parts {
						for _, o := range ox.Tasks {
							if !writes(o, f) {
								continue
							}
							listed = true
							if len(o.Run)+len(o.Pre)+len(ox.Setup) > 0 || slices.ContainsFunc(o.Writes, reBinaryFile.MatchString) {
								made = true // or that task's own problem
							}
						}
					}
					switch {
					case made || exists(f):
					case !reBinaryFile.MatchString(f):
						if !listed && maker == "" {
							unclear = append(unclear, fmt.Sprintf("%s: %s reads %s, which no task writes and which isn't there. If a script makes it, add it to writes and list the command in run.", where, c.ID, f))
						}
					case maker != "":
						unclear = append(unclear, fmt.Sprintf("%s: %s reads %s, which no Builder can write. That is fine if %s makes it.", where, c.ID, f, maker))
					case !slices.Contains(reads, f):
						reads = append(reads, f)
					}
				}
			}
			if need := slices.Concat(bins, reads); len(need) > 0 {
				refused = append(refused, fmt.Sprintf("%s: a Builder writes text files only, so it can't make %s. List the command that makes it in the task's run; SHIP runs it after the task's files are written and before its checks. For example %s", where, listFiles(need, 4), exampleRun(t, script, need)))
			} else if script != "" && len(folders) > 0 {
				unclear = append(unclear, fmt.Sprintf("%s writes %s and %s. If the script makes those files, list its command in the task's run, for example %s", where, script, strings.Join(folders, ", "), exampleRun(t, script, nil)))
			}
		}
	}
	return refused, unclear
}

// exampleRun is the task as it could be sent again.
func exampleRun(t spec.Task, script string, need []string) string {
	ws := slices.Clone(t.Writes)
	if script == "" {
		script = "scripts/make-" + strings.ToLower(t.ID) + ".mjs"
		ws = append([]string{script}, ws...)
	}
	for _, f := range need {
		if !(Task{Writes: ws}).mayWrite(f) {
			ws = append(ws, f)
		}
	}
	cmd := "node "
	switch path.Ext(script) {
	case ".py":
		cmd = "python3 "
	case ".sh":
		cmd = "sh "
	case ".rb":
		cmd = "ruby "
	}
	return fmt.Sprintf(`{"id":"%s",…,"writes":["%s"],"run":[{"command":"%s"}]}`, t.ID, strings.Join(ws, `","`), cmd+script)
}

// intakePlanProblems is planProblems for a plan nobody has built yet: it also refuses the
// tasks a Builder can't do. Where the charter gives every part to the Lead it doesn't.
func intakePlanProblems(ctx context.Context, s *State, p spec.Plan) (probs, unclear []string) {
	probs = planProblems(ctx, s.Root, p, s.SpecSrc.outline(), s.Notes)
	refused, unclear := outputProblems(s.Root, p)
	if c, _, err := policy.Load(s.Root); err == nil && (c.SpecRunner() == "lead" || c.Team.Off()) {
		return probs, unclear
	}
	return append(probs, refused...), unclear
}
