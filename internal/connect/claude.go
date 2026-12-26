package connect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Claude is SHIP in Claude Code: one folder SHIP owns, skills/ship in Claude Code's
// configuration folder, which Claude Code loads as a plugin (skill, agents, hooks and MCP
// servers). Nothing is written per project. A folder SHIP didn't write, or that someone
// edited since, is moved to the backups, never deleted.
type Claude struct {
	Home     string // the SHIP store
	Dir      string // Claude Code's configuration folder
	Link     string // the ship command on PATH
	Version  string
	Binary   []byte
	AllowRun bool // ship_run without Claude Code's permission prompt
	Short    bool // turn Claude Code's own /ship off, so /ship starts SHIP
	Dry      bool

	acts []string
}

// ClaudeManifest records what `ship connect claude` changed.
type ClaudeManifest struct {
	When     time.Time         `json:"when"`
	Pinned   string            `json:"pinned"`
	Dir      string            `json:"dir"`
	Files    map[string]string `json:"files"`              // path in Dir → digest
	Moved    string            `json:"moved,omitempty"`    // what was at Dir before SHIP
	Link     string            `json:"link,omitempty"`     // the ship command, when SHIP made it here
	Settings string            `json:"settings,omitempty"` // the settings file Short changed
	Inserted string            `json:"inserted,omitempty"` // the text it put there
	AllowRun bool              `json:"allow_run,omitempty"`
}

func claudeManifestPath(home string) string { return filepath.Join(home, "connect-claude.json") }

// LoadClaude returns the manifest of SHIP's Claude Code installation, nil without one.
func LoadClaude(home string) (*ClaudeManifest, error) {
	b, err := os.ReadFile(claudeManifestPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m ClaudeManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("Claude Code manifest: %w", err)
	}
	return &m, nil
}

func (m *ClaudeManifest) save(home string) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	return fsx.WriteFileAtomic(claudeManifestPath(home), append(b, '\n'), 0o600)
}

func (c *Claude) say(format string, args ...any) {
	c.acts = append(c.acts, fmt.Sprintf(format, args...))
}

// do says what happens and, unless this is a dry run, does it.
func (c *Claude) do(what string, f func() error) error {
	c.say("%s", what)
	if c.Dry {
		return nil
	}
	if err := mutate(what); err != nil {
		return err
	}
	return f()
}

func (c *Claude) lock() (func(), error) {
	if c.Dry {
		return func() {}, nil
	}
	l, err := fsx.LockFile(filepath.Join(c.Home, ".connect.lock"))
	if err != nil {
		return nil, err
	}
	return func() { l.Unlock() }, nil
}

// Install writes the pinned binary and the plugin folder. files makes the plugin's files for
// that binary.
func (c *Claude) Install(files func(binary string, allowRun bool) map[string][]byte) ([]string, error) {
	unlock, err := c.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	m, err := LoadClaude(c.Home)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(c.Dir, "skills", "ship")
	if m == nil {
		m = &ClaudeManifest{Dir: dir}
		if exists(dir) {
			m.Moved = c.backup()
		}
	} else if m.Dir != dir {
		return nil, fmt.Errorf("SHIP is installed in %s, not in %s; undo that first", m.Dir, dir)
	}
	m.When, m.AllowRun = time.Now(), m.AllowRun || c.AllowRun
	m.Pinned = filepath.Join(c.Home, "bin", "ship-"+c.Version+"-"+digest(c.Binary)[:8])
	if !c.Dry { // from here on an undo knows what there is to undo
		if err := m.save(c.Home); err != nil {
			return nil, err
		}
	}
	for _, step := range []func() error{
		func() error { return c.binary(m.Pinned) },
		func() error { return c.command(m) },
		func() error { return c.folder(m, files(m.Pinned, m.AllowRun)) },
		func() error { return c.shortCommand(m) },
	} {
		if err := step(); err != nil {
			return c.acts, err
		}
	}
	return c.acts, nil
}

func (c *Claude) backup() string {
	return filepath.Join(c.Home, "connect-backups", time.Now().Format("20060102_150405.000000000"), "claude-skills-ship")
}

func (c *Claude) binary(path string) error {
	prior, err := os.ReadFile(path)
	if err == nil && bytes.Equal(prior, c.Binary) {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot reuse %s: it exists with different content", path)
	}
	return c.do("install "+path, func() error { return fsx.WriteFileAtomic(path, c.Binary, 0o755) })
}

// command points the ship command at the binary, unless `ship connect antigravity` or the
// owner manages it.
func (c *Claude) command(m *ClaudeManifest) error {
	target, err := os.Readlink(c.Link)
	switch _, antigravity, _ := loadManifest(c.Home); {
	case target == m.Pinned:
		return nil
	case antigravity || err != nil && !errors.Is(err, os.ErrNotExist) || err == nil && filepath.Dir(target) != filepath.Join(c.Home, "bin"):
		c.say("leave %s as it is: SHIP's Claude Code part doesn't manage it", c.Link)
		return nil
	}
	return c.do("link "+c.Link, func() error {
		m.Link = c.Link
		if err := m.save(c.Home); err != nil {
			return err
		}
		return replaceLink(c.Link, m.Pinned)
	})
}

// folder replaces the plugin folder in one move.
func (c *Claude) folder(m *ClaudeManifest, files map[string][]byte) error {
	if same, err := m.unedited(); err != nil {
		return err
	} else if !same {
		aside := c.backup()
		if m.Files == nil && m.Moved != "" && !exists(m.Moved) {
			aside = m.Moved
		}
		if err := c.do(fmt.Sprintf("move %s, which SHIP didn't write like this, to %s", m.Dir, aside), func() error { return move(m.Dir, aside) }); err != nil {
			return err
		}
	}
	return c.do("write the plugin folder "+m.Dir, func() error {
		if old, _ := filepath.Glob(filepath.Join(c.Dir, ".ship-new-*")); len(old) > 0 {
			_ = os.RemoveAll(old[0]) // left by an interruption
		}
		m.Files = map[string]string{}
		if err := os.MkdirAll(filepath.Dir(m.Dir), 0o755); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(c.Dir, ".ship-new-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		for rel, data := range files {
			m.Files[rel] = digest(data)
			if err := os.MkdirAll(filepath.Dir(filepath.Join(tmp, rel)), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(tmp, rel), data, 0o644); err != nil {
				return err
			}
		}
		if err := os.Chmod(tmp, 0o755); err != nil {
			return err
		}
		// Between the two moves there is no folder, which the next connect or undo expects.
		if err := os.RemoveAll(m.Dir); err != nil {
			return err
		}
		if err := m.save(c.Home); err != nil {
			return err
		}
		return os.Rename(tmp, m.Dir)
	})
}

// unedited reports whether the folder holds exactly what SHIP wrote, or nothing.
func (m *ClaudeManifest) unedited() (bool, error) {
	if !exists(m.Dir) {
		return true, nil
	}
	seen, same := 0, true
	err := filepath.WalkDir(m.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(m.Dir, p)
		b, err := os.ReadFile(p)
		seen++
		same = same && err == nil && d.Type().IsRegular() && m.Files[filepath.ToSlash(rel)] == digest(b)
		return nil
	})
	return same && seen == len(m.Files), err
}

const shortSetting = `"skillOverrides": {"ship-local": "off"}`

// shortCommand turns Claude Code's own /ship off, by adding text to the owner's settings and
// leaving every other character as it is.
func (c *Claude) shortCommand(m *ClaudeManifest) error {
	if !c.Short {
		return nil
	}
	path := filepath.Join(c.Dir, "settings.json")
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	perm := os.FileMode(0o600)
	text, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		text = []byte("{}\n")
	} else if err != nil {
		return err
	} else if st, err := os.Stat(path); err == nil {
		perm = st.Mode().Perm()
	}
	var now struct {
		SkillOverrides map[string]any `json:"skillOverrides"`
	}
	if err := json.Unmarshal(text, &now); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if v, set := now.SkillOverrides["ship-local"]; v == "off" {
		return nil
	} else if set || now.SkillOverrides != nil {
		c.say("leave %s, which already has skillOverrides: add \"ship-local\": \"off\" there yourself and /ship starts SHIP", path)
		return nil
	}
	at := bytes.IndexByte(text, '{') + 1
	insert := "\n  " + shortSetting
	if rest := bytes.TrimSpace(text[at:]); rest[0] != '}' {
		insert += ","
	} else {
		insert += "\n"
	}
	return c.do("turn off Claude Code's own /ship in "+path, func() error {
		m.Settings, m.Inserted = path, insert
		if err := m.save(c.Home); err != nil {
			return err
		}
		return fsx.WriteFileAtomic(path, []byte(string(text[:at])+insert+string(text[at:])), perm)
	})
}

// Undo removes what Install wrote and puts back what it moved. It may be run again after an
// interruption.
func (c *Claude) Undo() ([]string, error) {
	unlock, err := c.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	m, err := LoadClaude(c.Home)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("SHIP isn't connected to Claude Code: nothing to undo")
	}
	for _, step := range []func(*ClaudeManifest) error{c.undoSettings, c.undoFolder, c.undoBinary} {
		if err := step(m); err != nil {
			return c.acts, fmt.Errorf("%w (run --undo again to finish)", err)
		}
	}
	if c.Dry {
		return c.acts, nil
	}
	return c.acts, os.Remove(claudeManifestPath(c.Home))
}

func (c *Claude) undoSettings(m *ClaudeManifest) error {
	if m.Settings == "" {
		return nil
	}
	text, err := os.ReadFile(m.Settings)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	before := strings.Replace(string(text), m.Inserted, "", 1)
	if before == string(text) || !json.Valid([]byte(before)) {
		if strings.Contains(string(text), `"ship-local"`) {
			c.say("leave %s, which changed since: remove \"ship-local\" from skillOverrides to get Claude Code's own /ship back", m.Settings)
		}
		return nil
	}
	return c.do("turn Claude Code's own /ship back on in "+m.Settings, func() error {
		if before == "{}\n" {
			return os.Remove(m.Settings)
		}
		st, err := os.Stat(m.Settings)
		if err != nil {
			return err
		}
		return fsx.WriteFileAtomic(m.Settings, []byte(before), st.Mode().Perm())
	})
}

func (c *Claude) undoFolder(m *ClaudeManifest) error {
	moved := m.Moved != "" && exists(m.Moved)
	same, err := m.unedited()
	switch aside := c.backup(); {
	case err != nil || !exists(m.Dir):
	case same:
		err = c.do("remove "+m.Dir, func() error { return os.RemoveAll(m.Dir) })
	case m.Files != nil && (moved || m.Moved == ""): // else it is the owner's own again
		err = c.do(fmt.Sprintf("move %s, which was edited since, to %s", m.Dir, aside), func() error { return move(m.Dir, aside) })
	}
	if err != nil {
		return err
	}
	if !moved {
		return nil
	}
	return c.do("put back the earlier "+m.Dir, func() error { return move(m.Moved, m.Dir) })
}

// undoBinary removes the binary and the ship command, unless Antigravity has SHIP too.
func (c *Claude) undoBinary(m *ClaudeManifest) error {
	if _, antigravity, err := loadManifest(c.Home); err != nil || antigravity {
		return err
	}
	if target, err := os.Readlink(m.Link); m.Link != "" && err == nil && target == m.Pinned {
		if err := c.do("remove "+m.Link, func() error { return os.Remove(m.Link) }); err != nil {
			return err
		}
	}
	return c.do("remove "+m.Pinned, func() error { return removeIfExists(m.Pinned) })
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Rename(from, to)
}
