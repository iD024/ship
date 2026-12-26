package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

// The search budget holds across processes. Two Reviewer servers (two engines,
// each with its own session) share one packet's 15 searches, and a restarted server
// still sees the slots spent.
func TestSearchBudgetAcrossServers(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	a, b := New(e.Home, ActorReviewer), New(e.Home, ActorReviewer)
	for i := 0; i < maxSearches; i++ {
		rv := a
		if i%2 == 1 {
			rv = b
		}
		if _, err := rv.Search(ctx, SearchInput{Packet: pk, Pattern: "Discount"}); err != nil {
			t.Fatalf("search %d: %v", i+1, err)
		}
	}
	restarted := New(e.Home, ActorReviewer)
	if _, err := restarted.Search(ctx, SearchInput{Packet: pk, Pattern: "Discount"}); err == nil || !strings.Contains(err.Error(), "report now") {
		t.Fatalf("search 16 from a restarted server must be refused: %v", err)
	}
	if _, err := b.Search(ctx, SearchInput{Packet: pk, Path: "price.go", Lines: &LineRange{Start: 1, End: 3}}); err == nil || !strings.Contains(err.Error(), "report now") {
		t.Fatalf("a line read shares the budget: %v", err)
	}
	// The report still goes through at the cap, and the log replays.
	if _, err := restarted.Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	if r := loadState(t, e, item).requestByPacket(pk); r == nil || r.Searches != maxSearches {
		t.Fatalf("replayed searches: %+v", r)
	}
}

// Of many searches racing from two servers, exactly maxSearches are accepted.
func TestSearchBudgetRace(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	servers := []*Engine{New(e.Home, ActorReviewer), New(e.Home, ActorReviewer)}
	var ok, refused atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 2*maxSearches; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := servers[i%2].Search(ctx, SearchInput{Packet: pk, Pattern: "Total", Fixed: true}); err == nil {
				ok.Add(1)
			} else if strings.Contains(err.Error(), "report now") {
				refused.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != maxSearches || refused.Load() != maxSearches {
		t.Fatalf("accepted %d, refused %d; want %d each", ok.Load(), refused.Load(), maxSearches)
	}
	if r := loadState(t, e, item).requestByPacket(pk); r.Searches != maxSearches {
		t.Fatalf("recorded %d searches", r.Searches)
	}
	// A new packet starts with a fresh budget.
	write(t, mustRoot(t, e, item), "price.go", priceV2+"\n// more\n")
	pk2 := requestReview(t, e, item, "")
	if _, err := servers[0].Search(ctx, SearchInput{Packet: pk2, Pattern: "Total"}); err != nil {
		t.Fatalf("new packet: %v", err)
	}
}

func TestSearchFrozenLines(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	write(t, repo, "page.html", "<div>\n```\ninside a fence\n```\n<p>token: ghp_"+strings.Repeat("a", 36)+"</p>\n</div>\n")
	os.MkdirAll(filepath.Join(repo, "web"), 0o755)
	write(t, repo, "web/app.js", "const a = 1;\nconst b = 2;\n")
	if err := os.Symlink("page.html", filepath.Join(repo, "link.html")); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "blob.bin", "a\x00b")
	write(t, repo, "big.txt", strings.Repeat(strings.Repeat("x", 400)+"\n", 90))
	pk := requestReview(t, e, item, "")
	// Live edits after the freeze don't show: the range comes from the reviewed tree.
	write(t, repo, "price.go", "package shop\n// changed after the packet\n")
	rv := New(e.Home, ActorReviewer)
	lines := func(path string, start, end int) (string, error) {
		return rv.Search(ctx, SearchInput{Packet: pk, Path: path, Lines: &LineRange{Start: start, End: end}})
	}
	got, err := lines("price.go", 4, 400)
	if err != nil || !strings.Contains(got, "price.go lines 4-9 of 9") || !strings.Contains(got, "4: func Discount(price int) int {") || strings.Contains(got, "changed after") {
		t.Fatalf("range: %v\n%s", err, got)
	}
	got, err = lines("page.html", 1, 6)
	if err != nil || !strings.Contains(got, "````\n1: <div>") || strings.Contains(got, "ghp_aaaa") {
		t.Fatalf("fence must outgrow backticks and secrets must be redacted: %v\n%s", err, got)
	}
	if got, err = lines("web/app.js", 2, 2); err != nil || !strings.Contains(got, "2: const b = 2;") {
		t.Fatalf("nested path: %v\n%s", err, got)
	}
	if got, err = lines("big.txt", 1, 90); err != nil || !strings.Contains(got, "truncated: cut at 16 KB") {
		t.Fatalf("byte cap: %v\n%s", err, got)
	}
	for _, c := range []struct {
		path       string
		start, end int
		want       string
	}{
		{"price.go", 50, 60, "past the end"},
		{"missing.go", 1, 2, "not in the reviewed tree"},
		{"link.html", 1, 2, "symbolic link"},
		{"blob.bin", 1, 2, "binary"},
		{"web", 1, 2, "directory"},
	} {
		if _, err := lines(c.path, c.start, c.end); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.path, c.want, err)
		}
	}
	// Shape errors are refused before they spend a slot.
	used := loadState(t, e, item).requestByPacket(pk).Searches
	for _, in := range []SearchInput{
		{Packet: pk},
		{Packet: pk, Pattern: "x", Path: "price.go", Lines: &LineRange{Start: 1, End: 2}},
		{Packet: pk, Path: "price.go", Fixed: true, Lines: &LineRange{Start: 1, End: 2}},
		{Packet: pk, Lines: &LineRange{Start: 1, End: 2}},
		{Packet: pk, Path: "../etc/passwd", Lines: &LineRange{Start: 1, End: 2}},
		{Packet: pk, Path: "price.go", Lines: &LineRange{Start: 0, End: 2}},
		{Packet: pk, Path: "price.go", Lines: &LineRange{Start: 5, End: 2}},
	} {
		if _, err := rv.Search(ctx, in); err == nil {
			t.Errorf("shape %+v must be refused", in)
		}
	}
	if now := loadState(t, e, item).requestByPacket(pk).Searches; now != used {
		t.Fatalf("shape errors spent %d slots", now-used)
	}
	// The old pattern form still works.
	if got, err := rv.Search(ctx, SearchInput{Packet: pk, Pattern: "Discount\\(", Path: "total.go"}); err != nil || !strings.Contains(got, "total.go:4:") {
		t.Fatalf("pattern search: %v\n%s", err, got)
	}
}

// A caller on an unchanged line of a changed file is listed; the definition and the
// changed lines are not.
func TestReferencesIncludeSameFileCallers(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	write(t, repo, "price.go", priceV2+"\n// Net is a second caller in the same file.\nfunc Net(p int) int { return p - Discount(p) }\n")
	sh(t, repo, "git add price.go && git commit -qm net")
	// Edit only Discount's body: Net's call is now on an unchanged line of a changed file.
	write(t, repo, "price.go", strings.Replace(priceV2, "return 15", "return 16", 1)+"\n// Net is a second caller in the same file.\nfunc Net(p int) int { return p - Discount(p) }\n")
	base, err := snapshot.Git(ctx, repo, nil, "rev-parse", "HEAD^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshotCompute(repo)
	if err != nil {
		t.Fatal(err)
	}
	diff, _ := snapshotDiffTrees(repo, base, snap.Tree)
	refs := references(ctx, repo, snap.Tree, diff, []string{"price.go"})
	joined := strings.Join(refs, "\n")
	if !strings.Contains(joined, "Discount → total.go:4:") || !strings.Contains(joined, "Discount → price.go:12:") {
		t.Fatalf("both callers must be listed:\n%s", joined)
	}
	if strings.Contains(joined, "price.go:4:") || strings.Contains(joined, "price.go:3:") {
		t.Fatalf("the definition is not a caller:\n%s", joined)
	}
	_ = item
	_ = e
}

// codebase-memory's callers are added to the packet and labelled; a name the frozen tree
// doesn't have is dropped and counted.
func TestPacketMergesIndexCallers(t *testing.T) {
	e, item, repo := provenStandard(t, "standard")
	write(t, repo, "audit.go", "package shop\n\n// Audit logs a discount.\nfunc Audit(p int) int {\n\tx := Discount(p)\n\treturn x\n}\n")
	write(t, repo, ".ship/project.json", `{"schema":"ship.project/1","id":"`+loadState(t, e, item).Project+`","context":{"provider":"codebase-memory"}}`)
	bin := t.TempDir()
	write(t, bin, "codebase-memory-mcp", `#!/bin/sh
in=$(cat)
case "$3$in" in
index_status*) printf '{"content":[{"text":"{\\"status\\":\\"ready\\",\\"root_path\\":\\"%s\\"}"}]}\n' "$INDEX_ROOT" ;;
trace_path*'"Discount"'*) printf '{"content":[{"text":"callers: 2\\nshop:\\n  Audit 1\\n  Ghost 1\\n"}]}\n' ;;
*) echo '{"content":[{"text":"callers: 0\\n"}]}' ;;
esac
`)
	os.Chmod(filepath.Join(bin, "codebase-memory-mcp"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("INDEX_ROOT", repo)
	pk := requestReview(t, e, item, "")
	txt, err := reviewer(e).ReviewPacketText(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(txt, "Discount ← called by Audit (codebase-memory; no location given, use ship_search)") {
		t.Fatalf("the index's caller is missing:\n%s", txt)
	}
	if !strings.Contains(txt, "codebase-memory hints dropped: 1") || strings.Contains(txt, "Ghost") {
		t.Fatalf("a hint outside the frozen tree must be dropped and counted:\n%s", txt)
	}
}

// A test edited after its RED run is listed in the packet with its hunk; a rename shows
// both paths.
func TestPacketListsTestsChangedAfterRed(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	weakened := strings.Replace(priceTest, "Discount(200) != 15", "Discount(200) == -1", 1)
	write(t, repo, "price_test.go", weakened)
	write(t, repo, "extra_test.go", "package shop\n")
	pk := requestReview(t, e, item, "")
	txt, err := reviewer(e).ReviewPacketText(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Tests changed after RED", "price_test.go changed after the RED run for AC1", "extra_test.go added", "+\tif Discount(200) == -1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("packet lacks %q:\n%s", want, txt)
		}
	}
}

func TestTestsChangedAfterRedRename(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	sh(t, repo, "git add -A && git commit -qm proven")
	// A new RED baseline is the committed tree; then rename the test.
	st := loadState(t, e, item)
	h := &handle{e: e, st: st}
	if err := os.Rename(filepath.Join(repo, "price_test.go"), filepath.Join(repo, "discount_test.go")); err != nil {
		t.Fatal(err)
	}
	snap, err := snapshotCompute(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := h.testsChangedAfterRed(ctx, snap)
	if len(got) != 1 || !strings.Contains(got[0], "discount_test.go") {
		t.Fatalf("rename: %v", got)
	}
	// A RED tree that no longer exists shows as unknown.
	for i := range h.st.Runs {
		h.st.Runs[i].Tree = strings.Repeat("ab", 20)
	}
	if got, _ := h.testsChangedAfterRed(ctx, snap); len(got) != 1 || !strings.HasPrefix(got[0], "unknown") {
		t.Fatalf("missing tree: %v", got)
	}
}

func lowP1(conf string) Finding {
	f := missedCaller
	f.Confidence = conf
	return f
}

// Low-confidence P1s at standard risk become owner questions: READY FOR REVIEW, never
// VERIFIED. Sensitive work, a P0, or a finding without confidence keeps the fix round.
func TestLowConfidenceP1RoutesToOwner(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "unsure", Findings: []Finding{lowP1("low")}}); err != nil {
		t.Fatal(err)
	}
	st, _ := e.Status(ctx, item, "")
	if !strings.Contains(st, "questions for the owner") || !strings.Contains(st, "Don't start a fix round") {
		t.Fatalf("status:\n%s", st)
	}
	r := finish(t, e, item)
	if r.Status != StReadyForReview || len(r.Missing) > 0 || !strings.Contains(strings.Join(r.Proof, "\n"), "dismiss-finding") {
		t.Fatalf("finish: %+v", r)
	}
	h, _ := e.Handoff(ctx, item)
	if !strings.Contains(h, "Question for the owner (low-confidence P1)") {
		t.Fatalf("handoff:\n%s", h)
	}
	if _, err := New(e.Home, "user").Decide(ctx, item, "review-accept", "", "fine"); err != nil {
		t.Fatalf("the owner can accept: %v", err)
	}

	for _, c := range []struct {
		risk string
		f    Finding
	}{
		{"sensitive", lowP1("low")},
		{"standard", lowP1("")},
		{"standard", lowP1("medium")},
		{"standard", func() Finding { f := lowP1("low"); f.Severity = "P0"; return f }()},
	} {
		e, item, _ := provenStandard(t, c.risk)
		pk := requestReview(t, e, item, "")
		if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "x", Findings: []Finding{c.f}}); err != nil {
			t.Fatal(err)
		}
		if r := finish(t, e, item); len(r.Missing) == 0 {
			t.Errorf("%s %s/%q must keep the fix round: %+v", c.risk, c.f.Severity, c.f.Confidence, r)
		}
	}
}

// Delta rounds: a narrow delta counts half, a wide one counts full, and three actual
// rounds stop regardless.
func TestDeltaRoundAccounting(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	report := func(pk string, f ...Finding) {
		t.Helper()
		v := "pass_with_caveats"
		if len(f) > 0 {
			v = "fail"
		}
		if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: v, Summary: "x", Findings: f}); err != nil {
			t.Fatal(err)
		}
	}
	report(requestReview(t, e, item, ""), missedCaller)
	write(t, repo, "price.go", priceV2+"\n// narrow fix\n")
	report(requestReview(t, e, item, ""), missedCaller)
	if used, rounds, _ := loadState(t, e, item).roundsUsed("code"); used != 1.5 || rounds != 2 {
		t.Fatalf("narrow delta: used %v of %d rounds", used, rounds)
	}
	st, _ := e.Status(ctx, item, "")
	if !strings.Contains(st, "1.5 of 2 review rounds used") {
		t.Fatalf("budget line:\n%s", st)
	}
	// A delta that reaches a file outside the earlier review counts full.
	write(t, repo, "new.go", "package shop\n")
	report(requestReview(t, e, item, ""), missedCaller)
	if used, rounds, _ := loadState(t, e, item).roundsUsed("code"); used != 2.5 || rounds != 3 {
		t.Fatalf("wide delta: used %v of %d rounds", used, rounds)
	}
	write(t, repo, "price.go", priceV2+"\n// another\n")
	if out, _ := e.RequestReview(ctx, ReviewRequestInput{Item: item}); !strings.HasPrefix(out, "Refused: 2.5 of 2") {
		t.Fatalf("over budget: %s", out)
	}
	// Even with an extension, MaxReviewRounds actual rounds per budget stay the cap.
	e2, item2, repo2 := provenStandard(t, "standard")
	New(e2.Home, "user").Decide(ctx, item2, "extend-budget", "", "more")
	for i := 0; i < 6; i++ {
		write(t, repo2, "price.go", priceV2+strings.Repeat("\n// n", i+1)+"\n")
		out, _ := e2.RequestReview(ctx, ReviewRequestInput{Item: item2})
		pk := rePk.FindString(out)
		if pk == "" {
			if i < 6 {
				break
			}
		}
		if _, err := reviewer(e2).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "x", Findings: []Finding{missedCaller}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, rounds, _ := loadState(t, e2, item2).roundsUsed("code"); rounds > 2*MaxReviewRounds {
		t.Fatalf("hard stop exceeded: %d rounds", rounds)
	}
}

// A rejected report names a root note and where notes go; scratch off says so.
func TestNotesHint(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	write(t, repo, "test-2.md", "")
	_, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"})
	if err == nil || !strings.Contains(err.Error(), "test-2.md looks like a note") || !strings.Contains(err.Error(), "notes/**") || !strings.Contains(err.Error(), "never hides or moves it") {
		t.Fatalf("hint: %v", err)
	}
	if got := notesHint([]string{"total.go"}, nil); !strings.Contains(got, "outside the repository") || strings.Contains(got, "looks like a note") {
		t.Fatalf("scratch off: %s", got)
	}
	if got := notesHint([]string{"docs/README.md", "README.md"}, policyScratch()); strings.Contains(got, "looks like a note") {
		t.Fatalf("docs are not notes: %s", got)
	}
}

// Disclosures are optional context: shown in the packet and handoff, never a gate.
func TestDisclosures(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	out, err := e.RequestReview(ctx, ReviewRequestInput{Item: item, Disclosures: "Special cases: Discount caps at 15."})
	if err != nil {
		t.Fatal(err)
	}
	txt, _ := reviewer(e).ReviewPacketText(ctx, rePk.FindString(out))
	if !strings.Contains(txt, "## The Lead's disclosures (a claim to check, not a fact)\nSpecial cases: Discount caps at 15.") {
		t.Fatalf("packet:\n%s", txt)
	}
	reviewer(e).Report(ctx, ReportInput{Packet: rePk.FindString(out), Verdict: "pass", Summary: "ok"})
	r, _, err := e.Finish(ctx, FinishInput{Item: item, Summary: "done"})
	h, _ := e.Handoff(ctx, item)
	if err != nil || r.Status != StVerified || !strings.Contains(h, "Disclosures (the Lead's own account; not checked by the engine): Special cases: Discount caps at 15.") {
		t.Fatalf("finish %v %+v\n%s", err, r, h)
	}
	// Without disclosures, finish still works and says so.
	e2, item2, _ := provenStandard(t, "routine")
	r, _, err = e2.Finish(ctx, FinishInput{Item: item2, Summary: "done"})
	h, _ = e2.Handoff(ctx, item2)
	if err != nil || r.Status != StVerified || !strings.Contains(h, "Disclosures: not given.") {
		t.Fatalf("finish without disclosures %v %+v\n%s", err, r, h)
	}
}

func snapshotDiffTrees(root, from, to string) (string, error) {
	return snapshot.Diff(ctx, root, from, to)
}

func snapshotCompute(root string) (snapshot.Snapshot, error) {
	return snapshot.Compute(ctx, root, nil, policy.DefaultScratch, os.TempDir())
}

func policyScratch() []string { return policy.DefaultScratch }

// The meter records one content-free line per tool call, attributed to the single open
// item when stats are read.
func TestMeterClassesAndStats(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	writeHooks(t, repo)
	secret := "ghp_" + strings.Repeat("Z", 36)
	hook := func(event string, m map[string]any) []byte {
		t.Helper()
		return e.Hook(ctx, event, hookIn(t, m))
	}
	user, _ := os.UserHomeDir()
	pre := tool("c", "c", "read_file", map[string]any{"Path": filepath.Join(user, ".gemini/antigravity/mcp/ship/ship_start.json")}, repo)
	hook("PreToolUse", pre) // before the item: counted as pre-start
	time.Sleep(5 * time.Millisecond)
	item := start(t, e, repo, "debug", "routine")
	calls := []map[string]any{
		tool("c", "c", "read_file", map[string]any{"Path": filepath.Join(repo, "price.go"), "StartLine": 1, "EndLine": 40}, repo),
		tool("c", "c", "read_file", map[string]any{"Path": "total.go"}, repo),
		tool("c", "c", "read_file", map[string]any{"Path": "/etc/hostname"}, repo),
		tool("c", "c", "read_file", map[string]any{"Path": filepath.Join(user, ".gemini/config/plugins/superpowers/skills/systematic-debugging/SKILL.md")}, repo),
		tool("c", "c", "write_file", map[string]any{"TargetFile": filepath.Join(repo, "price.go"), "CodeContent": "token " + secret}, repo),
		tool("c", "c", "run_command", map[string]any{"CommandLine": "echo " + secret}, repo),
		tool("c", "c", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_run", "Arguments": map[string]any{"item": item}}, repo),
		tool("c", "c", "call_mcp_tool", map[string]any{"ServerName": "codebase-memory-mcp", "ToolName": "list_projects", "Arguments": map[string]any{}}, repo),
		tool("c", "c", "grep_search", map[string]any{"SearchPath": repo, "Query": secret}, repo),
		tool("sub", "c", "read_file", map[string]any{"Path": filepath.Join(repo, "total.go")}, repo),
	}
	hook("PreInvocation", map[string]any{"conversationId": "c", "rootConversationId": "c", "cwd": repo})
	for _, c := range calls {
		hook("PreToolUse", c)
	}
	raw, err := os.ReadFile(e.meterPath(loadState(t, e, item).Project))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "hostname") || strings.Contains(string(raw), "token") {
		t.Fatalf("the meter stored content or an outside path:\n%s", raw)
	}
	for _, want := range []string{`"class":"schema","path":"ship/ship_start"`, `"class":"read","path":"price.go","lines":[1,40]`, `"class":"read","path":"outside"`, `"class":"skill","path":"systematic-debugging"`, `"class":"write","path":"price.go"`, `"class":"run"`, `"class":"ship","path":"ship/ship_run"`, `"class":"graph"`, `"class":"search","path":"."`, `"actor":"subagent"`, `"class":"turn"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("meter lacks %s:\n%s", want, raw)
		}
	}
	out, err := e.Stats(item)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Meter (all tool calls seen by the guard hook): 10 calls in 1 turns", "Meter before ship_start: 1 calls (schema 1)", "2 distinct project files; 40 lines in ranged reads", "Meter skills: read systematic-debugging; named in the briefing but not read: none", "graph calls 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats lack %q:\n%s", want, out)
		}
	}
	// A second open item makes later calls unattributed.
	start(t, e, repo, "build", "routine")
	hook("PreToolUse", calls[0])
	if out, _ := e.Stats(item); !strings.Contains(out, "1 call(s) unattributed") {
		t.Fatalf("unattributed:\n%s", out)
	}
}

func TestMeterOffAndFailureKeepDecisions(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	pid := loadState(t, e, item).Project
	// No hook seen while SHIP calls were counted: stats say the meter is off.
	e.RecordCall(item, "ship_status", time.Millisecond, false)
	if out, _ := e.Stats(item); !strings.Contains(out, "Meter: OFF (no hook seen)") {
		t.Fatalf("stats:\n%s", out)
	}
	// A meter that can't write leaves the guard's decision unchanged.
	os.MkdirAll(e.meterPath(pid), 0o755)
	writeHooks(t, repo)
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "run_command", map[string]any{"CommandLine": "go test ./..."}, repo)))); d != "deny" {
		t.Fatalf("decision changed: %s", d)
	}
	os.RemoveAll(e.meterPath(pid))
	// {"meter": false} turns it off.
	write(t, repo, ".ship/project.json", `{"schema":"ship.project/1","id":"`+pid+`","meter":false}`)
	e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "read_file", map[string]any{"Path": "price.go"}, repo)))
	if _, err := os.Stat(e.meterPath(pid)); err == nil {
		t.Fatal("meter:false must record nothing")
	}
}

// The hook stays fast with a large meter log: appending never reads it.
func TestMeterHookLatency(t *testing.T) {
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	writeHooks(t, repo)
	item := start(t, e, repo, "build", "routine")
	pid := loadState(t, e, item).Project
	var big strings.Builder
	for i := 0; i < 10000; i++ {
		big.WriteString(`{"ts":"2026-12-12T00:00:00Z","tool":"read_file","class":"read","path":"price.go"}` + "\n")
	}
	os.WriteFile(e.meterPath(pid), []byte(big.String()), 0o600)
	in := tool("c", "c", "read_file", map[string]any{"Path": "price.go"}, repo)
	var times []time.Duration
	for i := 0; i < 40; i++ {
		t0 := time.Now()
		e.meter(pid, repo, "PreToolUse", parseHook(t, in))
		times = append(times, time.Since(t0))
	}
	sortDur(times)
	// The median: a slow call or two only says that the machine is busy with other tests.
	if mid := times[len(times)/2]; mid > 5*time.Millisecond {
		t.Fatalf("meter median %s over 5 ms", mid)
	}
}

func parseHook(t *testing.T, m map[string]any) *hookInput {
	t.Helper()
	var in hookInput
	b, _ := json.Marshal(m)
	if err := json.Unmarshal(b, &in); err != nil {
		t.Fatal(err)
	}
	return &in
}

func sortDur(d []time.Duration) {
	for i := 1; i < len(d); i++ {
		for j := i; j > 0 && d[j] < d[j-1]; j-- {
			d[j], d[j-1] = d[j-1], d[j]
		}
	}
}

func TestInstallHintAndUsageHint(t *testing.T) {
	e, item, repo := provenStandard(t, "standard")
	bin := t.TempDir()
	write(t, bin, "npm", "#!/bin/sh\necho added 1 package > installed.txt\n")
	write(t, bin, "helper", "#!/bin/sh\necho 'usage: helper --page FILE' >&2\nexit 2\n")
	os.Chmod(filepath.Join(bin, "npm"), 0o755)
	os.Chmod(filepath.Join(bin, "helper"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := e.Run(ctx, RunInput{Item: item, Purpose: "explore", Command: "npm install -D jsdom"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if notes := strings.Join(out.Notes, "\n"); !strings.Contains(notes, "This is an install") || !strings.Contains(notes, "installed.txt") {
		t.Fatalf("install notes: %s", notes)
	}
	out, err = e.Run(ctx, RunInput{Item: item, Purpose: "check", Command: "helper"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if notes := strings.Join(out.Notes, "\n"); !strings.Contains(notes, "printed its usage (usage: helper --page FILE)") {
		t.Fatalf("usage notes: %s", notes)
	}
	// A passing command with no usage text gets no usage hint.
	out, _ = e.Run(ctx, RunInput{Item: item, Purpose: "check", Command: "true"}, nil)
	if strings.Contains(strings.Join(out.Notes, "\n"), "usage") {
		t.Fatalf("spurious usage hint: %v", out.Notes)
	}
	if _, err := e.Run(ctx, RunInput{Item: item, Purpose: "bogus", Command: "npm ci"}, nil); err == nil || !strings.Contains(err.Error(), `got "bogus"`) {
		t.Fatalf("unknown purpose: %v", err)
	}
	_ = repo
}

func skill(t *testing.T, dir, name, front string) {
	t.Helper()
	write(t, dir, filepath.Join(name, "SKILL.md"), front)
}

func TestDoctorSkillsPinsAndDoneChecks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, ".gemini", "config", "skills")
	good := "---\nname: %s\ndescription: d\n---\nbody\n"
	skill(t, cfg, "ship", strings.ReplaceAll(good, "%s", "ship"))
	elsewhere := t.TempDir()
	skill(t, elsewhere, "linked", strings.ReplaceAll(good, "%s", "linked"))
	os.Symlink(filepath.Join(elsewhere, "linked"), filepath.Join(cfg, "linked"))
	os.Symlink(filepath.Join(elsewhere, "missing"), filepath.Join(cfg, "dangling"))
	os.MkdirAll(filepath.Join(cfg, "filelink"), 0o755)
	os.Symlink(filepath.Join(elsewhere, "linked", "SKILL.md"), filepath.Join(cfg, "filelink", "SKILL.md"))
	skill(t, cfg, "nofront", "just text\n")
	skill(t, filepath.Join(home, ".gemini", "skills"), "cli-thing", strings.ReplaceAll(good, "%s", "cli-thing"))
	skill(t, filepath.Join(home, ".gemini", "config", "plugins", "superpowers", "skills"), "ship-copy", strings.ReplaceAll(good, "%s", "ship"))
	write(t, home, ".gemini/config/GEMINI.md", "codebase-memory: at session start call list_projects then index_status")

	repo := shopRepo(t)
	e := newEngine(t, t.TempDir())
	start(t, e, repo, "build", "routine") // writes a charter with detected done checks
	var b strings.Builder
	e.doctor27(&b, repo)
	out := b.String()
	for _, want := range []string{
		filepath.Join(cfg, "linked") + ": symbolic link",
		"rm \"" + filepath.Join(cfg, "linked") + "\" && cp -r",
		filepath.Join(cfg, "dangling") + ": dangling symbolic link",
		"SKILL.md is a symbolic link",
		"SKILL.md has no frontmatter",
		"1 skill(s) in the agy CLI's own folder, which the Antigravity App doesn't load: cli-thing",
		"skill name ship is shadowed by " + filepath.Join(cfg, "ship"),
		"[info] " + filepath.Join(home, ".gemini/config/GEMINI.md"),
		"loading not observed by doctor",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "no done checks") {
		t.Errorf("a charter with done checks gets no suggestion:\n%s", out)
	}
	// A charter written before the project had a test suite: doctor suggests the check.
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`)
	b.Reset()
	e.doctor27(&b, repo)
	if !strings.Contains(b.String(), `"done_checks": [{"name":"go-test","command":"go test ./..."}`) {
		t.Errorf("done check suggestion missing:\n%s", b.String())
	}
	// An opted-in repo whose Reviewer is pinned to an older SHIP.
	write(t, repo, ".agents/agents/ship-reviewer.md", "command: \"/x/bin/ship-0.2.6-83705af4\"\n--role\nship_review\n")
	write(t, e.Home, "workspaces/w.json", `{"root":"`+repo+`","files":{"a":{"created":true}}}`)
	b.Reset()
	e.doctor27(&b, repo)
	if !strings.Contains(b.String(), repo+": Reviewer 0.2.6, guard unknown, 1 open item(s) (older than this "+Version) {
		t.Errorf("pin view:\n%s", b.String())
	}
	if note := e.ReviewerPinNote(repo); !strings.Contains(note, "Reviewer pinned to SHIP 0.2.6") {
		t.Errorf("pin note: %q", note)
	}
	brief, err := e.Start(ctx, StartInput{Project: repo, Request: "Make Discount a percentage", Mode: "build", Risk: "standard", Reason: "callers"})
	if err != nil || !strings.Contains(brief, "Reviewer pinned to SHIP 0.2.6") {
		t.Errorf("briefing pin line: %v\n%s", err, brief)
	}
}
