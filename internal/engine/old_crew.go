package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/worktree"
)

// Up to 0.3.12 a crew built an item: several Builders at once, each in a git worktree, whose
// work SHIP merged. No crew is started any more. What is here takes over an item that such a
// version left part-way: every file its Builders wrote goes into the checkout, or under a ref
// where the checkout has another version by now. Then the item goes on like any other.

// Crew is what an item's log says about its crew, nil when it never had one.
type Crew struct {
	Base     string // the commit the waves since the last fresh start build on
	Waves    []*crewWave
	Attempts []*crewAttempt
	Applied  bool   // that version put the merged waves in the checkout
	Solo     string // why that version left the rest to the Lead, if it did
	Over     bool   // SHIP took the crew's work over
	Taken    []crewWork
}

type crewWave struct {
	N     int      `json:"wave"`
	Base  string   `json:"base"`
	Tasks []string `json:"tasks"`
	Fresh bool     `json:"fresh"` // it started from the checkout, where the earlier waves were

	Merged []string `json:"-"` // the tasks, once they were merged into Commit
	Commit string   `json:"-"`
}

type crewAttempt struct {
	Packet   string `json:"packet"`
	Task     string `json:"task"`
	Wave     int    `json:"wave"` // 0: the Lead built it in the checkout
	From     string `json:"from"`
	Worktree string `json:"worktree"`
	Reason   string `json:"reason"`

	Commit string `json:"-"` // what it reported, or what that version saved of it
	Placed bool   `json:"-"` // that version put its files in the checkout
}

// crewWork is one piece of the crew's work, in the event crew_taken.
type crewWork struct {
	Tasks  []string `json:"tasks"`
	Merged bool     `json:"merged,omitempty"` // finished and merged, not only started
	Files  []string `json:"files"`
	Kept   string   `json:"kept,omitempty"` // the ref with the files, when they aren't in the checkout
	Why    string   `json:"why,omitempty"`

	from, commit string
}

func (w crewWork) line() string {
	if w.Kept != "" {
		return fmt.Sprintf("%s's files are kept in %s: %s (%s). See one with `git show %s:PATH`.", joinAnd(w.Tasks), w.Kept, listFiles(w.Files, 12), w.Why, w.Kept)
	}
	return fmt.Sprintf("%s's files so far are in your checkout: %s.", joinAnd(w.Tasks), listFiles(w.Files, 12))
}

// ---------- the log ----------

// crew is the item's crew, made when its first event is folded.
func (s *State) crew() *Crew {
	if s.Crew == nil {
		s.Crew = &Crew{}
	}
	return s.Crew
}

func (c *Crew) attempt(packet string) *crewAttempt {
	if i := slices.IndexFunc(c.Attempts, func(a *crewAttempt) bool { return a.Packet == packet }); i >= 0 {
		return c.Attempts[i]
	}
	return &crewAttempt{}
}

func foldWaveStarted(s *State, e record.Event) {
	c := s.crew()
	w, _ := decoded[crewWave](e)
	if len(c.Waves) == 0 || w.Fresh {
		c.Base, c.Applied = w.Base, false
	}
	c.Waves = append(c.Waves, &w)
}

func foldWaveIntegrated(s *State, e record.Event) {
	p, _ := decoded[struct {
		Wave   int      `json:"wave"`
		Commit string   `json:"commit"`
		Merged []string `json:"merged"`
	}](e)
	for _, w := range s.crew().Waves {
		if w.N == p.Wave {
			w.Merged, w.Commit = p.Merged, p.Commit
		}
	}
}

func foldTaskPacket(s *State, e record.Event) {
	a, _ := decoded[crewAttempt](e)
	s.crew().Attempts = append(s.crew().Attempts, &a)
}

// foldTaskWork reads task_reported and work_saved.
func foldTaskWork(s *State, e record.Event) {
	p, _ := decoded[struct {
		Packet string `json:"packet"`
		Commit string `json:"commit"`
		Done   bool   `json:"done"`
	}](e)
	a := s.crew().attempt(p.Packet)
	if a.Placed = p.Done; p.Commit != "" {
		a.Commit = p.Commit
	}
}

// foldTaskRun keeps a Builder's RED: it is the criterion's, whichever worktree it ran in.
// Its GREEN never proves the checkout.
func foldTaskRun(s *State, e record.Event) {
	p, _ := decoded[struct {
		Evidence evidence.Record `json:"evidence"`
	}](e)
	if p.Evidence.Derived != "" || evidence.IsValidRed(p.Evidence) {
		s.addRun(p.Evidence, e.Seq)
	}
}

func foldCrewSolo(s *State, e record.Event) {
	p, _ := decoded[struct {
		Reason string `json:"reason"`
	}](e)
	s.crew().Solo = p.Reason
}

func foldCrewTaken(s *State, e record.Event) {
	p, _ := decoded[struct {
		Works []crewWork `json:"works"`
	}](e)
	c := s.crew()
	c.Over, c.Taken = true, p.Works
}

// ---------- taking it over ----------

// crewOut says how the crew's work gets into the checkout, or "" when none is missing there.
func (s *State) crewOut() string {
	c := s.Crew
	switch {
	case c == nil || len(c.Waves) == 0 || c.Over || c.Applied || c.Solo != "":
		return ""
	case s.SpecRole == "part":
		return "The Builders' work isn't in your checkout yet: call ship_next(project), which puts it there."
	}
	return fmt.Sprintf("The Builders' work isn't in your checkout yet: call ship_start(project=%s, item=%s), which puts it there; then build what is left yourself.", s.Root, s.Item)
}

// takeCrew takes the crew's work over, once, and says where the files went. What it does to
// the checkout is the same when an interruption makes it start again.
func (h *handle) takeCrew(ctx context.Context) (string, error) {
	c := h.st.Crew
	if c == nil || len(c.Waves) == 0 || c.Over {
		return "", nil
	}
	works, err := h.crewWorks(ctx)
	if err != nil {
		return "", err
	}
	var said []string
	for i := range works {
		if err := h.placeWork(ctx, &works[i]); err != nil {
			return "", err
		}
		said = append(said, works[i].line())
	}
	if err := h.append("crew_taken", "", map[string]any{"works": works}); err != nil {
		return "", err
	}
	_, err = h.e.removeCrew(ctx, h.pid, h.st.Root, h.st.Item)
	return strings.Join(said, "\n"), err
}

// notApplied are the merged waves that didn't reach the checkout: their tasks, and the
// commit that holds them all.
func (c *Crew) notApplied() (tasks []string, commit string) {
	commit = c.Base
	for _, w := range c.Waves {
		if w.Fresh {
			tasks, commit = nil, w.Base
		}
		if tasks = append(tasks, w.Merged...); w.Commit != "" {
			commit = w.Commit
		}
	}
	if c.Applied {
		tasks = nil
	}
	return tasks, commit
}

func (c *Crew) merged(task string) bool {
	return slices.ContainsFunc(c.Waves, func(w *crewWave) bool { return slices.Contains(w.Merged, task) })
}

// inCheckout reports whether a Builder finished the task and its work is in the checkout.
func (c *Crew) inCheckout(task string) bool {
	if c == nil || !c.merged(task) {
		return false
	}
	out, _ := c.notApplied()
	return !slices.Contains(out, task) || slices.ContainsFunc(c.Taken, func(w crewWork) bool {
		return w.Merged && w.Kept == "" && slices.Contains(w.Tasks, task)
	})
}

// crewWorks is what the checkout may lack: the merged waves, then each task's newest work
// that was never merged, reported or not.
func (h *handle) crewWorks(ctx context.Context) ([]crewWork, error) {
	c := h.st.Crew
	works := []crewWork{}
	add := func(w crewWork) (bool, error) {
		var err error
		w.Files, err = h.repo().ChangedPaths(ctx, w.from, w.commit)
		if len(w.Files) > 0 {
			works = append(works, w)
		}
		return len(w.Files) > 0, err
	}
	tasks, head := c.notApplied()
	if len(tasks) > 0 {
		if _, err := add(crewWork{Tasks: tasks, Merged: true, from: c.Base, commit: head}); err != nil {
			return nil, err
		}
	}
	for _, t := range h.st.Tasks {
		newest := true
		for _, a := range slices.Backward(c.Attempts) {
			if a.Task != t.ID || a.Wave == 0 {
				continue
			}
			if a.Placed || c.merged(t.ID) && a.Reason != "finish_fix" {
				break
			}
			from, commit := head, a.Commit
			if a.Reason == "finish_fix" {
				from = a.From
			}
			if commit == "" && newest { // an older attempt's worktree is the newest one's now
				var err error
				if commit, err = h.commitWorktree(ctx, a); err != nil {
					return nil, fmt.Errorf("%s's files in %s can't be read: %w", a.Task, a.Worktree, err)
				}
			}
			newest = false
			if commit == "" {
				continue
			}
			if found, err := add(crewWork{Tasks: []string{t.ID}, from: from, commit: commit}); err != nil {
				return nil, err
			} else if found {
				break
			}
		}
	}
	return works, nil
}

// commitWorktree is a commit of what attempt a's worktree holds, or "" when it is gone.
func (h *handle) commitWorktree(ctx context.Context, a *crewAttempt) (string, error) {
	r, tmp := h.repo(), h.e.tmpDir()
	if ok, err := r.WorktreeExists(ctx, a.Worktree); err != nil || !ok {
		return "", err
	}
	if err := fsx.MkdirPrivate(tmp); err != nil {
		return "", err
	}
	snap, err := snapshot.Compute(ctx, a.Worktree, h.charter.ExtraInputs, slices.Concat(h.charter.Scratch, h.shared()), tmp)
	if err != nil {
		return "", err
	}
	tree, err := r.WithoutShared(ctx, snap.Tree, a.From, h.shared())
	if err != nil {
		return "", err
	}
	return r.Base(ctx, tree, a.From, fmt.Sprintf("SHIP: %s's unreported files (%s)", a.Task, a.Packet))
}

// placeWork puts w's files in the checkout. Where the checkout has a version of its own, all
// of them stay out, under a ref.
func (h *handle) placeWork(ctx context.Context, w *crewWork) error {
	r := h.repo()
	snap, err := h.snapshot(ctx)
	if err != nil {
		return err
	}
	differ, err := r.ChangedPaths(ctx, snap.Tree, w.commit)
	if err != nil {
		return err
	}
	here, err := r.ChangedPaths(ctx, w.from, snap.Tree)
	if err != nil {
		return err
	}
	var put, own []string
	for _, f := range w.Files {
		if slices.Contains(differ, f) {
			put = append(put, f)
			if slices.Contains(here, f) {
				own = append(own, f)
			}
		}
	}
	if len(own) > 0 {
		return h.keepWork(ctx, w, "your checkout has its own version of "+listFiles(own, 6))
	}
	return r.PutBack(ctx, h.st.Root, w.commit, put)
}

func (h *handle) keepWork(ctx context.Context, w *crewWork, why string) error {
	w.Kept, w.Why = "refs/ship/saved/"+h.st.Item+"/"+strings.Join(w.Tasks, "-"), why
	return h.repo().SetRef(ctx, w.Kept, w.commit)
}

// startedNote is what the one who builds the task now reads about a Builder's work on it.
func (h *handle) startedNote(task string) string {
	if h.st.Crew == nil {
		return ""
	}
	for _, w := range h.st.Crew.Taken {
		switch {
		case !slices.Contains(w.Tasks, task):
		case w.Kept != "":
			return fmt.Sprintf("A Builder worked on this task. Its version of %s is in %s (`git show %s:PATH`).", listFiles(w.Files, 12), w.Kept, w.Kept)
		case !w.Merged:
			return "A Builder started this task. Its files are already in the checkout: " + listFiles(w.Files, 12) + ". Read them, then finish the task."
		}
	}
	return ""
}

// removeCrew removes the item's worktrees and branches. Only work that is saved goes.
func (e *Engine) removeCrew(ctx context.Context, pid, root, item string) (acts []string, err error) {
	r := worktree.Repo{Root: root}
	for _, dir := range []string{e.wtDir(pid, item), filepath.Join(root, ".ship", "wt", item)} { // the second is 0.3.8's
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			p := filepath.Join(dir, en.Name())
			if ok, err := r.WorktreeExists(ctx, p); err != nil {
				return acts, err
			} else if !ok {
				continue // git doesn't know the folder, so its files were never read
			}
			if err := r.Remove(ctx, p); err != nil {
				return acts, err
			}
			acts = append(acts, "removed worktree "+p)
		}
	}
	e.pruneWtDirs(pid, root, item)
	bs, err := r.Branches(ctx, "ship/"+item+"/")
	for _, b := range bs {
		if err := r.DeleteBranch(ctx, b); err != nil {
			return acts, err
		}
		acts = append(acts, "deleted branch "+b)
	}
	return acts, err
}

// Clean removes what an item left in the repository at root: worktrees, its ship/<item>/
// branches and its base ref.
func (e *Engine) Clean(ctx context.Context, root, item string) (string, error) {
	if e.Actor != "user" {
		return "", errors.New("ship clean is run by the user")
	}
	item = strings.TrimSpace(item)
	if !strings.HasPrefix(item, "it_") || strings.ContainsAny(item, "/\\ .") {
		return "", errors.New("usage: ship clean ITEM (an it_… id)")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var acts []string
	h, herr := e.open(item, false, false)
	if herr == nil {
		root = h.st.Root
		if h.st.Crew != nil && !h.st.Crew.Over {
			if !Terminal(h.st.Status) && h.st.crewOut() != "" {
				return "", fmt.Errorf("the work of %s's Builders isn't in the checkout yet: /ship continue puts it there, or cancel the item first (`ship decide %s cancel`)", item, item)
			}
			works, err := h.crewWorks(ctx)
			if err != nil {
				return "", err
			}
			for i := range works {
				if err := h.keepWork(ctx, &works[i], "the item is "+h.st.Status); err != nil {
					return "", err
				}
				acts = append(acts, works[i].line())
			}
		}
	}
	if root == "" {
		return "", errors.New("give the repository with --project")
	}
	pid, err := projectIDAt(root)
	if err != nil {
		return "", err
	}
	removed, err := e.removeCrew(ctx, pid, root, item)
	acts = append(acts, removed...)
	if err != nil {
		return strings.Join(acts, "\n"), err
	}
	r, base := worktree.Repo{Root: root}, "refs/ship/"+item+"/base"
	if c, _ := r.RefCommit(ctx, base); c != "" {
		if err := r.DeleteRef(ctx, base); err != nil {
			return strings.Join(acts, "\n"), err
		}
		acts = append(acts, "deleted "+base)
	}
	if herr != nil || Terminal(h.st.Status) {
		dropTrees(ctx, root, item) // an open item keeps its base
	}
	if len(acts) == 0 {
		return "Nothing to clean for " + item + " in " + root + ".", nil
	}
	return strings.Join(acts, "\n"), nil
}
