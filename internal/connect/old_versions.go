package connect

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// OldVersions is `ship clean --old-versions`: every connect leaves its pinned binary in
// home/bin, and nothing removed the earlier ones. A binary goes only when SHIP knows that
// nothing uses it; when that can't be told, nothing is removed.
type OldVersions struct {
	Home   string
	Link   string              // the ship command on PATH ("" = none)
	Gemini []string            // Antigravity's .gemini folders
	Items  map[string][]string // binary name → the open items that used it
	Dry    bool
}

// procDir is where running processes are listed; tests replace it.
var procDir = "/proc"

// keepNewest is how many binaries stay besides the current one, to go back to.
const keepNewest = 2

var pinnedName = regexp.MustCompile(`^ship-.+-[0-9a-f]{8}$`)

// PinnedFile is one binary a connect installed.
type PinnedFile struct {
	Name string
	Size int64
	Time time.Time
}

// PinnedFiles lists the store's pinned binaries, newest first.
func PinnedFiles(home string) ([]PinnedFile, error) {
	ents, err := os.ReadDir(filepath.Join(home, "bin"))
	if err != nil {
		return nil, err
	}
	var out []PinnedFile
	for _, en := range ents {
		if !pinnedName.MatchString(en.Name()) || !en.Type().IsRegular() {
			continue
		}
		fi, err := en.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, PinnedFile{en.Name(), fi.Size(), fi.ModTime()})
	}
	slices.SortStableFunc(out, func(a, b PinnedFile) int { return b.Time.Compare(a.Time) })
	return out, nil
}

// Clean removes the binaries nothing uses and reports what stays, with the reasons.
func (o OldVersions) Clean() (string, error) {
	if !o.Dry { // a connect or undo must not change what is in use meanwhile
		lock, err := fsx.LockFile(filepath.Join(o.Home, ".connect.lock"))
		if err != nil {
			return "", err
		}
		defer lock.Unlock()
	}
	files, why, err := o.inUse()
	if err != nil {
		return "", fmt.Errorf("%w; nothing was removed", err)
	}
	var kept, gone strings.Builder
	var removed int
	var freed int64
	for _, f := range files {
		if reasons := why[f.Name]; len(reasons) > 0 {
			fmt.Fprintf(&kept, "  %s (%s): %s\n", f.Name, megabytes(f.Size), strings.Join(reasons, "; "))
			continue
		}
		if !o.Dry {
			if err := os.Remove(filepath.Join(o.Home, "bin", f.Name)); err != nil {
				return "", fmt.Errorf("%w; %d binaries were removed before it", err, removed)
			}
		}
		removed++
		freed += f.Size
		fmt.Fprintf(&gone, "  %s (%s, installed %s)\n", f.Name, megabytes(f.Size), f.Time.Format("2006-01-02"))
	}
	out := fmt.Sprintf("SHIP binaries in %s: %d\nKept %d:\n%s", filepath.Join(o.Home, "bin"), len(files), len(files)-removed, kept.String())
	switch {
	case removed == 0:
		return out + "Nothing to remove.", nil
	case o.Dry:
		return out + fmt.Sprintf("Would remove %d (%s):\n%sDry run: nothing was removed.", removed, megabytes(freed), gone.String()), nil
	}
	return out + fmt.Sprintf("Removed %d (%s):\n%s", removed, megabytes(freed), strings.TrimSuffix(gone.String(), "\n")), nil
}

func megabytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// uses collects, per binary name, why it stays.
type uses struct {
	files []PinnedFile
	why   map[string][]string
}

func (u *uses) keep(name, reason string) {
	if !slices.Contains(u.why[name], reason) {
		u.why[name] = append(u.why[name], reason)
	}
}

// text keeps every binary that text names.
func (u *uses) text(text, reason string) {
	for _, f := range u.files {
		if strings.Contains(text, f.Name) {
			u.keep(f.Name, reason)
		}
	}
}

// file keeps every binary the file names. A missing file names none.
func (u *uses) file(path, reason string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	u.text(string(b), reason)
	return nil
}

// inUse lists the pinned binaries and why each one that stays does. Whatever it can't
// read is an error, because it could name a binary.
func (o OldVersions) inUse() ([]PinnedFile, map[string][]string, error) {
	claude, err := LoadClaude(o.Home)
	if err != nil {
		return nil, nil, err
	}
	man, ok, err := loadManifest(o.Home)
	switch {
	case err != nil:
		return nil, nil, err
	case !ok && claude == nil:
		return nil, nil, errors.New("SHIP isn't connected to Antigravity or Claude Code, so it can't tell which binary is the current one")
	case !ok:
		man = &Manifest{Pinned: claude.Pinned}
	case man.Undoing:
		return nil, nil, errors.New("an interrupted `ship connect antigravity --undo` has to be finished first")
	}
	files, err := PinnedFiles(o.Home)
	if err != nil {
		return nil, nil, err
	}
	current := filepath.Base(man.Pinned)
	if !slices.ContainsFunc(files, func(f PinnedFile) bool { return f.Name == current }) {
		return nil, nil, fmt.Errorf("the current binary %s is missing; run `ship connect` again first", man.Pinned)
	}
	u := &uses{files: files, why: map[string][]string{}}
	u.keep(current, "the current version")
	if claude != nil {
		u.text(claude.Pinned, "Claude Code runs it")
	}
	newest := 0
	for _, f := range files {
		if f.Name != current && newest < keepNewest {
			newest++
			u.keep(f.Name, fmt.Sprintf("one of the %d newest others", keepNewest))
		}
	}
	for _, step := range []func(*uses, *Manifest) error{o.command, o.workspaces, o.antigravity, o.undo, o.processes} {
		if err := step(u, man); err != nil {
			return nil, nil, err
		}
	}
	for _, f := range files {
		switch ids := o.Items[f.Name]; {
		case len(ids) == 1:
			u.keep(f.Name, "open item "+ids[0])
		case len(ids) > 1:
			u.keep(f.Name, fmt.Sprintf("%d open items (%s, …)", len(ids), ids[0]))
		}
	}
	return files, u.why, nil
}

func (o OldVersions) command(u *uses, _ *Manifest) error {
	if o.Link == "" {
		return nil
	}
	target, err := os.Readlink(o.Link)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil { // a copied file there names no binary in the store
		if fi, serr := os.Lstat(o.Link); serr == nil && fi.Mode()&os.ModeSymlink == 0 {
			return nil
		}
		return err
	}
	u.text(target, "the ship command "+o.Link+" points to it")
	return nil
}

func (o OldVersions) workspaces(u *uses, _ *Manifest) error {
	manifests, err := filepath.Glob(filepath.Join(o.Home, "workspaces", "*.json"))
	if err != nil {
		return err
	}
	for _, p := range manifests {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var w WorkspaceManifest
		if err := json.Unmarshal(b, &w); err != nil {
			return fmt.Errorf("workspace manifest %s: %w", p, err)
		}
		reason := "connected workspace " + w.Root
		if _, err := os.Stat(w.Root); errors.Is(err, os.ErrNotExist) {
			reason += " (its folder is gone)"
		}
		u.text(w.Binary, reason)
		roles, _ := filepath.Glob(filepath.Join(w.Root, ".agents", "agents", "*.md"))
		for _, f := range append(roles, filepath.Join(w.Root, ".agents", "hooks.json")) {
			if err := u.file(f, reason); err != nil {
				return err
			}
		}
	}
	return nil
}

func (o OldVersions) antigravity(u *uses, _ *Manifest) error {
	for _, base := range o.Gemini {
		for _, pattern := range []string{"config/*.json", "config/agents/*.md", "antigravity*/*.json"} {
			files, _ := filepath.Glob(filepath.Join(base, pattern))
			for _, f := range files {
				if err := u.file(f, "Antigravity's "+f); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// undo keeps what `ship connect antigravity --undo` would put back.
func (o OldVersions) undo(u *uses, man *Manifest) error {
	const reason = "`ship connect antigravity --undo` goes back to it"
	u.text(man.PreviousLink, reason)
	for _, b := range man.Backups {
		if _, err := os.Stat(b); err != nil {
			return err
		}
		if err := u.file(b, reason); err != nil {
			return err
		}
	}
	return nil
}

func (o OldVersions) processes(u *uses, _ *Manifest) error {
	ents, err := os.ReadDir(procDir)
	if err != nil {
		return fmt.Errorf("can't tell which binaries are running: %w", err)
	}
	pids := map[string][]int{}
	for _, en := range ents {
		pid, err := strconv.Atoi(en.Name())
		if err != nil {
			continue
		}
		// Another user's process hides its file but not its command line; one that ended
		// meanwhile has neither.
		exe, _ := os.Readlink(filepath.Join(procDir, en.Name(), "exe"))
		line, _ := os.ReadFile(filepath.Join(procDir, en.Name(), "cmdline"))
		for _, f := range u.files {
			if strings.Contains(exe, f.Name) || strings.Contains(string(line), f.Name) {
				pids[f.Name] = append(pids[f.Name], pid)
			}
		}
	}
	for name, p := range pids {
		reason := fmt.Sprintf("running (process %d)", slices.MinFunc(p, cmp.Compare[int]))
		if len(p) > 1 {
			reason = fmt.Sprintf("running (%d processes)", len(p))
		}
		u.keep(name, reason)
	}
	return nil
}
