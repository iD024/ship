package diagnose

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Every source file a finding points at exists: a rename must take the rules along.
func TestFindingsNameFilesThatExist(t *testing.T) {
	rules, _ := filepath.Glob("*.go")
	ref := regexp.MustCompile(`internal/[a-z]+/[a-z0-9_]+\.go`)
	n := 0
	for _, f := range rules {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range ref.FindAllString(string(b), -1) {
			n++
			if _, err := os.Stat(filepath.Join("..", "..", r)); err != nil {
				t.Errorf("%s names %s, which doesn't exist", f, r)
			}
		}
	}
	if n < 15 {
		t.Fatalf("only %d references found: is the pattern still right?", n)
	}
}
