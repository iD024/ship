package conduct

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/worktree"
)

// pollEvery is the pause when Next says wait.
var pollEvery = 2 * time.Second

// Loop builds a spec run headless. It calls e.Next in-process, runs the invocations it
// returns through r (at most conduct.max_parallel at a time), and returns on ask, stopped,
// done or `do`. Each step writes one line to out and to .ship/runs/<run>/conduct.log. When
// ctx is cancelled the running agents are killed and the run stays resumable: calling Loop
// again continues where Next says.
func Loop(ctx context.Context, e *engine.Engine, in engine.NextInput, r AgentRunner, out io.Writer) error {
	charter, _, err := policy.Load(in.Project)
	if err != nil {
		return err
	}
	_ = worktree.Repo{Root: in.Project}.EnsureExclude(ctx) // best effort: keeps the run log out of snapshots
	l := &logger{out: out, project: in.Project}
	defer l.close()
	probed := false
	for {
		if err := ctx.Err(); err != nil {
			l.say("", "interrupted; the run is resumable: run the same command again")
			return err
		}
		res, err := e.Next(ctx, in)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			return err
		}
		in.Run = res.Run
		l.run = res.Run
		if !probed {
			probed = true
			probeUsage(ctx, e, in.Project, r, l)
		}
		switch res.Action {
		case "invoke":
			if err := runBatch(ctx, res, r, charter.MaxParallel(), l); err != nil {
				return err
			}
		case "wait":
			l.say(res.Step, "waiting")
			select {
			case <-ctx.Done():
			case <-time.After(pollEvery):
			}
		case "do":
			l.say(res.Step, "needs the Lead to build this itself: "+res.Do)
			l.say(res.Step, "headless can't build itself. Fix: install the Builder role with `ship connect antigravity --project "+in.Project+"`, then run this again")
			return nil
		default: // ask, stopped, done
			l.say(res.Step, res.Action+": "+firstText(res))
			return nil
		}
	}
}

func firstText(r engine.NextResult) string {
	for _, s := range []string{r.Report, r.Ask, r.Say, r.Next} {
		if s != "" {
			return s
		}
	}
	return ""
}

// runBatch runs one result's invocations with at most limit at a time. Every started agent
// finishes (or is killed with ctx) before it returns; the first failure is reported.
func runBatch(ctx context.Context, res engine.NextResult, r AgentRunner, limit int, l *logger) error {
	sem := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for _, inv := range res.Invoke {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			if err := runOne(ctx, res.Step, inv, r, l); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return first
}

// runOne starts one agent. A run that printed nothing, or whose subagent had no tools,
// is retried once; after that the failure is reported and the run left resumable.
func runOne(ctx context.Context, step string, inv engine.Invocation, r AgentRunner, l *logger) error {
	var err error
	for try := 1; try <= 2; try++ {
		l.say(step, fmt.Sprintf("start %s (try %d)", inv.Agent, try))
		var res Result
		res, err = r.Run(ctx, inv.Agent, inv.Message)
		if err == nil && strings.Contains(res.Response, "NO TOOLS") {
			err = errors.New(inv.Agent + " replied NO TOOLS")
		}
		if err == nil {
			l.say(step, fmt.Sprintf("%s finished (conversation %s)", inv.Agent, res.ConversationID))
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		retry := errors.Is(err, ErrPrintedNothing) || strings.HasSuffix(err.Error(), "NO TOOLS")
		l.say(step, fmt.Sprintf("%s failed: %v", inv.Agent, err))
		if !retry {
			break
		}
	}
	return fmt.Errorf("%s failed: %w (the run is resumable: run the same command again)", inv.Agent, err)
}

var rePct = regexp.MustCompile(`(\d{1,3})(?:\.\d+)?\s*%`)

// probeUsage records the first percentage `agy usage` prints as a quota reading, when
// the runner can probe it. Nothing parsed, nothing stored.
func probeUsage(ctx context.Context, e *engine.Engine, project string, r AgentRunner, l *logger) {
	u, ok := r.(interface{ Usage(context.Context) string })
	if !ok {
		return
	}
	m := rePct.FindStringSubmatch(u.Usage(ctx))
	if m == nil {
		return
	}
	if n, _ := strconv.Atoi(m[1]); n <= 100 {
		if msg, err := e.MeterQuota(ctx, project, n); err == nil {
			l.say("", msg)
		}
	}
}

type logger struct {
	mu      sync.Mutex
	out     io.Writer
	project string
	run     string
	f       *os.File
}

func (l *logger) say(step, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := time.Now().Format("15:04:05") + " "
	if step != "" {
		line += step + ": "
	}
	line += msg + "\n"
	io.WriteString(l.out, line)
	if l.f == nil && l.run != "" {
		d := filepath.Join(l.project, ".ship", "runs", l.run)
		if os.MkdirAll(d, 0o755) == nil {
			l.f, _ = os.OpenFile(filepath.Join(d, "conduct.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		}
	}
	if l.f != nil {
		io.WriteString(l.f, line)
	}
}

func (l *logger) close() {
	if l.f != nil {
		l.f.Close()
	}
}
