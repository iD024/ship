// Package spec turns a Markdown requirements file into an outline of numbered sections,
// and holds the rules for a plan made from it: parts, questions and their order. Every
// function is pure: no file or clock access.
package spec

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

// Section is one heading and what belongs under it.
type Section struct {
	ID    string `json:"id"`
	Level int    `json:"level"`
	Title string `json:"title,omitempty"`
	Path  string `json:"path"`
	Start int    `json:"start"` // 1-based, inclusive
	End   int    `json:"end"`   // 1-based, inclusive; includes child sections
	Hash  string `json:"hash"`  // the section's own lines (up to the next heading of any level)
	Bytes int    `json:"bytes,omitempty"`
}

// Marker is a line that looks unfinished.
type Marker struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Outline is the parsed structure of one file.
type Outline struct {
	Lines    int       `json:"lines"`
	Bytes    int       `json:"bytes"`
	SHA      string    `json:"sha"`
	Sections []Section `json:"sections"`
	Markers  []Marker  `json:"markers,omitempty"`
	// Warnings are structure problems that need no question, e.g. an unclosed code fence.
	Warnings []Marker `json:"warnings,omitempty"`
}

// Find returns the section with this id.
func (o Outline) Find(id string) *Section {
	for i := range o.Sections {
		if o.Sections[i].ID == id {
			return &o.Sections[i]
		}
	}
	return nil
}

var (
	reHeading = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	reFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	reMarkers = []*regexp.Regexp{
		regexp.MustCompile(`\[NEEDS CLARIFICATION`),
		regexp.MustCompile(`\bTBD\b`),
		regexp.MustCompile(`\bTODO\b`),
		regexp.MustCompile(`\?\?\?`),
		regexp.MustCompile(`\(\?\)`),
	}
)

type heading struct {
	line  int // 0-based index into lines
	level int
	title string
}

// Parse reads a Markdown document. Headings are ATX only ("## Title") and are ignored
// inside fenced code blocks; so are markers.
func Parse(data []byte) (Outline, error) {
	sum := sha256.Sum256(data)
	o := Outline{Bytes: len(data), SHA: hex.EncodeToString(sum[:])}
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1] // a trailing newline is not another line
	}
	o.Lines = len(lines)

	var heads []heading
	fenceCh, fenceLen, fenceLine := byte(0), 0, 0
	for i, l := range lines {
		if m := reFence.FindStringSubmatch(l); m != nil {
			ch, n := m[1][0], len(m[1])
			switch {
			case fenceCh == 0:
				if ch == '`' && strings.Contains(m[2], "`") {
					break // an inline code span, not a fence
				}
				fenceCh, fenceLen, fenceLine = ch, n, i+1
				continue
			case ch == fenceCh && n >= fenceLen && strings.TrimSpace(m[2]) == "":
				fenceCh, fenceLen = 0, 0
				continue
			}
		}
		if fenceCh != 0 {
			continue
		}
		if m := reHeading.FindStringSubmatch(l); m != nil && strings.TrimSpace(m[2]) != "" {
			heads = append(heads, heading{line: i, level: len(m[1]), title: strings.TrimSpace(m[2])})
		}
		for _, re := range reMarkers {
			if re.MatchString(l) {
				o.Markers = append(o.Markers, Marker{Line: i + 1, Text: clipRunes(strings.TrimSpace(l), 120)})
				break
			}
		}
	}

	if fenceCh != 0 {
		o.Warnings = append(o.Warnings, Marker{Line: fenceLine, Text: "unclosed code fence; headings after it are not counted"})
	}

	hash := func(from, to int) string { // 0-based, [from, to)
		var b strings.Builder
		for i := from; i < to; i++ {
			b.WriteString(strings.TrimRight(lines[i], " \t\r"))
			b.WriteByte('\n')
		}
		h := sha256.Sum256([]byte(b.String()))
		return hex.EncodeToString(h[:])[:16]
	}
	size := func(from, to int) int {
		n := 0
		for i := from; i < to; i++ {
			n += len(lines[i]) + 1
		}
		return n
	}
	first := o.Lines
	if len(heads) > 0 {
		first = heads[0].line
	}
	if strings.TrimSpace(strings.Join(lines[:first], "")) != "" {
		o.Sections = append(o.Sections, Section{ID: "S0", Level: 0, Title: "(preamble)", Path: "(preamble)", Start: 1, End: first, Hash: hash(0, first), Bytes: size(0, first)})
	}
	var stack []heading
	for k, h := range heads {
		for len(stack) > 0 && stack[len(stack)-1].level >= h.level {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, h)
		var path []string
		for _, a := range stack {
			path = append(path, a.title)
		}
		own := o.Lines
		if k+1 < len(heads) {
			own = heads[k+1].line
		}
		end := o.Lines
		for _, n := range heads[k+1:] {
			if n.level <= h.level {
				end = n.line
				break
			}
		}
		o.Sections = append(o.Sections, Section{
			ID: "S" + strconv.Itoa(k+1), Level: h.level, Title: h.title, Path: strings.Join(path, " > "),
			Start: h.line + 1, End: end, Hash: hash(h.line, own), Bytes: size(h.line, end),
		})
	}
	return o, nil
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Match pairs each section of old with the section of now that has the same path (the
// nth section with a repeated path matches the nth one). Sections whose path is gone have
// no entry.
func Match(old, now Outline) map[string]Section {
	idx := map[string][]Section{}
	for _, s := range now.Sections {
		idx[s.Path] = append(idx[s.Path], s)
	}
	seen := map[string]int{}
	out := map[string]Section{}
	for _, s := range old.Sections {
		n := seen[s.Path]
		seen[s.Path]++
		if cands := idx[s.Path]; n < len(cands) {
			out[s.ID] = cands[n]
		}
	}
	return out
}

// Drift compares two outlines of the same file. The result maps each old section id to
// "changed" (its own lines differ) or "removed" (its path is gone); unchanged sections
// are absent.
func Drift(old, now Outline) map[string]string {
	m := Match(old, now)
	out := map[string]string{}
	for _, s := range old.Sections {
		switch c, ok := m[s.ID]; {
		case !ok:
			out[s.ID] = "removed"
		case c.Hash != s.Hash:
			out[s.ID] = "changed"
		}
	}
	return out
}
