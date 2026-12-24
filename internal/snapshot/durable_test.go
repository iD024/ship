package snapshot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 0.3.10 fix 1: a snapshot's objects reach the disk before SHIP relies on them.
func TestM310SnapshotFlushesItsObjects(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE2_EVENT", log)
	if _, err := Compute(context.Background(), repo, nil, nil, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if n := strings.Count(string(b), `"category":"fsync","name":"hardware-flush"`); n < 2 { // the blob, then the tree
		t.Fatalf("want a flush for the added file and for the tree, got %d", n)
	}
}
