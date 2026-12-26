// Package connect installs a pinned ship binary and wires it into Antigravity (WSL side):
// MCP server entry, the /ship skill, and disabling the legacy SHIP hooks. Every change is
// journaled in a manifest before it happens, so `ship connect antigravity --undo` can
// reverse a complete, partial or interrupted installation.
package connect

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Manifest records what connect changed. Fields up to Shadowed exist since M1; the
// journal fields (Created, Written, Kind, Edited, Link, PreviousLink, Undoing) were
// added by M1 hardening. A manifest without them is restored the way M1 restored it.
type Manifest struct {
	When         time.Time         `json:"when"`
	Pinned       string            `json:"pinned"`
	BackupDir    string            `json:"backup_dir"`
	Backups      map[string]string `json:"backups"`       // original path -> backup copy
	MovedSkill   string            `json:"moved_skill"`   // where the old skills/ship entry went
	LegacyTarget string            `json:"legacy_target"` // old skill symlink target
	SkillDir     string            `json:"skill_dir"`
	Shadowed     map[string]string `json:"shadowed,omitempty"` // other skill dirs named "ship" -> where they were moved

	Created      map[string]bool     `json:"created,omitempty"` // paths that did not exist before SHIP
	Written      map[string][]string `json:"written,omitempty"` // path -> digests SHIP wrote (link -> targets)
	Kind         map[string]string   `json:"kind,omitempty"`    // path -> mcp | settings | hooks | skill | binary
	Edited       map[string]bool     `json:"edited,omitempty"`  // changed by someone else after SHIP wrote it
	Link         string              `json:"link,omitempty"`
	PreviousLink string              `json:"previous_link,omitempty"`
	Undoing      bool                `json:"undoing,omitempty"`
}

// mutate runs before every change to the user's files. Tests replace it to simulate an
// interruption at each step.
var mutate = func(desc string) error { return nil }

// InstallAntigravity copies the running binary to home/bin/ship-<version>-<hash>, points
// ~/.local/bin/ship at it and wires ~/.gemini/config. Agents always run this pinned copy.
func InstallAntigravity(home, version string, skill []byte, dry, allowMCP bool) ([]string, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(exe)
	if err != nil {
		return nil, err
	}
	pinned := filepath.Join(home, "bin", "ship-"+version+"-"+digest(src)[:8])
	cfg := filepath.Join(user, ".gemini", "config")
	return connect(cfg, home, pinned, skill, dry, allowMCP, src, filepath.Join(user, ".local", "bin", "ship"))
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func replaceLink(link, target string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(link), ".ship-link-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "link")
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

func (m *Manifest) save(home string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(filepath.Join(home, "connect-manifest.json"), append(b, '\n'), 0o600)
}

func (m *Manifest) backupName(path string) string {
	name := filepath.Join(m.BackupDir, filepath.Base(path))
	for _, b := range m.Backups {
		if b == name {
			return name + "-" + digest([]byte(path))[:8]
		}
	}
	return name
}

// write replaces path with data. The original is backed up once, across retries and
// reconnects, and the manifest records the new digest before the file changes, so
// recovery can recognize either content.
func (m *Manifest) write(home, path, kind string, data []byte, perm os.FileMode) error {
	current, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.Backups[path] == "" && !m.Created[path] {
		if !exists {
			m.Created[path] = true
		} else {
			backup := m.backupName(path)
			if err := mutate("back up " + path); err != nil {
				return err
			}
			if err := fsx.WriteFileAtomic(backup, current, 0o600); err != nil {
				return err
			}
			m.Backups[path] = backup
		}
	} else if exists && len(m.Written[path]) > 0 && !slices.Contains(m.Written[path], digest(current)) && !m.isBackup(path, current) {
		m.Edited[path] = true // keep the owner's later edits on undo
	}
	m.Kind[path] = kind
	if d := digest(data); !slices.Contains(m.Written[path], d) {
		m.Written[path] = append(m.Written[path], d)
	}
	if err := m.save(home); err != nil {
		return err
	}
	if err := mutate("write " + path); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(path, data, perm)
}

func (m *Manifest) isBackup(path string, data []byte) bool {
	if m.Backups[path] == "" {
		return false
	}
	orig, err := os.ReadFile(m.Backups[path])
	return err == nil && bytes.Equal(orig, data)
}

func readJSON(p string) (map[string]any, os.FileMode, bool, error) {
	m := map[string]any{}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return m, 0o644, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, 0, false, err
	}
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, 0, false, fmt.Errorf("%s: %w", p, err)
		}
	}
	if m == nil {
		return nil, 0, false, fmt.Errorf("%s: expected a JSON object", p)
	}
	return m, st.Mode().Perm(), true, nil
}

func marshal(m map[string]any) []byte {
	b, _ := json.MarshalIndent(m, "", "  ")
	return append(b, '\n')
}

func loadManifest(home string) (*Manifest, bool, error) {
	b, err := os.ReadFile(filepath.Join(home, "connect-manifest.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false, fmt.Errorf("connect manifest: %w", err)
	}
	m.init()
	return &m, true, nil
}

func (m *Manifest) init() {
	if m.Backups == nil {
		m.Backups = map[string]string{}
	}
	if m.Created == nil {
		m.Created = map[string]bool{}
	}
	if m.Written == nil {
		m.Written = map[string][]string{}
	}
	if m.Kind == nil {
		m.Kind = map[string]string{}
	}
	if m.Edited == nil {
		m.Edited = map[string]bool{}
	}
	if m.Shadowed == nil {
		m.Shadowed = map[string]string{}
	}
}

// installer is one run of connect. With dry it only says what it would do.
type installer struct {
	cfgDir, home string
	pinned       string // the binary Antigravity runs
	skillDir     string // skills/ship
	dry          bool
	man          *Manifest
	acts         []string // what was done, for the owner
}

func connect(cfgDir, home, pinned string, skill []byte, dry, allowMCP bool, binary []byte, link string) ([]string, error) {
	if !dry {
		lock, err := fsx.LockFile(filepath.Join(home, ".connect.lock"))
		if err != nil {
			return nil, err
		}
		defer lock.Unlock()
	}
	in := &installer{cfgDir: cfgDir, home: home, pinned: pinned, skillDir: filepath.Join(cfgDir, "skills", "ship"), dry: dry}
	if err := in.openManifest(); err != nil {
		return nil, err
	}
	for _, stage := range []func() error{
		func() error { return in.binary(binary, link) },
		in.server,
		func() error { return in.permission(allowMCP) },
		in.moveOldSkill,
		func() error { return in.writeSkill(skill) },
		in.moveShadowingSkills,
		in.moveLegacyAgents,
		in.hooks,
	} {
		if err := stage(); err != nil {
			return in.acts, err
		}
	}
	return in.acts, nil
}

func (in *installer) say(format string, args ...any) {
	in.acts = append(in.acts, fmt.Sprintf(format, args...))
}

func (in *installer) openManifest() error {
	man, exists, err := loadManifest(in.home)
	if err != nil {
		return err
	}
	if !exists {
		now := time.Now()
		man = &Manifest{When: now, BackupDir: filepath.Join(in.home, "connect-backups", now.Format("20060102_150405.000000000"))}
		man.init()
	}
	if man.Undoing {
		return errors.New("an earlier undo was interrupted: run `ship connect antigravity --undo` again first")
	}
	if man.SkillDir != "" && man.SkillDir != in.skillDir {
		return errors.New("the existing install manifest belongs to a different configuration directory; undo it first")
	}
	in.man = man
	return nil
}

// binary writes the pinned binary and points the ~/.local/bin/ship link at it.
func (in *installer) binary(binary []byte, link string) error {
	man := in.man
	if binary != nil {
		previous, err := os.Readlink(link)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cannot replace %s (not a symlink SHIP can manage): %w", link, err)
		}
		if man.Link == "" {
			man.Link, man.PreviousLink = link, previous
		}
		if link != man.Link {
			return errors.New("the existing install manifest belongs to a different user home; undo it first")
		}
		in.say("install %s and link %s", in.pinned, link)
		if !in.dry {
			if err := in.writeBinary(binary, link); err != nil {
				return err
			}
		}
	}
	man.Pinned = in.pinned
	return nil
}

func (in *installer) writeBinary(binary []byte, link string) error {
	man := in.man
	if prior, err := os.ReadFile(in.pinned); errors.Is(err, os.ErrNotExist) {
		if err := man.write(in.home, in.pinned, "binary", binary, 0o755); err != nil {
			return err
		}
	} else if err != nil || digest(prior) != digest(binary) {
		return fmt.Errorf("cannot reuse %s: it exists with different content", in.pinned)
	}
	if !slices.Contains(man.Written[link], in.pinned) {
		man.Written[link] = append(man.Written[link], in.pinned)
	}
	if err := man.save(in.home); err != nil {
		return err
	}
	if err := mutate("link " + link); err != nil {
		return err
	}
	return replaceLink(link, in.pinned)
}

// server adds the MCP server entry.
func (in *installer) server() error {
	path := filepath.Join(in.cfgDir, "mcp_config.json")
	mcp, perm, _, err := readJSON(path)
	if err != nil {
		return err
	}
	servers, _ := mcp["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers["ship"] = map[string]any{"command": in.pinned, "args": []string{"mcp"}, "env": map[string]string{"PATH": os.Getenv("PATH"), "SHIP_HOME": in.home}}
	mcp["mcpServers"] = servers
	in.say("add MCP server \"ship\" (%s mcp) to %s", in.pinned, path)
	if in.dry {
		return nil
	}
	return in.man.write(in.home, path, "mcp", marshal(mcp), perm)
}

// permission allows the ship MCP tools without per-call prompts, only when the user asks
// (--allow-mcp): agy print mode soft-denies anything not allowed. SHIP's own command policy
// still refuses destructive/external commands without the user's words.
func (in *installer) permission(allowMCP bool) error {
	path := filepath.Join(filepath.Dir(in.cfgDir), "antigravity-cli", "settings.json")
	if _, err := os.Stat(path); err != nil || !allowMCP {
		return nil
	}
	st, perm, _, err := readJSON(path)
	if err != nil {
		return err
	}
	perms, _ := st["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	allow, _ := perms["allow"].([]any)
	if slices.Contains(allow, any("mcp(ship/*)")) {
		return nil
	}
	perms["allow"] = append(allow, "mcp(ship/*)")
	st["permissions"] = perms
	in.say("allow mcp(ship/*) in %s", path)
	if in.dry {
		return nil
	}
	return in.man.write(in.home, path, "settings", marshal(st), perm)
}

// moveOldSkill moves the skills/ship entry from before SHIP managed it aside.
func (in *installer) moveOldSkill() error {
	man := in.man
	if man.SkillDir == "" {
		man.SkillDir = in.skillDir
		if err := in.findOldSkill(); err != nil {
			return err
		}
	}
	if man.MovedSkill == "" {
		return nil
	}
	if _, err := os.Lstat(man.MovedSkill); !errors.Is(err, os.ErrNotExist) {
		return err // moved already, or unreadable
	}
	in.say("move old %s to %s", in.skillDir, man.MovedSkill)
	if in.dry {
		return nil
	}
	if err := man.save(in.home); err != nil {
		return err
	}
	if err := fsx.MkdirPrivate(man.BackupDir); err != nil {
		return err
	}
	if err := mutate("move " + in.skillDir); err != nil {
		return err
	}
	return os.Rename(in.skillDir, man.MovedSkill)
}

func (in *installer) findOldSkill() error {
	man := in.man
	fi, err := os.Lstat(in.skillDir)
	if errors.Is(err, os.ErrNotExist) {
		man.Created[in.skillDir] = true
		return nil
	}
	if err != nil {
		return err
	}
	man.LegacyTarget = in.skillDir
	if fi.Mode()&os.ModeSymlink != 0 {
		if man.LegacyTarget, err = os.Readlink(in.skillDir); err != nil {
			return err
		}
	}
	man.MovedSkill = filepath.Join(man.BackupDir, "skills-ship")
	return nil
}

func (in *installer) writeSkill(skill []byte) error {
	path := filepath.Join(in.skillDir, "SKILL.md")
	in.say("write %s", path)
	if in.dry {
		return nil
	}
	if err := in.man.save(in.home); err != nil {
		return err
	}
	if err := mutate("create " + in.skillDir); err != nil {
		return err
	}
	if err := os.MkdirAll(in.skillDir, 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(in.skillDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("expected skill directory at %s", in.skillDir)
	}
	return in.man.write(in.home, path, "skill", skill, 0o644)
}

// moveShadowingSkills moves any other skill folder aside that also declares "name: ship"
// (e.g. an old skills/ship.backup.* copy): Antigravity picked it for /ship.
func (in *installer) moveShadowingSkills() error {
	entries, err := os.ReadDir(filepath.Join(in.cfgDir, "skills"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, en := range entries {
		dir := filepath.Join(in.cfgDir, "skills", en.Name())
		if dir == in.skillDir || skillName(filepath.Join(dir, "SKILL.md")) != "ship" {
			continue
		}
		dst := filepath.Join(in.man.BackupDir, "shadowed-skills", en.Name())
		in.say("move %s (also named ship, would shadow the new skill) to %s", dir, dst)
		if err := in.moveAside(dir, dst, "shadow backup already exists"); err != nil {
			return err
		}
	}
	return nil
}

// moveLegacyAgents moves legacy SHIP subagents (the old ship-critic, or a global
// ship-reviewer) aside: they would compete with the project's generated ship-reviewer.
func (in *installer) moveLegacyAgents() error {
	entries, err := os.ReadDir(filepath.Join(in.cfgDir, "agents"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, en := range entries {
		p := filepath.Join(in.cfgDir, "agents", en.Name())
		md := p
		if en.IsDir() {
			md = filepath.Join(p, "agent.md")
		} else if !strings.HasSuffix(en.Name(), ".md") {
			continue
		}
		if n := skillName(md); n != "ship-critic" && n != "ship-reviewer" {
			continue
		}
		dst := filepath.Join(in.man.BackupDir, "shadowed-agents", en.Name())
		in.say("move legacy SHIP subagent %s to %s", p, dst)
		if err := in.moveAside(p, dst, "agent backup already exists"); err != nil {
			return err
		}
	}
	return nil
}

// moveAside moves p to dst in the backup and notes it for the undo.
func (in *installer) moveAside(p, dst, taken string) error {
	if in.dry {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s: %s", taken, dst)
	}
	in.man.Shadowed[p] = dst
	if err := in.man.save(in.home); err != nil {
		return err
	}
	if err := mutate("move " + p); err != nil {
		return err
	}
	return os.Rename(p, dst)
}

// hooks disables the legacy ship_guard group (Antigravity rejects its outputs) and repoints
// hooks that referenced files inside the old skill folder (e.g. RTK) to the legacy repo.
// Then the manifest is complete, and a copy goes to the backup.
func (in *installer) hooks() error {
	man := in.man
	path := filepath.Join(in.cfgDir, "hooks.json")
	hooks, perm, _, err := readJSON(path)
	if err != nil {
		return err
	}
	changed := false
	if g, ok := hooks["ship_guard"].(map[string]any); ok && g["enabled"] != false {
		g["enabled"] = false
		changed = true
		in.say("disable legacy hook group ship_guard in %s", path)
	}
	if man.LegacyTarget != "" && man.LegacyTarget != in.skillDir {
		old := in.skillDir + "/"
		repl := strings.TrimRight(man.LegacyTarget, "/") + "/"
		if n := rewriteStrings(hooks, old, repl); n > 0 {
			changed = true
			in.say("repoint %d hook command(s) from %s to %s", n, old, repl)
		}
	}
	if in.dry {
		return nil
	}
	if changed {
		if err := man.write(in.home, path, "hooks", marshal(hooks), perm); err != nil {
			return err
		}
	}
	if err := man.save(in.home); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(man, "", "  ")
	return fsx.WriteFileAtomic(filepath.Join(man.BackupDir, "manifest.json"), b, 0o600)
}

// skillName returns the "name:" field of a SKILL.md front matter, or "".
func skillName(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for _, l := range lines[1:] {
		l = strings.TrimSpace(l)
		if l == "---" {
			break
		}
		if v, ok := strings.CutPrefix(l, "name:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

func rewriteStrings(v any, old, repl string) int {
	n := 0
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && strings.Contains(s, old) {
				t[k] = strings.ReplaceAll(s, old, repl)
				n++
			} else {
				n += rewriteStrings(x, old, repl)
			}
		}
	case []any:
		for i, x := range t {
			if s, ok := x.(string); ok && strings.Contains(s, old) {
				t[i] = strings.ReplaceAll(s, old, repl)
				n++
			} else {
				n += rewriteStrings(x, old, repl)
			}
		}
	}
	return n
}

type step struct {
	desc string
	do   func() error
}

// Undo reverses the last connect. It first checks every path and refuses, changing
// nothing, if any change would discard something SHIP did not write. A configuration
// file edited after installation keeps the owner's edits: only SHIP's own entry is
// removed. Once it starts changing files it marks the manifest, so an interrupted undo
// is finished by running it again.
func Undo(home string) ([]string, error) {
	lock, err := fsx.LockFile(filepath.Join(home, ".connect.lock"))
	if err != nil {
		return nil, err
	}
	defer lock.Unlock()
	man, exists, err := loadManifest(home)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("no connect manifest: nothing to undo")
	}
	claude, err := LoadClaude(home)
	if err != nil {
		return nil, err
	}
	if claude != nil { // it runs this binary too, and keeps the ship command
		delete(man.Created, claude.Pinned)
	}
	plan, err := man.undoPlan()
	if err != nil {
		return nil, err
	}
	man.Undoing = true
	if err := man.save(home); err != nil {
		return nil, err
	}
	var acts []string
	for _, s := range plan {
		if err := mutate(s.desc); err != nil {
			return acts, err
		}
		if err := s.do(); err != nil {
			return acts, fmt.Errorf("%s: %w (run --undo again to finish)", s.desc, err)
		}
		acts = append(acts, s.desc)
	}
	if err := fsx.MkdirPrivate(man.BackupDir); err != nil {
		return acts, err
	}
	if err := os.Rename(filepath.Join(home, "connect-manifest.json"), filepath.Join(man.BackupDir, "manifest.undone.json")); err != nil || claude == nil || man.Link == "" {
		return acts, err
	}
	c := &Claude{Home: home, Link: man.Link}
	err = c.command(claude)
	return append(acts, c.acts...), err
}

func (m *Manifest) undoPlan() ([]step, error) {
	var plan []step
	if m.Link != "" {
		current, err := os.Readlink(m.Link)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is not a symlink SHIP installed; move it aside and retry --undo: %w", m.Link, err)
		}
		if current != m.PreviousLink {
			if current != "" && !slices.Contains(m.Written[m.Link], current) {
				return nil, fmt.Errorf("%s now points to %s, which SHIP did not install; fix it and retry --undo", m.Link, current)
			}
			link, prev := m.Link, m.PreviousLink
			if prev == "" {
				plan = append(plan, step{"remove " + link, func() error { return removeIfExists(link) }})
			} else {
				plan = append(plan, step{"restore " + link + " -> " + prev, func() error { return replaceLink(link, prev) }})
			}
		}
	}
	skillFile := filepath.Join(m.SkillDir, "SKILL.md")
	var paths []string
	for p := range m.Backups {
		paths = append(paths, p)
	}
	for p := range m.Created {
		if m.Backups[p] == "" && p != m.SkillDir && p != skillFile {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		s, err := m.undoFile(p)
		if err != nil {
			return nil, err
		}
		if s != nil {
			plan = append(plan, *s)
		}
	}
	moved := false
	if m.MovedSkill != "" {
		_, err := os.Lstat(m.MovedSkill)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		moved = err == nil
	}
	if m.SkillDir != "" && (moved || m.Created[m.SkillDir]) {
		fi, err := os.Lstat(m.SkillDir)
		switch {
		case err == nil && !fi.IsDir():
			return nil, fmt.Errorf("%s was replaced after installation; move it aside and retry --undo", m.SkillDir)
		case err == nil:
			entries, err := os.ReadDir(m.SkillDir)
			if err != nil {
				return nil, err
			}
			for _, en := range entries {
				if en.Name() != "SKILL.md" {
					return nil, fmt.Errorf("%s contains %s, which SHIP did not install; move it aside and retry --undo", m.SkillDir, en.Name())
				}
			}
			if data, err := os.ReadFile(skillFile); err == nil && len(m.Written[skillFile]) > 0 && !slices.Contains(m.Written[skillFile], digest(data)) {
				return nil, fmt.Errorf("%s was edited after installation; move it aside and retry --undo", skillFile)
			}
			dir := m.SkillDir
			plan = append(plan, step{"remove " + dir, func() error {
				if err := removeIfExists(skillFile); err != nil {
					return err
				}
				return os.Remove(dir)
			}})
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
		if moved {
			from, to := m.MovedSkill, m.SkillDir
			plan = append(plan, step{"restore " + to, func() error { return os.Rename(from, to) }})
		}
	}
	var shadowed []string
	for orig := range m.Shadowed {
		shadowed = append(shadowed, orig)
	}
	sort.Strings(shadowed)
	for _, orig := range shadowed {
		moved := m.Shadowed[orig]
		if _, err := os.Lstat(moved); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(orig); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot restore %s: the path is occupied; move it aside and retry --undo", orig)
		}
		plan = append(plan, step{"restore " + orig, func() error { return os.Rename(moved, orig) }})
	}
	return plan, nil
}

// undoFile plans the reversal of one file SHIP wrote or created.
func (m *Manifest) undoFile(p string) (*step, error) {
	current, err := os.ReadFile(p)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, err
	}
	var original []byte
	if b := m.Backups[p]; b != "" {
		if original, err = os.ReadFile(b); err != nil {
			return nil, fmt.Errorf("backup of %s is unreadable: %w", p, err)
		}
	}
	perm := os.FileMode(0o600)
	if st, err := os.Stat(p); err == nil {
		perm = st.Mode().Perm()
	}
	switch {
	case missing && original == nil:
		return nil, nil // created by SHIP and already gone
	case missing:
		return &step{"restore " + p, func() error { return fsx.WriteFileAtomic(p, original, perm) }}, nil
	case original != nil && bytes.Equal(current, original):
		return nil, nil // already restored
	}
	edited := m.Edited[p] || (len(m.Written[p]) > 0 && !slices.Contains(m.Written[p], digest(current)))
	if !edited {
		if original == nil {
			return &step{"remove " + p, func() error { return removeIfExists(p) }}, nil
		}
		return &step{"restore " + p, func() error { return fsx.WriteFileAtomic(p, original, perm) }}, nil
	}
	if kind := m.Kind[p]; kind == "mcp" || kind == "settings" {
		reverted, err := revertConfig(kind, current, original)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		return &step{"remove SHIP's entry from " + p + " (keeping later edits)", func() error { return fsx.WriteFileAtomic(p, reverted, perm) }}, nil
	}
	hint := "move it aside"
	if b := m.Backups[p]; b != "" {
		hint = "compare it with the original at " + b + " and restore what you need"
	}
	return nil, fmt.Errorf("%s was changed after SHIP installed it; SHIP will not overwrite those edits. %s, then retry --undo", p, hint)
}

// revertConfig removes SHIP's own entry from an edited configuration file, restoring
// the original value of that entry and leaving everything else as it is now.
func revertConfig(kind string, current, original []byte) ([]byte, error) {
	var cur, orig map[string]any
	if err := json.Unmarshal(current, &cur); err != nil || cur == nil {
		return nil, errors.New("not a JSON object; edit it by hand and retry --undo")
	}
	if original != nil {
		_ = json.Unmarshal(original, &orig)
	}
	child := func(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }
	switch kind {
	case "mcp":
		if servers := child(cur, "mcpServers"); servers != nil {
			if was, ok := child(orig, "mcpServers")["ship"]; ok {
				servers["ship"] = was
			} else {
				delete(servers, "ship")
			}
		}
	case "settings":
		had := slices.Contains(asList(child(orig, "permissions")["allow"]), any("mcp(ship/*)"))
		if perms := child(cur, "permissions"); perms != nil && !had {
			perms["allow"] = slices.DeleteFunc(asList(perms["allow"]), func(v any) bool { return v == "mcp(ship/*)" })
		}
	}
	return marshal(cur), nil
}

func asList(v any) []any { l, _ := v.([]any); return l }

func removeIfExists(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
