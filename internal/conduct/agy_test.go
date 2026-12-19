package conduct

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeAgy(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAgyRunParsesEnvelopeAndPassesArguments(t *testing.T) {
	dir := t.TempDir()
	bin := fakeAgy(t, `printf '%s\n' "$@" > "`+dir+`/args"
env | grep AGY_CLI_DISABLE_AUTO_UPDATE >> "`+dir+`/args"
read x && echo "stdin: $x" >> "`+dir+`/args"
echo 'warming up' >&2
echo '{"status":"SUCCESS","response":"done it","error":"","conversation_id":"c-42"}'
`)
	r, err := Agy{Bin: bin, Dir: dir, DeadlineMin: 7}.Run(bg, "ship-builder", "Do it's task tk_1")
	if err != nil || r.Status != "SUCCESS" || r.Response != "done it" || r.ConversationID != "c-42" {
		t.Fatalf("%+v %v", r, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "args"))
	want := "-p\nDo it's task tk_1\n--agent\nship-builder\n--output-format\njson\n--print-timeout\n7m\nAGY_CLI_DISABLE_AUTO_UPDATE=true\n"
	if string(b) != want {
		t.Fatalf("args:\n%q\nwant\n%q", b, want)
	}
}

func TestAgyRunFailures(t *testing.T) {
	for name, c := range map[string]struct {
		body, want string
		is         error
	}{
		"empty":     {`exit 0`, "printed nothing", ErrPrintedNothing},
		"exit":      {`echo boom; exit 3`, "exited 3: boom", nil},
		"status":    {`echo '{"status":"ERROR","error":"quota exhausted"}'`, "quota exhausted", nil},
		"not json":  {`echo hello`, "no JSON envelope", nil},
		"envelope+": {`echo '{"status":"SUCCESS","response":"x"}'; echo trailing >&2`, "", nil},
	} {
		_, err := Agy{Bin: fakeAgy(t, c.body), Dir: t.TempDir(), DeadlineMin: 1}.Run(bg, "a", "m")
		switch {
		case c.want == "" && err != nil, c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)), c.is != nil && !errors.Is(err, c.is):
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAgyUsage(t *testing.T) {
	if u := (Agy{Bin: fakeAgy(t, `[ "$1" = usage ] && echo "42% used"`)}).Usage(bg); !strings.Contains(u, "42%") {
		t.Fatalf("usage %q", u)
	}
	if u := (Agy{Bin: filepath.Join(t.TempDir(), "missing")}).Usage(bg); u != "" {
		t.Fatalf("a missing command stores nothing: %q", u)
	}
}
