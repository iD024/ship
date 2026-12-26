package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/secrets"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/worktree"
)

// 0.3.10 fix 2, everything up front. When a spec is read SHIP checks what the build needs:
// git, a first commit, a git identity, the agent files and the commands the plan runs. What
// is missing is offered in the one message that shows the design and the plan. Nothing is
// written to the folder before the owner's yes; after it the engine does what was offered:
//
//	spec_setup  what the yes also approves (recorded when the intake starts)
//	spec_ready  what was done of it, once

// SpecSetup is the event spec_setup: what the folder lacked when the spec was read.
type SpecSetup struct {
	Git      bool   `json:"git,omitempty"`       // no git repository
	Commit   bool   `json:"commit,omitempty"`    // no commit yet
	NoName   bool   `json:"no_name,omitempty"`   // git has no user name and email
	Agents   string `json:"agents,omitempty"`    // "install", or the older version to update
	NoAgents string `json:"no_agents,omitempty"` // why Builders can't be used: the Lead builds
	Browser  string `json:"browser,omitempty"`   // what the plan's journeys lack (journey.Missing)
}

// SpecReady is the event spec_ready.
type SpecReady struct {
	Git      bool     `json:"git,omitempty"`
	Commit   string   `json:"commit,omitempty"`
	Left     []string `json:"left,omitempty"` // files that stayed out of the first commit
	Agents   bool     `json:"agents,omitempty"`
	NoAgents string   `json:"no_agents,omitempty"`

	Browser   bool   `json:"browser,omitempty"`    // the browser for the journeys was downloaded
	NoBrowser string `json:"no_browser,omitempty"` // why not
}

// setupStop is a setup step that needs the owner before the build can go on.
type setupStop struct{ Text string }

func (e *setupStop) Error() string { return e.Text }

// AgentRoles are the subagent files SHIP writes to a project's .agents/agents.
func AgentRoles() []connect.Role {
	return []connect.Role{{Name: "ship-reviewer", Tmpl: assets.Reviewer}, {Name: "ship-builder", Tmpl: assets.Builder}}
}

// ---------- a folder without git ----------

func (e *Engine) noGitDir(root string) string {
	return filepath.Join(e.Home, "nogit", rootKey(root)+".git")
}

// useNoGit makes git calls in root use the private directory its spec was read with, if any.
func (e *Engine) useNoGit(root string) bool {
	d := e.noGitDir(root)
	if _, err := os.Stat(d); err != nil {
		return false
	}
	fsx.UseNoGit(root, d)
	return true
}

// repoRoot is the project folder path belongs to: its git worktree, or the folder whose spec
// was read before it had git.
func (e *Engine) repoRoot(ctx context.Context, path string) (string, error) {
	root, err := snapshot.RepoRoot(ctx, path)
	if err == nil {
		return root, nil
	}
	dir, derr := realDir(path)
	if derr != nil || fsx.HasGit(dir) {
		return "", err
	}
	for {
		if e.useNoGit(dir) {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", err
		}
		dir = up
	}
}

func realDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", path)
	}
	return abs, nil
}

// readWithoutGit lets an intake read a spec in a folder that has no git: its snapshots go to
// a private git directory in the SHIP store, and the folder itself stays as it is.
func (e *Engine) readWithoutGit(ctx context.Context, project, specPath string) error {
	dir, err := realDir(project)
	if project == "" || err != nil || fsx.HasGit(dir) {
		return nil // ensureProject says what is wrong, if anything is
	}
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("git is not installed on this machine, and SHIP needs it. Tell the user to install it (for example `sudo pacman -S git` or `sudo apt install git`), then start again")
	}
	if _, err := e.repoRoot(ctx, dir); err == nil {
		return nil
	}
	if home, _ := os.UserHomeDir(); dir == filepath.Dir(dir) || home != "" && dir == filepath.Clean(home) {
		return fmt.Errorf("%s is the home folder or the root of the disk, not a project: give the folder that holds the spec's project", dir)
	}
	if _, _, err := resolveSpecFile(dir, specPath); err != nil {
		return err
	}
	d := e.noGitDir(dir)
	if err := fsx.MkdirPrivate(d); err != nil {
		return err
	}
	if _, err := gitCmdEnv(ctx, dir, []string{"GIT_DIR=" + d, "GIT_WORK_TREE=" + dir}, "init", "-q"); err != nil {
		os.RemoveAll(d)
		return err
	}
	fsx.UseNoGit(dir, d)
	return nil
}

// ---------- the check ----------

// checkSetup says what the folder lacks for a spec build, or nil.
func (e *Engine) checkSetup(ctx context.Context, root string) *SpecSetup {
	w := SpecSetup{Git: !fsx.HasGit(root)}
	c, _, err := policy.Load(root)
	if err != nil {
		return nil // the first part says what is wrong with the charter
	}
	if tip, err := refTip(ctx, root, "HEAD"); err == nil && tip == "" {
		w.Commit = true
	}
	w.NoName = (w.Commit || c.SpecCommit() == "branch") && commitIdentity(ctx, root) != nil
	if !c.Team.Off() && c.SpecRunner() != "lead" {
		w.Agents, w.NoAgents = e.agentFiles(root)
	}
	if w == (SpecSetup{}) {
		return nil
	}
	return &w
}

// commitIdentity is the environment for a commit SHIP makes on its own: nothing when git
// knows who the owner is, else SHIP's name. The git configuration is never written.
func commitIdentity(ctx context.Context, root string) []string {
	for _, v := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := gitCmd(ctx, root, "-c", "user.useConfigOnly=true", "var", v); err != nil {
			return []string{"GIT_AUTHOR_NAME=" + worktree.BaseAuthor, "GIT_AUTHOR_EMAIL=" + worktree.Email, "GIT_COMMITTER_NAME=" + worktree.BaseAuthor, "GIT_COMMITTER_EMAIL=" + worktree.Email}
		}
	}
	return nil
}

// agentFiles says what to do about the Builder and Reviewer files: offer is "install" or the
// version they have now; why is set when Builders can't be used here at all.
func (e *Engine) agentFiles(root string) (offer, why string) {
	_, err := os.Stat(e.rolePath(root, agentBuilder))
	have := err == nil
	no := func(s string) (string, string) {
		if have {
			return "", "" // the ones there are used as they are
		}
		return "", s
	}
	if e.Host == HostClaude { // they come with SHIP's own folder there
		return no("SHIP's folder for Claude Code is incomplete (the owner can run `ship connect claude`)")
	}
	bin := connect.PinnedBinary(e.Home)
	if bin == "" {
		return no("SHIP isn't connected to Antigravity on this machine (the owner can run `ship connect antigravity`)")
	}
	if m := rePinned.FindStringSubmatch(filepath.Base(bin)); m != nil && m[1] != Version {
		return no(fmt.Sprintf("the connected SHIP is %s but this conversation runs %s (a restart of the App fixes that)", m[1], Version))
	}
	acts, err := connect.Workspace(e.Home, root, bin, AgentRoles(), true, false)
	if err != nil {
		return no(err.Error())
	}
	if !slices.ContainsFunc(acts, func(a string) bool { return strings.Contains(a, " subagent ") }) {
		return "", ""
	}
	if v := pinnedVersion(builderRolePath(root)); v != "" && v != Version {
		return v, ""
	}
	return "install", ""
}

func installAgents(home, root, bin string) error {
	_, err := connect.Workspace(home, root, bin, AgentRoles(), false, false)
	return err
}

const gitignoreText = "node_modules/\n.env\n.env.*\n!.env.example\n.ship/wt/\n.ship/runs/\n.ship/debug/\n"

// writesGitignore: the first commit brings a .gitignore only when there is none and no task
// of the plan is to write it.
func writesGitignore(s *State) bool {
	if _, err := os.Lstat(filepath.Join(s.Root, ".gitignore")); err == nil {
		return false
	}
	for _, p := range s.SpecPlan.Parts {
		for _, t := range p.Tasks {
			if slices.Contains(t.Writes, ".gitignore") {
				return false
			}
		}
	}
	return true
}

// setupOffer is what the one message to the owner also says: what their yes sets up, and
// what SHIP can't provide.
func setupOffer(s *State) string {
	out := []string{"\"" + healthLine(s.SpecPlan) + "\""}
	if w := s.SpecSetup; w != nil {
		var will []string
		as := ""
		if w.NoName {
			as = " (as \"SHIP\", because git has no name and email here)"
		}
		if w.Git {
			will = append(will, "run git init here")
		}
		if w.Commit {
			ig := ""
			if writesGitignore(s) {
				ig = ", a .gitignore"
			}
			will = append(will, "make a first commit"+as+" with only "+s.Spec+ig+" and SHIP's own files; every other file stays untracked")
		} else if as != "" {
			will = append(will, "commit each part to its ship branch"+as)
		}
		switch w.Agents {
		case "":
		case "install":
			will = append(will, "install its Builder and Reviewer agents in .agents/")
		default:
			will = append(will, "update its Builder and Reviewer agents in .agents/ from "+w.Agents+" to "+Version)
		}
		if d := browserDownload(s); d != "" {
			will = append(will, d)
		}
		if len(will) > 0 {
			out = append(out, "\"After your yes, SHIP will: "+strings.Join(will, "; ")+".\"")
		}
		if w.NoAgents != "" {
			out = append(out, "Builders can't be used here: "+w.NoAgents+". The Lead builds the parts itself.")
		}
	}
	if js := s.SpecPlan.Journeys; len(js) > 0 {
		var names []string
		for _, j := range js {
			names = append(names, j.ID+" "+j.Title)
		}
		out = append(out, "\"SHIP opens the app in a hidden browser and clicks through it: "+strings.Join(names, "; ")+".\"")
		if s.SpecSetup != nil && s.SpecSetup.Browser == journey.NoNode {
			out = append(out, "That needs Node.js and npm, which aren't installed here. Without them the build goes on, and SHIP lists what only a click-through proves for their eyes.")
		}
	}
	if cs := planCommands(s.SpecPlan); len(cs) > 0 {
		more := ""
		if len(cs) > 12 {
			more = fmt.Sprintf(" and %d more", len(cs)-12)
		}
		out = append(out, "\"The build also runs these commands: "+strings.Join(cs[:min(len(cs), 12)], ", ")+more+".\"")
	}
	if m := missingCommands(s.SpecPlan); len(m) > 0 {
		out = append(out, "The plan runs commands this machine doesn't have: "+strings.Join(m, ", ")+". They need to install those, or its checks will fail.")
	}
	if r := reviewPlan(s); r != "" {
		out = append(out, "\""+r+"\"")
	}
	out = append(out, "\"After your yes, the build starts in a new conversation: you open one and send /ship continue.\"")
	return " Say this in the same message, once: " + strings.Join(out, " ")
}

// checkBrowser records what the journeys of plan p lack on this machine, so that the offer
// before the yes and what is done after it are the same.
func (h *handle) checkBrowser(p spec.Plan) error {
	if len(p.Journeys) == 0 {
		return nil
	}
	var w SpecSetup
	if h.st.SpecSetup != nil {
		w = *h.st.SpecSetup
	}
	lacks := journey.Missing(h.e.Home)
	if w.Browser == lacks {
		return nil
	}
	w.Browser = lacks
	return h.append("spec_setup", "", w)
}

// browserDownload is what the yes to a plan with journeys also downloads, or "".
func browserDownload(s *State) string {
	if s.SpecSetup == nil {
		return ""
	}
	what := ""
	switch s.SpecSetup.Browser {
	case journey.NoTool:
		what = "the tool that drives the browser (about 20 MB)"
	case journey.NoChromium:
		what = "a small Chromium (about 300 MB)"
	case journey.NoBoth:
		what = "a small Chromium and the tool that drives it (about 300 MB)"
	default:
		return ""
	}
	return "download " + what + " into SHIP's own folder, once and never into this project"
}

// ---------- commands the plan runs ----------

// missingCommands are the programs the plan's setup, pre, run, check and done commands start that
// are not on the PATH, sorted.
func missingCommands(p spec.Plan) []string {
	var cmds []string
	for _, x := range p.Parts {
		for _, c := range x.Setup {
			cmds = append(cmds, c.Command)
		}
		for _, t := range x.Tasks {
			for _, c := range slices.Concat(t.Pre, t.Run) {
				cmds = append(cmds, c.Command)
			}
			for _, c := range t.Criteria {
				cmds = append(cmds, c.Check)
			}
		}
	}
	for _, d := range p.DoneChecks {
		cmds = append(cmds, d.Command)
	}
	if p.App != nil {
		cmds = append(cmds, p.App.Start)
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range cmds {
		for _, n := range commandNames(c) {
			if !seen[n] {
				seen[n] = true
				if _, err := exec.LookPath(n); err != nil {
					out = append(out, n)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

var (
	reAssign    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	reProgram   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)
	shellBefore = strings.Fields("if then elif else while until do ! { time") // a command follows
	shellSkip   = strings.Fields("for case select function in fi done esac } [[ [ test cd echo printf exit export set unset true false source . eval exec command read return shift trap wait : type local pwd ulimit umask let declare break continue pushd popd")
	runsAnother = strings.Fields("env timeout nice nohup xargs sudo")
)

// commandNames are the programs a shell command line starts, in order. It reads quotes and
// separators only; what it can't be sure of (a path, a variable) it leaves out.
func commandNames(cmd string) []string {
	var out []string
	start := true    // the next word is a command
	wrapped := false // the next plain word is the command of env, timeout, …
	word := func(w string) {
		switch {
		case w == "" || !start:
		case reAssign.MatchString(w) || slices.Contains(shellBefore, w):
		case wrapped && (w[0] == '-' || w[0] >= '0' && w[0] <= '9'):
		default:
			wrapped = slices.Contains(runsAnother, w)
			start = wrapped
			if reProgram.MatchString(w) && !slices.Contains(shellSkip, w) {
				out = append(out, w)
			}
		}
	}
	var cur strings.Builder
	quoted := false // the word had quotes, so it may be empty text or data
	end := func() { word(cur.String()); cur.Reset(); quoted = false }
	next := func() { end(); start, wrapped = true, false }
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; r {
		case '\'', '"':
			quoted = true
			for i++; i < len(rs) && rs[i] != r; i++ {
				if rs[i] == '\\' && r == '"' {
					i++
				}
				if i < len(rs) {
					cur.WriteRune(rs[i])
				}
			}
		case '\\':
			if i++; i < len(rs) {
				cur.WriteRune(rs[i])
			}
		case ' ', '\t':
			end()
		case '>', '<': // a redirection: its target is no command
			if cur.Len() > 0 && !quoted && strings.Trim(cur.String(), "0123456789") == "" {
				cur.Reset()
			}
			end()
			for i+1 < len(rs) && strings.ContainsRune("><&| \t", rs[i+1]) {
				i++
			}
			for i+1 < len(rs) && !strings.ContainsRune(" \t;|&()<>\n", rs[i+1]) {
				i++
			}
		case ';', '|', '&', '(', ')', '\n', '`':
			if r == '(' && strings.HasSuffix(cur.String(), "$") {
				cur.Reset()
			}
			next()
		default:
			cur.WriteRune(r)
		}
	}
	end()
	return out
}

// ---------- after the yes ----------

// readyIntake is makeReady for a finished intake that no one holds.
func (e *Engine) readyIntake(ctx context.Context, in *State) error {
	if in == nil || in.SpecSetup == nil || in.SpecReady != nil {
		return nil
	}
	release, err := e.begin(in.Item, "ship_start")
	if err != nil {
		return err
	}
	defer release()
	h, err := e.open(in.Item, true, true)
	if err != nil {
		return err
	}
	defer h.log.Release(h.w)
	return e.makeReady(ctx, h)
}

// makeReady does what the yes to a spec approved besides the plan: git init, the agent files
// and the first commit. Each step looks at the folder as it is now, so it can be repeated,
// and a repository that has a history by then is left exactly as it is.
func (e *Engine) makeReady(ctx context.Context, h *handle) error {
	st := h.st
	w := st.SpecSetup
	if st.SpecRole != "intake" || st.Status != StAnswered || w == nil || st.SpecReady != nil {
		return nil
	}
	var did SpecReady
	if w.Git && !fsx.HasGit(st.Root) {
		fsx.DropNoGit(st.Root)
		if _, err := gitCmd(ctx, st.Root, "init", "-q"); err != nil {
			e.useNoGit(st.Root)
			return &setupStop{"git init failed in " + st.Root + ": " + err.Error()}
		}
	}
	did.Git = w.Git
	tip, err := refTip(ctx, st.Root, "HEAD")
	if err != nil {
		return err
	}
	first := w.Commit && tip == ""
	if first {
		_, pid, created, err := e.ensureProject(ctx, st.Root, true)
		if err != nil {
			return err
		}
		c, _, err := policy.Load(st.Root)
		if err != nil {
			return err
		}
		if slices.Contains(created, ".ship/charter.json") {
			if _, err := e.projectBaseline(ctx, pid, st.Root, c, true); err != nil {
				return err
			}
		}
		h.charter = c
		if writesGitignore(st) {
			if err := writeProjectFile(st.Root, ".gitignore", []byte(gitignoreText)); err != nil {
				return err
			}
		}
	}
	did.NoAgents = w.NoAgents
	if w.Agents != "" {
		busy := false
		if w.Agents != "install" { // files another open item uses are not swapped under it
			busy, _ = e.WorkspaceBusy(st.Root)
		}
		if !busy {
			if err := installAgents(e.Home, st.Root, connect.PinnedBinary(e.Home)); err != nil {
				if _, serr := os.Stat(e.rolePath(st.Root, agentBuilder)); serr != nil {
					did.NoAgents = err.Error()
				}
			} else {
				did.Agents = true
			}
		}
	}
	if first {
		if did.Commit, did.Left, err = h.firstCommit(ctx); err != nil {
			return err
		}
	}
	if browserDownload(st) != "" {
		// Without a browser the build goes on, so a failed download never stops it here.
		if err := journey.Install(ctx, e.Home); err != nil {
			did.NoBrowser = err.Error()
		} else {
			did.Browser = true
		}
	}
	if err := h.append("spec_ready", "", did); err != nil {
		return err
	}
	if did.Git {
		fsx.DropNoGit(st.Root)
		os.RemoveAll(e.noGitDir(st.Root)) // the private copy of the folder's snapshots
	}
	return nil
}

// firstCommit commits the spec and the files SHIP wrote, nothing else, as the first commit
// of a repository that has none. The files are scanned for secrets before.
func (h *handle) firstCommit(ctx context.Context) (commit string, left []string, err error) {
	st := h.st
	cand := []string{st.Spec, ".ship/project.json", ".ship/charter.json"}
	if f := st.SpecFiles; f != nil {
		cand = append(cand, f.Design.Path, f.Plan.Path)
	}
	if read, _ := os.ReadFile(filepath.Join(st.Root, ".gitignore")); string(read) == gitignoreText {
		cand = append(cand, ".gitignore")
	}
	for _, r := range AgentRoles() {
		cand = append(cand, ".agents/agents/"+r.Name+".md")
	}
	var groups map[string]any
	if b, _ := os.ReadFile(filepath.Join(st.Root, ".agents", "hooks.json")); json.Unmarshal(b, &groups) == nil && len(groups) == 1 && groups[connect.GuardGroup] != nil {
		cand = append(cand, ".agents/hooks.json")
	}
	var files, lines []string
	ents := map[string]string{}
	for _, f := range cand {
		full := filepath.Join(st.Root, filepath.FromSlash(f))
		fi, err := os.Lstat(full)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if strings.HasPrefix(f, ".agents/agents/") && pinnedVersion(full) == "" {
			continue // the owner's own agent
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return "", nil, err
		}
		for i, l := range strings.Split(string(b), "\n") {
			lines = append(lines, fmt.Sprintf("%s:%d: %s", f, i+1, l))
		}
		mode := "100644"
		if fi.Mode()&0o111 != 0 {
			mode = "100755"
		}
		files, ents[f] = append(files, f), mode
	}
	stop := func(what string) error {
		return &setupStop{"the first commit was not made: " + what + ". Remove it from the file (or, for a false alarm, add the path to secrets_allow in .ship/charter.json), then say continue"}
	}
	if found := secrets.ScanLines(lines, h.charter.SecretsAllow); len(found) > 0 {
		var at []string
		for _, x := range firstNF(found, 3) {
			at = append(at, fmt.Sprintf("%s (%s)", x.Location, x.Rule))
		}
		return "", nil, stop("possible secret at " + strings.Join(at, ", "))
	}
	if _, err := secrets.Gitleaks(ctx, st.Root, lines, h.charter.SecretsAllow); err != nil {
		return "", nil, stop(err.Error())
	}
	for _, f := range files {
		id, err := hashFile(ctx, st.Root, f, true)
		if err != nil {
			return "", nil, err
		}
		ents[f] += " " + id
	}
	commit, err = commitFromTree(ctx, st.Root, commitIdentity(ctx, st.Root), "", "Start "+specBase(st.Spec)+": the spec and SHIP's files\n", files, ents)
	if err != nil {
		return "", nil, &setupStop{"the first commit could not be made: " + err.Error()}
	}
	for _, args := range [][]string{{"diff", "--cached", "--name-only", "-z"}, {"ls-files", "-o", "--exclude-standard", "--directory", "--no-empty-directory", "-z"}} {
		out, err := gitCmd(ctx, st.Root, args...)
		if err != nil {
			continue // only for the message
		}
		left = append(left, strings.FieldsFunc(out, func(r rune) bool { return r == 0 })...)
	}
	return commit, left, nil
}

// readyLine says in the finished plan what was set up.
func readyLine(s *State) string {
	r := s.SpecReady
	if r == nil {
		return ""
	}
	var did []string
	if r.Git {
		did = append(did, "git init")
	}
	if r.Commit != "" {
		l := "first commit " + shortID(r.Commit)
		if len(r.Left) > 0 {
			l += " (left out of it: " + listFiles(r.Left, 6) + ")"
		}
		did = append(did, l)
	}
	if r.Agents {
		did = append(did, "agents installed in .agents/")
	}
	if r.Browser {
		did = append(did, "a browser for the journeys")
	}
	line := ""
	if len(did) > 0 {
		line = "Set up: " + strings.Join(did, "; ") + ".\n"
	}
	if r.NoBrowser != "" {
		line += "The browser for the journeys isn't there: " + r.NoBrowser + ". The build goes on without it, and what only a journey proves is listed for the owner's eyes. Tell them.\n"
	}
	return line
}

// sameConversation reports whether nothing says that a conversation was opened since the
// event session wrote at ts. The App keeps one SHIP server for several conversations, so a
// /ship continue counts besides another server.
func (e *Engine) sameConversation(session string, ts time.Time) bool {
	c := e.continued.Load()
	return session == e.Session && (c == nil || !c.After(ts))
}

// approvedHere reports whether the owner's yes to the plan st came in this conversation.
func (e *Engine) approvedHere(st *State) bool {
	yes := specYes(st)
	return st.SpecRole == "intake" && yes != nil && e.sameConversation(st.LeaseSession, yes.TS)
}

// newConversation is what the owner hears after the yes. The planning is the longest part of
// a run's history, and every step of a conversation sends all of it again; the App also
// reads new agent files only when a conversation starts.
const newConversation = "The plan is saved. Open a new conversation in this folder and send /ship continue: the build starts there with a short history, which uses far fewer tokens."

// stopForNewConversation stops the run once, before its first step, when that comes in the
// conversation of the yes. It returns nil otherwise, and once the owner heard it and stayed.
func (n *conductor) stopForNewConversation() (*NextResult, error) {
	here := false
	for _, st := range n.e.projectStates(n.pid) {
		if st.run() != n.run {
			continue
		}
		if st.AskedNewConv {
			return nil, nil
		}
		here = here || n.e.approvedHere(st)
	}
	if !here {
		return nil, nil
	}
	return n.emit(n.part.ID, NextResult{Action: "ask", newConv: true, Ask: newConversation,
		Next: "Tell the owner this and end your turn. If they already said they stay here, call ship_next again now."})
}
