package main

import (
	"testing"
)

// 0.3.5 fix: a CLI started by ship_run takes the session that ran it, so it writes as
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
