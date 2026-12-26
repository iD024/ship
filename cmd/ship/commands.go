package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/mcp"
)

// command runs one `ship` command with the arguments after its name.
type command func(ctx context.Context, e *engine.Engine, args []string) error

// commands are the commands but those that read the debug trace (dispatchDebug).
var commands = map[string]command{
	"mcp":       cmdMCP,
	"hook":      cmdHook,
	"version":   cmdVersion,
	"--version": cmdVersion,
	"-v":        cmdVersion,
	"help":      cmdHelp,
	"--help":    cmdHelp,
	"-h":        cmdHelp,
	"doctor":    cmdDoctor,
	"conduct":   cmdRemoved("ship conduct"),
	"workflow":  cmdRemoved("ship workflow"),
	"status":    cmdStatus,
	"handoff":   cmdHandoff,
	"log":       cmdLog,
	"decide":    cmdDecide,
	"connect":   cmdConnect,
	"start":     cmdStart,
	"continue":  cmdContinue,
	"record":    cmdRecord,
	"meter":     cmdMeter,
	"spec":      cmdSpec,
	"clean":     cmdClean,
	"commit":    cmdCommit,
	"stats":     cmdStats,
	"run":       cmdRun,
	"finish":    cmdFinish,
	"journey":   cmdJourney,
}

// flagSet is a command's flags; every command has --project.
type flagSet struct {
	*flag.FlagSet
	project *string
}

func newFlags(cmd string) flagSet {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	return flagSet{fs, fs.String("project", "", "repository path (default: current directory)")}
}

func (f flagSet) repo() string { return cwdRepo(*f.project) }

// show prints a command's reply as it is.
func show(out string, err error) error {
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}

// showLine is show for a reply without a line end.
func showLine(out string, err error) error {
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

func cmdMCP(ctx context.Context, e *engine.Engine, _ []string) error {
	return mcp.New(e).ServeContext(ctx, os.Stdin, os.Stdout)
}

func cmdHook(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("hook")
	in := fs.String("host", "", "claude: the event comes from Claude Code")
	home := fs.String("home", "", "SHIP store")
	allowRun := fs.Bool("allow-run", false, "SHIP's tools that run commands need no prompt")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errors.New("usage: ship hook EVENT")
	}
	if *home != "" {
		e.Home = *home
	}
	if e.Host = *in; e.Host == engine.HostClaude {
		os.Stdout.Write(hookClaude(ctx, e, fs.Arg(0), *allowRun))
		return nil
	}
	os.Stdout.Write(hook(ctx, e, fs.Arg(0)))
	return nil
}

func cmdVersion(context.Context, *engine.Engine, []string) error {
	fmt.Println("ship", engine.Version)
	return nil
}

func cmdHelp(context.Context, *engine.Engine, []string) error {
	fmt.Print(usage)
	return nil
}

func cmdDoctor(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("doctor")
	runner := fs.String("runner", "", "removed in 0.3.11")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if *runner != "" {
		return errors.New(removedHint("ship doctor --runner"))
	}
	fmt.Print(engine.Doctor(ctx, e))
	fmt.Println(tracingLine(e, fs.repo()))
	return nil
}

func cmdRemoved(what string) command {
	return func(context.Context, *engine.Engine, []string) error { return errors.New(removedHint(what)) }
}

func cmdStatus(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return show(e.Status(ctx, fs.Arg(0), fs.repo()))
}

func cmdHandoff(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: ship handoff ITEM")
	}
	return show(e.Handoff(ctx, args[0]))
}

func cmdLog(_ context.Context, e *engine.Engine, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: ship log ITEM")
	}
	return printLog(e, args[0])
}

func cmdDecide(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("decide")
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
	return showLine(e.Decide(ctx, fs.Arg(0), fs.Arg(1), fs.Arg(2), *reason))
}

func cmdConnect(_ context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("connect")
	dry := fs.Bool("dry-run", false, "show what would change")
	undo := fs.Bool("undo", false, "restore the files changed by the last connect")
	allowMCP := fs.Bool("allow-mcp", false, "SHIP's tools run without the host's prompts (antigravity: the CLI)")
	short := fs.Bool("short", false, "claude: turn Claude Code's own /ship off, so /ship starts SHIP")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if a := fs.Arg(0); a != "antigravity" && a != "claude" {
		return errors.New("usage: ship connect antigravity [--project DIR] [--dry-run|--undo] | ship connect claude [--short] [--dry-run|--undo]")
	}
	if e.Actor != "user" {
		return errors.New("connect is run by the user, in their own terminal")
	}
	if fs.Arg(0) == "claude" {
		return connectClaude(e, *short, *allowMCP, *dry, *undo)
	}
	if *fs.project != "" {
		return connectProject(e, *fs.project, *dry, *undo)
	}
	if *undo {
		acts, err := connect.Undo(e.Home)
		printActs(acts)
		return err
	}
	acts, err := connect.InstallAntigravity(e.Home, engine.Version, assets.Skill, *dry, *allowMCP)
	printActs(acts)
	if err != nil || *dry {
		return err
	}
	refreshProjects(e)
	fmt.Println("Done. Restart Antigravity (or start a new conversation) so it loads the ship MCP server and the /ship skill. Undo: ship connect antigravity --undo")
	return nil
}

// connectClaude writes or removes SHIP's folder in Claude Code.
func connectClaude(e *engine.Engine, short, allowRun, dry, undo bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	c := &connect.Claude{Home: e.Home, Dir: host.ClaudeDir(), Link: filepath.Join(user, ".local", "bin", "ship"), Version: engine.Version, Binary: binary, Short: short, AllowRun: allowRun, Dry: dry}
	if undo {
		acts, err := c.Undo()
		printActs(acts)
		return err
	}
	acts, err := c.Install(func(binary string, allowRun bool) map[string][]byte {
		return assets.ClaudePlugin(engine.Version, binary, e.Home, allowRun)
	})
	printActs(acts)
	if err != nil || dry {
		return err
	}
	fmt.Println("Done. Start a new Claude Code session and send /ship:ship with your request. (Claude Code has its own /ship, which opens pull requests; ship connect claude --short turns that one off.) Undo: ship connect claude --undo")
	return nil
}

// connectProject opts one repository in: guard hooks and the ship-reviewer subagent.
func connectProject(e *engine.Engine, project string, dry, undo bool) error {
	acts, err := connect.Workspace(e.Home, project, connect.PinnedBinary(e.Home), engine.AgentRoles(), dry, undo)
	printActs(acts)
	if err == nil && !dry && !undo {
		fmt.Println("Done. New Antigravity conversations in this repository load the guard and the ship-reviewer and ship-builder subagents. Undo: ship connect antigravity --project DIR --undo")
	}
	return err
}

// refreshProjects points opted-in repositories, which run the pinned binary, at the new one.
func refreshProjects(e *engine.Engine) {
	for _, root := range connect.OptedIn(e.Home) {
		if busy, err := e.WorkspaceBusy(root); err != nil || busy {
			fmt.Printf("  - deferred refresh for %s (open items or unavailable state). Retry ship connect antigravity --project %s after checking status.\n", root, root)
			continue
		}
		acts, err := connect.Workspace(e.Home, root, connect.PinnedBinary(e.Home), engine.AgentRoles(), false, false)
		if err != nil {
			fmt.Printf("  ! %s: %v (rerun ship connect antigravity --project %s)\n", root, err, root)
		} else if len(acts) > 0 && acts[0] != "already up to date" {
			fmt.Printf("  - updated the SHIP guard and subagents in %s\n", root)
		}
	}
}

func cmdStart(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("start")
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
	return show(e.Start(ctx, engine.StartInput{Project: fs.repo(), Request: strings.Join(fs.Args(), " "), Mode: *mode, Risk: *risk, Reason: *reason, Base: *base, Spec: *specPath, Part: *part, Replan: *replan}))
}

func cmdContinue(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("continue")
	takeover := fs.Bool("takeover", false, "take the item from another live session")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	return show(e.Start(ctx, engine.StartInput{Project: fs.repo(), Continue: fs.Arg(0) == "", Item: fs.Arg(0), Takeover: *takeover}))
}

func cmdRecord(ctx context.Context, e *engine.Engine, args []string) error {
	in, err := recordInput(args)
	if err != nil {
		return err
	}
	return showLine(e.Record(ctx, in))
}

func cmdMeter(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("meter")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	n, err := strconv.Atoi(fs.Arg(1))
	if fs.NArg() != 2 || fs.Arg(0) != "quota" || err != nil {
		return errors.New("usage: ship meter quota N [--project DIR]   (N is the percentage the App shows)")
	}
	return showLine(e.MeterQuota(ctx, fs.repo(), n))
}

func cmdSpec(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("spec")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: ship spec PATH [--project DIR]")
	}
	return show(e.SpecStatus(ctx, fs.repo(), fs.Arg(0)))
}

func cmdClean(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("clean")
	old := fs.Bool("old-versions", false, "remove the SHIP binaries nothing uses any more")
	dry := fs.Bool("dry-run", false, "with --old-versions: show what would go without removing it")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if *old && fs.NArg() != 0 || !*old && (fs.NArg() != 1 || *dry) {
		return errors.New("usage: ship clean ITEM [--project DIR] | ship clean --old-versions [--dry-run]")
	}
	var out string
	var err error
	if *old {
		out, err = e.CleanOldVersions(*dry)
	} else {
		out, err = e.Clean(ctx, fs.repo(), fs.Arg(0))
	}
	if out != "" {
		fmt.Println(out)
	}
	return err
}

func cmdCommit(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("commit")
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
		res, err := e.CommitSpec(ctx, fs.repo(), *specPath, *dry)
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
}

func cmdStats(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("stats")
	all := fs.Bool("all", false, "one line per item")
	compare := fs.String("compare", "", "another item (e.g. a solo run) to compare ITEM with")
	specPath := fs.String("spec", "", "per-part figures for this spec")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	switch n := fs.NArg(); {
	case *specPath != "":
		if n != 0 || *compare != "" || *all {
			return errors.New("usage: ship stats --spec PATH [--project DIR]")
		}
		return show(e.SpecStats(ctx, fs.repo(), *specPath))
	case *compare != "":
		if n != 1 {
			return errors.New("usage: ship stats ITEM --compare OTHER")
		}
		return show(e.CompareStats(fs.Arg(0), *compare))
	case n > 1 || n == 1 && *all:
		return errors.New("usage: ship stats [ITEM | --all] [--project DIR]")
	case n == 1:
		return show(e.Stats(fs.Arg(0)))
	}
	return show(e.ProjectStats(ctx, fs.repo(), *all))
}

func cmdRun(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("run")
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
}

func cmdFinish(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("finish")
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
