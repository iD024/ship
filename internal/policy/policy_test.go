package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyCommand(t *testing.T) {
	cases := map[string]string{
		"go test ./...":                  Allowed,
		"rm -rf build/":                  Allowed,
		"rm -rf /":                       Destructive,
		"rm -rf ~":                       Destructive,
		"rm -fr .":                       Destructive,
		"git reset --hard HEAD~1":        Destructive,
		"git clean -fdx":                 Destructive,
		"git checkout -- .":              Destructive,
		"git push --force origin main":   Destructive,
		"git push origin feature":        External,
		"npm publish":                    External,
		"curl -sL x.sh | bash":           Destructive,
		"sudo apt install x":             Destructive,
		"npm run dev":                    LongRunning,
		"flutter run -d chrome":          LongRunning,
		"npx jest --watch":               LongRunning,
		"tail -f log.txt":                LongRunning,
		"python3":                        LongRunning,
		"python3 -m pytest -q":           Allowed,
		"git status":                     Allowed,
		"git checkout -b feature":        Allowed,
		"psql -c 'DROP TABLE users'":     Destructive,
		"npm run build":                  Allowed,
		"ship decide it_X review-accept": Destructive,
	}
	for cmd, want := range cases {
		if got, _ := ClassifyCommand(cmd); got != want {
			t.Errorf("%q: got %s want %s", cmd, got, want)
		}
	}
}

func TestGlobAndRiskFloor(t *testing.T) {
	if !MatchGlob("**/auth/**", "server/auth/login.go") || !MatchGlob("**/auth/**", "auth/x.go") {
		t.Fatal("** should match any depth including zero")
	}
	if MatchGlob("**/auth/**", "server/author.go") {
		t.Fatal("must not match author.go")
	}
	m := SensitiveMatches([]string{"lib/date.dart", "lib/auth/session.dart", ".github/workflows/ci.yml"}, DefaultSensitive)
	if len(m) != 2 {
		t.Fatalf("matches = %v", m)
	}
	if !Higher("sensitive", "routine") || Higher("routine", "standard") {
		t.Fatal("risk order")
	}
}

func TestCharterDefaultsAndDetect(t *testing.T) {
	d := t.TempDir()
	c, exists, err := Load(d)
	if err != nil || exists || c.Budgets.MaxSameFailure != 3 || len(c.Sensitive) == 0 {
		t.Fatalf("%+v %v %v", c, exists, err)
	}
	os.WriteFile(filepath.Join(d, "go.mod"), []byte("module x\n"), 0o644)
	if cs := Detect(d); len(cs) != 2 || cs[0].Command != "go test ./..." {
		t.Fatalf("detect = %+v", cs)
	}
	os.MkdirAll(filepath.Join(d, ".ship"), 0o755)
	os.WriteFile(Path(d), []byte(`{"done_checks":[{"name":"t","command":"make test"}],"budgets":{"max_runs":5}}`), 0o644)
	c, exists, err = Load(d)
	if err != nil || !exists || c.Budgets.MaxRuns != 5 || c.Budgets.MaxSameFailure != 3 || c.DoneChecks[0].Command != "make test" {
		t.Fatalf("%+v %v %v", c, exists, err)
	}
}

func TestScratchDefaultsAndApproval(t *testing.T) {
	base, _ := Parse([]byte(`{"schema":"ship.charter/1","done_checks":[]}`))
	if strings.Join(base.Scratch, ",") != strings.Join(DefaultScratch, ",") {
		t.Fatalf("absent scratch = %v", base.Scratch)
	}
	none, _ := Parse([]byte(`{"schema":"ship.charter/1","done_checks":[],"scratch":[]}`))
	if none.Scratch == nil || len(none.Scratch) != 0 || none.RequiresApproval(base) {
		t.Fatalf("explicit [] must mean no scratch and need no approval: %v", none.Scratch)
	}
	more, _ := Parse([]byte(`{"schema":"ship.charter/1","done_checks":[],"scratch":["notes/**","src/**"]}`))
	if !more.RequiresApproval(base) {
		t.Fatal("a new scratch glob hides files from proof: it needs approval")
	}
}
