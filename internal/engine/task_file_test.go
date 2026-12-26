package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
)

func TestM37NamedFilesResolvesTraceForms(t *testing.T) {
	t.Parallel()
	files := []string{"lib/features/timer/data/repo.dart", "lib/main.dart", "test/core/app_test.dart", "README.md"}
	tail := "#0 Repo.load (package:iron_log/features/timer/data/repo.dart:35:20)\n" +
		"/root/x/test/core/app_test.dart:12: failed\nsee lib/main.dart:3 and main.dart and docs/nowhere.md"
	got := strings.Join(namedFiles(tail, "/root/x", files), ",")
	if got != "lib/features/timer/data/repo.dart,test/core/app_test.dart,lib/main.dart" {
		t.Fatalf("named: %s", got)
	}
}

func TestM35BriefSizes(t *testing.T) {
	t.Parallel()
	if n := len(assets.Brief); n != 1468 {
		t.Errorf("builder brief is %d bytes, want 1468", n)
	}
	if n := len(assets.UIBrief); n == 0 || n > 1500 {
		t.Errorf("UI brief is %d bytes, want 1..1500", n)
	}
	if !strings.HasPrefix(string(assets.UIBrief), "UI brief") {
		t.Errorf("UI brief title: %.40q", assets.UIBrief)
	}
}

func TestM35IsUIPath(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p     string
		globs []string
		want  bool
	}{
		{"web/app.css", nil, true},
		{"src/App.tsx", nil, true},
		{"lib/screens/home.dart", nil, true},
		{"lib/widgets/card.dart", nil, true},
		{"lib/ui/theme.dart", nil, true},
		{"lib/models/user.dart", nil, false},
		{"lib/build_utils.dart", nil, false},
		{"lib/services/guide_service.dart", nil, false},
		{"lib/home_page.dart", nil, true},
		{"test/screen_test.dart", nil, false},
		{"main.go", nil, false},
		{"views/a.tpl", []string{"views/**"}, true},
		{"views/a.tpl", nil, false},
	}
	for _, c := range cases {
		if got := isUIPath(c.p, c.globs); got != c.want {
			t.Errorf("isUIPath(%q,%v)=%v want %v", c.p, c.globs, got, c.want)
		}
	}
}

func TestM35CheckWithNoTestsNote(t *testing.T) {
	t.Parallel()
	if got := noTestsNote("check", 0); got != "Check passed (no tests in this command)." {
		t.Errorf("got %q", got)
	}
	for _, c := range []struct {
		purpose string
		exit    int
	}{{"check", 5}, {"red", 0}, {"green", 0}, {"explore", 0}} {
		if got := noTestsNote(c.purpose, c.exit); !strings.Contains(got, "proves nothing") {
			t.Errorf("%s/%d: %q", c.purpose, c.exit, got)
		}
	}
}
