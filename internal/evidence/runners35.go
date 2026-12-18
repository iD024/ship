package evidence

import (
	"regexp"
	"strings"
)

// 0.3.5: Gradle (JUnit through Gradle), Maven Surefire, XCTest and swift-testing
// (xcodebuild test, swift test) and dotnet test. Each is chosen by the command, like the
// Go, pytest, flutter and cargo parsers.

var (
	reGradleCmd     = regexp.MustCompile(`(^|[\s;&|(/])gradlew?(\.bat)?\s(.*\s)?(:?[\w:-]*:)?(test\w*|check|connected\w*Test)\b`)
	reGradleSummary = regexp.MustCompile(`(?m)^(\d+) tests? completed(?:, (\d+) failed)?(?:, (\d+) skipped)?`)
	reGradleCase    = regexp.MustCompile(`(?m)^(\S.*? > .+?) (PASSED|FAILED|SKIPPED)\s*$`)
	reGradleNone    = regexp.MustCompile(`No tests found for given includes|No tests found matching`)
	reGradleCompile = regexp.MustCompile(`(?m)^e: |Compilation failed|Task :[\w:-]*compile\w*(Kotlin|Java\w*|Groovy|Scala) FAILED|Could not resolve all|Plugin \[id: .*\] was not found`)

	reMavenCmd     = regexp.MustCompile(`(^|[\s;&|(/])mvnw?(\.cmd)?\s(.*\s)?(test|verify|install|package|surefire:test)\b`)
	reMavenTotal   = regexp.MustCompile(`(?m)Tests run: (\d+), Failures: (\d+), Errors: (\d+), Skipped: (\d+)\s*$`)
	reMavenFail    = regexp.MustCompile(`(?m)^\[ERROR\]   (\S+?)(?::\d+)?(?:\s|$)`)
	reMavenNone    = regexp.MustCompile(`No tests matching pattern|No tests were executed|No tests to run`)
	reMavenCompile = regexp.MustCompile(`COMPILATION ERROR|Could not resolve dependencies`)

	reXCCmd       = regexp.MustCompile(`(^|[\s;&|(/])(xcodebuild\s(.*\s)?test(-without-building)?\b|swift test\b)`)
	reXCExecuted  = regexp.MustCompile(`Executed (\d+) tests?, with (\d+) failures? \((\d+) unexpected\)`)
	reXCFail      = regexp.MustCompile(`(?m)Test Case '-?\[?([^']+?)\]?' failed`)
	reXCBuild     = regexp.MustCompile(`\*\* TEST BUILD FAILED \*\*|\*\* BUILD FAILED \*\*|(?m):\d+:\d+: error: `)
	reSwiftRun    = regexp.MustCompile(`Test run with (\d+) tests? (passed|failed)`)
	reSwiftFailed = regexp.MustCompile(`(?m)^✘ Test (.+?) failed after`)

	reDotnetCmd     = regexp.MustCompile(`(^|[\s;&|(/])dotnet\s+test\b`)
	reDotnetSummary = regexp.MustCompile(`(?:Passed|Failed)!\s+-\s+Failed:\s+(\d+), Passed:\s+(\d+), Skipped:\s+(\d+), Total:\s+(\d+)`)
	reDotnetFail    = regexp.MustCompile(`(?m)^\s+Failed (\S+) \[`)
	reDotnetNone    = regexp.MustCompile(`No test matches the given testcase filter|No test is available`)
	reDotnetBuild   = regexp.MustCompile(`error CS\d+|Build FAILED\.`)
)

// parseMore runs the 0.3.5 parsers; ok is false when none applies to the command.
func parseMore(c, out string) (Tests, bool) {
	t := Tests{Selected: -1}
	switch {
	case reGradleCmd.MatchString(c):
		t.Runner, t.Parsed = "gradle", true
		for _, m := range reGradleCase.FindAllStringSubmatch(out, -1) {
			switch m[2] {
			case "PASSED":
				t.Passed++
			case "FAILED":
				t.Failed++
				t.Failing = append(t.Failing, m[1])
			case "SKIPPED":
				t.Skipped++
			}
		}
		if m := reGradleSummary.FindAllStringSubmatch(out, -1); len(m) > 0 {
			l := m[len(m)-1] // printed only when a test failed: the totals of the last test task
			total, failed, skipped := atoi(l[1]), atoi(l[2]), atoi(l[3])
			t.Failed, t.Skipped, t.Passed = failed, skipped, total-failed-skipped
			t.Selected = total
		} else if n := t.Passed + t.Failed + t.Skipped; n > 0 {
			t.Selected = n
		}
		switch {
		case reGradleNone.MatchString(out):
			t.Selected = 0
		case t.Failed == 0 && reGradleCompile.MatchString(out):
			t.SetupErr = true
		}
	case reMavenCmd.MatchString(c):
		t.Runner, t.Parsed = "maven", true
		if m := reMavenTotal.FindAllStringSubmatch(out, -1); len(m) > 0 {
			l := m[len(m)-1] // the Results: totals come last
			t.Selected = atoi(l[1])
			t.Failed = atoi(l[2]) + atoi(l[3]) // a test that throws fails too
			t.Skipped = atoi(l[4])
			t.Passed = t.Selected - t.Failed - t.Skipped
		}
		for _, m := range reMavenFail.FindAllStringSubmatch(out, -1) {
			if strings.Contains(m[1], ".") && !strings.HasSuffix(m[1], ":") {
				t.Failing = append(t.Failing, m[1])
			}
		}
		switch {
		case reMavenNone.MatchString(out):
			t.Selected = 0
		case t.Failed == 0 && reMavenCompile.MatchString(out):
			t.SetupErr = true
		}
	case reXCCmd.MatchString(c):
		t.Runner, t.Parsed = "xctest", true
		if m := reXCExecuted.FindAllStringSubmatch(out, -1); len(m) > 0 {
			l := m[len(m)-1] // "All tests" sums the suites
			t.Selected, t.Failed = atoi(l[1]), atoi(l[2])
			t.Passed = t.Selected - t.Failed
			seen := map[string]bool{}
			for _, f := range reXCFail.FindAllStringSubmatch(out, -1) {
				if !seen[f[1]] {
					seen[f[1]] = true
					t.Failing = append(t.Failing, f[1])
				}
			}
		} else if m := reSwiftRun.FindAllStringSubmatch(out, -1); len(m) > 0 {
			t.Selected = atoi(m[len(m)-1][1])
			for _, f := range reSwiftFailed.FindAllStringSubmatch(out, -1) {
				if !strings.HasPrefix(f[1], "run with") {
					t.Failing = append(t.Failing, f[1])
				}
			}
			t.Failed = len(t.Failing)
			t.Passed = t.Selected - t.Failed
		} else if reXCBuild.MatchString(out) {
			t.SetupErr = true
		}
	case reDotnetCmd.MatchString(c):
		t.Runner, t.Parsed = "dotnet", true
		var failed, passed, skipped, total int
		for _, m := range reDotnetSummary.FindAllStringSubmatch(out, -1) { // one line per test project
			failed += atoi(m[1])
			passed += atoi(m[2])
			skipped += atoi(m[3])
			total += atoi(m[4])
		}
		if total > 0 {
			t.Failed, t.Passed, t.Skipped, t.Selected = failed, passed, skipped, total
		}
		for _, m := range reDotnetFail.FindAllStringSubmatch(out, -1) {
			t.Failing = append(t.Failing, m[1])
		}
		switch {
		case reDotnetNone.MatchString(out) && total == 0:
			t.Selected = 0
		case total == 0 && reDotnetBuild.MatchString(out):
			t.SetupErr = true
		}
	default:
		return t, false
	}
	return t, true
}
