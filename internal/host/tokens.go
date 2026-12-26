package host

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Antigravity keeps each conversation as conversations/<uuid>.db (SQLite). Two tables
// matter here: gen_metadata, one protobuf row per model call with its token usage, and
// trajectory_metadata_blob, one protobuf row naming the workspace, the creation time
// and the parent conversation (set for subagent conversations). The databases are read
// through the sqlite3 command line tool, read-only, and nothing is ever written.

// Usage is the summed token usage of the decodable rows of one conversation.
type Usage struct {
	Input, Output, CacheWrite, CacheRead, Thinking, Response int
	Rows                                                     int // rows that decoded
}

// Add folds o into u.
func (u *Usage) Add(o Usage) {
	u.Input += o.Input
	u.Output += o.Output
	u.CacheWrite += o.CacheWrite
	u.CacheRead += o.CacheRead
	u.Thinking += o.Thinking
	u.Response += o.Response
	u.Rows += o.Rows
}

// Conversation is one conversation of a workspace, with its agent's model calls summed.
type Conversation struct {
	ID, Parent, Workspace, Path string
	Agent, Title                string // a subagent conversation's agent name and title ("ship-builder", "SHIP Builder P5 T2")
	Created                     time.Time
	Usage                       Usage
	Claude                      bool // Claude Code's, not Antigravity's
}

const (
	maxDBs      = 200
	dbTimeout   = 5 * time.Second
	createdSlop = time.Hour
)

// Conversations returns the conversations of the workspace root created between from
// (less an hour) and to, with their summed usage, and one note.
func Conversations(root string, from, to time.Time) ([]Conversation, string) {
	convs, st := scan(conversationDirs(), root, from, to)
	claude := claudeConversations(ClaudeDir(), root, from, to)
	if len(claude) == 0 {
		return convs, st.note()
	}
	note := fmt.Sprintf("Claude Code conversations: %d found", len(claude))
	if len(convs) > 0 {
		note = st.note() + "; " + note
	}
	return append(convs, claude...), note
}

// scanStats are the counts behind the note.
type scanStats struct {
	dbs, queried, failed, found, rows, skipped int
	noSQLite                                   bool
}

func (s scanStats) note() string {
	switch {
	case s.noSQLite || (s.queried > 0 && s.failed == s.queried):
		return "Antigravity conversations: unknown (no sqlite3)"
	case s.dbs == 0 || s.found == 0:
		return "Antigravity conversations: not found"
	}
	return fmt.Sprintf("Antigravity conversations: %d found, %d rows decoded, %d skipped", s.found, s.rows, s.skipped)
}

// conversationDirs are the places conversation databases live: Antigravity's data
// directories under the home directory and, in WSL, under the Windows profiles.
func conversationDirs() []string {
	var out []string
	for _, base := range GeminiBases() {
		m, _ := filepath.Glob(filepath.Join(base, "antigravity*", "conversations"))
		out = append(out, m...)
	}
	return out
}

func scan(dirs []string, root string, from, to time.Time) ([]Conversation, scanStats) {
	var st scanStats
	type dbFile struct {
		path string
		mod  time.Time
	}
	var files []dbFile
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
				continue
			}
			fi, err := e.Info()
			if err != nil || fi.Size() == 0 || fi.ModTime().Before(from) {
				continue
			}
			files = append(files, dbFile{filepath.Join(d, e.Name()), fi.ModTime()})
		}
	}
	st.dbs = len(files)
	if len(files) == 0 {
		return nil, st
	}
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		st.noSQLite = true
		return nil, st
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > maxDBs {
		files = files[:maxDBs]
	}
	want := normWorkspace(root)
	seen := map[string]bool{}
	var out []Conversation
	for _, f := range files {
		st.queried++
		traj, err := queryHex(bin, f.path, "select hex(data) from trajectory_metadata_blob")
		if err != nil {
			st.failed++
			continue
		}
		c, ok := decodeTrajectory(traj)
		if !ok || normWorkspace(c.Workspace) != want || c.Created.IsZero() {
			continue
		}
		if c.Created.Before(from.Add(-createdSlop)) || c.Created.After(to) {
			continue
		}
		c.ID = strings.TrimSuffix(filepath.Base(f.path), ".db")
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		c.Path = f.path
		rows, err := queryHex(bin, f.path, "select hex(data) from gen_metadata order by idx")
		if err != nil {
			st.failed++
		}
		for _, r := range rows {
			if u, ok := decodeUsage(r); ok {
				c.Usage.Add(u)
				st.rows++
			} else {
				st.skipped++
			}
		}
		st.found++
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, st
}

// queryHex runs one read-only query that selects a single hex column and returns the
// decoded blobs, one per row.
func queryHex(bin, path, query string) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	uri := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro"
	out, err := exec.CommandContext(ctx, bin, "-readonly", "-batch", "-noheader", uri, query).Output()
	if err != nil {
		return nil, err
	}
	var rows [][]byte
	for _, l := range strings.Fields(string(out)) {
		if b, err := hex.DecodeString(l); err == nil {
			rows = append(rows, b)
		}
	}
	return rows, nil
}

// decodeTrajectory reads the first trajectory_metadata_blob row that parses.
func decodeTrajectory(rows [][]byte) (Conversation, bool) {
	for _, r := range rows {
		fs, err := parseFields(r)
		if err != nil {
			continue
		}
		var c Conversation
		if w := stringOf(fs, 7); strings.HasPrefix(w, "file://") {
			c.Workspace = w // subagent rows carry a different message in field 7
		} else {
			if w, ok := sub(fs, 1); ok {
				c.Workspace = stringOf(w, 1)
			}
		}
		if ts, ok := sub(fs, 2); ok {
			sec, _ := varintOf(ts, 1)
			ns, _ := varintOf(ts, 2)
			if sec > 0 {
				c.Created = time.Unix(int64(sec), int64(ns)).UTC()
			}
		}
		c.Parent = stringOf(fs, 5)
		// Field 6 is the root conversation (the parent's, in a subagent's), so a
		// conversation's own id is its file name; see scan.
		if a, ok := sub(fs, 8); ok {
			c.Agent, c.Title = stringOf(a, 1), stringOf(a, 2)
		}
		return c, true
	}
	return Conversation{}, false
}

// decodeUsage reads one gen_metadata row: the usage message is field 1, then 4. A row
// whose output total is not thinking plus response is skipped.
func decodeUsage(row []byte) (Usage, bool) {
	fs, err := parseFields(row)
	if err != nil {
		return Usage{}, false
	}
	m, ok := sub(fs, 1)
	if !ok {
		return Usage{}, false
	}
	u, ok := sub(m, 4)
	if !ok {
		return Usage{}, false
	}
	get := func(n int) uint64 { v, _ := varintOf(u, n); return v }
	if get(3) != get(9)+get(10) {
		return Usage{}, false
	}
	return Usage{Input: int(get(2)), Output: int(get(3)), CacheWrite: int(get(4)), CacheRead: int(get(5)), Thinking: int(get(9)), Response: int(get(10)), Rows: 1}, true
}

// normWorkspace reduces a file:// URI or a path to one comparable form: no scheme,
// cleaned, and a Windows drive path (C:\x or /C:/x) written as WSL's /mnt/c/x.
func normWorkspace(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "file://") {
		s = strings.TrimPrefix(s, "file://")
		if u, err := url.PathUnescape(s); err == nil {
			s = u
		}
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimPrefix(s, "/")
	if len(s) >= 2 && s[1] == ':' && (s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') {
		s = "mnt/" + strings.ToLower(s[:1]) + s[2:]
	}
	s = filepath.ToSlash(filepath.Clean("/" + s))
	if strings.HasPrefix(s, "/mnt/") {
		s = strings.ToLower(s)
	}
	return s
}
