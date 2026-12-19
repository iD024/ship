package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/worktree"
)

// Doctor checks added in M3: the Builder role beside the Reviewer, and crew leftovers
// (engine worktrees and ship/ branches) of items that are no longer open. Doctor only
// reports; `ship clean ITEM` removes an item's leftovers.

// crewLeftovers lists, for one repository, the worktree folders and branches that belong
// to items with no open state in this store.
func (e *Engine) crewLeftovers(ctx context.Context, root string) (wts, branches []string) {
	open := map[string]bool{}
	if pid, err := projectIDAt(root); err == nil {
		for _, it := range e.openItems(pid) {
			open[it.Item] = true
		}
	}
	ents, _ := os.ReadDir(filepath.Join(root, ".ship", "wt"))
	for _, en := range ents {
		if en.IsDir() && !open[en.Name()] {
			wts = append(wts, filepath.Join(root, ".ship", "wt", en.Name()))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	bs, _ := worktree.Repo{Root: root}.Branches(ctx, "ship/")
	for _, b := range bs {
		item, _, _ := strings.Cut(strings.TrimPrefix(b, "ship/"), "/")
		if strings.HasPrefix(item, "it_") && !open[item] {
			branches = append(branches, b)
		}
	}
	return wts, branches
}

// leftoverItems names the items behind leftovers, for the `ship clean` hint.
func leftoverItems(wts, branches []string) []string {
	var items []string
	for _, w := range wts {
		items = append(items, filepath.Base(w))
	}
	for _, b := range branches {
		item, _, _ := strings.Cut(strings.TrimPrefix(b, "ship/"), "/")
		items = append(items, item)
	}
	slices.Sort(items)
	return slices.Compact(items)
}

// doctor3 appends the M3 checks for one repository (the working directory's, or an
// opted-in one) to Doctor's report.
func (e *Engine) doctor3(b *strings.Builder, root string) {
	if root == "" {
		return
	}
	if c, _, err := policy.Load(root); err == nil {
		if c.ReviewOn() {
			fmt.Fprintf(b, "[ok  ] %s: independent review is on for standard-risk work\n", root)
		} else {
			fmt.Fprintf(b, "[ok  ] %s: independent review is off (items end \"checked, not reviewed\"). To turn it on, set \"review\": \"on\" in .ship/charter.json\n", root)
		}
	}
	rv := pinnedVersion(filepath.Join(root, ".agents", "agents", "ship-reviewer.md"))
	bv := pinnedVersion(builderRolePath(root))
	switch {
	case rv != "" && bv == "":
		fmt.Fprintf(b, "[WARN] %s: no ship-builder role, so crews are unavailable here. Fix (run it yourself): ship connect antigravity --project %s\n", root, root)
	case bv != "" && rv != "" && bv != rv:
		fmt.Fprintf(b, "[WARN] %s: ship-builder runs SHIP %s but ship-reviewer runs %s. Fix (run it yourself): ship connect antigravity --project %s\n", root, bv, rv, root)
	}
	if lv := pinnedVersion(liteRolePath(root)); bv != "" && lv == "" {
		fmt.Fprintf(b, "[WARN] %s: no ship-builder-lite role, so small tasks run on ship-builder. Fix (run it yourself): ship connect antigravity --project %s\n", root, root)
	} else if lv != "" && bv != "" && lv != bv {
		fmt.Fprintf(b, "[WARN] %s: ship-builder-lite runs SHIP %s but ship-builder runs %s. Fix (run it yourself): ship connect antigravity --project %s\n", root, lv, bv, root)
	}
	wts, branches := e.crewLeftovers(context.Background(), root)
	if len(wts)+len(branches) == 0 {
		return
	}
	fmt.Fprintf(b, "[WARN] %s: crew leftovers of items that aren't open: %d worktree folder(s), %d branch(es)", root, len(wts), len(branches))
	for _, it := range leftoverItems(wts, branches) {
		fmt.Fprintf(b, "\n       remove (run it yourself): ship clean %s", it)
	}
	b.WriteString("\n")
}

// AgyBin is the agy binary `ship doctor --runner agy` checks (a package var so tests can
// point it at a fake).
var AgyBin = "agy"

// agyProbeTimeout bounds the one real agy call of the doctor.
var agyProbeTimeout = 60 * time.Second

// DoctorAgy checks the headless runner (0.3.6 section 5.3): agy on the PATH and its
// version, one real call (status SUCCESS, a response), and both Builder role files in
// the project's .agents/agents. One pass or fail line each.
func DoctorAgy(ctx context.Context, root string) string {
	var b strings.Builder
	line := func(good bool, s string) {
		mark := "ok  "
		if !good {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "[%s] %s\n", mark, s)
	}
	env := append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	p, err := exec.LookPath(AgyBin)
	line(err == nil, "agy on PATH: "+cmp.Or(p, AgyBin))
	if err == nil {
		vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		v, verr := exec.CommandContext(vctx, p, "--version").CombinedOutput()
		cancel()
		line(verr == nil, "agy version: "+clip(strings.TrimSpace(string(v)), 120))
		pctx, cancel := context.WithTimeout(ctx, agyProbeTimeout)
		c := exec.CommandContext(pctx, p, "-p", "Reply with OK", "--output-format", "json")
		c.Env, c.Dir, c.WaitDelay = env, root, time.Second // stdin is /dev/null
		out, perr := c.Output()
		cancel()
		var reply struct{ Status, Response, Error string }
		ok := false
		for _, l := range slices.Backward(strings.Split(strings.TrimSpace(string(out)), "\n")) {
			if json.Unmarshal([]byte(l), &reply) == nil {
				ok = true
				break
			}
		}
		switch {
		case perr != nil:
			line(false, "agy -p \"Reply with OK\": "+perr.Error())
		case len(bytes.TrimSpace(out)) == 0:
			line(false, "agy -p \"Reply with OK\": printed nothing (known non-TTY issue)")
		case !ok || !strings.EqualFold(reply.Status, "SUCCESS") || strings.TrimSpace(reply.Response) == "":
			line(false, "agy -p \"Reply with OK\": expected status SUCCESS and a response, got "+clip(strings.TrimSpace(string(out)), 200))
		default:
			line(true, "agy -p \"Reply with OK\": SUCCESS, response "+clip(strings.TrimSpace(reply.Response), 60))
		}
	}
	for _, r := range []string{builderRolePath(root), liteRolePath(root)} {
		_, err := os.Stat(r)
		line(err == nil, "role file "+r)
	}
	b.WriteString("Note: this can't prove that the MCP servers (ship, ship_build) load in headless runs. Run the owner test (build brief section 8.3, step 5: `ship conduct docs/spec.md` on a fresh clone) to see that.\n")
	return b.String()
}
