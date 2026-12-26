package connect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Workspace opt-in: `ship connect antigravity --project DIR` writes these files into
// the repository, and only there:
//
//	DIR/.agents/hooks.json                the ship_guard_m2 hook group (`ship hook <event>`)
//	DIR/.agents/agents/ship-reviewer.md   the isolated Reviewer subagent
//	DIR/.agents/agents/ship-builder.md    the Builder subagent
//
// Other hook groups in hooks.json are kept. Every change is journaled in the SHIP store
// before it happens; --undo removes SHIP's group (keeping later edits to other groups)
// and the role file, and refuses, changing nothing, if the role file was edited.

// GuardGroup is the name of SHIP's hook group in .agents/hooks.json.
const GuardGroup = "ship_guard_m2"

// WorkspaceManifest journals one repository's opt-in.
type WorkspaceManifest struct {
	Root        string            `json:"root"`
	When        time.Time         `json:"when"`
	Binary      string            `json:"binary"`
	Files       map[string]*WFile `json:"files"`
	CreatedDirs []string          `json:"created_dirs,omitempty"`
	Undoing     bool              `json:"undoing,omitempty"`
}

// WFile is one file SHIP wrote in the workspace.
type WFile struct {
	Created bool     `json:"created"`
	Backup  string   `json:"backup,omitempty"`
	Written []string `json:"written"` // digests SHIP wrote
}

func workspaceKey(root string) string { return digest([]byte(filepath.Clean(root)))[:16] }

func workspaceManifestPath(home, root string) string {
	return filepath.Join(home, "workspaces", workspaceKey(root)+".json")
}

func loadWorkspace(home, root string) (*WorkspaceManifest, error) {
	b, err := os.ReadFile(workspaceManifestPath(home, root))
	if errors.Is(err, os.ErrNotExist) {
		return &WorkspaceManifest{Root: root, When: time.Now(), Files: map[string]*WFile{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var m WorkspaceManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("workspace manifest %s: %w", workspaceManifestPath(home, root), err)
	}
	if m.Files == nil {
		m.Files = map[string]*WFile{}
	}
	return &m, nil
}

func (m *WorkspaceManifest) save(home string) error {
	if err := fsx.MkdirPrivate(filepath.Join(home, "workspaces")); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return fsx.WriteFileAtomic(workspaceManifestPath(home, m.Root), b, 0o600)
}

// GuardHooks returns SHIP's hook group for a binary path.
func GuardHooks(binary string) map[string]any {
	h := func(event string) map[string]any {
		return map[string]any{"type": "command", "command": shellQuote(binary) + " hook " + event, "timeout": 5}
	}
	return map[string]any{
		"enabled": true,
		// "*": the matcher syntax beyond "*" is not verified on the host, and tool names
		// change; the guard itself allows everything it does not decide about.
		"PreToolUse":    []any{map[string]any{"matcher": "*", "hooks": []any{h("PreToolUse")}}},
		"PreInvocation": []any{h("PreInvocation")},
		"Stop":          []any{h("Stop")},
	}
}

func shellQuote(s string) string {
	for _, r := range s {
		if !(r == '/' || r == '.' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b, _ := json.Marshal(s) // double quotes; the binary path never holds $ or `
			return string(b)
		}
	}
	return s
}

// PinnedBinary is the binary the last `ship connect antigravity` installed, or "".
func PinnedBinary(home string) string {
	m, ok, err := loadManifest(home)
	if err != nil || !ok || m.Undoing {
		return ""
	}
	if fi, err := os.Stat(m.Pinned); err != nil || fi.IsDir() {
		return ""
	}
	return m.Pinned
}

// OptedIn lists the repositories with a recorded workspace opt-in.
func OptedIn(home string) []string {
	files, _ := filepath.Glob(filepath.Join(home, "workspaces", "*.json"))
	var roots []string
	for _, f := range files {
		var m WorkspaceManifest
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &m) == nil && m.Root != "" && !m.Undoing && len(m.Files) > 0 {
			roots = append(roots, m.Root)
		}
	}
	slices.Sort(roots)
	return roots
}

// RenderReviewer fills the role file template: the reviewer runs its own SHIP server
// (the pinned binary, role reviewer, this store) instead of inheriting the Lead's MCP
// servers. Probed on Antigravity: a subagent's mcpServers entry needs the full
// definition; a bare name makes the subagent unavailable.
func RenderReviewer(tmpl []byte, binary, home string) []byte {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) } // valid YAML
	r := strings.NewReplacer("__SHIP_BINARY__", q(binary), "__SHIP_HOME__", q(home))
	return []byte(r.Replace(string(tmpl)))
}

// Role is one subagent role file a workspace opt-in writes to .agents/agents/<Name>.md.
type Role struct {
	Name string // ship-reviewer, ship-builder
	Tmpl []byte // with __SHIP_BINARY__ and __SHIP_HOME__ placeholders
}

// Workspace installs (or with undo removes) the guard hooks and the role files in root.
// binary is the pinned ship binary the hooks run.
func Workspace(home, root, binary string, roles []Role, dry, undo bool) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("project %s is not a directory", root)
	}
	if !dry {
		if err := fsx.MkdirPrivate(home); err != nil {
			return nil, err
		}
		lock, err := fsx.LockFile(filepath.Join(home, ".connect.lock"))
		if err != nil {
			return nil, err
		}
		defer lock.Unlock()
	}
	m, err := loadWorkspace(home, root)
	if err != nil {
		return nil, err
	}
	if undo {
		return m.undo(home, dry)
	}
	if m.Undoing {
		return nil, errors.New("an earlier undo of this project was interrupted: run it again with --undo first")
	}
	if binary == "" || !filepath.IsAbs(binary) {
		return nil, errors.New("install SHIP first (`ship connect antigravity`): the hooks run the pinned binary")
	}
	m.Binary = binary
	hooksPath := filepath.Join(root, ".agents", "hooks.json")
	var acts []string

	// A user's own role file stops the whole opt-in before anything is written.
	for _, r := range roles {
		rolePath := filepath.Join(root, ".agents", "agents", r.Name+".md")
		if cur, err := os.ReadFile(rolePath); err == nil && !bytes.Equal(cur, RenderReviewer(r.Tmpl, binary, home)) && !m.wrote(rolePath, cur) {
			return nil, fmt.Errorf("%s exists and was not written by SHIP; move it aside and retry", rolePath)
		}
	}

	// 1. Hooks: add or update SHIP's group, keep the others.
	cur, err := os.ReadFile(hooksPath)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	groups := map[string]any{}
	if existed && len(bytes.TrimSpace(cur)) > 0 {
		if err := json.Unmarshal(cur, &groups); err != nil {
			return nil, fmt.Errorf("%s is not valid JSON (%v); fix it first", hooksPath, err)
		}
	}
	if groups == nil {
		return nil, errors.New("hooks.json must be a JSON object")
	}
	groups[GuardGroup] = GuardHooks(binary)
	data := marshal(groups)
	if !existed || !bytes.Equal(cur, data) {
		acts = append(acts, "add the "+GuardGroup+" hook group to "+hooksPath)
		if !dry {
			if err := m.writeFile(home, root, hooksPath, cur, existed, data); err != nil {
				return acts, err
			}
		}
	}

	// 2. Role files.
	for _, r := range roles {
		rendered := RenderReviewer(r.Tmpl, binary, home)
		rolePath := filepath.Join(root, ".agents", "agents", r.Name+".md")
		cur, err := os.ReadFile(rolePath)
		existed := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return acts, err
		}
		if existed && bytes.Equal(cur, rendered) {
			continue
		}
		if existed && !m.wrote(rolePath, cur) {
			return acts, fmt.Errorf("%s exists and was not written by SHIP; move it aside and retry", rolePath)
		}
		acts = append(acts, "write the "+r.Name+" subagent "+rolePath)
		if !dry {
			if err := m.writeFile(home, root, rolePath, cur, existed, rendered); err != nil {
				return acts, err
			}
		}
	}
	gone, err := m.retire(home, roles, dry)
	acts = append(acts, gone...)
	if err != nil {
		return acts, err
	}
	if len(acts) == 0 {
		acts = append(acts, "already up to date")
	} else if !dry {
		acts = append(acts, "these files are part of the repository's working tree: commit them, or list them in .gitignore, before starting SHIP items")
	}
	return acts, nil
}

// retire removes the role files an older version wrote and this one no longer has
// (ship-builder-lite). One that was edited since stays: it is the owner's.
func (m *WorkspaceManifest) retire(home string, roles []Role, dry bool) (acts []string, err error) {
	for _, p := range slices.Sorted(maps.Keys(m.Files)) {
		name := strings.TrimSuffix(filepath.Base(p), ".md")
		if filepath.Base(p) == "hooks.json" || slices.ContainsFunc(roles, func(r Role) bool { return r.Name == name }) {
			continue
		}
		cur, err := os.ReadFile(p)
		if err != nil || !m.wrote(p, cur) {
			continue
		}
		acts = append(acts, "remove "+p+", which this version doesn't use")
		if dry {
			continue
		}
		if err := os.Remove(p); err != nil {
			return acts, err
		}
		delete(m.Files, p)
		if err := m.save(home); err != nil {
			return acts, err
		}
	}
	return acts, nil
}

func (m *WorkspaceManifest) wrote(path string, data []byte) bool {
	f := m.Files[path]
	return f != nil && slices.Contains(f.Written, digest(data))
}

// writeFile journals, backs up (once) and writes one workspace file.
func (m *WorkspaceManifest) writeFile(home, root, path string, cur []byte, existed bool, data []byte) error {
	f := m.Files[path]
	if f == nil {
		f = &WFile{Created: !existed}
		m.Files[path] = f
		if existed && !slices.Contains(f.Written, digest(cur)) {
			f.Backup = filepath.Join(home, "workspaces", workspaceKey(root)+"-backup", filepath.Base(filepath.Dir(path))+"-"+filepath.Base(path))
			if err := fsx.MkdirPrivate(filepath.Dir(f.Backup)); err != nil {
				return err
			}
			if err := fsx.WriteFileAtomic(f.Backup, cur, 0o600); err != nil {
				return err
			}
		}
	}
	if !slices.Contains(f.Written, digest(data)) {
		f.Written = append(f.Written, digest(data))
	}
	for d := filepath.Dir(path); d != root; d = filepath.Dir(d) {
		if _, err := os.Stat(d); errors.Is(err, os.ErrNotExist) && !slices.Contains(m.CreatedDirs, d) {
			m.CreatedDirs = append(m.CreatedDirs, d)
		}
	}
	if err := m.save(home); err != nil {
		return err
	}
	if err := mutate("write " + path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(path, data, 0o644)
}

// undo reverses the opt-in. It plans every step first and changes nothing if a step
// would discard something SHIP did not write.
func (m *WorkspaceManifest) undo(home string, dry bool) ([]string, error) {
	if len(m.Files) == 0 && !m.Undoing {
		return []string{"nothing to undo for " + m.Root}, nil
	}
	var plan []step
	paths := make([]string, 0, len(m.Files))
	for p := range m.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		f := m.Files[p]
		cur, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		switch {
		case filepath.Base(p) == "hooks.json":
			groups := map[string]any{}
			if err := json.Unmarshal(cur, &groups); err != nil {
				return nil, fmt.Errorf("%s was edited and is not valid JSON; remove the %s group by hand", p, GuardGroup)
			}
			if _, ok := groups[GuardGroup]; !ok {
				continue
			}
			delete(groups, GuardGroup)
			// Restore original formatting only when the other groups still match.
			if !f.Created {
				orig, err := os.ReadFile(f.Backup)
				if err != nil {
					return nil, err
				}
				var prior map[string]any
				if len(bytes.TrimSpace(orig)) == 0 {
					prior = map[string]any{}
				} else if err := json.Unmarshal(orig, &prior); err != nil {
					return nil, err
				}
				if original, ok := prior[GuardGroup]; ok {
					groups[GuardGroup] = original
				}
				if bytes.Equal(marshal(prior), marshal(groups)) {
					plan = append(plan, step{"restore " + p, func() error { return fsx.WriteFileAtomic(p, orig, 0644) }})
					continue
				}
			}
			if len(groups) == 0 && f.Created {
				plan = append(plan, step{"remove " + p, func() error { return removeIfExists(p) }})
			} else {
				data := marshal(groups)
				plan = append(plan, step{"remove the " + GuardGroup + " group from " + p + " (keeping later edits)", func() error { return fsx.WriteFileAtomic(p, data, 0o644) }})
			}
		case slices.Contains(f.Written, digest(cur)) && f.Created:
			plan = append(plan, step{"remove " + p, func() error { return removeIfExists(p) }})
		case slices.Contains(f.Written, digest(cur)):
			orig, err := os.ReadFile(f.Backup)
			if err != nil {
				return nil, fmt.Errorf("backup of %s is missing (%v); restore it by hand", p, err)
			}
			plan = append(plan, step{"restore " + p, func() error { return fsx.WriteFileAtomic(p, orig, 0o644) }})
		default:
			return nil, fmt.Errorf("%s was edited after SHIP wrote it; compare and remove it yourself, then run --undo again", p)
		}
	}
	dirs := slices.Clone(m.CreatedDirs)
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		plan = append(plan, step{"remove " + d + " if empty", func() error {
			if err := os.Remove(d); err != nil && !errors.Is(err, os.ErrNotExist) {
				if ents, rerr := os.ReadDir(d); rerr == nil && len(ents) > 0 {
					return nil // holds other files: keep it
				}
				return err
			}
			return nil
		}})
	}
	var acts []string
	for _, s := range plan {
		acts = append(acts, s.desc)
	}
	if dry {
		return acts, nil
	}
	m.Undoing = true
	if err := m.save(home); err != nil {
		return acts, err
	}
	for _, s := range plan {
		if err := mutate(s.desc); err != nil {
			return acts, err
		}
		if err := s.do(); err != nil {
			return acts, err
		}
	}
	return acts, os.Remove(workspaceManifestPath(home, m.Root))
}

// Wrote reports whether data is what the opt-in of root wrote to its file rel.
func Wrote(home, root, rel string, data []byte) bool {
	root, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	m, err := loadWorkspace(home, root)
	return err == nil && m.wrote(filepath.Join(root, filepath.FromSlash(rel)), data)
}
