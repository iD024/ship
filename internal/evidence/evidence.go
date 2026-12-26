// Package evidence defines ship.evidence/1 records, test-output parsing and the single
// rule for whether a record proves anything right now.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Schema = "ship.evidence/1"

// Verdict of a run, from the command's point of view.
const (
	Pass        = "pass"         // exit 0 and (if tests were parsed) at least one test ran and none failed
	Fail        = "fail"         // tests ran and some failed (or unparsed non-zero exit)
	Error       = "error"        // setup/build/collection failure: not a valid RED
	NoTests     = "no_tests"     // zero tests selected: never counts
	Timeout     = "timeout"      // deadline or idle limit: no verdict
	Canceled    = "canceled"     // stopped by the caller: no verdict
	OutputLimit = "output_limit" // too much output: no verdict
	StartError  = "start_error"
	Unavailable = "unavailable" // a journey on a machine without a browser: neither pass nor failure
)

// Tests holds parsed counts. Selected is -1 when the runner prints no count.
type Tests struct {
	Runner   string   `json:"runner"`
	Parsed   bool     `json:"parsed"`
	Selected int      `json:"selected"`
	Passed   int      `json:"passed"`
	Failed   int      `json:"failed"`
	Skipped  int      `json:"skipped"`
	SetupErr bool     `json:"setup_error,omitempty"`
	Failing  []string `json:"failing,omitempty"` // names of failing tests when visible
}

// Record is one engine-run command and what it proved.
type Record struct {
	Schema      string    `json:"schema"`
	ID          string    `json:"id"`
	Item        string    `json:"item"`
	Command     string    `json:"command"`
	CommandKey  string    `json:"command_key"` // identity of (normalised command, cwd)
	Cwd         string    `json:"cwd"`         // relative to repo root
	Snapshot    string    `json:"snapshot"`
	Tree        string    `json:"tree"`
	Env         string    `json:"env"`
	Purpose     string    `json:"purpose"` // red | green | check | done | explore
	Criterion   string    `json:"criterion,omitempty"`
	Exit        int       `json:"exit"`
	Verdict     string    `json:"verdict"`
	Tests       Tests     `json:"tests"`
	Started     time.Time `json:"started"`
	DurationMs  int64     `json:"duration_ms"`
	OutputBlob  string    `json:"output_blob"`
	OutputBytes int64     `json:"output_bytes"`
	Survivors   int       `json:"survivors,omitempty"`
	Signature   string    `json:"signature,omitempty"` // failure signature for loop detection
	Source      string    `json:"source"`              // "engine" (only engine runs count)
	// Derived marks the engine's own run of a spec part's check without the part's
	// code: red (it fails), weak (it passes anyway) or untried (it can't run there).
	Derived string `json:"derived,omitempty"`
	// Reused is the run this result comes from: the same command had already run on
	// the same files for another criterion.
	Reused string `json:"reused,omitempty"`
}

// Only plain argument lists can safely share an identity across spacing changes.
// Shell syntax (including quoting, escapes and line breaks) keeps its exact bytes.
var plainCommand = regexp.MustCompile("^[a-zA-Z0-9_./:=+@, \\t-]+$")

// CommandKey identifies the command and working directory. Never execute the key text.
func CommandKey(cmd, cwd string) string {
	if plainCommand.MatchString(cmd) {
		cmd = strings.Join(strings.Fields(cmd), " ")
	}
	h := sha256.Sum256([]byte(cmd + "\x00" + cwd))
	return "ck_" + hex.EncodeToString(h[:])[:16]
}

// IsCurrent is THE rule used by every gate: a record proves something now only if it
// was run by the engine on the current snapshot and the current environment.
func IsCurrent(r Record, snapshotID, envID string) bool {
	return r.Source == "engine" && r.Snapshot == snapshotID && r.Env == envID
}

// IsValidRed: a failing run that really exercised tests. Setup errors, zero tests,
// timeouts and cancellations are not a RED.
func IsValidRed(r Record) bool {
	return r.Source == "engine" && r.Purpose == "red" && r.Criterion != "" &&
		r.Verdict == Fail && r.Exit != 0 && r.Exit != 126 && r.Exit != 127 &&
		r.Tests.Parsed && !r.Tests.SetupErr && r.Tests.Selected != 0 && r.Tests.Failed > 0
}

// IsCheckRed: the RED of a criterion that isn't a test: the engine ran its command before
// the work and it failed (not for a missing tool, a timeout or a cancel).
func IsCheckRed(r Record) bool {
	return r.Source == "engine" && r.Purpose == "red" && r.Criterion != "" &&
		r.Verdict == Fail && r.Exit != 0 && r.Exit != 126 && r.Exit != 127
}

// IsPass: a passing run that really exercised tests (when countable).
func IsPass(r Record) bool { return r.Source == "engine" && r.Verdict == Pass }

// Stands: nothing more can be asked of this run. It passed, or it is a journey on a machine
// without a browser: that proves nothing, and the reports say so, but it never blocks.
func Stands(r Record) bool { return IsPass(r) || r.Source == "engine" && r.Verdict == Unavailable }

var (
	reGoCmd     = regexp.MustCompile(`(^|[\s;&|(])go test\b`)
	reGoOK      = regexp.MustCompile(`(?m)^ok\s+\S+`)
	reGoNoTests = regexp.MustCompile(`(?m)^ok\s+\S+.*\[no tests to run\]|testing: warning: no tests to run`)
	reGoFail    = regexp.MustCompile(`(?m)^--- FAIL: (\S+)`)
	reGoPass    = regexp.MustCompile(`(?m)^--- PASS: `)
	reGoSkip    = regexp.MustCompile(`(?m)^--- SKIP: `)
	reGoFailPkg = regexp.MustCompile(`(?m)^FAIL\s+\S+`)

	rePySummary = regexp.MustCompile(`(?m)^(?:=+ )?(\d+ (?:passed|failed|errors?|skipped|deselected|xfailed|xpassed|warnings?).*?) in [\d.]+s`)
	rePyCount   = regexp.MustCompile(`(\d+) (passed|failed|errors?|skipped|xfailed|xpassed|deselected)`)
	rePyFailed  = regexp.MustCompile(`(?m)^FAILED (\S+)`)

	reJest     = regexp.MustCompile(`(?m)^Tests:\s+(.*?)(\d+) total`)
	reJestPart = regexp.MustCompile(`(\d+) (failed|passed|skipped|todo)`)
	reJestFail = regexp.MustCompile(`(?m)^\s+● (.+?)$`)
	reVitest   = regexp.MustCompile(`(?m)^\s*Tests\s+(.*?)\((\d+)\)`)

	reFlutterAll  = regexp.MustCompile(`\+(\d+)(?: ~(\d+))?: All tests passed!`)
	reFlutterSome = regexp.MustCompile(`\+(\d+)(?: ~(\d+))?(?: -(\d+))?: Some tests failed\.`)
	reFlutterNone = regexp.MustCompile(`No tests ran\.|No tests match|Test directory "[^"]*" not found|does not appear to be a test file`)
	reFlutterLoad = regexp.MustCompile(`Failed to load "|Error: Compilation failed|Compilation failed for testPath`)
	reFlutterFail = regexp.MustCompile(`(?m)^\d\d:\d\d \+\d+(?: ~\d+)? -\d+: (.+?) \[E\]`)

	// node --test: the spec reporter prints "ℹ tests 3", TAP prints "# tests 3".
	reNodeCmd     = regexp.MustCompile(`(^|[\s;&|(])node(\s+\S+)*\s+--test\b`)
	reNodeSummary = regexp.MustCompile(`(?m)^(?:ℹ|#) (tests|pass|fail|cancelled|skipped|todo) (\d+)\s*$`)
	reNodeFailTAP = regexp.MustCompile(`(?m)^\s*not ok \d+ - (.+?)(?: # .*)?\s*$`)
	reNodeFailSpc = regexp.MustCompile(`(?m)^\s*✖ (.+?) \([\d.]+m?s\)`)
	reNodeLoad    = regexp.MustCompile(`ERR_MODULE_NOT_FOUND|Cannot find module|SyntaxError: |ERR_REQUIRE_ESM|ERR_UNKNOWN_FILE_EXTENSION`)

	reCargo    = regexp.MustCompile(`test result: (?:ok|FAILED)\. (\d+) passed; (\d+) failed; (\d+) ignored`)
	reCargoErr = regexp.MustCompile(`(?m)^error(\[E\d+\])?: could not compile|^error: could not compile`)
)

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// ParseTests extracts counts from a test runner's output. command helps pick the parser.
func ParseTests(command, out string, exit int) Tests {
	c := " " + strings.Join(strings.Fields(command), " ") + " "
	t := Tests{Selected: -1}
	if m, ok := parseMore(c, out); ok {
		return m
	}
	switch {
	case reGoCmd.MatchString(c):
		t.Runner, t.Parsed = "go", true
		fails := reGoFail.FindAllStringSubmatch(out, -1)
		for _, f := range fails {
			t.Failing = append(t.Failing, f[1])
		}
		t.Failed = len(fails)
		t.Passed = len(reGoPass.FindAllString(out, -1))
		t.Skipped = len(reGoSkip.FindAllString(out, -1))
		okPkgs := len(reGoOK.FindAllString(out, -1)) - len(reGoNoTests.FindAllString(out, -1))
		setup := strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]")
		t.SetupErr = setup || (t.Failed == 0 && reGoFailPkg.MatchString(out))
		switch {
		case t.Passed+t.Failed > 0:
			t.Selected = t.Passed + t.Failed + t.Skipped
		case okPkgs > 0 || t.SetupErr:
			t.Selected = -1 // tests ran but counts need -v (or build failed)
		default:
			t.Selected = 0
		}
	case strings.Contains(c, "pytest") || strings.Contains(c, "py.test"):
		t.Runner, t.Parsed = "pytest", true
		if m := rePySummary.FindAllStringSubmatch(out, -1); len(m) > 0 {
			sum := m[len(m)-1][1]
			for _, p := range rePyCount.FindAllStringSubmatch(sum, -1) {
				n := atoi(p[1])
				switch p[2] {
				case "passed", "xpassed":
					t.Passed += n
				case "failed":
					t.Failed += n
				case "error", "errors":
					t.SetupErr = true
				case "skipped", "xfailed":
					t.Skipped += n
				}
			}
		}
		for _, f := range rePyFailed.FindAllStringSubmatch(out, -1) {
			t.Failing = append(t.Failing, f[1])
		}
		if exit == 2 || exit == 3 || exit == 4 {
			t.SetupErr = true
		}
		t.Selected = t.Passed + t.Failed + t.Skipped
		if exit == 5 {
			t.Selected = 0
		} else if t.SetupErr && t.Selected == 0 {
			t.Selected = -1
		}
	case reNodeCmd.MatchString(c) || reNodeSummary.MatchString(out) && strings.Contains(out, "duration_ms"):
		t.Runner = "node"
		counts := map[string]int{}
		for _, m := range reNodeSummary.FindAllStringSubmatch(out, -1) {
			counts[m[1]] = atoi(m[2]) // the last summary wins
		}
		if _, ok := counts["tests"]; !ok {
			break // no summary: the run never got as far as the test runner
		}
		t.Parsed = true
		t.Passed, t.Failed = counts["pass"], counts["fail"]
		t.Skipped = counts["skipped"] + counts["todo"]
		t.Selected = counts["tests"]
		seen := map[string]bool{}
		for _, re := range []*regexp.Regexp{reNodeFailTAP, reNodeFailSpc} {
			for _, f := range re.FindAllStringSubmatch(out, -1) {
				if n := strings.TrimSpace(f[1]); n != "failing tests:" && !seen[n] {
					seen[n] = true
					t.Failing = append(t.Failing, n)
				}
			}
		}
		// A test file that can't load is a setup error, as a Go build failure is; cancelled
		// tests without a failure mean a timeout or a crash, not a RED.
		t.SetupErr = reNodeLoad.MatchString(out) || counts["cancelled"] > 0 && t.Failed == 0
	case reJest.MatchString(out):
		t.Runner, t.Parsed = "jest", true
		m := reJest.FindStringSubmatch(out)
		for _, p := range reJestPart.FindAllStringSubmatch(m[1], -1) {
			switch p[2] {
			case "failed":
				t.Failed = atoi(p[1])
			case "passed":
				t.Passed = atoi(p[1])
			default:
				t.Skipped += atoi(p[1])
			}
		}
		t.Selected = atoi(m[2])
		for _, f := range reJestFail.FindAllStringSubmatch(out, -1) {
			t.Failing = append(t.Failing, strings.TrimSpace(f[1]))
		}
	case reVitest.MatchString(out):
		t.Runner, t.Parsed = "vitest", true
		m := reVitest.FindStringSubmatch(out)
		for _, p := range reJestPart.FindAllStringSubmatch(m[1], -1) {
			switch p[2] {
			case "failed":
				t.Failed = atoi(p[1])
			case "passed":
				t.Passed = atoi(p[1])
			default:
				t.Skipped += atoi(p[1])
			}
		}
		t.Selected = atoi(m[2])
	case strings.Contains(c, "flutter test") || strings.Contains(c, "dart test"):
		t.Runner, t.Parsed = "flutter", true
		if m := reFlutterSome.FindAllStringSubmatch(out, -1); len(m) > 0 {
			l := m[len(m)-1]
			t.Passed, t.Skipped, t.Failed = atoi(l[1]), atoi(l[2]), atoi(l[3])
		} else if m := reFlutterAll.FindAllStringSubmatch(out, -1); len(m) > 0 {
			l := m[len(m)-1]
			t.Passed, t.Skipped = atoi(l[1]), atoi(l[2])
		}
		if reFlutterLoad.MatchString(out) {
			t.SetupErr = true
		}
		for _, f := range reFlutterFail.FindAllStringSubmatch(out, -1) {
			t.Failing = append(t.Failing, f[1])
		}
		t.Selected = t.Passed + t.Failed + t.Skipped
		if reFlutterNone.MatchString(out) {
			t.Selected = 0
		}
	case strings.Contains(c, "cargo test") || strings.Contains(c, "cargo nextest"):
		t.Runner, t.Parsed = "cargo", true
		for _, m := range reCargo.FindAllStringSubmatch(out, -1) {
			t.Passed += atoi(m[1])
			t.Failed += atoi(m[2])
			t.Skipped += atoi(m[3])
		}
		t.SetupErr = reCargoErr.MatchString(out)
		t.Selected = t.Passed + t.Failed + t.Skipped
	}
	return t
}

// Classify turns a process result + parsed tests into a verdict.
func Classify(runnerOutcome string, exit int, t Tests) string {
	switch runnerOutcome {
	case "timeout", "idle_timeout":
		return Timeout
	case "canceled":
		return Canceled
	case "output_limit":
		return OutputLimit
	case "start_error":
		return StartError
	}
	if t.SetupErr || exit == 126 || exit == 127 {
		return Error
	}
	if !t.Parsed {
		if exit == 0 {
			return Pass
		}
		return Fail
	}
	if t.Selected == 0 {
		return NoTests
	}
	if exit == 0 {
		if t.Failed > 0 {
			return Fail
		}
		return Pass
	}
	if t.Failed > 0 {
		return Fail
	}
	return Error // non-zero exit without failing tests: setup/build problem
}

var reNoise = regexp.MustCompile(`\d+(\.\d+)?(ms|s|µs)|0x[0-9a-f]+|\b\d{2,}\b|/tmp/\S+`)

// Signature summarises a failure so repeats of "the same failure" can be counted.
func Signature(verdict string, t Tests, tail string) string {
	if verdict == Pass || verdict == Unavailable {
		return ""
	}
	var b strings.Builder
	b.WriteString(verdict)
	if len(t.Failing) > 0 {
		b.WriteString("|" + strings.Join(t.Failing, ","))
	} else {
		lines := strings.Split(strings.TrimSpace(tail), "\n")
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		b.WriteString("|" + reNoise.ReplaceAllString(strings.Join(lines, "\n"), "#"))
	}
	h := sha256.Sum256([]byte(b.String()))
	return "fs_" + hex.EncodeToString(h[:])[:12]
}
