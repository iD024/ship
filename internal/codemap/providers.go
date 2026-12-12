package codemap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ---------- graphify ----------

const graphPath = "graphify-out/graph.json"

// GraphifyPresent reports whether the checkout has a graphify graph.
func GraphifyPresent(root string) bool {
	fi, err := os.Stat(filepath.Join(root, graphPath))
	return err == nil && fi.Mode().IsRegular()
}

type graphNode struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	SourceFile string `json:"source_file"`
	Location   string `json:"source_location"`
}

type graphEdge struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"`
	Location string `json:"source_location"`
}

type graph struct {
	Nodes []graphNode `json:"nodes"`
	Links []graphEdge `json:"links"`
	Edges []graphEdge `json:"edges"`
}

const maxGraphBytes = 64 << 20

func loadGraph(root string) (*graph, error) {
	p := filepath.Join(root, graphPath)
	fi, err := os.Stat(p)
	if err != nil {
		return nil, errors.New("no " + graphPath)
	}
	if fi.Size() > maxGraphBytes {
		return nil, fmt.Errorf("%s is over %d MB", graphPath, maxGraphBytes>>20)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var g graph
	if err := json.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %v", graphPath, err)
	}
	if len(g.Nodes) == 0 {
		return nil, errors.New(graphPath + " has no nodes")
	}
	if len(g.Links) == 0 {
		g.Links = g.Edges
	}
	return &g, nil
}

// GraphifyFresh reports whether graph.json is newer than HEAD's commit and than every
// tracked file changed since HEAD. A stale graph may suggest files (labelled stale) but
// never supplies callers.
func GraphifyFresh(ctx context.Context, root string) bool {
	fi, err := os.Stat(filepath.Join(root, graphPath))
	if err != nil {
		return false
	}
	out, err := gitOut(ctx, root, "log", "-1", "--format=%ct")
	if err != nil {
		return false
	}
	if ct, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err != nil || fi.ModTime().Before(time.Unix(ct, 0)) {
		return false
	}
	changed, err := gitOut(ctx, root, "diff", "--name-only", "-z", "HEAD")
	if err != nil {
		return false
	}
	for _, f := range strings.Split(changed, "\x00") {
		if f == "" {
			continue
		}
		if cf, err := os.Lstat(filepath.Join(root, f)); err == nil && cf.ModTime().After(fi.ModTime()) {
			return false
		}
	}
	return true
}

func gitOut(ctx context.Context, root string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir = root
	c.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	b, err := c.Output()
	return string(b), err
}

// relPath turns a provider path into a checkout-relative one, or "".
func relPath(root, p string) string {
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(root, p)
		if err != nil {
			return ""
		}
		p = r
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if !filepath.IsLocal(p) {
		return ""
	}
	return p
}

func graphifyCandidates(ctx context.Context, opt Options, files []string) (Result, error) {
	g, err := loadGraph(opt.Root)
	if err != nil {
		return Result{}, err
	}
	res := Result{Source: "graphify"}
	if !GraphifyFresh(ctx, opt.Root) {
		res.Notes = append(res.Notes, "stale map: graphify-out/graph.json is older than the latest commit or a changed file")
	}
	terms := Terms(opt.Request)
	byFile := map[string]*Candidate{}
	labels := map[string][]string{}
	for _, n := range g.Nodes {
		path := relPath(opt.Root, n.SourceFile)
		hit := false
		for _, t := range terms {
			if slices.ContainsFunc(words(n.Label+" "+n.ID), func(w string) bool { return match(t, w) }) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if path == "" || !slices.Contains(files, path) {
			res.Dropped++
			continue
		}
		c := byFile[path]
		if c == nil {
			c = &Candidate{Path: path}
			byFile[path] = c
		}
		c.Score++
		if len(labels[path]) < 3 && !slices.Contains(labels[path], n.Label) {
			labels[path] = append(labels[path], clip(n.Label, 48))
		}
	}
	var cs []Candidate
	for p, c := range byFile {
		c.Reason = "graph nodes " + quoteList(labels[p])
		if slices.Contains(opt.Changed, p) {
			c.Score += 2
			c.Reason += "; changed in the working tree"
		}
		cs = append(cs, *c)
	}
	res.Candidates = top(cs)
	return res, nil
}

var reLine = regexp.MustCompile(`\d+`)

// GraphifyCallers returns "path:line" call sites of symbol from a fresh graph, as the
// graph recorded them (the caller of the review packet re-checks each one against the
// frozen tree).
func GraphifyCallers(ctx context.Context, root, symbol string, limit int) ([]Site, error) {
	if !GraphifyFresh(ctx, root) {
		return nil, errors.New("graphify map is stale")
	}
	g, err := loadGraph(root)
	if err != nil {
		return nil, err
	}
	targets := map[string]bool{}
	nodes := map[string]graphNode{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
		if n.Label == symbol || n.Label == symbol+"()" || strings.HasSuffix(n.ID, "."+symbol) || strings.HasSuffix(n.ID, "_"+strings.ToLower(symbol)) {
			targets[n.ID] = true
		}
	}
	var out []Site
	for _, e := range g.Links {
		if !targets[e.Target] || (e.Relation != "calls" && e.Relation != "uses" && e.Relation != "references") {
			continue
		}
		src := nodes[e.Source]
		path := relPath(root, src.SourceFile)
		if path == "" {
			continue
		}
		loc := e.Location
		if loc == "" {
			loc = src.Location
		}
		line, _ := strconv.Atoi(reLine.FindString(loc))
		out = append(out, Site{Path: path, Line: line, Symbol: symbol, Source: "graphify"})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Site is one provider-reported call site.
type Site struct {
	Path   string // repository-relative; "" when the provider gives only a name
	Line   int
	Caller string // the calling function's name, when known
	Symbol string
	Source string
}

// ---------- codebase-memory ----------

const cbmBinary = "codebase-memory-mcp"

// CBMAvailable reports whether codebase-memory's CLI is on PATH.
func CBMAvailable() bool {
	_, err := exec.LookPath(cbmBinary)
	return err == nil
}

// cbmProject is codebase-memory's project name for a checkout: its path with the
// separators turned into dashes.
func cbmProject(root string) string {
	return strings.ReplaceAll(strings.Trim(filepath.ToSlash(root), "/"), "/", "-")
}

// cbmCall runs one codebase-memory tool through its CLI (arguments on stdin) and
// returns the tool's text.
func cbmCall(ctx context.Context, tool string, args map[string]any) (string, error) {
	in, _ := json.Marshal(args)
	c := exec.CommandContext(ctx, cbmBinary, "cli", "--json", tool)
	c.Stdin = strings.NewReader(string(in))
	c.WaitDelay = time.Second
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v", cbmBinary, tool, err)
	}
	var env struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	// The CLI prints log lines before the JSON result.
	s := string(out)
	if i := strings.Index(s, "{\"content\""); i >= 0 {
		s = s[i:]
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &env); err != nil || len(env.Content) == 0 {
		return "", fmt.Errorf("%s %s: unreadable output", cbmBinary, tool)
	}
	if env.IsError {
		return "", fmt.Errorf("%s %s: %s", cbmBinary, tool, clip(env.Content[0].Text, 160))
	}
	return env.Content[0].Text, nil
}

// cbmReady checks that codebase-memory has an index for exactly this checkout and
// returns its status as reported.
func cbmReady(ctx context.Context, root string) (string, error) {
	txt, err := cbmCall(ctx, "index_status", map[string]any{"project": cbmProject(root)})
	if err != nil {
		return "", err
	}
	var st struct {
		Status   string `json:"status"`
		RootPath string `json:"root_path"`
	}
	if json.Unmarshal([]byte(txt), &st) != nil || st.RootPath == "" {
		return "", errors.New("no codebase-memory index for this repo")
	}
	if filepath.Clean(st.RootPath) != filepath.Clean(root) {
		return "", errors.New("codebase-memory index is for another path")
	}
	if st.Status == "" {
		st.Status = "unknown"
	}
	return st.Status, nil
}

type cbmHit struct {
	Name, Label, Path string
	Line              int
}

// parseCBMResults reads search_graph's text table: "  qn label file lines rank".
func parseCBMResults(txt string) []cbmHit {
	var out []cbmHit
	sc := bufio.NewScanner(strings.NewReader(txt))
	for sc.Scan() {
		l := sc.Text()
		if !strings.HasPrefix(l, "  ") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		name := f[0]
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		line, _ := strconv.Atoi(strings.SplitN(f[3], "-", 2)[0])
		out = append(out, cbmHit{Name: name, Label: f[1], Path: f[2], Line: line})
	}
	return out
}

func cbmCandidates(ctx context.Context, opt Options, files []string) (Result, error) {
	status, err := cbmReady(ctx, opt.Root)
	if err != nil {
		return Result{}, err
	}
	res := Result{Source: "codebase-memory"}
	if status != "ready" {
		res.Notes = append(res.Notes, "codebase-memory index status: "+status)
	}
	terms := Terms(opt.Request)
	if len(terms) == 0 {
		return res, nil
	}
	txt, err := cbmCall(ctx, "search_graph", map[string]any{"project": cbmProject(opt.Root), "query": strings.Join(terms, " "), "limit": 30})
	if err != nil {
		return Result{}, err
	}
	byFile := map[string]*Candidate{}
	names := map[string][]string{}
	rank := 30.0
	for _, h := range parseCBMResults(txt) {
		rank--
		path := relPath(opt.Root, h.Path)
		if path == "" || !slices.Contains(files, path) {
			res.Dropped++
			continue
		}
		c := byFile[path]
		if c == nil {
			c = &Candidate{Path: path}
			byFile[path] = c
		}
		c.Score += 1 + rank/30
		if len(names[path]) < 3 && !slices.Contains(names[path], h.Name) {
			names[path] = append(names[path], h.Name)
		}
	}
	var cs []Candidate
	for p, c := range byFile {
		c.Reason = "graph matches " + quoteList(names[p])
		if slices.Contains(opt.Changed, p) {
			c.Score += 2
			c.Reason += "; changed in the working tree"
		}
		cs = append(cs, *c)
	}
	res.Candidates = top(cs)
	return res, nil
}

// CBMCallers returns the names of functions that call symbol, from codebase-memory's
// index (an inbound trace, depth 1). The trace gives no file or line: the review packet
// keeps a name only when it appears in the frozen tree.
func CBMCallers(ctx context.Context, root, symbol string, limit int) ([]Site, error) {
	if status, err := cbmReady(ctx, root); err != nil {
		return nil, err
	} else if status != "ready" {
		return nil, errors.New("codebase-memory index status: " + status)
	}
	txt, err := cbmCall(ctx, "trace_path", map[string]any{"project": cbmProject(root), "function_name": symbol, "direction": "inbound", "depth": 1})
	if err != nil {
		return nil, err
	}
	var out []Site
	for _, l := range strings.Split(txt, "\n") {
		if !strings.HasPrefix(l, "  ") {
			continue
		}
		f := strings.Fields(l)
		if len(f) == 0 || f[0] == symbol {
			continue
		}
		out = append(out, Site{Caller: f[0], Symbol: symbol, Source: "codebase-memory"})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
