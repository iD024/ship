package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/engine"
)

// watchEvery is how often `ship watch` reloads the records; a test shortens it.
var watchEvery = 2 * time.Second

// watchIterations stops `ship watch` after this many polls when above zero (tests).
var watchIterations = 0

func cmdTimeline(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("timeline", flag.ContinueOnError)
	sf := addScopeFlags(fs)
	asJSON := fs.Bool("json", false, "the loaded records as JSON")
	htmlOut := fs.String("html", "", "write one self-contained HTML page to this file")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	sc, err := sf.scope(fs)
	if err != nil {
		return err
	}
	in, err := e.DebugInput(sc)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(in)
	}
	if *htmlOut != "" {
		f, err := os.Create(*htmlOut)
		if err != nil {
			return err
		}
		if err := diagnose.RenderHTML(in, f); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println("wrote", *htmlOut)
		return nil
	}
	diagnose.RenderTimeline(in, os.Stdout)
	return nil
}

func cmdWatch(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	sf := addScopeFlags(fs)
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	sc, err := sf.scope(fs)
	if err != nil {
		return err
	}
	var last time.Time
	first := true
	lastStatus := ""
	for n := 1; ; n++ {
		in, err := e.DebugInput(sc)
		if err != nil {
			return err
		}
		if first {
			for _, h := range diagnose.Header(in) {
				fmt.Println(h)
			}
			fmt.Println()
			first = false
		}
		rows := diagnose.Timeline(in)
		if lastStatus != "" {
			fmt.Print("\r\033[K") // erase the status line before more rows
		}
		last = diagnose.WriteRows(os.Stdout, rows, last)
		lastStatus = WaitingOn(in)
		fmt.Print(lastStatus)
		if watchIterations > 0 && n >= watchIterations {
			fmt.Println()
			return nil
		}
		select {
		case <-ctx.Done():
			fmt.Println()
			return nil
		case <-time.After(watchEvery):
		}
	}
}

// WaitingOn is the one status line for `ship watch`: what SHIP is waiting on now.
func WaitingOn(in *diagnose.Input) string {
	now := time.Now()
	ends := map[string]bool{}
	for _, l := range in.Lines {
		if l.Kind == "run" && l.Event == "end" {
			ends[l.RunID] = true
		}
	}
	open := false
	for _, it := range in.Items {
		if it.Open {
			open = true
		}
	}
	if !open {
		return "nothing open: no item is waiting"
	}
	// a run started and not ended
	for i := len(in.Lines) - 1; i >= 0; i-- {
		l := in.Lines[i]
		if l.Kind == "run" && l.Event == "start" && l.RunID != "" && !ends[l.RunID] {
			cmd := l.Command
			if f := strings.Fields(cmd); len(f) > 2 {
				cmd = strings.Join(f[:2], " ")
			}
			return fmt.Sprintf("%s running %s", cmd, since(now, l.TS))
		}
	}
	// a packet handed out and not reported
	reported := map[string]bool{}
	for _, l := range in.Lines {
		if l.Kind == "call" && (l.Tool == "ship_report" || l.Event == "task_reported") && l.Packet != "" {
			reported[l.Packet] = true
		}
	}
	for i := len(in.Lines) - 1; i >= 0; i-- {
		l := in.Lines[i]
		if l.Kind == "conduct" && l.Event == "packet" && l.Packet != "" && !reported[l.Packet] {
			task := l.Task
			if task == "" {
				task = in.Packets[l.Packet].Task
			}
			return fmt.Sprintf("waiting on Builder %s for %s", task, since(now, l.TS))
		}
	}
	for i := len(in.Lines) - 1; i >= 0; i-- {
		l := in.Lines[i]
		if l.Kind == "call" && l.Tool == "ship_next" {
			return fmt.Sprintf("waiting on the Lead (last ship_next %s ago)", since(now, l.TS))
		}
	}
	if n := len(in.Lines); n > 0 {
		return fmt.Sprintf("waiting on the Lead (last activity %s ago)", since(now, in.Lines[n-1].TS))
	}
	return "waiting for the first call"
}

func since(now, t time.Time) string {
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}
