// Command ship is the SHIP engine: an MCP server for agents (`ship mcp`) and a CLI for you.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/record"
)

const usage = `ship — SHIP engine (` + engine.Version + `)

Agents use the MCP server:   ship mcp
You use the CLI:
  ship status [--project DIR] [ITEM]         list items, or one item's briefing
  ship handoff ITEM                          the nine-field handoff note
  ship log ITEM                              raw event log (one line per event)
  ship stats [ITEM | --all] [--project DIR]  calls, runs, review rounds, packet size and time: the newest
                                             item here, one item, or one line per item
  ship stats --spec PATH [--project DIR]     per part of a spec run: quota, Builders, fixes, takeovers, minutes
  ship meter quota N [--project DIR]         record the quota percentage the App shows (0-100) for the current part
  ship stats ITEM --compare OTHER            ITEM's figures beside OTHER's
  ship decide ITEM ACTION [TARGET] --reason "…"
        actions: review-accept | approve-charter | approve-design | dismiss-finding ID
                 | waive secrets|review|red:AC1 | lower-risk routine|standard
                 | extend-budget | unblock | cancel | close-with-exception
                 | go-solo   (a part of a spec: the Lead builds what is left of it)
        review-accept    accept the last successful finish attempt (same files, charter, evidence
                         and independent review)
        approve-design   approve the current design (sensitive designs; standard designs may be
                         approved in chat)
        dismiss-finding  overrule a review finding (full id from ship status, e.g. code-pk_…-R1-F2;
                         a short R1-F2 works when unambiguous) or a whole review (pk_…)
        waive review     sensitive work without an independent review: covers this snapshot only
        approve-charter  accept the current .ship/charter.json after it weakened the approved rules;
                         it also becomes the project's baseline for new items
        waive secrets    covers the current snapshot only; waive red:AC1 covers AC1 as now defined
  ship clean ITEM [--project DIR]            remove an item's worktrees, ship/ITEM/ branches
                                             and base ref (refused while its work isn't applied)
  ship clean --old-versions [--dry-run]      remove the SHIP binaries nothing uses any more; says what it
                                             keeps and why. Yours to run
  ship commit ITEM [--message TEXT] [--dry-run]   commit a finished item's files (yours to run; never pushes)
  ship commit --spec PATH [--dry-run]        commit every finished part of a spec, in order, one commit each
  ship spec PATH [--project DIR]             a spec's parts, their status and open questions
  ship journey PLAN.json [J1 …] [--shots DIR] [--project DIR]
                                             open the app a plan names in a hidden browser and do its journeys;
                                             exit code 1 = one failed, 3 = there is no browser to check with
  ship doctor                                environment checks
  ship timeline [ITEM|--spec PATH|--last|--since 2h] [--json|--html FILE] [--project DIR]
                                             what happened, in order: one plain line per call, run, hook and
                                             step; ⚠ marks what went wrong, ⏸ a long silence
  ship watch [ITEM|--spec PATH|--last|--since 2h]
                                             the same timeline live, with what SHIP is waiting on (Ctrl-C stops)
  ship diagnose [ITEM|--spec PATH|--last] [--json]
                                             find the cause of a stuck or failed run: what, evidence, likely
                                             cause, where in SHIP, what to do next
  ship debug bundle [ITEM|--spec PATH|--last|--since D]
                                             one redacted markdown file (30 KB at most) in .ship/debug/
  ship debug clean --older 14d               remove old trace rotations, crash reports, full answers, bundles
  ship debug on [--full|--deep] | off        trace on or off; --full keeps whole answers, --deep the flight
                                             recorder (24 h); yours to run
  ship debug dump                            goroutine dump from live SHIP servers (SIGUSR1); yours to run
  ship connect antigravity [--dry-run|--undo] [--allow-mcp]
                                             install the pinned binary and wire Antigravity (backed up)
  ship connect antigravity --project DIR [--dry-run|--undo]
                                             opt a repository in: workspace hooks (guard) and the
                                             ship-reviewer and ship-builder subagents in DIR/.agents
  ship connect claude [--dry-run|--undo] [--short] [--allow-mcp]
                                             put SHIP in Claude Code: one folder, ~/.claude/skills/ship. Start it
                                             with /ship:ship. --short turns Claude Code's own /ship off, so /ship
                                             starts SHIP; --allow-mcp lets SHIP's tools run commands without asking
  ship hook EVENT                            answer a hook event of the host (stdin JSON); used by the hooks SHIP
                                             installs, always exits 0

CLI fallback for agents without MCP (same engine, same rules):
  ship start --project DIR --mode M --risk R --reason "…" [--base REF] "request"
  ship start --project DIR --spec PATH [--part P3] [--replan] ["request"]   build from a spec file
  ship continue [--project DIR] [--takeover]
  ship record ITEM KIND [--text …] [--source user_chat|lead] [--criteria JSON] [--steps JSON] [--tasks JSON]
                       kind=spec: [--parts JSON] [--questions JSON] [--context JSON] [--constraints JSON] [--done_checks JSON]
  ship run ITEM [--purpose red|green|check|explore] [--criterion AC1] [--timeout S] -- COMMAND…
  ship run ITEM --criterion all [--purpose red]   every criterion check that needs it, in one go
  ship finish ITEM [--summary …] [--no-run]
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	cmd, args := os.Args[1], os.Args[2:]
	actor, home, host := "user", "", ""
	if cmd == "mcp" {
		actor = "lead"
		mf := flag.NewFlagSet("mcp", flag.ContinueOnError)
		role := mf.String("role", "lead", "lead; reviewer: a server for the ship-reviewer subagent (ship_packet, ship_search, ship_report)")
		mf.StringVar(&home, "home", "", "SHIP store (default: $SHIP_HOME or ~/.local/share/ship)")
		mf.StringVar(&host, "host", "", "claude: the server runs in Claude Code")
		if err := mf.Parse(args); err != nil || (*role != "lead" && *role != engine.ActorReviewer) {
			fmt.Fprintln(os.Stderr, "usage: ship mcp [--role lead|reviewer] [--home DIR]")
			os.Exit(2)
		}
		if *role == engine.ActorReviewer {
			actor = *role
		}
	} else if os.Getenv("SHIP_RUN") == "1" || os.Getenv("ANTIGRAVITY_AGENT") != "" || os.Getenv("CLAUDECODE") != "" {
		actor = "lead" // invoked from an agent's terminal or from inside ship_run
	}
	e := engine.New(home, actor)
	e.Host = host
	e.CLI = cmd != "mcp" || os.Getenv("SHIP_RUN") == "1"
	if s := sessionFromEnv(os.Getenv); s != "" && cmd != "mcp" {
		e.Session = s
	}
	if err := dispatch(ctx, e, cmd, args); err != nil {
		var held *record.LeaseHeldError
		if errors.As(err, &held) {
			fmt.Fprintln(os.Stderr, "ship:", err, "(use --takeover to take it)")
		} else {
			fmt.Fprintln(os.Stderr, "ship:", err)
		}
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		os.Exit(1)
	}
}

func cwdRepo(p string) string {
	if p != "" {
		a, _ := filepath.Abs(p)
		return a
	}
	wd, _ := os.Getwd()
	return wd
}

// removedHint answers a command that no longer exists.
func removedHint(what string) string {
	return what + " was removed in 0.3.11: use /ship in the Antigravity App instead"
}

func dispatch(ctx context.Context, e *engine.Engine, cmd string, args []string) error {
	if run := commands[cmd]; run != nil {
		return run(ctx, e, args)
	}
	if handled, err := dispatchDebug(ctx, e, cmd, args); handled {
		return err
	}
	fmt.Print(usage)
	return fmt.Errorf("unknown command %q", cmd)
}

// recordInput parses `ship record ITEM KIND [flags]`. JSON flags take the same values
// as the MCP tool's fields.
func recordInput(args []string) (engine.RecordInput, error) {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	text := fs.String("text", "", "text")
	source := fs.String("source", "lead", "user_chat|lead (decisions)")
	crit := fs.String("criteria", "", "JSON list of criteria")
	steps := fs.String("steps", "", "JSON list of steps")
	tasks := fs.String("tasks", "", "JSON list of tasks (kind=criteria or plan)")
	stepID := fs.String("step", "", "step id (kind=step)")
	status := fs.String("status", "", "step status")
	mode := fs.String("mode", "", "mode (kind=mode)")
	risk := fs.String("risk", "", "risk (kind=risk)")
	ref := fs.String("ref", "", "finding id (kind=finding) or question id (decision)")
	resolution := fs.String("resolution", "", "fix|contest|escalate|decline (kind=finding)")
	parts := fs.String("parts", "", "JSON list of parts (kind=spec)")
	questions := fs.String("questions", "", "JSON list of questions (kind=spec)")
	context := fs.String("context", "", "JSON list of section ids (kind=spec)")
	constraints := fs.String("constraints", "", "JSON list of constraints (kind=spec)")
	doneChecks := fs.String("done_checks", "", "JSON list of {name,command} (kind=spec)")
	if err := fs.Parse(reorder(args)); err != nil {
		return engine.RecordInput{}, err
	}
	if fs.NArg() < 2 {
		return engine.RecordInput{}, errors.New("usage: ship record ITEM KIND [flags]")
	}
	in := engine.RecordInput{Item: fs.Arg(0), Kind: fs.Arg(1), Text: *text, Source: *source, StepID: *stepID, Status: *status, Mode: *mode, Risk: *risk, Ref: *ref, Resolution: *resolution}
	for _, j := range []struct {
		name, val string
		dst       any
	}{{"criteria", *crit, &in.Criteria}, {"steps", *steps, &in.Steps}, {"tasks", *tasks, &in.Tasks}, {"context", *context, &in.Context}, {"constraints", *constraints, &in.Constraints}} {
		if j.val == "" {
			continue
		}
		if err := json.Unmarshal([]byte(j.val), j.dst); err != nil {
			return engine.RecordInput{}, fmt.Errorf("--%s: %w", j.name, err)
		}
	}
	if *parts != "" {
		in.Parts = json.RawMessage(*parts)
	}
	if *questions != "" {
		in.Questions = json.RawMessage(*questions)
	}
	if *doneChecks != "" {
		in.DoneChecks = json.RawMessage(*doneChecks)
	}
	return in, nil
}

var reSession = regexp.MustCompile(`^ses_[0-9A-Za-z]{1,40}$`)

// sessionFromEnv is the session of the ship_run that started this CLI, if any.
// Taking it lets `ship record` inside ship_run write as the lease holder.
func sessionFromEnv(getenv func(string) string) string {
	if getenv("SHIP_RUN") != "1" {
		return ""
	}
	if s := getenv("SHIP_SESSION"); reSession.MatchString(s) {
		return s
	}
	return ""
}

// reorder moves flags before positional args so `ship decide ITEM review-accept --reason x` works.
func reorder(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) && !isBoolFlag(a) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func isBoolFlag(a string) bool {
	switch strings.TrimLeft(a, "-") {
	case "dry-run", "undo", "takeover", "no-run", "allow-mcp", "all", "last", "json", "full", "deep", "old-versions", "short":
		return true
	}
	return false
}

func indexOf(s []string, x string) int {
	for i, v := range s {
		if v == x {
			return i
		}
	}
	return -1
}

func printActs(acts []string) {
	for _, a := range acts {
		fmt.Println(" -", a)
	}
}

func printLog(e *engine.Engine, item string) error {
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", item))
	if len(m) == 0 {
		return fmt.Errorf("item %s not found", item)
	}
	lg, err := record.Open(m[0], item)
	if err != nil {
		return err
	}
	evs, rec, err := lg.Events()
	if err != nil {
		return err
	}
	for _, ev := range evs {
		p := string(ev.Payload)
		if len(p) > 160 {
			p = p[:160] + "…"
		}
		fmt.Printf("%3d %s %-6s %-16s %s %s\n", ev.Seq, ev.TS.Local().Format("02 Jan 15:04:05"), ev.Actor, ev.Kind, ev.Snapshot, p)
	}
	if rec != nil {
		fmt.Printf("(recovered: cut %d bytes of a torn last line)\n", rec.TruncatedBytes)
	}
	return nil
}

// hook answers a hook event and never fails: a panic becomes the event's "allow".
func hook(ctx context.Context, e *engine.Engine, event string) (out []byte) {
	defer func() {
		if recover() != nil {
			out = []byte("{}\n")
			if event == "PreToolUse" {
				out = []byte(`{"decision":"allow"}` + "\n")
			}
		}
	}()
	return e.Hook(ctx, event, os.Stdin)
}

// hookClaude is hook for Claude Code, where no answer leaves a call to its own permissions.
func hookClaude(ctx context.Context, e *engine.Engine, event string, allowRun bool) (out []byte) {
	defer func() {
		if recover() != nil {
			out = []byte("{}\n")
		}
	}()
	return e.HookClaude(ctx, event, os.Stdin, allowRun)
}
