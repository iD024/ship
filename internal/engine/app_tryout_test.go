package engine

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/spec"
)

// What the first run of 0.4.0 in the Antigravity App showed.

// stop is what the guard says when the Lead stops right after a ship_next.
func (f *conductFx) stop(t *testing.T) string {
	t.Helper()
	f.e.Hook(ctx, "PreToolUse", hookIn(t, tool("a", "a", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_next", "Arguments": map[string]any{}}, f.repo)))
	d, _ := decision(t, f.e.Hook(ctx, "Stop", hookIn(t, map[string]any{"conversationId": "a", "rootConversationId": "a", "cwd": f.repo, "terminationReason": "NO_TOOL_CALL"})))
	return d
}

// The Lead starts the Builder and stops: the App wakes it with the Builder's answer.
func TestHookLetsTheLeadWaitForItsBuilder(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	if len(r.Invoke) != 1 || f.stop(t) != "stop" {
		t.Fatalf("the Builder is at work: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	if f.stop(t) != "continue" {
		t.Fatal("the Builder reported, so the Lead has to go on")
	}
}

// One server of the App serves several conversations, so no reply may count on an earlier one.
func TestEveryBriefingIsWhole(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "standard", "test -e base", `{"review":"off","done_checks":[{"command":"test -e base"}]}`)
	for range 2 {
		out, err := e.Status(ctx, item, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Guard:", "Adapters:", "Done checks"} {
			if !strings.Contains(out, want) {
				t.Fatalf("no %q:\n%s", want, out)
			}
		}
	}
}

// A task that only makes what a journey shows needs no check of its own.
func TestPartThatOnlyAJourneyProves(t *testing.T) {
	t.Parallel()
	for _, role := range []bool{false, true} {
		repo := partsRepo(t, parallelCharter, role)
		home := t.TempDir()
		haveBrowser(t, home)
		e := newEngine(t, home)
		quickNext(e)
		e.knobs.nextWait = time.Minute
		b := &fakeBrowser{}
		e.knobs.journey = b.run
		long := `The page then says "Already on the list", ` + strings.Repeat("in words a person reads, ", 5) + "and stays open"
		item, _ := specIntake(t, e, repo)
		parts := []obj{{"id": "P1", "title": "Page", "goal": "Show the shop", "sections": []string{"S3", "S4"}, "accept": []string{long},
			"tasks": []obj{{"id": "T1", "title": "Page", "writes": []string{"page.html"}}}}}
		plan := RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, parts), Context: []string{"S2"},
			Questions: rawJSON(t, []obj{{"id": "Q1", "text": "Where do paid orders go?", "assume": "to a second list", "blocks": []string{"P1"}}}),
			App:       rawJSON(t, obj{"static": "."}),
			Journeys:  rawJSON(t, []obj{{"id": "J1", "title": "Add a plant", "after": "P1", "covers": []string{"P1:1"}, "steps": []string{"open /", "width 360", `see "1 item"`}}})}
		out, err := e.Record(ctx, plan)
		if err != nil || strings.Contains(out, "NOT RECORDED") {
			t.Fatalf("%v\n%s", err, out)
		}
		designAndYes(t, e, item)
		if r, _, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"}); err != nil || r.Status != StAnswered {
			t.Fatalf("finish intake: %v %+v", err, r)
		}
		inNewConversation(e)
		planFile := read(t, repo, "docs/ship/shop-plan.md")
		f := &conductFx{e: e, repo: repo}
		r := f.next(t, NextInput{})
		if role {
			if len(r.Invoke) != 1 {
				t.Fatalf("no Builder: %+v", r)
			}
			if work := read(t, repo, reWorkFile.FindStringSubmatch(r.Invoke[0].Message)[1]); !strings.Contains(work, "Where do paid orders go? -> to a second list") {
				t.Errorf("the Builder isn't told the decision:\n%s", work)
			}
			f.build(t, r.Invoke[0], map[string]string{"page.html": "alpha\n"})
			r = f.next(t, NextInput{})
		} else {
			write(t, repo, "page.html", "alpha\n")
			r = f.next(t, NextInput{Done: "T1"})
		}
		if told := r.Do + workOf(t, repo, r); !strings.Contains(told, `there is no "1 item"`) {
			t.Fatalf("the journey fails: %+v\n%s", r, told)
		}
		if role {
			f.build(t, r.Invoke[0], map[string]string{"page.html": shopP1})
		} else {
			write(t, repo, "page.html", shopP1)
		}
		r = f.next(t, NextInput{})
		if r.Action != "done" {
			t.Fatalf("%+v", r)
		}
		for _, want := range []string{"SPEC VERIFIED", long, "J1 Add a plant: passed at 360 px", "Where do paid orders go? -> to a second list"} {
			if !strings.Contains(r.Report, want) {
				t.Errorf("no %q in:\n%s", want, r.Report)
			}
		}
		if read(t, repo, "docs/ship/shop-plan.md") != planFile {
			t.Error("the build changed the plan file, which is committed before it")
		}
	}
}

// `node --check site/app.js` reads the product: that file isn't a test of itself.
func TestAParsedFileIsNotTheChecksScript(t *testing.T) {
	t.Parallel()
	if s := checkScript(Criterion{Check: "node --check site/app.js"}); s != "" {
		t.Errorf("script %q", s)
	}
	if s := checkScript(Criterion{Check: "node scripts/x.mjs"}); s != "scripts/x.mjs" {
		t.Errorf("script %q", s)
	}
}

// workOf is what the Builders of r are given to read.
func workOf(t *testing.T, repo string, r NextResult) string {
	t.Helper()
	out := ""
	for _, i := range r.Invoke {
		out += read(t, repo, reWorkFile.FindStringSubmatch(i.Message)[1])
	}
	return out
}

// ---------- what the second App run showed ----------

// The part that writes package.json installs from it: not before the file is there, and
// again when a fix changes it.
func TestInstallWaitsForThePackageListAndFollowsIt(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm not on PATH")
	}
	list := func(deps string) string {
		return `{"name":"shop","version":"1.0.0","dependencies":{` + deps + `}}`
	}
	const leaf, pot = `"leaf":"file:lib/leaf"`, `"pot":"file:lib/pot"`
	const check = `node -e "require('leaf'); require('pot')"`
	for _, role := range []bool{true, false} {
		parts := twoParts()[:1]
		parts[0]["setup"] = []obj{{"command": "npm install"}, {"command": "ls node_modules > installed.txt"}}
		parts[0]["tasks"] = []obj{ptask("T1", "Setup", []string{"package.json", "lib/**", "installed.txt", ".gitignore"}, ac("AC1", check, 1))}
		f := newConduct(t, parallelCharter, role, parts)
		files := map[string]string{".gitignore": "node_modules\n", "package.json": list(leaf)}
		for _, n := range []string{"leaf", "pot"} {
			files["lib/"+n+"/package.json"] = `{"name":"` + n + `","version":"1.0.0"}`
			files["lib/"+n+"/index.js"] = "module.exports = 1\n"
		}
		give := func(r NextResult, files map[string]string) NextResult {
			t.Helper()
			if role {
				if r.Action != "invoke" {
					t.Fatalf("no Builder: %+v", r)
				}
				f.build(t, r.Invoke[0], files)
				return f.next(t, NextInput{})
			}
			if r.Action != "do" {
				t.Fatalf("%+v", r)
			}
			for p, s := range files {
				write(t, f.repo, p, s)
			}
			return f.next(t, NextInput{Done: "T1"})
		}
		r := give(f.next(t, NextInput{}), files)
		if told := r.Do + workOf(t, f.repo, r); !strings.Contains(told, "Cannot find module 'pot'") {
			t.Fatalf("leaf is installed, pot isn't in the list: %+v\n%s", r, told)
		}
		r = give(r, map[string]string{"package.json": "{ not json"})
		if told := r.Do + workOf(t, f.repo, r); !strings.Contains(told, "SHIP ran `npm install` before the checks and it failed") {
			t.Fatalf("a broken list goes back to who wrote it: %+v\n%s", r, told)
		}
		if role {
			continue // its two fixes are used up
		}
		if r = give(r, map[string]string{"package.json": list(leaf + "," + pot)}); r.Action != "done" {
			t.Fatalf("%+v", r)
		}
		if got := read(t, f.repo, "installed.txt"); got != "leaf\n" {
			t.Fatalf("the command after the install waits for it and runs once: %q", got)
		}
	}
}

func TestLockedInstallNeedsALockfileOfItsOwn(t *testing.T) {
	t.Parallel()
	part := func(cmd, writes string) spec.Plan {
		return spec.Plan{Parts: []spec.Part{{ID: "P1", Setup: []spec.SetupCmd{{Command: cmd}}, Tasks: []spec.Task{{ID: "T1", Writes: []string{writes}}}}}}
	}
	for _, c := range []struct {
		cmd, writes string
		refused     bool
	}{{"npm ci", "package.json", true}, {"pnpm install --frozen-lockfile", "package.json", true}, {"npm install", "package.json", false}, {"npm ci", "a.js", false}} {
		if got := setupPlanProblems("/work/repo", part(c.cmd, c.writes)); (len(got) > 0) != c.refused {
			t.Errorf("%+v: %v", c, got)
		}
	}
	for cmd, want := range map[string]string{"pip install -r dev.txt": "web/dev.txt", "pip install black": "", "npm init -y && npm install leaf": "", "yarn": "web/package.json"} {
		if got := packageList(spec.SetupCmd{Command: cmd, Cwd: "web"}); got != want {
			t.Errorf("%s: %q", cmd, got)
		}
	}
}

// The Lead starts the Reviewer and stops: the App wakes it with the Reviewer's answer.
func TestHookLetsTheLeadWaitForItsReviewer(t *testing.T) {
	t.Parallel()
	f, _ := countedRun(t, fmt.Sprintf(countDone, `,"review":"on"`), false, shared("sensitive"))
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1", Disclosures: "none"})
	pk := rePacketRef.FindString(r.Invoke[0].Message)
	if d := f.stop(t); d != "stop" {
		t.Fatalf("the Reviewer is at work: %s", d)
	}
	if _, err := reviewer(f.e).ReviewPacketText(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewer(f.e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "fine"}); err != nil {
		t.Fatal(err)
	}
	if d := f.stop(t); d != "continue" {
		t.Fatalf("it reported, so the Lead has to go on: %s", d)
	}
}

// An answer that settles a line of the spec stands beside that line in the report.
func TestReportPointsToTheAnswerThatSettledALine(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "docs/shop.md", "# Shop\n\n- Orders up to and including 999 pay the fee.\n- The total is the subtotal plus the fee.\n")
	mark := (&specView{root: root, path: "docs/shop.md"}).settledLines(spec.Plan{Questions: []spec.Question{{ID: "Q902", Line: 3}, {ID: "Q1"}}})
	if got := mark("Orders up to and including 999 pay the fee"); got != " (as decided in Q902)" {
		t.Errorf("%q", got)
	}
	if got := mark("The total is the subtotal plus the fee."); got != "" {
		t.Errorf("%q", got)
	}
}
