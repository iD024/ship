package evidence

import (
	"strings"
	"testing"
)

// 0.3.5 fix (third ship-bench run): `./gradlew :app:testDebugUnitTest` failed 3 JUnit
// tests and SHIP said "no test counts", so no RED could be recorded for a Kotlin project.
// Gradle, Maven, XCTest/swift test and dotnet test are parsed now, beside the runners
// that already were.
const gradleFail = `> Task :app:compileDebugUnitTestKotlin
> Task :app:testDebugUnitTest

StarterCatalogTest > scheduleForStarting rotates training days while preserving rest days FAILED
    java.lang.AssertionError at StarterCatalogTest.kt:25

StarterCatalogTest > default weekly schedule matches starter Push Pull Legs and Rest calendar FAILED
    java.lang.AssertionError at StarterCatalogTest.kt:12

StarterCatalogTest > all 12 starter exercises match spec names sets reps and rest seconds FAILED
    java.lang.IllegalStateException at StarterCatalogTest.kt:41

3 tests completed, 3 failed

> Task :app:testDebugUnitTest FAILED

FAILURE: Build failed with an exception.

* What went wrong:
Execution failed for task ':app:testDebugUnitTest'.
> There were failing tests. See the report at: file:///x/app/build/reports/tests/testDebugUnitTest/index.html

BUILD FAILED in 3m 59s
`

func TestM35MoreRunners(t *testing.T) {
	gt := `./gradlew :app:testDebugUnitTest --tests "com.gymwidget.domain.StarterCatalogTest"`
	cases := []struct {
		name, cmd, out           string
		exit                     int
		verdict, runner          string
		failed, passed, selected int
		failing                  string
	}{
		{"gradle fail", gt, gradleFail, 1, Fail, "gradle", 3, 0, 3, "StarterCatalogTest > scheduleForStarting rotates training days while preserving rest days,StarterCatalogTest > default weekly schedule matches starter Push Pull Legs and Rest calendar,StarterCatalogTest > all 12 starter exercises match spec names sets reps and rest seconds"},
		{"gradle some", "./gradlew test", "A > a PASSED\nA > b FAILED\n    x\n5 tests completed, 2 failed, 1 skipped\nBUILD FAILED in 2s\n", 1, Fail, "gradle", 2, 2, 5, "A > b"},
		{"gradle pass logged", gt, "> Task :app:testDebugUnitTest\n\nStarterCatalogTest > a PASSED\n\nStarterCatalogTest > b PASSED\n\nBUILD SUCCESSFUL in 4s\n", 0, Pass, "gradle", 0, 2, 2, ""},
		{"gradle pass quiet", "gradle test", "> Task :test\n\nBUILD SUCCESSFUL in 4s\n", 0, Pass, "gradle", 0, 0, -1, ""},
		{"gradle no match", gt, "> Task :app:testDebugUnitTest FAILED\n\nFAILURE: Build failed with an exception.\n\n* What went wrong:\nExecution failed for task ':app:testDebugUnitTest'.\n> No tests found for given includes: [com.x.Nope](--tests filter)\n", 1, NoTests, "gradle", 0, 0, 0, ""},
		{"gradle compile", gt, "> Task :app:compileDebugUnitTestKotlin FAILED\ne: file:///x/StarterCatalogTest.kt:12:5 Unresolved reference: StarterCatalog\n\nFAILURE: Build failed with an exception.\n", 1, Error, "gradle", 0, 0, -1, ""},
		{"maven pass", "./mvnw test", "[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 0, Time elapsed: 0.05 s - in CalcTest\n[INFO] Results:\n[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 0\n[INFO] BUILD SUCCESS\n", 0, Pass, "maven", 0, 3, 3, ""},
		{"maven fail", "mvn -q test", "[ERROR] Tests run: 4, Failures: 1, Errors: 1, Skipped: 1, Time elapsed: 0.1 s <<< FAILURE! - in CalcTest\n[ERROR] Results:\n[ERROR] Failures: \n[ERROR]   CalcTest.add:12 expected: <5> but was: <-1>\n[ERROR] Errors: \n[ERROR]   CalcTest.div:20 » Arithmetic / by zero\n[ERROR] Tests run: 4, Failures: 1, Errors: 1, Skipped: 1\n[INFO] BUILD FAILURE\n", 1, Fail, "maven", 2, 1, 4, "CalcTest.add,CalcTest.div"},
		{"maven compile", "mvn test", "[ERROR] COMPILATION ERROR : \n[ERROR] /x/CalcTest.java:[3,8] cannot find symbol\n[INFO] BUILD FAILURE\n", 1, Error, "maven", 0, 0, -1, ""},
		{"maven none", "mvn test -Dtest=Nope", "[ERROR] Failed to execute goal ... No tests matching pattern \"Nope\" were executed!\n", 1, NoTests, "maven", 0, 0, 0, ""},
		{"xctest fail", "xcodebuild test -scheme Gym -destination 'platform=iOS Simulator,name=iPhone 16'", "Test Case '-[GymTests.CatalogTests testSchedule]' started.\n/x/CatalogTests.swift:9: error: -[GymTests.CatalogTests testSchedule] : XCTAssertEqual failed\nTest Case '-[GymTests.CatalogTests testSchedule]' failed (0.002 seconds).\nTest Suite 'All tests' failed at 2026-12-18 10:00:00.000.\n\t Executed 5 tests, with 1 failure (0 unexpected) in 0.010 (0.012) seconds\n** TEST FAILED **\n", 65, Fail, "xctest", 1, 4, 5, "GymTests.CatalogTests testSchedule"},
		{"swift test pass", "swift test", "Test Suite 'All tests' passed at 2026-12-18.\n\t Executed 3 tests, with 0 failures (0 unexpected) in 0.003 (0.004) seconds\n", 0, Pass, "xctest", 0, 3, 3, ""},
		{"xcode build fail", "xcodebuild test -scheme Gym", "/x/Catalog.swift:3:5: error: cannot find 'Foo' in scope\n** TEST BUILD FAILED **\n", 65, Error, "xctest", 0, 0, -1, ""},
		{"swift testing fail", "swift test", "✘ Test \"schedule\" failed after 0.001 seconds with 1 issue.\n✘ Test run with 3 tests failed after 0.002 seconds with 1 issue.\n", 1, Fail, "xctest", 1, 2, 3, "\"schedule\""},
		{"dotnet fail", "dotnet test", "  Failed Gym.Tests.CatalogTests.Schedule [12 ms]\nFailed!  - Failed:     1, Passed:     2, Skipped:     0, Total:     3, Duration: 30 ms\n", 1, Fail, "dotnet", 1, 2, 3, "Gym.Tests.CatalogTests.Schedule"},
		{"dotnet pass", "dotnet test", "Passed!  - Failed:     0, Passed:     3, Skipped:     0, Total:     3, Duration: 30 ms\n", 0, Pass, "dotnet", 0, 3, 3, ""},
		{"dotnet build", "dotnet test", "/x/A.cs(3,5): error CS0246: The type or namespace name 'Foo' could not be found\nBuild FAILED.\n", 1, Error, "dotnet", 0, 0, -1, ""},
		// The runners parsed before stay as they were.
		{"jest", "npx jest", "  ● cart › adds an item\nTests:       1 failed, 4 passed, 5 total\n", 1, Fail, "jest", 1, 4, 5, "cart › adds an item"},
		{"vitest", "npx vitest run", " Tests  1 failed | 2 passed (3)\n", 1, Fail, "vitest", 1, 2, 3, ""},
		{"go", "go test -v ./...", "--- FAIL: TestA (0.00s)\n--- PASS: TestB (0.00s)\nFAIL\nFAIL\tx\t0.01s\n", 1, Fail, "go", 1, 1, 2, "TestA"},
		{"cargo", "cargo test", "test result: FAILED. 3 passed; 1 failed; 0 ignored; 0 measured\n", 101, Fail, "cargo", 1, 3, 4, ""},
		{"pytest", "pytest", "FAILED t.py::test_a - assert 1 == 2\n===== 1 failed, 2 passed in 0.12s =====\n", 1, Fail, "pytest", 1, 2, 3, "t.py::test_a"},
	}
	for _, c := range cases {
		tc := ParseTests(c.cmd, c.out, c.exit)
		v := Classify("exited", c.exit, tc)
		if v != c.verdict || tc.Runner != c.runner || tc.Failed != c.failed || tc.Passed != c.passed || tc.Selected != c.selected || strings.Join(tc.Failing, ",") != c.failing {
			t.Errorf("%s: verdict=%s %+v\nwant %s runner=%s failed=%d passed=%d selected=%d failing=%q", c.name, v, tc, c.verdict, c.runner, c.failed, c.passed, c.selected, c.failing)
		}
	}
	if r := ParseTests(gt, gradleFail, 1); !IsValidRed(Record{Source: "engine", Purpose: "red", Criterion: "AC1", Exit: 1, Verdict: Classify("exited", 1, r), Tests: r}) {
		t.Fatalf("the ship-bench run is a valid RED now: %+v", r)
	}
}
