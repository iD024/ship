package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/host"
)

// A store with four pinned binaries, the newest connected, and one item last worked on
// while the oldest was installed.
func versionStore(t *testing.T) (e *Engine, item string, bin func(string) string) {
	t.Helper()
	user := t.TempDir()
	t.Setenv("HOME", user)
	was := host.CurrentRoots
	host.CurrentRoots = func() host.Roots { return host.Roots{Home: user} }
	t.Cleanup(func() { host.CurrentRoots = was })

	home, repo := t.TempDir(), fixture(t)
	e = newEngine(t, home)
	item = start(t, e, repo, "debug", "routine")
	bin = func(v string) string { return filepath.Join(home, "bin", "ship-"+v+"-0000000"+v[2:3]) }
	write(t, home, "connect-manifest.json", `{"pinned":"`+bin("0.6.0")+`"}`)
	for i, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0", "0.6.0"} {
		write(t, home, "bin/"+filepath.Base(bin(v)), v)
		at := time.Now().Add(time.Duration(i-2) * time.Hour) // 0.3.0 is the newest that isn't in the future
		if err := os.Chtimes(bin(v), at.Add(-time.Minute), at.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	return e, item, bin
}

func have(p string) bool { _, err := os.Stat(p); return err == nil }

func TestCleanOldVersionsIsForThePerson(t *testing.T) {
	e, _, bin := versionStore(t)
	for _, actor := range []string{"lead", ActorBuilder, ActorReviewer} {
		e.Actor = actor
		for _, dry := range []bool{true, false} {
			if out, err := e.CleanOldVersions(dry); err == nil || !strings.Contains(err.Error(), "run by the user") {
				t.Fatalf("%s dry=%v: %q, %v", actor, dry, out, err)
			}
		}
	}
	if !have(bin("0.1.0")) {
		t.Fatal("an agent's call removed a binary")
	}
}

// The item's log names no version. The binary installed when it was last worked on is
// the one it used.
func TestCleanOldVersionsKeepsAnOpenItemsBinary(t *testing.T) {
	e, item, bin := versionStore(t)
	e.Actor = "user"
	out, err := e.CleanOldVersions(false)
	if err != nil {
		t.Fatal(err)
	}
	if !have(bin("0.3.0")) || have(bin("0.1.0")) || have(bin("0.2.0")) || !strings.Contains(out, "open item "+item) {
		t.Fatalf("0.3.0 is the open item's; the two before it can go:\n%s", out)
	}
}

// The server log says which binary answered for the process holding the item.
func TestCleanOldVersionsReadsTheServerLog(t *testing.T) {
	e, item, bin := versionStore(t)
	e.Actor = "user"
	line, _ := json.Marshal(serverLine{TS: time.Now().Add(-time.Hour), Role: "lead", Event: "initialize", PID: e.PID, Command: bin("0.1.0")})
	write(t, e.Home, serversFile, string(line)+"\n")
	out, err := e.CleanOldVersions(false)
	if err != nil {
		t.Fatal(err)
	}
	if !have(bin("0.1.0")) || have(bin("0.2.0")) || have(bin("0.3.0")) || !strings.Contains(out, "open item "+item) {
		t.Fatalf("0.1.0 served the open item:\n%s", out)
	}
}

// A server run from a build outside the store says nothing about the pinned ones.
func TestCleanOldVersionsIgnoresAnUnpinnedServer(t *testing.T) {
	e, _, bin := versionStore(t)
	e.Actor = "user"
	line, _ := json.Marshal(serverLine{TS: time.Now().Add(-time.Hour), Role: "lead", Event: "initialize", PID: e.PID, Command: "/elsewhere/ship"})
	write(t, e.Home, serversFile, string(line)+"\n")
	if out, err := e.CleanOldVersions(false); err != nil || !have(bin("0.3.0")) {
		t.Fatalf("0.3.0 was installed when the item last changed: %v\n%s", err, out)
	}
}

func TestCleanOldVersionsLetsFinishedItemsGo(t *testing.T) {
	e, item, bin := versionStore(t)
	e.Actor = "user"
	if _, err := e.Decide(ctx, item, "cancel", "", "not needed"); err != nil {
		t.Fatal(err)
	}
	if out, err := e.CleanOldVersions(false); err != nil || have(bin("0.3.0")) {
		t.Fatalf("a finished item keeps no binary: %v\n%s", err, out)
	}
}

// An item whose log can't be read counts as open.
func TestCleanOldVersionsTreatsADamagedItemAsOpen(t *testing.T) {
	e, item, bin := versionStore(t)
	e.Actor = "user"
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", item, "events.jsonl"))
	if len(m) != 1 {
		t.Fatal(m)
	}
	if err := os.WriteFile(m[0], []byte("{broken\n{broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := e.CleanOldVersions(false); err != nil || !have(bin("0.3.0")) {
		t.Fatalf("a damaged log must keep its binary: %v\n%s", err, out)
	}
}

// A dry run only looks: the store is the same afterwards, down to an item log that a
// normal read would repair.
func TestCleanOldVersionsDryRunLeavesTheStoreAlone(t *testing.T) {
	e, item, _ := versionStore(t)
	e.Actor = "user"
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", item, "events.jsonl"))
	if len(m) != 1 {
		t.Fatal(m)
	}
	f, err := os.OpenFile(m[0], os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"torn`)
	f.Close()
	tree := func() string {
		var b strings.Builder
		filepath.Walk(e.Home, func(p string, fi os.FileInfo, err error) error {
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(p + " " + fi.ModTime().String() + " " + fi.Mode().String() + "\n")
			return nil
		})
		return b.String()
	}
	before := tree()
	out, err := e.CleanOldVersions(true)
	if err != nil || !strings.Contains(out, "Dry run") {
		t.Fatalf("%v\n%s", err, out)
	}
	if after := tree(); after != before {
		t.Fatalf("the dry run changed the store:\n%s\nbefore:\n%s", after, before)
	}
}
