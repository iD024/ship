package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/record"
)

// CleanOldVersions removes the pinned SHIP binaries nothing uses any more.
func (e *Engine) CleanOldVersions(dry bool) (string, error) {
	if e.Actor != "user" {
		return "", errors.New("ship clean --old-versions is run by the user")
	}
	items, err := e.openItemBinaries()
	if err != nil {
		return "", err
	}
	o := connect.OldVersions{Home: e.Home, Gemini: host.GeminiBases(), Items: items, Dry: dry}
	if user, err := os.UserHomeDir(); err == nil {
		o.Link = filepath.Join(user, ".local", "bin", "ship")
	}
	out, err := o.Clean()
	if err != nil {
		return "", err
	}
	more, err := e.cleanBrowsers(dry)
	return out + more, err
}

// cleanBrowsers removes the browser packages that no installed version uses. A dry run
// goes by the binaries that are there now, so it may name fewer than the real one removes.
func (e *Engine) cleanBrowsers(dry bool) (string, error) {
	files, err := connect.PinnedFiles(e.Home)
	if err != nil {
		return "", err
	}
	dirs, err := journey.Unused(e.Home, func(version string) bool {
		return slices.ContainsFunc(files, func(f connect.PinnedFile) bool {
			m := rePinned.FindStringSubmatch(f.Name)
			return m != nil && m[1] == version
		})
	})
	if err != nil || len(dirs) == 0 {
		return "", err
	}
	out := "\nBrowser tools no installed version uses, removed:"
	if dry {
		out = "\nBrowser tools no installed version uses, to be removed:"
	}
	for _, d := range dirs {
		if !dry {
			if err := os.RemoveAll(d); err != nil {
				return "", err
			}
		}
		out += "\n  " + filepath.Base(d)
	}
	return out, nil
}

// openItemBinaries maps a pinned binary's name to the open items that used it last. An
// item doesn't record its binary, so this is the one the server log gives for the process
// holding the item, or else the one that was the newest when the item last changed. An
// item whose log can't be read counts as open.
func (e *Engine) openItemBinaries() (map[string][]string, error) {
	files, err := connect.PinnedFiles(e.Home)
	if err != nil {
		return nil, err
	}
	dirs, err := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", "it_*"))
	if err != nil {
		return nil, err
	}
	servers := e.readServers()
	out := map[string][]string{}
	for _, d := range dirs {
		evs, lease, err := record.Peek(d)
		var last time.Time
		switch {
		case err != nil:
			fi, serr := os.Stat(filepath.Join(d, "events.jsonl"))
			if serr != nil {
				return nil, err
			}
			last = fi.ModTime()
		case len(evs) == 0 || Terminal(Project(evs).Status):
			continue
		default:
			last = evs[len(evs)-1].TS
		}
		name := servedBy(servers, lease)
		if !slices.ContainsFunc(files, func(f connect.PinnedFile) bool { return f.Name == name }) {
			name = "" // unknown, or not a pinned one
			for _, f := range files {
				if name == "" && !f.Time.After(last) { // files are newest first
					name = f.Name
				}
			}
		}
		if name != "" {
			out[name] = append(out[name], filepath.Base(d))
		}
	}
	return out, nil
}

// servedBy is the name of the binary that ran as the lease's process, or "". A process id
// is reused, so only the last server started under it before the lease counts.
func servedBy(servers []serverLine, le *record.Lease) string {
	name := ""
	for _, l := range servers {
		if le != nil && l.PID == le.PID && l.Command != "" && !l.TS.After(le.Acquired) {
			name = filepath.Base(l.Command)
		}
	}
	return name
}
