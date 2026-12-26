// Package engine is the single implementation of SHIP's rules. The MCP server and the CLI
// both call these functions; nothing else decides whether work is proven or done.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/snapshot"
)

// Version of the engine.
const Version = "0.4.0"

// Engine holds the store location and this process's session identity.
type Engine struct {
	Home     string // ~/.local/share/ship
	Session  string // one per process (MCP server or CLI invocation)
	Actor    string // "lead" (MCP), "user" (CLI) or "reviewer" (`ship mcp --role reviewer`)
	Host     string // HostClaude, or "" for Antigravity
	PID      int
	LeaseTTL time.Duration
	Now      func() time.Time
	// CLI: a `ship` command, not an MCP server an agent talks to. An agent's terminal looks
	// the same whoever runs it, so a chat reply can't be passed on from there.
	CLI bool

	// continued is when ship_start(continue=true) was last called here: the App keeps one
	// server for several conversations, and /ship continue opens a new one.
	continued atomic.Pointer[time.Time]

	// knobs let a test shorten waits or fake the host per engine; the zero value is production.
	knobs knobs

	busy sync.Map // item ID -> operation name, for mutations in progress in this session
}

// begin reserves an item for one mutation in this session. The lease fences other
// sessions; this reservation serializes concurrent tool calls within one session, so a
// finish (or a run) sees a stable item from its checks to its recorded outcome. A
// conflicting call is refused at once rather than queued. Reads (status, handoff),
// waiting on a run and cancelling a run take no reservation.
func (e *Engine) begin(item, op string) (func(), error) {
	if cur, busy := e.busy.LoadOrStore(item, op); busy {
		return nil, fmt.Errorf("item %s is busy with %s in this session; ship_status and ship_run with run_id still work. Retry %s after it completes (a running command keeps the item busy until it ends or is cancelled)", item, cur, op)
	}
	return func() { e.busy.Delete(item) }, nil
}

// New returns an engine for this process.
func New(home, actor string) *Engine {
	if home == "" {
		home = DefaultHome()
	}
	return &Engine{Home: home, Session: ids.New("ses"), Actor: actor, PID: os.Getpid(), LeaseTTL: 30 * time.Minute, Now: time.Now}
}

// DefaultHome is $SHIP_HOME or ~/.local/share/ship.
func DefaultHome() string {
	if h := os.Getenv("SHIP_HOME"); h != "" {
		return h
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "ship")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "ship")
}

func (e *Engine) projectDir(pid string) string { return filepath.Join(e.Home, "projects", pid) }
func (e *Engine) itemDir(pid, item string) string {
	return filepath.Join(e.projectDir(pid), "items", item)
}
func (e *Engine) tmpDir() string { return filepath.Join(e.Home, "tmp") }

// --- project identity ---

type projectFile struct {
	Schema string `json:"schema"`
	ID     string `json:"id"`
}

// Repositories without an explicit project file use a stable local identity.
// The first writable item persists that same identity in the checkout.
func localProjectID(root string) string {
	return "pr_" + strings.ToUpper(rootKey(root))
}

// HostClaude is Engine.Host in Claude Code. Without a host SHIP works in Antigravity.
const HostClaude = "claude"

func readOnly(mode string) bool { return mode == "answer" || mode == "review" }

// WorkspaceBusy checks the store without initializing the workspace.
func (e *Engine) WorkspaceBusy(root string) (bool, error) {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	pid, err := projectIDAt(root)
	if err != nil {
		return false, err
	}
	// An unreadable or partially initialized item is not evidence of an idle workspace.
	entries, err := os.ReadDir(filepath.Join(e.projectDir(pid), "items"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "it_") {
			continue
		}
		lg, err := record.Open(e.itemDir(pid, entry.Name()), entry.Name())
		if err != nil {
			return false, err
		}
		events, _, err := lg.Events()
		if err != nil {
			return false, err
		}
		if len(events) == 0 || !Terminal(Project(events).Status) {
			return true, nil
		}
	}
	return false, nil
}

func (e *Engine) ensureProject(ctx context.Context, path string, writable bool) (root, pid string, created []string, err error) {
	if path == "" {
		return "", "", nil, errors.New("project path is required (absolute path of the repository)")
	}
	root, err = e.repoRoot(ctx, path)
	if err != nil {
		return "", "", nil, err
	}
	pf := filepath.Join(root, ".ship", "project.json")
	pid, err = projectIDAt(root)
	if err != nil {
		return "", "", nil, err
	}
	if _, err := os.Stat(pf); writable && errors.Is(err, os.ErrNotExist) {
		p := projectFile{Schema: "ship.project/1", ID: pid}
		if err := os.MkdirAll(filepath.Join(root, ".ship"), 0o755); err != nil {
			return "", "", nil, err
		}
		if err := fsx.WriteFileAtomic(pf, projectText(pid), 0o644); err != nil {
			return "", "", nil, err
		}
		pid = p.ID
		created = append(created, ".ship/project.json")
	}
	if _, exists, err := policy.Load(root); writable && err != nil {
		return "", "", nil, err
	} else if !exists && writable {
		text := charterText(policy.Detect(root))
		if err := e.noteWritten(pid, ".ship/charter.json", text); err != nil {
			return "", "", nil, err
		}
		if err := fsx.WriteFileAtomic(policy.Path(root), text, 0o644); err != nil {
			return "", "", nil, err
		}
		created = append(created, ".ship/charter.json")
	}
	if err := fsx.MkdirPrivate(filepath.Join(e.projectDir(pid), "items")); err != nil {
		return "", "", nil, err
	}
	meta := map[string]any{"id": pid, "root": root, "seen": e.Now().UTC()}
	b, _ := json.MarshalIndent(meta, "", "  ")
	if err := fsx.WriteFileAtomic(filepath.Join(e.projectDir(pid), "project.json"), b, 0600); err != nil {
		return "", "", nil, err
	}
	return root, pid, created, nil
}

// findItem locates an item directory by id across projects.
func (e *Engine) findItem(item string) (pid, dir string, err error) {
	if !strings.HasPrefix(item, "it_") || strings.ContainsAny(item, "/.*?[]\\") {
		return "", "", fmt.Errorf("invalid item id %q", item)
	}
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", item))
	if len(m) == 0 {
		return "", "", fmt.Errorf("item %s not found", item)
	}
	dir = m[0]
	return filepath.Base(filepath.Dir(filepath.Dir(dir))), dir, nil
}

// handle is an opened item.
type handle struct {
	e             *Engine
	pid           string
	log           *record.Log
	w             record.Writer
	st            *State
	charter       policy.Charter
	policyPending bool
	writer        bool
	took          bool
	handoffErr    error // last handoff.md write failure in this operation, if not since repaired
	guard         string
	closeErr      error // why a finished part could not be closed with its commit
}

// --- approved charter baseline ---

func (e *Engine) baselinePath(pid string) string {
	return filepath.Join(e.projectDir(pid), "charter-approved.json")
}

func (e *Engine) saveBaseline(pid string, c policy.Charter) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(e.baselinePath(pid), append(b, '\n'), 0o600)
}

// projectBaseline returns the project's approved charter, which a new item adopts as
// its baseline. It lives in the SHIP store, outside the repository, and changes only
// through `ship decide ITEM approve-charter`. On first use it is established from a
// charter SHIP just created, else the newest existing item's baseline, else the
// committed charter (HEAD), else the charter as found.
func (e *Engine) projectBaseline(ctx context.Context, pid, root string, current policy.Charter, created bool) (policy.Charter, error) {
	b, err := os.ReadFile(e.baselinePath(pid))
	if err == nil {
		c, err := policy.Parse(b)
		if err != nil {
			return policy.Charter{}, fmt.Errorf("approved charter baseline %s: %w", e.baselinePath(pid), err)
		}
		return c, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return policy.Charter{}, err
	}
	base := current
	if !created {
		if found := e.newestItemBaseline(ctx, pid); found != nil {
			base = *found
		} else if raw, err := snapshot.Git(ctx, root, nil, "show", "HEAD:.ship/charter.json"); err == nil {
			if c, err := policy.Parse([]byte(raw)); err == nil {
				base = c
			}
		}
	}
	return base, e.saveBaseline(pid, base)
}

func (e *Engine) newestItemBaseline(ctx context.Context, pid string) *policy.Charter {
	items, _ := e.ListItems(pid)
	for _, it := range items {
		lg, err := record.Open(e.itemDir(pid, it.Item), it.Item)
		if err != nil {
			continue
		}
		evs, _, err := lg.Events()
		if err != nil {
			continue
		}
		if c := itemBaseline(ctx, Project(evs)); c != nil {
			return c
		}
	}
	return nil
}

// itemBaseline is the charter an item was approved under: recorded at start (or by a
// later approval) since M1 hardening; for older logs, the charter in the item's
// starting Git tree.
func itemBaseline(ctx context.Context, st *State) *policy.Charter {
	if st.Approved != nil {
		return st.Approved
	}
	if st.BaseTree == "" {
		return nil
	}
	raw, err := snapshot.Git(ctx, st.Root, nil, "show", st.BaseTree+":.ship/charter.json")
	if err != nil {
		return nil
	}
	c, err := policy.Parse([]byte(raw))
	if err != nil {
		return nil
	}
	return &c
}

// open loads an item; with write it also takes (or renews) the lease.
func (e *Engine) open(item string, write, takeover bool) (*handle, error) {
	pid, dir, err := e.findItem(item)
	if err != nil {
		return nil, err
	}
	lg, err := record.Open(dir, item)
	if err != nil {
		return nil, err
	}
	lg.Now = e.Now
	h := &handle{e: e, pid: pid, log: lg}
	if write {
		w, took, err := lg.Acquire(e.Session, e.Actor, e.PID, e.LeaseTTL, takeover)
		if err != nil {
			return nil, err
		}
		h.w, h.writer, h.took = w, true, took
	}
	if err := h.reload(); err != nil {
		return nil, err
	}
	e.useNoGit(h.st.Root)
	c, exists, err := policy.Load(h.st.Root)
	base := itemBaseline(context.Background(), h.st)
	if err != nil {
		if !readOnly(h.st.Mode) || base == nil {
			return nil, err
		}
		// An incomplete edit to the live charter must not invalidate a frozen
		// review. Use the recorded inputs for drift and refuse commands.
		c = *base
	}
	h.charter = c
	h.guard = e.GuardStatus(h.st.Root)
	h.st.Guard = h.guard
	h.policyPending = err != nil || (!exists && !readOnly(h.st.Mode)) || base == nil || c.RequiresApproval(*base)
	h.st.PolicyPending = h.policyPending
	return h, nil
}

func (h *handle) reload() error {
	evs, _, err := h.log.Events()
	if err != nil {
		return err
	}
	h.st = Project(evs)
	h.st.Now = h.e.Now()
	h.st.PolicyPending = h.policyPending
	h.st.Guard = h.guard
	return nil
}

func (h *handle) append(kind, snap string, payload any) error {
	if !h.writer {
		return errors.New("internal: append without lease")
	}
	after := -1
	switch kind {
	case "finish_attempt", "review_accepted", "status", "design_approved":
		after = h.st.LastSeq
	}
	ev, err := h.log.AppendAt(after, h.w, kind, snap, payload)
	if err != nil {
		return err
	}
	if err := h.reload(); err != nil {
		return err
	}
	h.writeHandoff()
	h.traceEvent(kind, payload) // outside the hash chain, best-effort
	if kind == "status" && Terminal(h.st.Status) && !finished(h.st) {
		dropTrees(context.Background(), h.st.Root, h.st.Item) // given up or read-only: nothing to rebuild
	}
	// A report may also arrive between recording the attempt and reloading
	// for the status transition. Do not adopt it without re-evaluation.
	if (kind == "finish_attempt" || kind == "review_accepted") && len(h.st.Reports) > 0 && h.st.Reports[len(h.st.Reports)-1].Seq > ev.Seq {
		return record.ErrDecisionChanged
	}
	return nil
}

// writeHandoff rewrites handoff.md from the log. The note is derived data: a failure is
// reported to the caller (see warning) but never undoes or blocks the recorded event. A
// stale note is removed so it cannot contradict the log; the next successful write, or
// ship_handoff (which renders from the log), recovers it.
func (h *handle) writeHandoff() {
	path := filepath.Join(h.log.Dir, "handoff.md")
	txt := RenderHandoff(h.st, h.charter)
	if err := fsx.WriteFileAtomic(path, []byte(txt), 0o600); err != nil {
		_ = os.Remove(path)
		h.handoffErr = fmt.Errorf("the event was recorded, but handoff.md for %s could not be updated (%v). ship_status(full=true) still renders it from the log; the next successful SHIP operation rewrites the file", h.st.Item, err)
		return
	}
	h.handoffErr = nil
}

// warning returns text to append to an operation's result when handoff.md is stale.
func (h *handle) warning() string {
	if h.handoffErr == nil {
		return ""
	}
	return "\nWarning: " + h.handoffErr.Error()
}

func (h *handle) snapshot(ctx context.Context) (snapshot.Snapshot, error) {
	c := h.runCharter(ctx)
	return snapshot.Compute(ctx, h.st.Root, c.ExtraInputs, c.Scratch, h.e.tmpDir())
}

// ItemSummary is one row of a project listing.
type ItemSummary struct {
	Item    string    `json:"item"`
	Status  string    `json:"status"`
	Mode    string    `json:"mode"`
	Risk    string    `json:"risk"`
	Request string    `json:"request"`
	Updated time.Time `json:"updated"`
	Holder  string    `json:"lease_holder,omitempty"`
	// "intake" for a spec intake, which may write its plan file under docs/ship/.
	SpecRole string `json:"spec_role,omitempty"`

	asks  bool // its last step told the Lead to ask the owner and end the turn
	waits bool // its Builder or Reviewer is at work: the answer wakes the Lead
}

// ListItems returns the project's items, newest first.
func (e *Engine) ListItems(pid string) ([]ItemSummary, error) {
	dirs, _ := filepath.Glob(filepath.Join(e.projectDir(pid), "items", "it_*"))
	var out []ItemSummary
	for _, d := range dirs {
		lg, err := record.Open(d, filepath.Base(d))
		if err != nil {
			continue
		}
		evs, _, err := lg.Events()
		if err != nil || len(evs) == 0 {
			continue
		}
		st := Project(evs)
		row := ItemSummary{Item: st.Item, Status: st.Status, Mode: st.Mode, Risk: st.Risk, Request: clip(st.Request, 100), Updated: st.Updated, SpecRole: st.SpecRole,
			asks:  st.SpecRole == "intake" || st.LastStep != nil && st.LastStep.Action == "ask",
			waits: builderAtWork(st) || reviewerAtWork(st)}
		if le, _ := lg.CurrentLease(); le != nil && le.Live(e.Now()) {
			row.Holder = le.Session
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// knobs are per-engine test settings. Zero values mean the production defaults.
type knobs struct {
	reinvokeAfter *time.Duration // how long an invoked Reviewer may go without fetching its packet (default 15 s)
	nextPollEvery time.Duration  // see nextPollEvery
	nextWait      time.Duration  // ship_next budget when wait_s is 0 (default 60 s)
	hostConv      func(root string, from, to time.Time) ([]host.Conversation, string)
	journey       func(ctx context.Context, root string, a journey.App, j journey.Journey, shots string) (journey.Result, error)
}

func (e *Engine) reinvokeAfter() time.Duration {
	if e.knobs.reinvokeAfter != nil {
		return *e.knobs.reinvokeAfter
	}
	return 15 * time.Second
}

func (e *Engine) nextPollEvery() time.Duration {
	if e.knobs.nextPollEvery > 0 {
		return e.knobs.nextPollEvery
	}
	return nextPollEvery
}

func (e *Engine) hostConversations(root string, from, to time.Time) ([]host.Conversation, string) {
	if e.knobs.hostConv != nil {
		return e.knobs.hostConv(root, from, to)
	}
	return host.Conversations(root, from, to)
}
