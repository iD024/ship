// Package fsx holds small filesystem helpers: private dirs, atomic writes, locks and process liveness.
package fsx

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// MkdirPrivate creates dir (and parents) with mode 0700.
func MkdirPrivate(dir string) error {
	return os.MkdirAll(dir, 0o700)
}

// WriteFileAtomic writes data to a temp file in the same dir, fsyncs it and renames it over path.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Lock is an exclusive advisory lock on a file (flock). Released by Unlock or process exit.
type Lock struct{ f *os.File }

// LockFile takes an exclusive flock on path, creating it if needed. It blocks until the lock is free.
func LockFile(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &Lock{f: f}, nil
}

// Unlock releases the lock.
func (l *Lock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// ProcStart returns the start time (clock ticks since boot) of pid from /proc, or "" if pid is not running.
func ProcStart(pid int) string {
	if pid <= 0 {
		return ""
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	s := string(b)
	// comm may contain spaces; fields after the last ')' are fixed.
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return ""
	}
	f := strings.Fields(s[i+1:])
	// f[0]=state (field 3), starttime is field 22 => f[19]
	if len(f) < 20 {
		return ""
	}
	if f[0] == "Z" || f[0] == "X" {
		return ""
	}
	return f[19]
}

// Alive reports whether pid is running and (if start != "") is the same process that had that start time.
func Alive(pid int, start string) bool {
	got := ProcStart(pid)
	if got == "" {
		return false
	}
	return start == "" || got == start
}

// GroupMembers returns the pids whose process group is pgid (excluding zombies).
func GroupMembers(pgid int) []int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		// f[0]=state, f[1]=ppid, f[2]=pgrp
		if len(f) < 3 || f[0] == "Z" || f[0] == "X" {
			continue
		}
		if g, _ := strconv.Atoi(f[2]); g == pgid {
			out = append(out, pid)
		}
	}
	return out
}

// GitDurable makes a git command SHIP runs force what it writes to disk: loose
// objects, packs and refs. Git leaves loose objects to the page cache by default, so a
// power cut could empty a commit SHIP had already reported. "batch" writes a bulk add's
// objects out together and flushes once, so a large snapshot costs one flush, not one per
// file. Only SHIP's own calls carry it; the owner's git config is never changed. A git too
// old for these settings ignores them.
var GitDurable = []string{"-c", "core.fsync=loose-object,pack,pack-metadata,reference", "-c", "core.fsyncMethod=batch"}

// maxJSONLine bounds one line of a log; a longer one is skipped, not fatal.
const maxJSONLine = 4 << 20

// JSONLines calls each with every line of the log at path, without the NUL bytes a crash
// leaves where unsynced lines were. A line that is cut short or too long doesn't stop the
// lines behind it; each decides what a line it can't parse means. A missing file has none.
func JSONLines(path string, each func(line []byte)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	var line []byte
	long := false
	for {
		b, err := r.ReadSlice('\n')
		if len(line) == 0 {
			b = bytes.TrimLeft(b, "\x00")
		}
		if long = long || len(line)+len(b) > maxJSONLine; !long {
			line = append(line, b...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if line = bytes.Trim(line, "\x00 \t\r\n"); !long && len(line) > 0 {
			each(line)
		}
		line, long = line[:0], false
		if err != nil {
			return
		}
	}
}
