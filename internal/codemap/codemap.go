// Package codemap suggests where to start reading for a request (M2.7).
//
// ship_start attaches up to three repository-relative candidate files, each with one
// reason, so the Lead reads the right files first instead of the whole project. The
// map is a hint, never a limit and never proof: a candidate list can be empty or wrong,
// and the Lead may read anything else it needs.
//
// Sources: the built-in ranker (paths, declarations and HTML/CSS/JS selectors matched
// against the request), graphify's graph.json, or codebase-memory's CLI. The project
// chooses with .ship/project.json {"context":{"provider":"auto|builtin|graphify|
// codebase-memory|off"}}; absent means builtin. A provider that fails, times out or
// isn't available falls back to builtin with a one-line note. Every path a provider
// returns is checked against the files in the checkout; others are dropped and counted.
// Nothing here can block start, resume or the guard.
package codemap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Providers are the accepted values of context.provider.
var Providers = map[string]bool{"auto": true, "builtin": true, "graphify": true, "codebase-memory": true, "off": true}

// Candidate is one suggested file.
type Candidate struct {
	Path   string  `json:"path"`
	Reason string  `json:"reason"`
	Lines  int     `json:"lines,omitempty"` // M2.8: the file's length, so the Lead reads big files in ranges
	Score  float64 `json:"-"`
}

// Result is what a map source suggests.
type Result struct {
	Source     string      // builtin, graphify, codebase-memory, or "" when off
	Candidates []Candidate // best first, at most MaxCandidates
	Partial    bool        // the scan hit a cap
	Notes      []string    // fallbacks, staleness, dropped hints
	Dropped    int         // provider hints that didn't match a file in the checkout
}

// Options describe one lookup.
type Options struct {
	Root     string
	Request  string
	Provider string   // "" = builtin
	Scratch  []string // charter scratch globs: never suggested
	Changed  []string // paths changed in the working tree: ranked up
	Timeout  time.Duration
}

const (
	// MaxCandidates is how many files the briefing lists.
	MaxCandidates = 3
	maxPaths      = 2000
	maxFileBytes  = 64 << 10
	maxTotalBytes = 1 << 20
	providerWait  = 5 * time.Second
)

// Find returns candidates for a request. It never fails: problems become notes.
func Find(ctx context.Context, opt Options) Result {
	r := find(ctx, opt)
	for i := range r.Candidates {
		r.Candidates[i].Lines = countLines(filepath.Join(opt.Root, r.Candidates[i].Path))
	}
	return r
}

// BigFile is the length from which the briefing asks for ranged reads.
const BigFile = 150

// countLines counts the lines of a regular file (no symlinks), reading at most 4 MiB; 0
// when it can't.
func countLines(path string) int {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 4<<20))
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func find(ctx context.Context, opt Options) Result {
	p := opt.Provider
	if p == "" {
		p = "builtin"
	}
	if p == "off" {
		return Result{}
	}
	if !Providers[p] {
		r := Builtin(ctx, opt)
		r.Notes = append(r.Notes, fmt.Sprintf("context provider %q is not supported (auto, builtin, graphify, codebase-memory or off); using builtin", p))
		return r
	}
	if p == "builtin" {
		return Builtin(ctx, opt)
	}
	wait := opt.Timeout
	if wait <= 0 {
		wait = providerWait
	}
	pctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var notes []string
	try := func(name string, f func(context.Context, Options, []string) (Result, error), files []string) (Result, bool) {
		r, err := f(pctx, opt, files)
		if err != nil {
			if errors.Is(pctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("no answer within %s", wait)
			}
			notes = append(notes, name+" map unavailable ("+err.Error()+")")
			return r, false
		}
		return r, len(r.Candidates) > 0 || name == p
	}
	files, partial, err := listFiles(ctx, opt.Root, opt.Scratch)
	if err != nil {
		r := Builtin(ctx, opt)
		r.Notes = append(r.Notes, "cannot list files for the "+p+" map: "+err.Error())
		return r
	}
	order := []string{p}
	if p == "auto" {
		order = nil
		if GraphifyPresent(opt.Root) {
			order = append(order, "graphify")
		}
		if CBMAvailable() {
			order = append(order, "codebase-memory")
		}
	}
	for _, name := range order {
		var r Result
		var ok bool
		switch name {
		case "graphify":
			r, ok = try(name, graphifyCandidates, files)
		case "codebase-memory":
			r, ok = try(name, cbmCandidates, files)
		}
		if ok {
			r.Partial = r.Partial || partial
			r.Notes = append(notes, r.Notes...)
			return r
		}
	}
	r := Builtin(ctx, opt)
	if p == "auto" && len(notes) == 0 {
		notes = append(notes, "auto: no fresh graphify graph or codebase-memory index for this repo")
	}
	r.Notes = append(notes, r.Notes...)
	return r
}

// Render is the briefing text for a result; "" when there is nothing to say.
func (r Result) Render() string {
	if r.Source == "" {
		return ""
	}
	var b strings.Builder
	switch {
	case len(r.Candidates) == 0:
		fmt.Fprintf(&b, "Likely files (%s map): none matched the request. Search for a named symbol or file instead of reading the whole project.", r.Source)
	default:
		fmt.Fprintf(&b, "Likely files (%s map; a starting point, not a limit; read these first):", r.Source)
		big := false
		for _, c := range r.Candidates {
			size := ""
			if c.Lines > 0 {
				size = fmt.Sprintf(" (%d lines)", c.Lines)
				big = big || c.Lines >= BigFile
			}
			fmt.Fprintf(&b, "\n- %s%s: %s", c.Path, size, c.Reason)
		}
		if big {
			fmt.Fprintf(&b, "\nRead files over %d lines in ranges around the named lines, not whole.", BigFile)
		}
	}
	if r.Partial {
		b.WriteString("\n(The scan stopped at its size cap; other files may match.)")
	}
	if r.Dropped > 0 {
		fmt.Fprintf(&b, "\n(Provider hints dropped: %d did not match a file in the checkout.)", r.Dropped)
	}
	for _, n := range r.Notes {
		b.WriteString("\n(" + n + ")")
	}
	return b.String()
}

// top sorts candidates and keeps the best MaxCandidates.
func top(cs []Candidate) []Candidate {
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].Score != cs[j].Score {
			return cs[i].Score > cs[j].Score
		}
		return cs[i].Path < cs[j].Path
	})
	if len(cs) > MaxCandidates {
		cs = cs[:MaxCandidates]
	}
	return cs
}
