package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

// SHIP's own files (.ship/** and the agent files) don't raise the risk while
// they are exactly as SHIP wrote them; an edited one does.

func indented(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }

// projectText is .ship/project.json as SHIP writes it.
func projectText(pid string) []byte {
	return indented(projectFile{Schema: "ship.project/1", ID: pid})
}

// charterText is the charter SHIP writes for a project that has none.
func charterText(done []policy.Check) []byte {
	if done == nil {
		done = []policy.Check{}
	}
	return indented(policy.Charter{Schema: policy.CharterSchema, DoneChecks: done, Sensitive: policy.DefaultSensitive, Scratch: policy.DefaultScratch, Budgets: policy.DefaultBudgets})
}

func (e *Engine) writtenPath(pid string) string {
	return filepath.Join(e.projectDir(pid), "written.json")
}

func (e *Engine) written(pid string) map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(e.writtenPath(pid)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func digestOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// noteWritten keeps the digest of a file SHIP is about to write into the project.
func (e *Engine) noteWritten(pid, rel string, data []byte) error {
	m := e.written(pid)
	m[rel] = digestOf(data)
	if err := fsx.MkdirPrivate(e.projectDir(pid)); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(e.writtenPath(pid), indented(m), 0o600)
}

// asWritten reports whether data is what SHIP wrote to rel.
func (h *handle) asWritten(rel string, data []byte) bool {
	if strings.HasPrefix(rel, ".agents/") {
		return connect.Wrote(h.e.Home, h.st.Root, rel, data)
	}
	if d := h.e.written(h.pid)[rel]; d != "" {
		return d == digestOf(data)
	}
	switch rel {
	case ".ship/project.json":
		return string(data) == string(projectText(h.pid))
	case ".ship/charter.json": // written by 0.3.9 or earlier, which kept no digest
		return string(data) == string(charterText(nil)) || string(data) == string(charterText(policy.Detect(h.st.Root)))
	}
	return false
}

// notAsWritten leaves out the files that are SHIP's own, unchanged, and the ones that only
// left the snapshot because a .gitignore now lists them: their content is as it was in base.
func (h *handle) notAsWritten(ctx context.Context, base, tree string, files []string) []string {
	return slices.DeleteFunc(files, func(f string) bool {
		if !strings.HasPrefix(f, ".ship/") && !strings.HasPrefix(f, ".agents/") {
			return false
		}
		data, err := os.ReadFile(filepath.Join(h.st.Root, filepath.FromSlash(f)))
		if err != nil {
			return false
		}
		is := strings.TrimRight(string(data), "\n")
		if text, err := snapshot.ShowFile(ctx, h.st.Root, tree, f); err == nil {
			return text == is && h.asWritten(f, data)
		}
		was, err := snapshot.ShowFile(ctx, h.st.Root, base, f)
		return err == nil && was == is || h.asWritten(f, data)
	})
}
