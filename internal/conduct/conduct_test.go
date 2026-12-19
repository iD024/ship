package conduct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iD024/ship/internal/engine"
)

var bg = context.Background()

const shopSpec = "# Shop\nOverview.\n\n## Stack\nGo only.\n\n## Cart\nAdd items.\n\n## Checkout\nPay by card.\n\n## Reports\nWeekly report.\n"
const testDesign = "# Design\n\n## Stack\nGo, stdlib only.\n\n## Data model\nA cart is a list of items.\n"
const checkSh = "#!/bin/sh\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' \"$1\"; exit 0; fi\nprintf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' \"$1\"; exit 1\n"

type obj = map[string]any

func put(t *testing.T, root, rel, s string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func sh(t *testing.T, dir, cmd string) {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
}

func task(id, title, file, word string, covers int) obj {
	return obj{"id": id, "title": title, "writes": []string{file},
		"criteria": []obj{{"id": "AC" + id[1:], "expect": "holds", "check": "./check.sh " + file + " " + word, "covers": []int{covers}}}}
}

func twoParts() []obj {
	return []obj{
		{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"}, "tasks": []obj{task("T1", "Alpha", "a.txt", "alpha", 1)}},
		{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "accept": []string{"Pay by card"}, "tasks": []obj{task("T1", "Beta", "b.txt", "beta", 1)}},
	}
}

type fx struct {
	repo, home string
	e          *engine.Engine // the owner's engine: what `ship conduct` uses
}

// newFx plans a spec through the engine's public API, as the Lead does in a build.
func newFx(t *testing.T, charter string, parts []obj) *fx {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo, home := t.TempDir(), t.TempDir()
	put(t, repo, ".ship/charter.json", charter, 0o644)
	put(t, repo, "check.sh", checkSh, 0o755)
	put(t, repo, "docs/shop.md", shopSpec, 0o644)
	put(t, repo, ".agents/agents/ship-builder.md", "name: ship-builder\n", 0o644)
	sh(t, repo, "git init -q && git config user.email t@t && git config user.name t && git add -A && git commit -qm setup")
	lead := engine.New(home, "lead")
	b, err := lead.Start(bg, engine.StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	intake := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	pj, _ := json.Marshal(parts)
	for _, in := range []engine.RecordInput{
		{Item: intake, Kind: "spec", Parts: pj, Context: []string{"S2"}},
		{Item: intake, Kind: "design", Text: testDesign},
		{Item: intake, Kind: "decision", Source: "user_chat", Text: "yes, build it"},
	} {
		if _, err := lead.Record(bg, in); err != nil {
			t.Fatalf("record %s: %v", in.Kind, err)
		}
	}
	if r, _, err := lead.Finish(bg, engine.FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != engine.StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	return &fx{repo: repo, home: home, e: engine.New(home, "user")}
}

var rePk = regexp.MustCompile(`pk_[0-9A-Z]{20}`)
var reTk = regexp.MustCompile(`tk_[0-9A-Z]{20}`)

// fakeBuilder is a scripted agent: it plays the Builder through the engine's public API.
type fakeBuilder struct {
	t    *testing.T
	home string
	mu   sync.Mutex
	runs int
	cur  atomic.Int32
	peak atomic.Int32
	hold time.Duration
	usg  string
	fail func(n int) error // n counts Run calls, from 1
}

func (f *fakeBuilder) Usage(context.Context) string { return f.usg }

func (f *fakeBuilder) Run(ctx context.Context, agent, message string) (Result, error) {
	f.mu.Lock()
	f.runs++
	n := f.runs
	f.mu.Unlock()
	c := f.cur.Add(1)
	defer f.cur.Add(-1)
	for p := f.peak.Load(); c > p && !f.peak.CompareAndSwap(p, c); p = f.peak.Load() {
	}
	if f.hold > 0 {
		select {
		case <-time.After(f.hold):
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	if f.fail != nil {
		if err := f.fail(n); err != nil {
			return Result{}, err
		}
	}
	if agent == "ship-reviewer" {
		_, err := engine.New(f.home, engine.ActorReviewer).Report(bg, engine.ReportInput{Packet: rePk.FindString(message), Verdict: "pass", Summary: "fine"})
		return Result{Status: "SUCCESS", Response: "ok"}, err
	}
	b := engine.New(f.home, engine.ActorBuilder)
	pk := reTk.FindString(message)
	pkt, err := b.BuilderPacket(bg, pk)
	if err != nil {
		return Result{}, err
	}
	file, word := "a.txt", "alpha"
	if strings.Contains(pkt, "b.txt") {
		file, word = "b.txt", "beta"
	}
	if out, err := b.BuilderRun(bg, engine.BuilderRunInput{Packet: pk, Criterion: "all", Purpose: "red"}); err != nil || !strings.Contains(out, "valid RED") {
		f.t.Errorf("red: %v %s", err, out)
	}
	if _, err := b.BuilderWrite(bg, pk, file, word+"\n"); err != nil {
		return Result{}, err
	}
	if out, err := b.BuilderRun(bg, engine.BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		f.t.Errorf("green: %v %s", err, out)
	}
	if _, err := b.BuilderReport(bg, engine.BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		return Result{}, err
	}
	return Result{Status: "SUCCESS", Response: "ok", ConversationID: "c1"}, nil
}

func TestLoopCompletesTwoPartRun(t *testing.T) {
	pollEvery = 10 * time.Millisecond
	f := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`, twoParts())
	r := &fakeBuilder{t: t, home: f.home, usg: "Plan usage: 37.5% of weekly quota used\n"}
	var out bytes.Buffer
	if err := Loop(bg, f.e, engine.NextInput{Project: f.repo}, r, &out); err != nil {
		t.Fatalf("Loop: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "done: ") || !strings.Contains(out.String(), "SPEC VERIFIED") || r.runs != 2 {
		t.Fatalf("runs %d, output:\n%s", r.runs, out.String())
	}
	logs, _ := filepath.Glob(filepath.Join(f.repo, ".ship", "runs", "*", "conduct.log"))
	if len(logs) != 1 {
		t.Fatalf("conduct.log: %v", logs)
	}
	if b, _ := os.ReadFile(logs[0]); !strings.Contains(string(b), "start ship-builder") {
		t.Fatalf("log:\n%s", b)
	}
	if stats, err := f.e.SpecStats(bg, f.repo, "docs/shop.md"); err != nil || !strings.Contains(stats, "37") {
		t.Fatalf("quota reading missing from stats (%v):\n%s", err, stats)
	}
}

func TestLoopNothingParsedFromUsageStoresNothing(t *testing.T) {
	pollEvery = 10 * time.Millisecond
	f := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`, twoParts()[:1])
	r := &fakeBuilder{t: t, home: f.home, usg: "usage: unavailable\n"}
	var out bytes.Buffer
	if err := Loop(bg, f.e, engine.NextInput{Project: f.repo}, r, &out); err != nil {
		t.Fatal(err)
	}
	if stats, _ := f.e.SpecStats(bg, f.repo, "docs/shop.md"); strings.Contains(stats, "Quota at") && !strings.Contains(stats, "not recorded") {
		t.Fatalf("nothing should be stored:\n%s", stats)
	}
}

func TestLoopRetriesEmptyOutputOnceThenReports(t *testing.T) {
	pollEvery = 10 * time.Millisecond
	f := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`, twoParts()[:1])
	r := &fakeBuilder{t: t, home: f.home, fail: func(n int) error {
		if n == 1 {
			return ErrPrintedNothing
		}
		return nil
	}}
	var out bytes.Buffer
	if err := Loop(bg, f.e, engine.NextInput{Project: f.repo}, r, &out); err != nil || r.runs != 2 {
		t.Fatalf("one empty run must be retried: %v, runs %d\n%s", err, r.runs, out.String())
	}

	g := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`, twoParts()[:1])
	always := &fakeBuilder{t: t, home: g.home, fail: func(int) error { return ErrPrintedNothing }}
	out.Reset()
	err := Loop(bg, g.e, engine.NextInput{Project: g.repo}, always, &out)
	if !errors.Is(err, ErrPrintedNothing) || always.runs != 2 || !strings.Contains(out.String(), "agy printed nothing") {
		t.Fatalf("second failure must be reported after one retry: %v, runs %d\n%s", err, always.runs, out.String())
	}
}

func TestLoopRespectsMaxParallel(t *testing.T) {
	pollEvery = 10 * time.Millisecond
	part := func() []obj {
		return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added", "Items can be listed"},
			"tasks": []obj{task("T1", "Alpha", "a.txt", "alpha", 1), task("T2", "Beta", "b.txt", "beta", 2)}}}
	}
	for _, c := range []struct {
		conduct string
		peak    int32
	}{{``, 1}, {`,"conduct":{"max_parallel":2}`, 2}} {
		f := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"}`+c.conduct+`}`, part())
		r := &fakeBuilder{t: t, home: f.home, hold: 300 * time.Millisecond}
		var out bytes.Buffer
		if err := Loop(bg, f.e, engine.NextInput{Project: f.repo}, r, &out); err != nil {
			t.Fatalf("Loop: %v\n%s", err, out.String())
		}
		if r.runs != 2 || r.peak.Load() != c.peak {
			t.Fatalf("max_parallel %q: %d runs, peak %d, want peak %d\n%s", c.conduct, r.runs, r.peak.Load(), c.peak, out.String())
		}
	}
}

func TestLoopCancelStopsAgentsAndReturns(t *testing.T) {
	pollEvery = 10 * time.Millisecond
	f := newFx(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`, twoParts()[:1])
	r := &fakeBuilder{t: t, home: f.home, hold: time.Minute}
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	if err := Loop(ctx, f.e, engine.NextInput{Project: f.repo}, r, &out); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want ctx error, got %v\n%s", err, out.String())
	}
}
