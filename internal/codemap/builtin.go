package codemap

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/policy"
)

// listFiles returns tracked and untracked, non-ignored files of the checkout (at most
// maxPaths), without scratch notes, generated files and binaries by name.
func listFiles(ctx context.Context, root string, scratch []string) ([]string, bool, error) {
	c := exec.CommandContext(ctx, "git", "ls-files", "-z", "-c", "-o", "--exclude-standard")
	c.Dir = root
	c.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	out, err := c.Output()
	if err != nil {
		return nil, false, fmt.Errorf("git ls-files: %v", err)
	}
	var files []string
	partial := false
	seen := map[string]bool{}
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" || seen[f] || skipPath(f) {
			continue
		}
		seen[f] = true
		matched := false
		for _, g := range scratch {
			if policy.MatchGlob(g, f) {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if len(files) == maxPaths {
			partial = true
			break
		}
		files = append(files, f)
	}
	return files, partial, nil
}

var (
	generatedDirs = []string{"node_modules/", "dist/", "build/", "vendor/", "coverage/", "out/", "target/", ".next/", ".ship/", ".agents/", ".git/", "graphify-out/", "__pycache__/", ".venv/", "venv/"}
	binaryExt     = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true, ".pdf": true, ".zip": true, ".gz": true, ".tgz": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true, ".mp3": true, ".mp4": true, ".wasm": true, ".exe": true, ".so": true, ".dylib": true, ".jar": true, ".class": true, ".pyc": true, ".bin": true, ".db": true, ".sqlite": true}
	lockFiles     = map[string]bool{"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "go.sum": true, "Cargo.lock": true, "poetry.lock": true, "composer.lock": true}
	// Files whose content is sampled for declarations and selectors. Others match by path.
	codeExt = map[string]bool{".go": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true, ".py": true, ".rb": true, ".rs": true, ".java": true, ".kt": true, ".dart": true, ".swift": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".cs": true, ".php": true, ".html": true, ".htm": true, ".css": true, ".scss": true, ".vue": true, ".svelte": true, ".sh": true}
)

func skipPath(f string) bool {
	low := strings.ToLower(f)
	for _, d := range generatedDirs {
		if strings.HasPrefix(low, d) || strings.Contains(low, "/"+d) {
			return true
		}
	}
	base := filepath.Base(f)
	if lockFiles[base] || strings.HasSuffix(low, ".min.js") || strings.HasSuffix(low, ".min.css") || strings.HasSuffix(low, ".map") {
		return true
	}
	return binaryExt[strings.ToLower(filepath.Ext(f))]
}

var (
	reWord  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*`)
	reCamel = regexp.MustCompile(`[A-Z]?[a-z0-9]+|[A-Z]+(?:[^a-z]|$)`)
	reDecl  = []*regexp.Regexp{
		regexp.MustCompile(`\bfunc\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)`),
		regexp.MustCompile(`\b(?:def|class|fn|function|interface|type|struct|enum)\s+([A-Za-z_$][\w$]*)`),
		regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=`),
		regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:async\s+)?([A-Za-z_$][\w$]*)\s*\([^)]*\)\s*\{`),
		regexp.MustCompile(`(?m)^\s*([A-Za-z_$][\w$]*)\s*:\s*(?:async\s*)?(?:function|\()`),
	}
	reHTMLAttr = regexp.MustCompile(`\b(?:id|class|name|for|data-[\w-]+)\s*=\s*["']([^"']{1,120})["']`)
	reSelector = regexp.MustCompile(`(?:querySelector(?:All)?|getElementById|getElementsByClassName|closest|matches)\(\s*["'` + "`" + `]([^"'` + "`" + `]{1,120})["'` + "`" + `]`)
	reCSSSel   = regexp.MustCompile(`(?m)^\s*([.#][\w-][^{,]{0,80})[{,]`)
	reStorage  = regexp.MustCompile(`\b(localStorage|sessionStorage|indexedDB|IDBDatabase|sqlite3?|SharedPreferences|AsyncStorage|writeFile|readFile|os\.WriteFile|json\.dump|pickle)\b`)
)

var stopwords = map[string]bool{"the": true, "and": true, "for": true, "are": true, "was": true, "were": true, "with": true, "that": true, "this": true, "from": true, "into": true, "when": true, "then": true, "than": true, "what": true, "where": true, "which": true, "who": true, "how": true, "why": true, "does": true, "did": true, "not": true, "but": true, "all": true, "any": true, "can": true, "could": true, "should": true, "would": true, "will": true, "have": true, "has": true, "had": true, "its": true, "our": true, "your": true, "you": true, "they": true, "them": true, "their": true, "there": true, "here": true, "make": true, "made": true, "add": true, "adds": true, "added": true, "fix": true, "fixed": true, "please": true, "need": true, "needs": true, "want": true, "also": true, "just": true, "like": true, "some": true, "show": true, "shows": true, "use": true, "using": true, "used": true, "get": true, "set": true, "new": true, "old": true, "file": true, "files": true, "code": true, "app": true, "work": true, "works": true, "working": true, "broken": true, "break": true, "breaks": true, "bug": true, "issue": true, "problem": true, "missing": true, "page": true, "after": true, "before": true, "again": true, "still": true, "now": true, "one": true, "two": true, "out": true, "off": true, "about": true, "ship": true, "build": true, "debug": true, "answer": true, "design": true, "review": true, "back": true, "only": true, "each": true, "every": true, "way": true, "thing": true, "things": true, "see": true, "look": true, "find": true, "tell": true, "know": true, "lets": true, "let": true}

// synonyms widen a request word to words code tends to use for it.
var synonyms = map[string][]string{
	"persist":   {"storage", "store", "save", "load", "localstorage", "database"},
	"persisted": {"storage", "store", "save", "load", "localstorage", "database"},
	"persists":  {"storage", "store", "save", "load", "localstorage", "database"},
	"saved":     {"save", "storage", "store"},
	"stored":    {"store", "storage", "save"},
	"remember":  {"storage", "store", "save"},
	"reload":    {"load", "storage", "init"},
	"style":     {"css", "styles"},
	"styling":   {"css", "styles"},
	"login":     {"auth", "session"},
	"signin":    {"auth", "session"},
	"counter":   {"count"},
	"counts":    {"count"},
	"total":     {"count", "total"},
	"stats":     {"metric", "count", "stat"},
	"metrics":   {"metric", "count", "stat"},
	"overdue":   {"due", "date"},
	"deadline":  {"due", "date"},
}

// words splits text into lowercase words, including camelCase and kebab parts.
func words(s string) []string {
	var out []string
	for _, w := range reWord.FindAllString(s, -1) {
		parts := reCamel.FindAllString(w, -1)
		if len(parts) > 1 {
			out = append(out, strings.ToLower(w))
		}
		for _, p := range parts {
			out = append(out, strings.ToLower(p))
		}
		if len(parts) == 0 {
			out = append(out, strings.ToLower(w))
		}
	}
	return out
}

// Terms are the request's search words, with synonyms.
func Terms(request string) []string {
	var out []string
	add := func(w string) {
		if len(w) >= 3 && !stopwords[w] && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	// A word written as a name (`Add`, Add() or a capital mid-sentence, as in "Fix Add:")
	// is kept even when it is also a stopword: it names code.
	for _, loc := range reWord.FindAllStringIndex(request, -1) {
		if w := request[loc[0]:loc[1]]; namedInText(request, loc[0], loc[1]) && len(w) >= 3 {
			if lw := strings.ToLower(w); !slices.Contains(out, lw) {
				out = append(out, lw)
			}
		}
	}
	for _, w := range words(request) {
		add(w)
		for _, s := range synonyms[w] {
			add(s)
		}
	}
	return out
}

// namedInText reports whether request[i:j] is written as a code name: in backticks,
// followed by "(", or capitalised but not at the start of a sentence.
func namedInText(request string, i, j int) bool {
	if i > 0 && request[i-1] == '`' || j < len(request) && (request[j] == '`' || request[j] == '(') {
		return true
	}
	if request[i] < 'A' || request[i] > 'Z' {
		return false
	}
	k := i - 1
	for k >= 0 && (request[k] == ' ' || request[k] == '\t' || request[k] == '"' || request[k] == '\'') {
		k--
	}
	return k >= 0 && !strings.ContainsRune(".!?:;\n", rune(request[k]))
}

// Overlap counts the search terms two requests share (M2.8), to spot a new request that
// repeats an open item.
func Overlap(a, b string) int {
	tb := Terms(b)
	n := 0
	for _, t := range Terms(a) {
		if slices.ContainsFunc(tb, func(u string) bool { return match(t, u) }) {
			n++
		}
	}
	return n
}

// match reports whether a request term and a code word name the same thing: equal, or
// one a prefix of the other when both have at least four letters (todo/todos).
func match(term, word string) bool {
	if term == word {
		return true
	}
	if len(term) < 4 || len(word) < 4 {
		return false
	}
	return strings.HasPrefix(term, word) || strings.HasPrefix(word, term)
}

type fileScore struct {
	path    string
	score   float64
	nameHit []string       // terms matched in the file name
	dirHit  []string       // terms matched in the directory
	decl    []string       // declarations or selectors that matched, as written
	at      map[string]int // M2.8: the line of each decl, when found
	storage string
	changed bool
}

func addOnce(list []string, s string, n int) []string {
	if len(list) < n && !slices.Contains(list, s) {
		return append(list, s)
	}
	return list
}

// Builtin ranks the checkout's files against the request.
func Builtin(ctx context.Context, opt Options) Result {
	res := Result{Source: "builtin"}
	terms := Terms(opt.Request)
	files, partial, err := listFiles(ctx, opt.Root, opt.Scratch)
	if err != nil {
		res.Notes = append(res.Notes, "builtin map unavailable: "+err.Error())
		return res
	}
	res.Partial = partial
	if len(terms) == 0 {
		return res
	}
	wantTests := slices.ContainsFunc(terms, func(t string) bool { return match(t, "test") || match(t, "spec") })
	persist := slices.ContainsFunc(terms, func(t string) bool { return t == "storage" })
	budget := maxTotalBytes
	var scored []fileScore
	for _, f := range files {
		if ctx.Err() != nil {
			res.Partial = true
			break
		}
		fs := fileScore{path: f, changed: slices.Contains(opt.Changed, f)}
		dir, base := filepath.Split(f)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		for _, t := range terms {
			for _, w := range words(stem) {
				if match(t, w) {
					fs.nameHit = addOnce(fs.nameHit, t, 4)
				}
			}
			for _, w := range words(dir) {
				if match(t, w) {
					fs.dirHit = addOnce(fs.dirHit, t, 4)
				}
			}
		}
		fs.score += 4*float64(len(fs.nameHit)) + 2*float64(len(fs.dirHit))
		ext := strings.ToLower(filepath.Ext(f))
		if codeExt[ext] && budget > 0 {
			text, n := sample(filepath.Join(opt.Root, f), min(maxFileBytes, budget))
			budget -= n
			if budget <= 0 {
				res.Partial = true
			}
			if text != "" {
				hits := contentHits(text, ext, terms)
				for _, h := range hits {
					fs.decl = addOnce(fs.decl, h, 3)
				}
				fs.at = lineOf(text, fs.decl)
				weight := 1.0
				if ext == ".css" || ext == ".scss" {
					weight = 0.5 // styles match many words; read them only when they lead
				}
				fs.score += weight * float64(min(len(hits), 6))
				if persist {
					if m := reStorage.FindString(text); m != "" {
						fs.storage = m
						fs.score += 3
					}
				}
			}
		}
		if fs.score == 0 {
			continue
		}
		if fs.changed {
			fs.score += 2
		}
		if !wantTests && isTest(f) {
			fs.score *= 0.6
		}
		scored = append(scored, fs)
	}
	var cs []Candidate
	for _, s := range scored {
		cs = append(cs, Candidate{Path: s.path, Score: s.score, Reason: s.reason()})
	}
	res.Candidates = top(cs)
	return res
}

func (s fileScore) reason() string {
	var parts []string
	if len(s.nameHit) > 0 {
		parts = append(parts, "name matches "+quoteList(s.nameHit))
	} else if len(s.dirHit) > 0 {
		parts = append(parts, "folder matches "+quoteList(s.dirHit))
	}
	if s.storage != "" {
		parts = append(parts, "uses "+s.storage)
	}
	if len(s.decl) > 0 {
		q := make([]string, len(s.decl))
		for i, d := range s.decl {
			q[i] = "`" + d + "`"
			if n := s.at[d]; n > 0 {
				q[i] += fmt.Sprintf(" (L%d)", n)
			}
		}
		parts = append(parts, "has "+strings.Join(q, ", "))
	}
	if s.changed {
		parts = append(parts, "changed in the working tree")
	}
	return strings.Join(parts, "; ")
}

// lineOf finds the 1-based line of each name's first occurrence in text.
func lineOf(text string, names []string) map[string]int {
	at := map[string]int{}
	for _, n := range names {
		if i := strings.Index(text, strings.TrimSuffix(n, "…")); i >= 0 {
			at[n] = strings.Count(text[:i], "\n") + 1
		}
	}
	return at
}

func quoteList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = "`" + x + "`"
	}
	return strings.Join(q, ", ")
}

// IsTest reports whether a path looks like a test file.
func IsTest(p string) bool { return isTest(p) }

func isTest(p string) bool {
	low := strings.ToLower(p)
	return strings.Contains(low, "_test.") || strings.Contains(low, ".test.") || strings.Contains(low, ".spec.") ||
		strings.HasPrefix(low, "test/") || strings.HasPrefix(low, "tests/") || strings.Contains(low, "/test/") || strings.Contains(low, "/tests/") || strings.Contains(low, "__tests__/")
}

// sample reads up to n bytes of a regular file without following symlinks. Binary
// content gives "".
func sample(path string, n int) (string, int) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", 0
	}
	f, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, int64(n)))
	if bytes.IndexByte(b, 0) >= 0 {
		return "", len(b)
	}
	return string(b), len(b)
}

// contentHits lists declarations, HTML attributes and selectors whose words match a term.
func contentHits(text, ext string, terms []string) []string {
	var names []string
	collect := func(re *regexp.Regexp) {
		for _, m := range re.FindAllStringSubmatch(text, 400) {
			names = append(names, strings.TrimSpace(m[1]))
		}
	}
	switch ext {
	case ".html", ".htm", ".vue", ".svelte":
		collect(reHTMLAttr)
		collect(reSelector)
		for _, re := range reDecl {
			collect(re)
		}
	case ".css", ".scss":
		collect(reCSSSel)
	default:
		for _, re := range reDecl {
			collect(re)
		}
		collect(reSelector)
	}
	var hits []string
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		for _, t := range terms {
			if slices.ContainsFunc(words(n), func(w string) bool { return match(t, w) }) {
				hits = append(hits, clip(n, 48))
				break
			}
		}
	}
	return hits
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
