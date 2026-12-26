package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What a build needs is checked when the spec is read, offered in the one
// message the owner says yes to, and done by the engine after that yes.

// connectedHome is a SHIP store with a connected (fake) binary of the given version.
func connectedHome(t *testing.T, version string) string {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin", "ship-"+version+"-0123abcd")
	write(t, home, "bin/ship-"+version+"-0123abcd", "#!/bin/sh\n")
	b, _ := json.Marshal(map[string]string{"pinned": bin})
	write(t, home, "connect-manifest.json", string(b))
	return home
}

// noGitIdentity runs the test without any git user name or email.
func noGitIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

// bareSpec is a folder that holds a spec and a note, and nothing else.
func bareSpec(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "docs/shop.md", strings.Replace(shopSpec, " TBD: max items.", "", 1))
	write(t, dir, "notes.txt", "mine\n")
	return dir
}

func barePart(check string) obj {
	return obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", check, 1))}}
}

func bareIntake(t *testing.T, e *Engine, repo string, parts ...obj) string {
	t.Helper()
	intake, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, parts), Context: []string{"S2"}}); err != nil {
		t.Fatal(err)
	}
	return intake
}

func treeNames(t *testing.T, repo, rev string) []string {
	t.Helper()
	return strings.Fields(gitOut(t, repo, "ls-tree", "-r", "--name-only", rev))
}

func fastConduct(e *Engine) *Engine {
	hour := time.Hour
	e.knobs.reinvokeAfter = &hour
	e.knobs.nextWait = 6 * time.Second
	e.knobs.nextPollEvery = 50 * time.Millisecond
	return e
}

func TestM310EmptyFolderReachesP1AfterOneYes(t *testing.T) {
	noGitIdentity(t)
	repo := bareSpec(t)
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	ask := intakeNext(stateOf(t, e, intake))
	for _, want := range []string{"After your yes, SHIP will", "git init", "first commit", "docs/shop.md", ".gitignore", "as \"SHIP\"", "Builder and Reviewer"} {
		if !strings.Contains(ask, want) {
			t.Fatalf("the one message lacks %q:\n%s", want, ask)
		}
	}
	for _, p := range []string{".git", ".agents", ".gitignore", ".ship/charter.json"} {
		if _, err := os.Stat(filepath.Join(repo, p)); err == nil {
			t.Fatalf("%s was made before the yes", p)
		}
	}
	yes(t, e, intake)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("finish: %v %+v", err, r)
	}
	if out := RenderFinish(r, handoff); !strings.Contains(out, "notes.txt") || !strings.Contains(out, "first commit") {
		t.Fatalf("the result names the commit and what stays untracked:\n%s", out)
	}
	inNewConversation(e)
	n, err := e.Next(ctx, NextInput{Project: repo})
	if err != nil {
		t.Fatal(err)
	}
	if n.Action != "invoke" && n.Action != "do" || !strings.HasPrefix(n.Step, "P1") {
		t.Fatalf("P1 did not start: %+v", n)
	}
	got := treeNames(t, repo, "HEAD")
	want := []string{".agents/agents/ship-builder.md", ".agents/agents/ship-reviewer.md", ".agents/hooks.json",
		".gitignore", ".ship/charter.json", ".ship/project.json", "docs/ship/shop-design.md", "docs/ship/shop-plan.md", "docs/shop.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("first commit holds\n%v, want\n%v", got, want)
	}
	if s := gitOut(t, repo, "status", "--porcelain"); s != "?? notes.txt" {
		t.Fatalf("status %q", s)
	}
	if a := gitOut(t, repo, "log", "-1", "--format=%an <%ae>"); a != "SHIP <ship@noreply.invalid>" {
		t.Fatalf("author %q", a)
	}
	if c := gitOut(t, repo, "config", "--local", "--list"); strings.Contains(c, "user.") {
		t.Fatalf("SHIP wrote the git identity:\n%s", c)
	}
	// Saying it again changes nothing.
	head := gitOut(t, repo, "rev-parse", "HEAD")
	if _, _, err := e.Finish(ctx, FinishInput{Item: intake}); err != nil || gitOut(t, repo, "rev-parse", "HEAD") != head {
		t.Fatalf("a repeated finish: %v", err)
	}
}

// A part of a project without an identity is still committed to its ship branch.
func TestM310PartCommitWithoutIdentity(t *testing.T) {
	noGitIdentity(t)
	repo := bareSpec(t)
	e := fastConduct(newEngine(t, t.TempDir()))
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	finishIntake(t, e, intake)
	item, _ := startPartItem(t, e, repo)
	write(t, repo, "a.txt", "alpha\n")
	if r := handVerify(t, e, item); r.Status != StVerified && r.Status != StChecked {
		t.Fatalf("finish: %+v", r)
	}
	if bc := stateOf(t, e, item).BranchCommit; bc == nil || bc.Commit == "" {
		t.Fatalf("not committed: %+v", bc)
	}
}

// handVerify waives the RED a test skipped and finishes.
func handVerify(t *testing.T, e *Engine, item string) *FinishResult {
	t.Helper()
	if _, err := owner(e).Decide(ctx, item, "waive", "red:AC1", "test"); err != nil {
		t.Fatal(err)
	}
	r, _, err := e.Finish(ctx, FinishInput{Item: item, Summary: "done"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestM310ExistingHistoryIsNeverTouched(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	write(t, repo, "mine.txt", "work in progress\n")
	head, count := gitOut(t, repo, "rev-parse", "HEAD"), gitOut(t, repo, "rev-list", "--count", "--all")
	e := newEngine(t, connectedHome(t, Version))
	intake := bareIntake(t, e, repo, barePart("./check.sh a.txt alpha"))
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	ask := intakeNext(stateOf(t, e, intake))
	if strings.Contains(ask, "git init") || strings.Contains(ask, "first commit") || !strings.Contains(ask, "Builder and Reviewer") {
		t.Fatalf("offer:\n%s", ask)
	}
	yes(t, e, intake)
	finish(t, e, intake)
	startPartItem(t, e, repo)
	if gitOut(t, repo, "rev-parse", "HEAD") != head || gitOut(t, repo, "rev-list", "--count", "--branches") != count {
		t.Fatal("SHIP changed the history")
	}
	if _, err := os.Stat(builderRolePath(repo)); err != nil {
		t.Fatalf("the Builder was not installed: %v", err)
	}
}

// Someone else's repository state between the offer and the yes wins over the offer.
func TestM310OwnerInitsBeforeTheYes(t *testing.T) {
	t.Parallel()
	repo := bareSpec(t)
	e := newEngine(t, t.TempDir())
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	sh(t, repo, "git init -q -b trunk && git add notes.txt && git -c user.name=o -c user.email=o@o commit -qm mine")
	head := gitOut(t, repo, "rev-parse", "HEAD")
	finishIntake(t, e, intake)
	startPartItem(t, e, repo)
	if gitOut(t, repo, "rev-parse", "HEAD") != head || gitOut(t, repo, "symbolic-ref", "--short", "HEAD") != "trunk" {
		t.Fatal("SHIP committed over the owner's history")
	}
}

func TestM310SecretStopsTheFirstCommit(t *testing.T) {
	t.Parallel()
	repo := bareSpec(t)
	spec := read(t, repo, "docs/shop.md")
	write(t, repo, "docs/shop.md", spec+"\nKey: "+"AKIA"+"ABCDEFGHIJKLMNOP\n")
	e := newEngine(t, t.TempDir())
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	designAndYes(t, e, intake)
	_, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
	if err == nil || !strings.Contains(err.Error(), "docs/shop.md:") || !strings.Contains(err.Error(), "aws-access-key") || strings.Contains(err.Error(), "ABCDEFGHIJKLMNOP") {
		t.Fatalf("finish: %v", err)
	}
	inNewConversation(e)
	n, err := e.Next(ctx, NextInput{Project: repo})
	if err != nil || n.Action != "ask" || !strings.Contains(n.Ask, "docs/shop.md:") {
		t.Fatalf("next: %v %+v", err, n)
	}
	if out, err := gitCmd(ctx, repo, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		t.Fatalf("committed %s", out)
	}
	write(t, repo, "docs/shop.md", spec)
	if _, err := e.Next(ctx, NextInput{Project: repo}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(treeNames(t, repo, "HEAD"), "docs/shop.md") {
		t.Fatal("the commit was not made once the secret was gone")
	}
}

func TestM310MissingCommandsAreNamedUpFront(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	p := barePart("cd sub && FOO=1 no-such-tool-x --version | grep -q 1 && ./check.sh a.txt alpha")
	p["setup"] = []obj{{"command": "no-such-setup-y install"}}
	intake := bareIntake(t, e, repo, p)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	ask := intakeNext(stateOf(t, e, intake))
	if !strings.Contains(ask, "no-such-setup-y, no-such-tool-x") {
		t.Fatalf("missing commands not named:\n%s", ask)
	}
	for _, not := range []string{"check.sh", "grep,", "git init", "Builders can't"} {
		if strings.Contains(ask, not) {
			t.Fatalf("%q does not belong here:\n%s", not, ask)
		}
	}
}

func TestM310PlanCommands(t *testing.T) {
	t.Parallel()
	for cmd, want := range map[string]string{
		"npm test":                                   "npm",
		"cd app && npx vitest run":                   "npx",
		"A=1 B='x y' node a.js | tee out.txt":        "node,tee",
		"test -f a && [ -s b ] || exit 1":            "",
		"./gradlew test; scripts/x.sh; $TOOL x":      "",
		"if grep -q x y; then pdftoppm a b; fi":      "grep,pdftoppm",
		"for f in *.png; do file \"$f\"; done":       "file",
		"! grep -q 'foo && bar; baz' src/a.ts":       "grep",
		"timeout 5 python3 -c 'import os; os.x()'":   "timeout,python3",
		"(cd a && make) && test $(ls | wc -l) -eq 3": "make,ls,wc",
		"node -e \"a(); b && c\" && jq . x.json":     "node,jq",
	} {
		if got := strings.Join(commandNames(cmd), ","); got != want {
			t.Errorf("%s: %q, want %q", cmd, got, want)
		}
	}
}

func TestM310UnusableAgentsAreToldOnceUpFront(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		home func(*testing.T) string
		file string
		want string
	}{
		"not connected":   {func(t *testing.T) string { return t.TempDir() }, "", "ship connect antigravity"},
		"another version": {func(t *testing.T) string { return connectedHome(t, "9.9.9") }, "", "9.9.9"},
		"the owner's own": {func(t *testing.T) string { return connectedHome(t, Version) }, "name: mine\n", "not written by SHIP"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := bareSpec(t)
			if c.file != "" {
				write(t, repo, ".agents/agents/ship-reviewer.md", c.file)
			}
			e := fastConduct(newEngine(t, c.home(t)))
			intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
			if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
				t.Fatal(err)
			}
			ask := intakeNext(stateOf(t, e, intake))
			if !strings.Contains(ask, c.want) || !strings.Contains(ask, "Lead builds") {
				t.Fatalf("offer:\n%s", ask)
			}
			yes(t, e, intake)
			finish(t, e, intake)
			inNewConversation(e)
			n, err := e.Next(ctx, NextInput{Project: repo})
			if err != nil || n.Action != "do" {
				t.Fatalf("the Lead builds: %v %+v", err, n)
			}
			if strings.Contains(n.Do, "ship connect") {
				t.Fatalf("told again:\n%s", n.Do)
			}
			if c.file != "" && read(t, repo, ".agents/agents/ship-reviewer.md") != c.file {
				t.Fatal("the owner's file was changed")
			}
		})
	}
}

// An agent file of an older SHIP is refreshed with the same yes.
func TestM310OldAgentFilesAreRefreshed(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	home := connectedHome(t, Version)
	old := connectedHome(t, "0.3.1")
	if err := installAgents(home, repo, filepath.Join(old, "bin", "ship-0.3.1-0123abcd")); err != nil {
		t.Fatal(err)
	}
	if v := pinnedVersion(builderRolePath(repo)); v != "0.3.1" {
		t.Fatalf("fixture: %q", v)
	}
	e := newEngine(t, home)
	intake := bareIntake(t, e, repo, barePart("./check.sh a.txt alpha"))
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	if ask := intakeNext(stateOf(t, e, intake)); !strings.Contains(ask, "update") || !strings.Contains(ask, "0.3.1") {
		t.Fatalf("offer:\n%s", ask)
	}
	yes(t, e, intake)
	finish(t, e, intake)
	if v := pinnedVersion(builderRolePath(repo)); v != Version {
		t.Fatalf("builder runs %q", v)
	}
}

// Files staged in a repository without a commit stay staged; only SHIP's files go in.
func TestM310UnbornRepoKeepsWhatIsStaged(t *testing.T) {
	t.Parallel()
	repo := bareSpec(t)
	sh(t, repo, "git init -q -b trunk && git add notes.txt && echo '/out/' > .gitignore")
	e := newEngine(t, t.TempDir())
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	finishIntake(t, e, intake)
	if got := treeNames(t, repo, "HEAD"); slices.Contains(got, "notes.txt") || slices.Contains(got, ".gitignore") || !slices.Contains(got, "docs/shop.md") {
		t.Fatalf("first commit: %v", got)
	}
	if s := gitOut(t, repo, "status", "--porcelain"); s != "A  notes.txt\n?? .gitignore" {
		t.Fatalf("status %q", s)
	}
	if read(t, repo, ".gitignore") != "/out/\n" {
		t.Fatal(".gitignore was changed")
	}
}

// A project that has everything hears nothing about setup.
func TestM310NothingMissingSaysNothing(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	intake := bareIntake(t, e, repo, barePart("./check.sh a.txt alpha"))
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	if ask := intakeNext(stateOf(t, e, intake)); strings.Contains(ask, "After your yes, SHIP will") {
		t.Fatalf("offer:\n%s", ask)
	}
	if stateOf(t, e, intake).SpecSetup != nil {
		t.Fatal("an event for nothing")
	}
}

func TestM310HomeFolderIsNotAProject(t *testing.T) {
	repo := bareSpec(t)
	t.Setenv("HOME", repo)
	_, err := newEngine(t, t.TempDir()).Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err == nil || !strings.Contains(err.Error(), "home folder") {
		t.Fatalf("start: %v", err)
	}
}

// Only a spec build sets git up; everything else still says what is missing.
func TestM310OtherWorkStillNeedsGit(t *testing.T) {
	t.Parallel()
	repo := bareSpec(t)
	e := newEngine(t, t.TempDir())
	if _, err := e.Start(ctx, StartInput{Project: repo, Request: "x", Mode: "build", Risk: "routine", Reason: "y"}); err == nil || !strings.Contains(err.Error(), "git init") {
		t.Fatalf("start: %v", err)
	}
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/nope.md"}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing spec: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(e.Home, "nogit", "*")); len(m) != 0 {
		t.Fatalf("left behind: %v", m)
	}
}

// The review and the end of a run cost most when they come on top of the planning: in one
// conversation each of their steps sent the whole history again.
func TestM40OneNewConversationRightAfterTheYes(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(*testing.T) (*conductFx, string){
		"agents installed by the yes": func(t *testing.T) (*conductFx, string) {
			f, offer, planned := installedRun(t, crewPart())
			has(t, offer, "new conversation", "/ship continue")
			return f, planned
		},
		"agents there before": func(t *testing.T) (*conductFx, string) {
			repo := partsRepo(t, autoCharter, true)
			e := fastConduct(newEngine(t, t.TempDir()))
			intake := intakeWith(t, e, repo, []obj{crewPart()})
			designAndYes(t, e, intake)
			_, planned := finishText(t, e, intake)
			return &conductFx{e: e, repo: repo}, planned
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, planned := run(t)
			has(t, planned, "/ship continue", "end your turn")
			if strings.Count(planned, "new conversation") != 1 {
				t.Fatalf("say it once:\n%s", planned)
			}
			r := f.next(t, NextInput{})
			if r.Action != "ask" || len(r.Invoke) != 0 {
				t.Fatalf("the first step, in the conversation of the yes: %+v", r)
			}
			has(t, r.Ask, "new conversation", "/ship continue")
			// The new one has the same SHIP server, and starts with /ship continue.
			if _, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true}); err != nil {
				t.Fatal(err)
			}
			if r = f.next(t, NextInput{}); r.Action != "invoke" {
				t.Fatalf("in the new conversation: %+v", r)
			}
		})
	}
}

// An owner who opened the new conversation when the plan was finished isn't stopped again.
func TestM310NoStopInAConversationOpenedAfterTheYes(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(*testing.T, *conductFx){
		"continue": func(t *testing.T, f *conductFx) {
			if _, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true}); err != nil {
				t.Fatal(err)
			}
		},
		"another server": func(_ *testing.T, f *conductFx) { f.e.Session = New(f.e.Home, "lead").Session },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _, _ := installedRun(t, crewPart())
			open(t, f)
			if r := f.next(t, NextInput{}); r.Action != "invoke" {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// Who stays in the conversation is asked once, and not again before the review.
func TestM40StayingInTheConversationIsAskedOnce(t *testing.T) {
	t.Parallel()
	p := barePart("grep -q alpha a.txt")
	p["risk"] = "sensitive"
	f, _, _ := installedRun(t, p)
	r := f.next(t, NextInput{})
	if r.Action != "ask" || !strings.Contains(r.Ask, "new conversation") || !strings.Contains(r.Next, "stay here") {
		t.Fatalf("%+v", r)
	}
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Step != "P1 builder" {
		t.Fatalf("%+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{Disclosures: "none"}); r.Action != "invoke" || r.Invoke[0].Agent != "ship-reviewer" {
		t.Fatalf("%+v", r)
	}
}
