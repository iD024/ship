package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/secrets"
)

// The files an intake was recorded from (docs/ship/<name>.json, and a design draft
// docs/ship/<name>.md) are the Lead's scratch paper. SHIP keeps a copy of each and removes it after the yes, when it was made in
// this run and is still what SHIP recorded. Any doubt leaves the file where it is.

// IntakeFile is the event intake_file: a file an intake was recorded from. SHA names the copy
// in the project's blobs.
type IntakeFile struct {
	Path    string `json:"path"`
	SHA     string `json:"sha"`
	Removed bool   `json:"-"`
}

// designDraft is the Markdown file an intake's design is given as, by file= or as its text,
// or "".
func (h *handle) designDraft(in RecordInput) string {
	if h.st.SpecRole != "intake" || in.Kind != "design" {
		return ""
	}
	path := strings.TrimSpace(in.Text)
	if path == "" {
		path = in.File
	}
	if strings.ContainsAny(path, "\n\r") || !strings.EqualFold(filepath.Ext(path), ".md") {
		return ""
	}
	if _, err := os.Stat(filepath.Join(h.st.Root, path)); err != nil && in.File == "" && strings.Contains(path, " ") {
		return "" // a sentence
	}
	return path
}

// designDraftPath is where the Lead writes the design; recording the plan records it too.
const (
	designDraftPath = "docs/ship/design.md"
	designCall      = "write it to " + designDraftPath + " with write_file (Markdown, up to 24 KiB: stack, architecture, data model, decisions with the user's answers, non-goals; its ## headings are the names tasks cite in design), then ship_record(kind=design, file=\"" + designDraftPath + "\")"
)

// planDesign records the design draft that lies beside the plan file, if it says something new.
func (h *handle) planDesign() (string, error) {
	data, err := readRecordFile(h.st.Root, designDraftPath)
	text := strings.TrimSpace(string(data))
	if err != nil || text == "" || h.st.SpecDesign != nil && h.st.SpecDesign.Text == text {
		return "", nil
	}
	said, err := h.e.recordSpecDesign(h, text)
	if err != nil {
		return "", err
	}
	return said + "\n", h.keepIntakeFile(designDraftPath)
}

// isDraftPath: docs/ship/<name>.md, one level deep, but not the names SHIP writes the design
// and the plan to.
func (h *handle) isDraftPath(path string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	design, plan := specFilePaths(h.st.Spec)
	return filepath.ToSlash(filepath.Dir(path)) == "docs/ship" && strings.HasSuffix(path, ".md") && path != design && path != plan && path != h.st.Spec
}

// keepIntakeFile copies the file a record call just read into SHIP's records.
func (h *handle) keepIntakeFile(path string) error {
	rel, err := filepath.Rel(canonical(h.st.Root), canonical(filepath.Join(h.st.Root, path)))
	if h.st.SpecRole != "intake" || err != nil || !intakeWritablePath(h.st.Root, path) && !h.isDraftPath(rel) {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(h.st.Root, rel))
	if err != nil || secrets.Redact(string(data)) != string(data) {
		return nil // SHIP's records don't hold it, so it stays
	}
	f := IntakeFile{Path: filepath.ToSlash(rel), SHA: shaHex(data)}
	if slices.Contains(h.st.IntakeFiles, f) {
		return nil
	}
	dir := filepath.Join(h.e.projectDir(h.pid), "blobs")
	if err := fsx.MkdirPrivate(dir); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(filepath.Join(dir, f.SHA), data, 0o600); err != nil {
		return err
	}
	return h.append("intake_file", "", f)
}

// dropIntakeFiles removes them once the plan is finished. It runs before git init, while the
// snapshot the intake started from can still be read, and can be repeated.
func (h *handle) dropIntakeFiles(ctx context.Context) error {
	st := h.st
	if st.SpecRole != "intake" || st.Status != StAnswered || st.StartTree == "" {
		return nil
	}
	var gone []string
	for _, f := range st.IntakeFiles {
		if f.Removed {
			continue
		}
		full := filepath.Join(st.Root, filepath.FromSlash(f.Path))
		fi, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || !h.madeInIntake(ctx, f.Path) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || shaHex(data) != f.SHA {
			continue
		}
		if kept, err := os.ReadFile(filepath.Join(h.e.projectDir(h.pid), "blobs", f.SHA)); err != nil || shaHex(kept) != f.SHA {
			continue
		}
		if os.Remove(full) == nil {
			gone = append(gone, f.Path)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	slices.Sort(gone)
	return h.append("intake_files_removed", "", map[string][]string{"files": gone})
}

// madeInIntake: the file was not there when the intake started. A file git ignores or tracks
// is never taken for one: the snapshot can't tell, or it is the project's.
func (h *handle) madeInIntake(ctx context.Context, path string) bool {
	st := h.st
	had, err := treeEntries(ctx, st.Root, st.StartTree, []string{path})
	if err != nil || len(had) > 0 {
		return false
	}
	var ge *gitError
	if _, err := gitCmd(ctx, st.Root, "check-ignore", "-q", "--", path); !errors.As(err, &ge) || ge.Code != 1 {
		return false
	}
	tracked, err := gitCmd(ctx, st.Root, "ls-files", "-z", "--", path)
	return err == nil && tracked == ""
}

// removedIntakeFiles is their line in the plan summary.
func removedIntakeFiles(st *State) string {
	var l []string
	for _, f := range st.IntakeFiles {
		if f.Removed {
			l = append(l, f.Path)
		}
	}
	if len(l) == 0 {
		return ""
	}
	slices.Sort(l)
	return fmt.Sprintf("Removed %s: the plan's draft. The approved design and plan are under Files below.\n", strings.Join(l, ", "))
}
