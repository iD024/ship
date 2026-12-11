package evidence

import "testing"

func TestParsersAndVerdicts(t *testing.T) {
	cases := []struct {
		name, cmd, out string
		exit           int
		verdict        string
		failed         int
	}{
		{"go pass -v", "go test -v ./...", "=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\nok  \tx/y\t0.01s\n", 0, Pass, 0},
		{"go pass no -v", "go test ./...", "ok  \tx/y\t0.01s\n", 0, Pass, 0},
		{"go fail", "go test ./...", "--- FAIL: TestPause (0.00s)\n    a_test.go:9: want 7 got 0\nFAIL\nFAIL\tx/y\t0.01s\nFAIL\n", 1, Fail, 1},
		{"go build fail", "go test ./...", "# x/y [x/y.test]\n./a_test.go:9:2: undefined: Pause\nFAIL\tx/y [build failed]\nFAIL\n", 1, Error, 0},
		{"go zero selected", "go test -run Nope ./...", "testing: warning: no tests to run\nPASS\nok  \tx/y\t0.01s [no tests to run]\n", 0, NoTests, 0},
		{"go no test files", "go test ./...", "?   \tx/y\t[no test files]\n", 0, NoTests, 0},
		{"pytest pass", "python -m pytest -q", "..\n2 passed in 0.01s\n", 0, Pass, 0},
		{"pytest pass banner", "pytest", "===== 3 passed, 1 skipped in 0.12s =====\n", 0, Pass, 0},
		{"pytest fail", "pytest", "FAILED t.py::test_a - assert 1 == 2\n===== 1 failed, 2 passed in 0.12s =====\n", 1, Fail, 1},
		{"pytest none", "pytest -k nope", "===== 3 deselected in 0.01s =====\n", 5, NoTests, 0},
		{"pytest collection error", "pytest", "===== 1 error in 0.10s =====\n", 2, Error, 0},
		{"jest fail", "npx jest", "Tests:       1 failed, 4 passed, 5 total\n", 1, Fail, 1},
		{"vitest pass", "npx vitest run", " Tests  3 passed (3)\n", 0, Pass, 0},
		{"flutter pass", "flutter test", "00:02 +12: All tests passed!\n", 0, Pass, 0},
		{"flutter fail", "flutter test", "00:02 +3 -1: Some tests failed.\n", 1, Fail, 1},
		{"flutter compile", "flutter test", "Failed to load \"/x/a_test.dart\": Compilation failed\n00:01 +0 -1: Some tests failed.\n", 1, Error, 1},
		{"cargo", "cargo test", "test result: FAILED. 3 passed; 1 failed; 0 ignored; 0 measured\n", 101, Fail, 1},
		{"test main failure", "go test ./...", "FAIL example.com/project 0.1s", 1, Error, 0},
		{"missing executable", "missing", "not found", 127, Error, 0},
		{"unknown pass", "make check", "all good\n", 0, Pass, 0},
		{"unknown fail", "make check", "boom\n", 2, Fail, 0},
	}
	for _, c := range cases {
		tc := ParseTests(c.cmd, c.out, c.exit)
		v := Classify("exited", c.exit, tc)
		if v != c.verdict || (tc.Parsed && tc.Failed != c.failed) {
			t.Errorf("%s: verdict=%s failed=%d tests=%+v; want %s/%d", c.name, v, tc.Failed, tc, c.verdict, c.failed)
		}
	}
}

func TestNoVerdictOutcomes(t *testing.T) {
	for _, o := range []string{"timeout", "idle_timeout", "canceled", "output_limit"} {
		if v := Classify(o, 137, Tests{}); v == Pass || v == Fail {
			t.Errorf("%s gave verdict %s", o, v)
		}
	}
}

func TestRedAndCurrency(t *testing.T) {
	r := Record{Source: "engine", Purpose: "red", Criterion: "AC1", Exit: 1, Verdict: Fail, Tests: Tests{Parsed: true, Selected: 1, Failed: 1}, Snapshot: "sn_a", Env: "en_a"}
	if !IsValidRed(r) {
		t.Fatal("failing test is a valid RED")
	}
	r.Tests.Failed = 0
	if IsValidRed(r) {
		t.Fatal("RED without failing tests must not count")
	}
	r.Verdict = Error
	if IsValidRed(r) {
		t.Fatal("setup error is not a RED")
	}
	p := Record{Source: "engine", Verdict: Pass, Snapshot: "sn_a", Env: "en_a"}
	if !IsCurrent(p, "sn_a", "en_a") || IsCurrent(p, "sn_b", "en_a") || IsCurrent(p, "sn_a", "en_b") {
		t.Fatal("currency must need both snapshot and environment")
	}
	p.Source = "observed"
	if IsCurrent(p, "sn_a", "en_a") {
		t.Fatal("observed results never count")
	}
}

func TestSignatureStableAcrossTimings(t *testing.T) {
	a := Signature(Fail, Tests{}, "error at 12ms\nboom 0x1f")
	b := Signature(Fail, Tests{}, "error at 99ms\nboom 0x2e")
	if a != b || a == "" {
		t.Fatal("signature should ignore timings and addresses")
	}
	if CommandKey("go  test ./...", ".") != CommandKey("go test ./...", ".") {
		t.Fatal("whitespace must not change command identity")
	}
}
