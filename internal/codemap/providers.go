package codemap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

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

// CBM is the provider name of codebase-memory, the one outside map source.
const CBM = "codebase-memory"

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
	res := Result{Source: CBM}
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

// CBMCallers returns the names of up to limit functions that call symbol, from codebase-memory's
// index (an inbound trace, depth 1). The trace gives no file or line: the review packet
// keeps a name only when it appears in the frozen tree.
func CBMCallers(ctx context.Context, root, symbol string, limit int) ([]string, error) {
	if status, err := cbmReady(ctx, root); err != nil {
		return nil, err
	} else if status != "ready" {
		return nil, errors.New("codebase-memory index status: " + status)
	}
	txt, err := cbmCall(ctx, "trace_path", map[string]any{"project": cbmProject(root), "function_name": symbol, "direction": "inbound", "depth": 1})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(txt, "\n") {
		if !strings.HasPrefix(l, "  ") {
			continue
		}
		f := strings.Fields(l)
		if len(f) == 0 || f[0] == symbol {
			continue
		}
		out = append(out, f[0])
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
