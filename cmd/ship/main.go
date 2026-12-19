// Command ship is the SHIP engine: an MCP server for agents (`ship mcp`) and a CLI for you.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/conduct"
	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/mcp"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/worktree"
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
  ship stats ITEM --compare OTHER            ITEM's figures beside OTHER's (a crew run vs a solo run)
  ship decide ITEM ACTION [TARGET] --reason "…"
        actions: review-accept | approve-charter | approve-design | dismiss-finding ID
                 | waive secrets|review|red:AC1 | lower-risk routine|standard
                 | extend-budget | unblock | cancel | close-with-exception
                 | retry-task TASK | go-solo | apply-integration   (a crew item)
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
        retry-task       one more Builder attempt at TASK; go-solo stops the crew; apply-integration
                         applies held crew work once your overlapping edits are put back
  ship clean ITEM [--project DIR]            remove an item's crew worktrees, ship/ITEM/ branches
                                             and base ref (refused while its work isn't applied)
  ship commit ITEM [--message TEXT] [--dry-run]   commit a finished item's files (yours to run; never pushes)
  ship commit --spec PATH [--dry-run]        commit every finished part of a spec, in order, one commit each
  ship spec PATH [--project DIR]             a spec's parts, their status and open questions
  ship doctor [--runner agy]                 environment checks; --runner agy also probes the headless runner
  ship conduct PATH [--runner agy] [--detach] [--project DIR]
                                             build a planned spec headless: the engine starts the agents
                                             (agy) itself; Ctrl-C leaves the run resumable
  ship workflow PATH [--project DIR]         (experimental) write .ship/workflows/<slug>.py for /run-workflow
  ship connect antigravity [--dry-run|--undo] [--allow-mcp]
                                             install the pinned binary and wire Antigravity (backed up)
  ship connect antigravity --project DIR [--dry-run|--undo]
                                             opt a repository in: workspace hooks (guard) and the
                                             ship-reviewer and ship-builder subagents in DIR/.agents
  ship hook EVENT                            answer an Antigravity hook event (stdin JSON); used by
                                             the workspace hooks, always exits 0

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
	actor, home := "user", ""
	if cmd == "mcp" {
		actor = "lead"
		mf := flag.NewFlagSet("mcp", flag.ContinueOnError)
		role := mf.String("role", "lead", "lead; reviewer: a server for the ship-reviewer subagent (ship_packet, ship_search, ship_report); builder: a server for ship-builder subagents (ship_packet, ship_write, ship_edit, ship_run, ship_report)")
		mf.StringVar(&home, "home", "", "SHIP store (default: $SHIP_HOME or ~/.local/share/ship)")
		if err := mf.Parse(args); err != nil || (*role != "lead" && *role != engine.ActorReviewer && *role != engine.ActorBuilder) {
			fmt.Fprintln(os.Stderr, "usage: ship mcp [--role lead|reviewer|builder] [--home DIR]")
			os.Exit(2)
		}
		if *role == engine.ActorReviewer || *role == engine.ActorBuilder {
			actor = *role
		}
	} else if os.Getenv("SHIP_RUN") == "1" || os.Getenv("ANTIGRAVITY_AGENT") != "" {
		actor = "lead" // invoked from an agent's terminal or from inside ship_run
	}
	e := engine.New(home, actor)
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
		os.Exit(1)
	}
}

var reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)

func specSlug(spec string) string {
	slug := strings.Trim(reNotSlug.ReplaceAllString(strings.ToLower(strings.TrimSuffix(filepath.Base(spec), filepath.Ext(spec))), "-"), "-")
	if slug == "" {
		return "spec"
	}
	return slug
}

// writeWorkflow writes .ship/workflows/<slug>.py from the embedded template (0.3.6
// section 5.2, experimental) and returns the line to paste into Antigravity.
func writeWorkflow(root, spec, run string) (string, error) {
	rel := filepath.Join(".ship", "workflows", specSlug(spec)+".py")
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	src := strings.NewReplacer("{{PROJECT}}", q(root), "{{SPEC}}", q(spec), "{{RUN}}", q(run)).Replace(string(assets.Workflow))
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
		return "", err
	}
	return "Experimental. Paste into Antigravity:\n/run-workflow Run " + filepath.ToSlash(rel), nil
}

// detachConduct starts this binary again in its own session, without --detach, with
// output in .ship/runs/conduct-<slug>.log, and returns that log path.
func detachConduct(root, spec string, args []string) (string, error) {
	dir := filepath.Join(root, ".ship", "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	_ = worktree.Repo{Root: root}.EnsureExclude(context.Background())
	log := filepath.Join(dir, "conduct-"+specSlug(spec)+".log")
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var rest []string
	for _, a := range args {
		if a != "--detach" && a != "-detach" {
			rest = append(rest, a)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	c := exec.Command(exe, append([]string{"conduct"}, rest...)...)
	c.Dir, c.Stdout, c.Stderr = root, f, f
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return "", err
	}
	return log, c.Process.Release()
}

func cwdRepo(p string) string {
	if p != "" {
		a, _ := filepath.Abs(p)
		return a
	}
	wd, _ := os.Getwd()
	return wd
}

func dispatch(ctx context.Context, e *engine.Engine, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	project := fs.String("project", "", "repository path (default: current directory)")
	switch cmd {
	case "mcp":
		return mcp.New(e).ServeContext(ctx, os.Stdin, os.Stdout)
	case "hook":
		if len(args) != 1 {
			return errors.New("usage: ship hook EVENT")
		}
		os.Stdout.Write(hook(ctx, e, args[0]))
		return nil
	case "version", "--version", "-v":
		fmt.Println("ship", engine.Version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usage)
		return nil
	case "doctor":
		rn := fs.String("runner", "", "also check a headless runner (agy)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		fmt.Print(engine.Doctor(ctx, e))
		switch *rn {
		case "":
		case "agy":
			fmt.Print("\nHeadless runner: agy\n" + engine.DoctorAgy(ctx, cwdRepo(*project)))
		default:
			return fmt.Errorf("unknown runner %q: only agy is supported", *rn)
		}
		return nil
	case "conduct":
		rn := fs.String("runner", "agy", "the headless runner (agy)")
		detach := fs.Bool("detach", false, "run in the background; output goes to the run log")
		if err := fs.Parse(reorder(args)); err != nil || fs.NArg() != 1 {
			return errors.New("usage: ship conduct PATH [--runner agy] [--detach] [--project DIR]")
		}
		if *rn != "agy" {
			return fmt.Errorf("unknown runner %q: only agy is supported", *rn)
		}
		root := cwdRepo(*project)
		if *detach {
			p, err := detachConduct(root, fs.Arg(0), os.Args[2:])
			if err != nil {
				return err
			}
			fmt.Println("conduct started in the background; follow it with: tail -f", p)
			return nil
		}
		c, _, err := policy.Load(root)
		if err != nil {
			return err
		}
		return conduct.Loop(ctx, e, engine.NextInput{Project: root, Spec: fs.Arg(0)}, conduct.Agy{Dir: root, DeadlineMin: c.Team.DeadlineMin()}, os.Stdout)
	case "workflow":
		run := fs.String("run", "", "run id (default: the spec's current run)")
		if err := fs.Parse(reorder(args)); err != nil || fs.NArg() != 1 {
			return errors.New("usage: ship workflow PATH [--project DIR] [--run ID]   (experimental)")
		}
		line, err := writeWorkflow(cwdRepo(*project), fs.Arg(0), *run)
		if err != nil {
			return err
		}
		fmt.Println(line)
		return nil
	case "status":
		if err := fs.Parse(args); err != nil {
			return err
		}
		out, err := e.Status(ctx, fs.Arg(0), cwdRepo(*project))
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "handoff":
		if len(args) != 1 {
			return errors.New("usage: ship handoff ITEM")
		}
		out, err := e.Handoff(ctx, args[0])
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "log":
		if len(args) != 1 {
			return errors.New("usage: ship log ITEM")
		}
		return printLog(e, args[0])
	case "decide":
		reason := fs.String("reason", "", "why (recorded)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if e.Actor != "user" {
			return errors.New("decisions are the user's: run `ship decide` yourself in your own terminal, not from an agent")
		}
		if fs.NArg() < 2 {
			return errors.New("usage: ship decide ITEM ACTION [TARGET] --reason \"…\"")
		}
		out, err := e.Decide(ctx, fs.Arg(0), fs.Arg(1), fs.Arg(2), *reason)
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "connect":
		dry := fs.Bool("dry-run", false, "show what would change")
		undo := fs.Bool("undo", false, "restore the files changed by the last connect")
		allowMCP := fs.Bool("allow-mcp", false, "also add mcp(ship/*) to Antigravity CLI permissions (no per-call prompts)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.Arg(0) != "antigravity" {
			return errors.New("usage: ship connect antigravity [--project DIR] [--dry-run|--undo]")
		}
		if e.Actor != "user" {
			return errors.New("connect is run by the user")
		}
		if *project != "" { // opt this repository in: guard hooks and the ship-reviewer subagent
			acts, err := connect.Workspace(e.Home, *project, connect.PinnedBinary(e.Home), workspaceRoles(), *dry, *undo)
			printActs(acts)
			if err == nil && !*dry && !*undo {
				fmt.Println("Done. New Antigravity conversations in this repository load the guard and the ship-reviewer and ship-builder subagents. Undo: ship connect antigravity --project DIR --undo")
			}
			return err
		}
		if *undo {
			acts, err := connect.Undo(e.Home)
			printActs(acts)
			return err
		}
		acts, err := connect.InstallAntigravity(e.Home, engine.Version, assets.Skill, *dry, *allowMCP)
		printActs(acts)
		if err == nil && !*dry {
			// Opted-in repositories run the pinned binary: point them at the new one.
			for _, root := range connect.OptedIn(e.Home) {
				if busy, err := e.WorkspaceBusy(root); err != nil || busy {
					fmt.Printf("  - deferred refresh for %s (open items or unavailable state). Retry ship connect antigravity --project %s after checking status.\n", root, root)
					continue
				}
				wacts, werr := connect.Workspace(e.Home, root, connect.PinnedBinary(e.Home), workspaceRoles(), false, false)
				if werr != nil {
					fmt.Printf("  ! %s: %v (rerun ship connect antigravity --project %s)\n", root, werr, root)
				} else if len(wacts) > 0 && wacts[0] != "already up to date" {
					fmt.Printf("  - updated the SHIP guard and subagents in %s\n", root)
				}
			}
		}
		if err == nil && !*dry {
			fmt.Println("Done. Restart Antigravity (or start a new conversation) so it loads the ship MCP server and the /ship skill. Undo: ship connect antigravity --undo")
		}
		return err
	case "start":
		mode := fs.String("mode", "", "answer|build|debug|design|review")
		risk := fs.String("risk", "", "routine|standard|sensitive")
		reason := fs.String("reason", "", "why this mode and risk")
		base := fs.String("base", "", "review mode: the ref to compare with")
		specPath := fs.String("spec", "", "a Markdown spec in the repository to build from")
		part := fs.String("part", "", "with --spec: start this part (e.g. P3)")
		replan := fs.Bool("replan", false, "with --spec: plan it again")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		out, err := e.Start(ctx, engine.StartInput{Project: cwdRepo(*project), Request: strings.Join(fs.Args(), " "), Mode: *mode, Risk: *risk, Reason: *reason, Base: *base, Spec: *specPath, Part: *part, Replan: *replan})
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "continue":
		takeover := fs.Bool("takeover", false, "take the item from another live session")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		out, err := e.Start(ctx, engine.StartInput{Project: cwdRepo(*project), Continue: fs.Arg(0) == "", Item: fs.Arg(0), Takeover: *takeover})
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "record":
		in, err := recordInput(args)
		if err != nil {
			return err
		}
		out, err := e.Record(ctx, in)
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "meter":
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		n, perr := strconv.Atoi(fs.Arg(1))
		if fs.NArg() != 2 || fs.Arg(0) != "quota" || perr != nil {
			return errors.New("usage: ship meter quota N [--project DIR]   (N is the percentage the App shows)")
		}
		out, err := e.MeterQuota(ctx, cwdRepo(*project), n)
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "spec":
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: ship spec PATH [--project DIR]")
		}
		out, err := e.SpecStatus(ctx, cwdRepo(*project), fs.Arg(0))
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "clean":
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: ship clean ITEM [--project DIR]")
		}
		out, err := e.Clean(ctx, cwdRepo(*project), fs.Arg(0))
		if out != "" {
			fmt.Println(out)
		}
		return err
	case "commit":
		msg := fs.String("message", "", "commit message (default: drafted from the item)")
		dry := fs.Bool("dry-run", false, "show the files and message without committing")
		specPath := fs.String("spec", "", "commit every finished, uncommitted part of this spec, in order")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if *specPath != "" {
			if fs.NArg() != 0 || *msg != "" {
				return errors.New("usage: ship commit --spec PATH [--dry-run] [--project DIR]")
			}
			res, err := e.CommitSpec(ctx, cwdRepo(*project), *specPath, *dry)
			if res != nil {
				fmt.Print(res.Render())
			}
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: ship commit ITEM [--message TEXT] [--dry-run] | ship commit --spec PATH [--dry-run] [--project DIR]")
		}
		res, err := e.Commit(ctx, fs.Arg(0), *msg, *dry)
		if err != nil {
			return err
		}
		fmt.Print(res.Render())
		return nil
	case "stats":
		all := fs.Bool("all", false, "one line per item")
		compare := fs.String("compare", "", "another item (e.g. a solo run) to compare ITEM with")
		specPath := fs.String("spec", "", "per-part figures for this spec")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if *specPath != "" {
			if fs.NArg() != 0 || *compare != "" || *all {
				return errors.New("usage: ship stats --spec PATH [--project DIR]")
			}
			out, err := e.SpecStats(ctx, cwdRepo(*project), *specPath)
			if err != nil {
				return err
			}
			fmt.Print(out)
			return nil
		}
		if *compare != "" {
			if fs.NArg() != 1 {
				return errors.New("usage: ship stats ITEM --compare OTHER")
			}
			out, err := e.CompareStats(fs.Arg(0), *compare)
			if err != nil {
				return err
			}
			fmt.Print(out)
			return nil
		}
		if fs.NArg() > 1 || fs.NArg() == 1 && *all {
			return errors.New("usage: ship stats [ITEM | --all] [--project DIR]")
		}
		var out string
		var err error
		if fs.NArg() == 1 {
			out, err = e.Stats(fs.Arg(0))
		} else {
			out, err = e.ProjectStats(ctx, cwdRepo(*project), *all)
		}
		if err != nil {
			return err
		}
		fmt.Print(out)
		return nil
	case "run":
		purpose := fs.String("purpose", "check", "red|green|check|explore")
		crit := fs.String("criterion", "", "criterion id")
		cwd := fs.String("cwd", "", "directory relative to repo root")
		timeout := fs.Int("timeout", 0, "deadline seconds")
		idle := fs.Int("idle", 0, "idle seconds")
		approval := fs.String("approval", "", "user's exact words approving a refused command")
		sep := indexOf(args, "--")
		if sep < 0 {
			if err := fs.Parse(reorder(args)); err != nil {
				return err
			}
			if fs.NArg() != 1 || !strings.EqualFold(*crit, engine.AllCriteria) {
				return errors.New("usage: ship run ITEM [flags] -- COMMAND…, or ship run ITEM --criterion all [--purpose red]")
			}
			out, err := e.RunCriteria(ctx, fs.Arg(0), *purpose)
			fmt.Println(out)
			return err
		}
		if err := fs.Parse(reorder(args[:sep])); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: ship run ITEM [flags] -- COMMAND…")
		}
		out, err := e.Run(ctx, engine.RunInput{Item: fs.Arg(0), Command: strings.Join(args[sep+1:], " "), Purpose: *purpose, Criterion: *crit, Cwd: *cwd, TimeoutS: *timeout, IdleS: *idle, Approval: *approval}, nil)
		if err != nil {
			return err
		}
		fmt.Print(engine.RenderRun(out))
		if out.Refused != "" {
			os.Exit(3)
		}
		return nil
	case "finish":
		summary := fs.String("summary", "", "what was done")
		noRun := fs.Bool("no-run", false, "don't run checks lacking current proof")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		run := !*noRun
		res, handoff, err := e.Finish(ctx, engine.FinishInput{Item: fs.Arg(0), Summary: *summary, RunChecks: &run})
		if err != nil {
			return err
		}
		fmt.Print(engine.RenderFinish(res, handoff))
		return nil
	}
	fmt.Print(usage)
	return fmt.Errorf("unknown command %q", cmd)
}

// reorder moves flags before positional args so `ship decide ITEM review-accept --reason x` works.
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

// sessionFromEnv is the session of the ship_run that started this CLI, if any (0.3.5).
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
	case "dry-run", "undo", "takeover", "no-run", "allow-mcp", "all", "detach":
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

// workspaceRoles are the subagent role files `connect --project` writes.
func workspaceRoles() []connect.Role {
	return []connect.Role{{Name: "ship-reviewer", Tmpl: assets.Reviewer}, {Name: "ship-builder", Tmpl: assets.Builder}, {Name: "ship-builder-lite", Tmpl: assets.BuilderLite}}
}
