package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M3 Day 5: doctor reports a missing or differently pinned Builder role, and crew
// leftovers of items that aren't open, with the clean command; an open item's crew
// is not a leftover.
func TestDoctorCrewChecks(t *testing.T) {
	t.Parallel()
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	open := start(t, e, repo, "build", "standard")
	write(t, repo, ".agents/agents/ship-reviewer.md", "command: \"/x/bin/ship-0.3.0-83705af4\"\n")
	var b strings.Builder
	e.doctor3(&b, repo)
	if !strings.Contains(b.String(), "no ship-builder role, so the Lead builds everything itself here") {
		t.Errorf("missing builder:\n%s", b.String())
	}
	write(t, repo, ".agents/agents/ship-builder.md", "command: \"/x/bin/ship-0.2.9-83705af4\"\n")
	b.Reset()
	e.doctor3(&b, repo)
	if !strings.Contains(b.String(), "ship-builder runs SHIP 0.2.9 but ship-reviewer runs 0.3.0") {
		t.Errorf("pin mismatch:\n%s", b.String())
	}
	write(t, repo, ".agents/agents/ship-builder.md", "command: \"/x/bin/ship-0.3.0-83705af4\"\n")

	gone := "it_01J00000000000000GONE"
	os.MkdirAll(filepath.Join(repo, ".ship", "wt", gone, "t1"), 0o755)
	os.MkdirAll(filepath.Join(repo, ".ship", "wt", open, "t1"), 0o755)
	sh2(t, repo, "git branch ship/"+gone+"/t1 && git branch ship/"+gone+"/integration && git branch ship/"+open+"/t1 && git branch ship/notes")
	b.Reset()
	e.doctor3(&b, repo)
	out := b.String()
	if !strings.Contains(out, "crew leftovers of items that aren't open: 1 worktree folder(s), 2 branch(es)") || !strings.Contains(out, "ship clean "+gone) {
		t.Errorf("leftovers:\n%s", out)
	}
	if strings.Contains(out, "ship clean "+open) || strings.Contains(out, "builder role") {
		t.Errorf("open item flagged, or a matching role warned:\n%s", out)
	}
}
