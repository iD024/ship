package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iD024/ship/internal/spec"
)

// A number in the prose that counts the rows of a table ("39 lessons" next to
// a 38-row "Lesson map") is a gap the Lead must ask about or mark assumed.

type countMismatch struct {
	Line  int // 1-based line of the prose
	N     int // the number the prose gives
	Noun  string
	Table string // the table's heading
	Rows  int
}

func (m countMismatch) text() string {
	return fmt.Sprintf("line %d says %d %s, but the %q table has %d rows", m.Line, m.N, m.Noun, m.Table, m.Rows)
}

var (
	reHeadLine = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	reSepRow   = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
	reCountNP  = regexp.MustCompile(`\b([0-9]{1,4})\s+([A-Za-z][A-Za-z-]*)(?:\s+([A-Za-z][A-Za-z-]*))?`)
	reFenceLn  = regexp.MustCompile("^ {0,3}(```|~~~)")
	reWord     = regexp.MustCompile(`[A-Za-z]+`)
	reNumber   = regexp.MustCompile(`[0-9]+`)
)

// genericHeaders are column names too common to name what a table counts.
var genericHeaders = map[string]bool{"id": true, "name": true, "description": true, "notes": true, "note": true, "status": true, "type": true,
	"value": true, "key": true, "title": true, "item": true, "count": true, "no": true, "number": true, "row": true, "map": true, "table": true, "list": true, "the": true}

// oddNouns are nouns the endings below get wrong, each with the key of its singular.
var oddNouns = map[string]string{"children": "child", "people": "person", "men": "man", "women": "woman", "feet": "foot", "teeth": "tooth", "mice": "mouse",
	"indices": "index", "indexes": "index", "vertices": "vertex", "matrices": "matrix", "appendices": "appendix", "axes": "axis", "analyses": "analysis",
	"theses": "thesis", "crises": "crisis", "criteria": "criterion", "phenomena": "phenomenon", "data": "datum", "media": "medium", "quizzes": "quiz",
	"shelves": "shelf", "leaves": "leaf", "halves": "half", "knives": "knife", "lives": "life", "wives": "wife", "wolves": "wolf", "loaves": "loaf",
	"lens": "lens", "series": "series", "species": "species", "news": "news", "gas": "gas", "canvas": "canvas", "atlas": "atlas", "alias": "alias", "bias": "bias"}

// nounKey is one key for the singular and the plural of an English noun: "category" and
// "categories", "cache" and "caches". It is for comparing only, not a word to show.
func nounKey(w string) string {
	w = strings.ToLower(w)
	if k, ok := oddNouns[w]; ok {
		return k
	}
	ends := func(xs ...string) bool {
		return slices.ContainsFunc(xs, func(x string) bool { return strings.HasSuffix(w, x) })
	}
	switch {
	case len(w) > 4 && ends("ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 4 && ends("ie"):
		return w[:len(w)-2] + "y"
	case len(w) > 4 && ends("ses", "xes", "zes", "ches", "shes", "oes"):
		return w[:len(w)-2]
	case len(w) > 3 && ends("se", "xe", "ze", "che", "she", "oe"):
		return w[:len(w)-1]
	case len(w) > 3 && ends("s") && !ends("ss", "us", "is"):
		return w[:len(w)-1]
	}
	return w
}

type mdTable struct {
	Heading string
	Rows    int
	Nouns   map[string]bool // keys (nounKey) of the words of the heading and of the column headers
	From    int             // 1-based first line
	To      int
}

func cells(line string) []string {
	t := strings.Trim(strings.TrimSpace(line), "|")
	var out []string
	for _, c := range strings.Split(t, "|") {
		out = append(out, strings.TrimSpace(c))
	}
	return out
}

// markdownTables finds the tables outside code fences.
func markdownTables(lines []string) []mdTable {
	var out []mdTable
	heading, fenced := "", false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if reFenceLn.MatchString(l) {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if m := reHeadLine.FindStringSubmatch(l); m != nil {
			heading = m[1]
			continue
		}
		if !strings.Contains(l, "|") || i+1 >= len(lines) || !reSepRow.MatchString(lines[i+1]) || !strings.Contains(lines[i+1], "-") {
			continue
		}
		t := mdTable{Heading: heading, Nouns: map[string]bool{}, From: i + 1}
		words := []string{}
		for _, w := range reWord.FindAllString(heading, -1) {
			words = append(words, w)
		}
		heads := cells(l)
		j := i + 2
		var cols []map[string]bool
		for range heads {
			cols = append(cols, map[string]bool{})
		}
		for ; j < len(lines) && strings.Contains(lines[j], "|") && strings.TrimSpace(lines[j]) != ""; j++ {
			t.Rows++
			for k, c := range cells(lines[j]) {
				if k < len(cols) {
					cols[k][c] = true
				}
			}
		}
		// A column header names what the table counts only when its cells differ row
		// to row (a "Lesson" column), not when they repeat (a "Week" column).
		for k, c := range heads {
			if len(cols[k]) == t.Rows && t.Rows > 0 {
				for _, w := range reWord.FindAllString(c, -1) {
					words = append(words, w)
				}
			}
		}
		for _, w := range words {
			if s := nounKey(w); !genericHeaders[s] && len(s) > 2 {
				t.Nouns[s] = true
			}
		}
		t.To = j
		out = append(out, t)
		i = j - 1
	}
	return out
}

// countMismatches finds the prose numbers that name a table's contents and disagree with
// its row count. A number that some matching table does have is not a mismatch.
func countMismatches(text string) []countMismatch {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	tables := markdownTables(lines)
	if len(tables) == 0 {
		return nil
	}
	inTable := func(n int) bool {
		for _, t := range tables {
			if n >= t.From && n <= t.To {
				return true
			}
		}
		return false
	}
	var out []countMismatch
	seen := map[string]bool{}
	fenced := false
	for i, l := range lines {
		if reFenceLn.MatchString(l) {
			fenced = !fenced
			continue
		}
		if fenced || inTable(i+1) || reHeadLine.MatchString(l) {
			continue
		}
		for _, m := range reCountNP.FindAllStringSubmatch(l, -1) {
			n, _ := strconv.Atoi(m[1])
			if n < 3 {
				continue
			}
			for _, w := range m[2:] {
				if w == "" {
					continue
				}
				noun := nounKey(w)
				var match, exact bool
				var first *mdTable
				for ti := range tables {
					t := &tables[ti]
					if !t.Nouns[noun] {
						continue
					}
					match = true
					if first == nil {
						first = t
					}
					if t.Rows == n {
						exact = true
					}
				}
				if match && !exact {
					key := noun + ":" + m[1]
					if !seen[key] {
						seen[key] = true
						out = append(out, countMismatch{Line: i + 1, N: n, Noun: strings.ToLower(w), Table: first.Heading, Rows: first.Rows})
					}
				}
				if match {
					break
				}
			}
		}
	}
	return out
}

// unresolvedCounts are the mismatches no recorded gap speaks about: a gap whose text
// names the noun and one of the two numbers resolves it (asked or assumed).
func unresolvedCounts(root, specPath string, p spec.Plan) []countMismatch {
	if specPath == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(root, specPath))
	if err != nil {
		return nil
	}
	var out []countMismatch
	for _, m := range countMismatches(string(b)) {
		resolved := false
		for _, g := range p.Gaps {
			named := slices.ContainsFunc(reWord.FindAllString(g.Text, -1), func(w string) bool { return nounKey(w) == nounKey(m.Noun) })
			counted := slices.ContainsFunc(reNumber.FindAllString(g.Text, -1), func(n string) bool { return n == strconv.Itoa(m.N) || n == strconv.Itoa(m.Rows) })
			resolved = resolved || (named && counted)
		}
		if !resolved {
			out = append(out, m)
		}
	}
	return out
}

// countGapLines tells the Lead what to record, one line per unresolved mismatch.
func countGapLines(root, specPath string, p spec.Plan) []string {
	var out []string
	for _, m := range unresolvedCounts(root, specPath, p) {
		out = append(out, fmt.Sprintf("Count mismatch: %s. Record a gap naming %q and both numbers (line %d, kind contradiction; changes_build true to ask the user, false to assume): %s.", m.text(), m.Noun, m.Line, gapFileCall))
	}
	return out
}
