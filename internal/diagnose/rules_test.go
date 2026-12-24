package diagnose

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() { time.Local = time.UTC } // evidence times in tests are UTC

// loadFixture reads testdata/<name>.jsonl (one Line per row) and the optional sibling
// <name>.input.json (Items, Packets, Failures, History, done checks, flags) into an Input.
func loadFixture(t *testing.T, name string) *Input {
	t.Helper()
	in := &Input{Packets: map[string]Packet{}, Now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	if b, err := os.ReadFile(filepath.Join("testdata", name+".input.json")); err == nil {
		if err := json.Unmarshal(b, in); err != nil {
			t.Fatalf("%s.input.json: %v", name, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if f, err := os.Open(filepath.Join("testdata", name+".jsonl")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var l Line
			if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
				t.Fatalf("%s.jsonl: %v", name, err)
			}
			in.Lines = append(in.Lines, l)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if in.Packets == nil {
		in.Packets = map[string]Packet{}
	}
	return in
}

func findRule(fs []Finding, rule int) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

func complete(t *testing.T, f Finding) {
	t.Helper()
	if f.Title == "" || f.What == "" || len(f.Evidence) == 0 || f.Cause == "" || f.Code == "" || f.Next == "" {
		t.Errorf("rule %d finding incomplete: %+v", f.Rule, f)
	}
}

func TestM38Rules(t *testing.T) {
	cases := []struct {
		rule int
		name string
		want int      // findings of that rule
		in   []string // text expected in the finding's What+Evidence
	}{
		{1, "rule01_pos", 1, []string{"tk_1", "no_tools_retry", "initialize"}},
		{1, "rule01_neg", 0, nil},
		{2, "rule02_pos", 1, []string{"pid=100", "stop mcp instance"}},
		{2, "rule02_neg", 0, nil},
		{2, "rule02_degraded_pos", 1, []string{"run_1", "abandoned"}},
		{2, "rule02_degraded_neg", 0, nil},
		{3, "rule03_pos", 1, []string{"run_1", "4242"}},
		{4, "rule04_empty_pos", 1, []string{"tk_f", "standard sentences", "project_config_test"}},
		{4, "rule04_wrongfiles_pos", 1, []string{"may write none", "lib/features/timer/**", "test/core/project_config_test.dart"}},
		{4, "rule04_neg", 0, nil},
		{5, "rule05_pos", 2, []string{"lib/main.dart", "lib/a.dart"}},
		{5, "rule05_neg", 0, nil},
		{6, "rule06_pos", 1, []string{"active", "done"}},
		{6, "rule06_verified_after_refusal_pos", 1, []string{"verified", "refused"}},
		{6, "rule06_neg", 0, nil},
		{7, "rule07_pos", 2, []string{"flutter analyze", "it_B"}},
		{7, "rule07_neg", 0, nil},
		{8, "rule08_pos", 1, []string{"flutter analyze; flutter test"}},
		{8, "rule08_neg", 0, nil},
		{9, "rule09_pos", 1, []string{"would be overwritten", "untracked"}},
		{9, "rule09_neg", 0, nil},
		{10, "rule10_pos", 2, []string{"21000ms", "/tmp/dump-1.txt", "no SHIP line"}},
		{10, "rule10_neg", 0, nil},
		{11, "rule11_pos", 1, []string{"20 lead turns", "P1"}},
		{11, "rule11_neg", 0, nil},
		{12, "rule12_pos", 1, []string{"ship_guard"}},
		{12, "rule12_neg", 0, nil},
		{13, "rule13_pos", 1, []string{"/tmp/crash-1.txt", "ship_finish"}},
		{13, "rule13_neg", 0, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := loadFixture(t, c.name)
			if c.name == "rule03_pos" {
				in.GroupAlive = func(pgid int) bool { return pgid == 4242 }
			}
			got := findRule(Diagnose(in), c.rule)
			if len(got) != c.want {
				t.Fatalf("rule %d: %d findings, want %d: %+v", c.rule, len(got), c.want, got)
			}
			var all strings.Builder
			for _, f := range got {
				complete(t, f)
				all.WriteString(f.What + "\n" + strings.Join(f.Evidence, "\n") + "\n")
			}
			for _, s := range c.in {
				if !strings.Contains(all.String(), s) {
					t.Errorf("rule %d output lacks %q:\n%s", c.rule, s, all.String())
				}
			}
		})
	}
}

func TestM38Rule3NeedsLiveGroup(t *testing.T) {
	in := loadFixture(t, "rule03_pos")
	for name, alive := range map[string]func(int) bool{"nil": nil, "dead": func(int) bool { return false }} {
		in.GroupAlive = alive
		if got := findRule(Diagnose(in), 3); len(got) != 0 {
			t.Errorf("%s GroupAlive: %+v", name, got)
		}
	}
}

func TestM38DegradedFlagAndRender(t *testing.T) {
	in := loadFixture(t, "rule02_degraded_pos")
	in.Scope = "spec docs/spec.md"
	in.From, in.To = in.Items[0].Created, in.Items[0].Updated
	fs := Diagnose(in)
	if len(fs) == 0 || !fs[0].Degraded {
		t.Fatalf("findings %+v", fs)
	}
	out := RenderFindings(fs, in)
	for _, want := range []string{"spec docs/spec.md", "(degraded: built from records older than the trace)", "#2 SHIP server killed by the host", "What:", "Evidence:", "Likely cause:", "Where in SHIP:", "Next:", "10:00:00", "events.jsonl#7"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	empty := RenderFindings(nil, loadFixture(t, "rule13_neg"))
	if !strings.Contains(empty, "No problems found") || !strings.Contains(empty, "#13") {
		t.Errorf("empty render:\n%s", empty)
	}
}

func TestM38MultiDayWindowShowsDate(t *testing.T) {
	in := loadFixture(t, "rule13_pos")
	in.From, in.To = in.Items[0].Created, in.Items[0].Created.Add(48*time.Hour)
	if out := RenderFindings(Diagnose(in), in); !strings.Contains(out, "Dec 19 10:00:00") {
		t.Errorf("no date:\n%s", out)
	}
}

func TestM38NeverPanicsOnEmptyInput(t *testing.T) {
	for _, in := range []*Input{nil, {}, {Lines: []Line{{}}, Packets: map[string]Packet{"x": {}}}} {
		_ = RenderFindings(Diagnose(in), in)
	}
}

func TestM38NormaliseError(t *testing.T) {
	a := normaliseError("ok\nFAILED at 12:01:22 0xdeadbeef lib/a.dart:12:5 task 5 errors")
	b := normaliseError("FAILED at 13:44:01 0xabc123 lib/a.dart:99:1 task 9 errors")
	if a == "" || a != b {
		t.Errorf("%q vs %q", a, b)
	}
}
