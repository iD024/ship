package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// SettingsFile in the store root holds the owner's `ship debug on|off` choices.
const SettingsFile = "debug.json"

// AutoOff is how long `ship debug on --full` or `--deep` stays on.
const AutoOff = 24 * time.Hour

// Settings are the owner's debug switches. The zero value is the default: the trace on,
// full answers and the flight recorder off.
type Settings struct {
	Off       bool      `json:"off,omitempty"`        // `ship debug off`: no trace lines anywhere
	FullUntil time.Time `json:"full_until,omitempty"` // store each answer's whole text until then
	DeepUntil time.Time `json:"deep_until,omitempty"` // keep the runtime flight recorder until then
}

// Full reports whether whole answers are kept at now.
func (s Settings) Full(now time.Time) bool { return !s.Off && now.Before(s.FullUntil) }

// Deep reports whether the flight recorder is on at now.
func (s Settings) Deep(now time.Time) bool { return !s.Off && now.Before(s.DeepUntil) }

// LoadSettings reads home/debug.json; a missing or unreadable file is the default.
func LoadSettings(home string) Settings {
	var s Settings
	if b, err := os.ReadFile(filepath.Join(home, SettingsFile)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// SaveSettings writes home/debug.json.
func SaveSettings(home string, s Settings) error {
	if err := fsx.MkdirPrivate(home); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return fsx.WriteFileAtomic(filepath.Join(home, SettingsFile), append(b, '\n'), 0o600)
}

type cached struct {
	at time.Time
	s  Settings
}

var settingsCache sync.Map // home -> cached

// CachedSettings is LoadSettings read at most once a second per home, so a busy server
// pays almost nothing per call.
func CachedSettings(home string) Settings {
	now := time.Now()
	if c, ok := settingsCache.Load(home); ok && now.Sub(c.(cached).at) < time.Second {
		return c.(cached).s
	}
	s := LoadSettings(home)
	settingsCache.Store(home, cached{at: now, s: s})
	return s
}

var projectOff sync.Map // repository root -> cached

// ProjectOff reports whether root/.ship/project.json says "trace": false (cached for a
// second per root).
func ProjectOff(root string) bool {
	if root == "" {
		return false
	}
	now := time.Now()
	if c, ok := projectOff.Load(root); ok && now.Sub(c.(cachedBool).at) < time.Second {
		return c.(cachedBool).v
	}
	v := false
	if b, err := os.ReadFile(filepath.Join(root, ".ship", "project.json")); err == nil && strings.Contains(string(b), `"trace"`) {
		var p struct {
			Trace *bool `json:"trace"`
		}
		if json.Unmarshal(b, &p) == nil && p.Trace != nil && !*p.Trace {
			v = true
		}
	}
	projectOff.Store(root, cachedBool{at: now, v: v})
	return v
}

type cachedBool struct {
	at time.Time
	v  bool
}

// FullDir is where whole answers go when `ship debug on --full` is set.
const FullDir = "trace-full"

// AppendFull stores one answer's whole text in dir/trace-full/<date>.jsonl, keyed by its
// hash. Best-effort, like Append.
func AppendFull(dir string, l Line, text string) {
	if dir == "" || Off() {
		return
	}
	defer func() { _ = recover() }()
	fd := filepath.Join(dir, FullDir)
	if fsx.MkdirPrivate(fd) != nil {
		return
	}
	rec := struct {
		TS   time.Time `json:"ts"`
		Item string    `json:"item,omitempty"`
		Tool string    `json:"tool,omitempty"`
		Sha  string    `json:"sha"`
		Text string    `json:"text"`
	}{l.TS.UTC(), l.Item, l.Tool, Hash(text), text}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	f, err := os.OpenFile(filepath.Join(fd, l.TS.UTC().Format("2006-01-02")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}
