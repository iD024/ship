package main

import (
	"os"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/engine"
)

// A CLI started by ship_run takes the session that ran it, so it writes as
// the lease holder; nothing else may name a session.
func TestM35SessionFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		m    map[string]string
		want string
	}{
		{map[string]string{"SHIP_RUN": "1", "SHIP_SESSION": "ses_01MA4N77JVG54816MB5F"}, "ses_01MA4N77JVG54816MB5F"},
		{map[string]string{"SHIP_SESSION": "ses_01MA4N77JVG54816MB5F"}, ""}, // not inside ship_run
		{map[string]string{"SHIP_RUN": "1", "SHIP_SESSION": "ses_x; rm -rf /"}, ""},
		{map[string]string{"SHIP_RUN": "1", "SHIP_SESSION": "../x"}, ""},
		{map[string]string{"SHIP_RUN": "1"}, ""},
	}
	for _, c := range cases {
		if got := sessionFromEnv(env(c.m)); got != c.want {
			t.Errorf("%v: %q want %q", c.m, got, c.want)
		}
	}
}

// The CLI record takes every kind=spec field the MCP tool takes.
func TestM35RecordFlagsCoverSpecFields(t *testing.T) {
	in, err := recordInput([]string{"it_01MA4NEMAG094E7DV16D", "spec",
		"--parts", `[{"id":"P1","title":"t","goal":"g","sections":["S1"]}]`,
		"--questions", `[{"id":"Q1","text":"?"}]`,
		"--context", `["S1"]`,
		"--constraints", `["no network"]`,
		"--done_checks", `[{"name":"test","command":"flutter test"}]`,
		"--tasks", `[{"id":"T1","title":"x","writes":["a.go"]}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if in.Item != "it_01MA4NEMAG094E7DV16D" || in.Kind != "spec" || len(in.Parts) == 0 || len(in.Questions) == 0 ||
		len(in.Context) != 1 || len(in.Constraints) != 1 || len(in.DoneChecks) == 0 || len(in.Tasks) != 1 {
		t.Fatalf("%+v", in)
	}
}

// The headless runner and the workflow template are gone; each command says so in
// one line, whatever its arguments, and does nothing else.
func TestRemovedCommandsSaySo(t *testing.T) {
	for _, c := range [][]string{
		{"conduct"}, {"conduct", "docs/spec.md", "--runner", "agy", "--detach"},
		{"workflow", "docs/spec.md"}, {"doctor", "--runner", "agy"},
	} {
		root := t.TempDir()
		t.Chdir(root)
		err := dispatch(t.Context(), engine.New(t.TempDir(), "user"), c[0], c[1:])
		if err == nil {
			t.Fatalf("%v: no error", c)
		}
		msg := err.Error()
		if !strings.Contains(msg, "was removed in 0.3.11") || !strings.Contains(msg, "/ship") || strings.Contains(msg, "\n") {
			t.Errorf("%v: %q", c, msg)
		}
		if ents, _ := os.ReadDir(root); len(ents) != 0 {
			t.Errorf("%v wrote %v", c, ents)
		}
	}
	for _, gone := range []string{"ship conduct", "ship workflow", "--runner"} {
		if strings.Contains(usage, gone) {
			t.Errorf("the help still lists %q", gone)
		}
	}
}

func TestReorderPutsFlagsFirst(t *testing.T) {
	got := reorder([]string{"docs/spec.md", "--dry-run", "--project", "x"})
	if strings.Join(got, " ") != "--dry-run --project x docs/spec.md" {
		t.Fatalf("%v", got)
	}
}
