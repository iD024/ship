package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A crash that loses git objects ends in a repaired run or a clear refusal,
// never in VERIFIED or "your files already match".

// damage empties or deletes one loose object, as a power cut does to an unsynced one.
func damage(t *testing.T, repo, oid, how string) {
	t.Helper()
	if len(oid) < 40 {
		t.Fatalf("no object to damage: %q", oid)
	}
	p := filepath.Join(repo, ".git", "objects", oid[:2], oid[2:])
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if how == "empty" {
		if err := os.WriteFile(p, nil, 0o444); err != nil {
			t.Fatal(err)
		}
	}
}

// victims are the objects a crash can take from a finished two-part run.
var victims = map[string]string{
	"tip commit":    "ship/shop",
	"tip tree":      "ship/shop^{tree}",
	"middle commit": "ship/shop~1",
	"middle tree":   "ship/shop~1^{tree}",
	"middle blob":   "ship/shop:a.txt",
}

func eachVictim(t *testing.T, fn func(t *testing.T, f *conductFx, oid, how string)) {
	for name, rev := range victims {
		for _, how := range []string{"empty", "delete"} {
			t.Run(name+" "+how, func(t *testing.T) {
				t.Parallel()
				f := newConduct(t, parallelCharter, true, twoParts())
				conductedTwoParts(t, f)
				oid := gitOut(t, f.repo, "rev-parse", rev)
				damage(t, f.repo, oid, how)
				fn(t, f, oid, how)
			})
		}
	}
}

func TestM310LandingStopsOnUnreadableHistory(t *testing.T) {
	t.Parallel()
	eachVictim(t, func(t *testing.T, f *conductFx, _, _ string) {
		head := gitOut(t, f.repo, "rev-parse", "HEAD")
		for _, dry := range []bool{true, false} {
			res, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", dry)
			if err == nil || !strings.Contains(err.Error(), "ship/shop") || !strings.Contains(err.Error(), "can't be read") {
				t.Fatalf("dry=%v: want a refusal naming the branch, got %v %+v", dry, err, res)
			}
			if gitOut(t, f.repo, "rev-parse", "HEAD") != head {
				t.Fatal("HEAD moved to a history that can't be read")
			}
		}
	})
}

// ship_next repairs the branch from the recorded finish trees and the checkout, and the
// repaired branch lands.
func TestM310NextRebuildsLostCommits(t *testing.T) {
	t.Parallel()
	eachVictim(t, func(t *testing.T, f *conductFx, oid, _ string) {
		r := f.next(t, NextInput{})
		if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
			t.Fatalf("after the loss: %+v", r)
		}
		if !strings.Contains(r.Say+r.Report, "rebuilt") {
			t.Fatalf("the repair must be told: %+v", r)
		}
		sh(t, f.repo, "git rev-list --objects ship/shop | cut -d' ' -f1 | git cat-file --batch > /dev/null && git fsck --connectivity-only ship/shop")
		if n := gitOut(t, f.repo, "rev-list", "--count", "HEAD..ship/shop"); n != "2" {
			t.Fatalf("want one commit per part, got %s", n)
		}
		if got := gitOut(t, f.repo, "show", "ship/shop:a.txt") + gitOut(t, f.repo, "show", "ship/shop:b.txt"); got != "alphabeta" {
			t.Fatalf("content %q", got)
		}
		res, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false)
		if err != nil || res.Landed == "" {
			t.Fatalf("land after the repair: %v %+v", err, res)
		}
	})
}

// Nothing left to rebuild from: the content is gone from git and from the checkout.
func TestM310UnrepairableLossAsks(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	damage(t, f.repo, gitOut(t, f.repo, "rev-parse", "ship/shop:a.txt"), "empty")
	write(t, f.repo, "a.txt", "something else\n")
	r := f.next(t, NextInput{})
	if r.Action != "ask" || !strings.Contains(r.Ask, "a.txt") || !strings.Contains(r.Ask, "P1") {
		t.Fatalf("want a question naming the file and part: %+v", r)
	}
	for _, bad := range []string{"git gc", "git prune", "rm ", "delete"} {
		if strings.Contains(r.Ask+r.Next, bad) {
			t.Fatalf("must never suggest removing git objects: %s", r.Ask)
		}
	}
}

// The branch ref itself is lost or filled with NULs.
func TestM310NextRestoresALostBranch(t *testing.T) {
	t.Parallel()
	for name, body := range map[string][]byte{"gone": nil, "NULs": make([]byte, 41)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newConduct(t, parallelCharter, true, twoParts())
			conductedTwoParts(t, f)
			tip := gitOut(t, f.repo, "rev-parse", "ship/shop")
			p := filepath.Join(f.repo, ".git", "refs", "heads", "ship", "shop")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if body != nil {
				if err := os.WriteFile(p, body, 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", true); err == nil {
					t.Fatal("landing must stop on a damaged branch")
				}
			}
			if r := f.next(t, NextInput{}); r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
				t.Fatalf("%+v", r)
			}
			if got := gitOut(t, f.repo, "rev-parse", "ship/shop"); got != tip {
				t.Fatalf("branch at %s want %s", got, tip)
			}
		})
	}
}

// SHIP was killed right after a part's commit moved the branch and before that was recorded,
// and the crash took the commit too. The branch is still this run's own: no second branch.
func TestM310UnrecordedCommitLostKeepsTheBranch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, part, rev, cut string }{
		{"the first part's commit", "P1", "ship/shop", "effect_intent"},
		{"the first part's tree", "P1", "ship/shop^{tree}", "effect_intent"},
		{"a later part's commit", "P2", "ship/shop", "effect_intent"},
		{"a later part's tree", "P2", "ship/shop^{tree}", "effect_intent"},
		{"the first part's branch", "P1", "", "effect_intent"},
		// Killed one step later: git was done, the part's own record was not there yet.
		{"the first part's commit, git done", "P1", "ship/shop", "effect_done"},
		{"a later part's commit, git done", "P2", "ship/shop", "effect_done"},
		{"the first part's branch, git done", "P1", "", "effect_done"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newConduct(t, parallelCharter, true, twoParts())
			r := f.next(t, NextInput{})
			f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
			r = f.next(t, NextInput{})
			if c.part == "P1" {
				_, dir, err := f.e.findItem(partItem(t, f, "P2")) // it hadn't started yet
				if err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
			} else {
				f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
				f.next(t, NextInput{})
			}
			cutAfterEffect(t, f.e, partItem(t, f, c.part), c.cut, "branch_commit")
			if c.rev != "" {
				damage(t, f.repo, gitOut(t, f.repo, "rev-parse", c.rev), "empty")
			} else {
				write(t, f.repo, ".git/refs/heads/ship/shop", strings.Repeat("\x00", 41))
			}

			r = f.next(t, NextInput{})
			if c.part == "P1" {
				if r.Action != "invoke" {
					t.Fatalf("P2 should start: %+v", r)
				}
				f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
				r = f.next(t, NextInput{})
			}
			if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
				t.Fatalf("%+v", r)
			}
			if b := gitOut(t, f.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/ship/shop*"); b != "ship/shop" {
				t.Fatalf("the run's branches: %q", b)
			}
			if n := gitOut(t, f.repo, "rev-list", "--count", "HEAD..ship/shop"); n != "2" {
				t.Fatalf("want one commit per part, got %s", n)
			}
			if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false); err != nil {
				t.Fatal(err)
			}
			sh(t, f.repo, "git gc -q && git fsck --no-reflogs > /dev/null") // no damaged object is left in the way (a reflog may still name it)
		})
	}
}

// cutAfterEffect ends an item's log at the intent (or the done event) of its last op effect,
// as a kill during that effect (or right after it) leaves it.
func cutAfterEffect(t *testing.T, e *Engine, item, kind, op string) {
	t.Helper()
	_, dir, err := e.findItem(item)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "events.jsonl")
	data := read(t, dir, "events.jsonl")
	var keep []string
	for i, l := range strings.SplitAfter(data, "\n") {
		if strings.Contains(l, `"kind":"`+kind+`"`) && strings.Contains(l, `"op":"`+op+`"`) {
			keep = strings.SplitAfter(data, "\n")[:i+1]
		}
	}
	if keep == nil {
		t.Fatalf("%s has no %s effect", item, op)
	}
	if err := os.WriteFile(p, []byte(strings.Join(keep, "")), 0o600); err != nil {
		t.Fatal(err)
	}
}
