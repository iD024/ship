package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/trace"
)

// The server's trace lines. None of this changes what the agent receives: the
// reply is sent first and every trace write is best-effort and swallowed.

// traceArgs are the argument fields that tie a call to an item or project.
type traceArgs struct {
	Item    string `json:"item"`
	Project string `json:"project"`
	Packet  string `json:"packet"`
	RunID   string `json:"run_id"`
	Spec    string `json:"spec"`
}

func parseTraceArgs(raw json.RawMessage) traceArgs {
	var a traceArgs
	_ = json.Unmarshal(raw, &a)
	return a
}

// traceServer writes a server line (start, stdin_closed, signal, exit, panic) to the
// store root, where `ship timeline` and `ship diagnose` look for server lines.
func (s *Server) traceServer(event, text string) {
	l := trace.Line{Kind: trace.KindServer, Event: event, Text: trace.Text(text)}
	if event == "start" {
		exe, _ := os.Executable()
		l.Command = trace.Clip(exe, 200)
	}
	s.E.Trace("", "", l)
}

// traceCall writes the call line for one finished tools/call.
func (s *Server) traceCall(reqID json.RawMessage, tool string, raw json.RawMessage, item, text string, isErr bool, d time.Duration) {
	defer func() { _ = recover() }()
	if !s.E.TraceOn("") {
		return
	}
	a := parseTraceArgs(raw)
	l := trace.Line{Kind: trace.KindCall, Method: "tools/call", Tool: tool, RequestID: trace.Clip(string(reqID), 40),
		Args: trace.SummarizeArgs(raw), Error: isErr, MS: d.Milliseconds(), Packet: a.Packet, RunID: a.RunID, Spec: a.Spec}
	trace.Answer(&l, text)
	if isErr {
		l.ErrorText = trace.Text(strings.TrimPrefix(text, "Error: "))
	}
	if tool == "ship_next" {
		var r struct{ Run, Step, Action string }
		if json.Unmarshal([]byte(text), &r) == nil {
			l.SpecRun, l.Step, l.Action = r.Run, r.Step, r.Action
		}
	}
	s.E.TraceCall(item, a.Project, l)
	if trace.CachedSettings(s.E.Home).Full(time.Now()) {
		dir := s.E.ItemProjectDir(item)
		if dir == "" {
			dir = s.E.TraceDir("")
		}
		trace.AppendFull(dir, l, text)
	}
}

// traceList writes the line for initialize or tools/list.
func (s *Server) traceList(method string, tools int) {
	s.E.Trace("", "", trace.Line{Kind: trace.KindCall, Method: method, Count: tools})
}

// watchSlow writes a slow line and a goroutine dump if the call is still running after
// trace.SlowAfter; the returned stop func ends the watch.
func (s *Server) watchSlow(reqID json.RawMessage, tool string, raw json.RawMessage) (stop func()) {
	if !s.E.TraceOn("") {
		return func() {}
	}
	t := time.AfterFunc(trace.SlowAfter, func() {
		defer func() { _ = recover() }()
		a := parseTraceArgs(raw)
		dir := s.E.ItemProjectDir(a.Item)
		if dir == "" {
			dir = s.E.TraceDir("")
		}
		dump := trace.WriteGoroutines(dir, "slow-"+tool)
		if p := s.flight.Snapshot(dir, "slow"); p != "" && dump == "" {
			dump = p
		}
		l := trace.Line{Kind: trace.KindSlow, Method: "tools/call", Tool: tool, RequestID: trace.Clip(string(reqID), 40),
			Args: trace.SummarizeArgs(raw), MS: trace.SlowAfter.Milliseconds(), File: dump, Packet: a.Packet, RunID: a.RunID}
		s.E.TraceCall(a.Item, a.Project, l)
	})
	return func() { t.Stop() }
}

// tracePanic writes a crash file and a panic line for a tool call that panicked.
func (s *Server) tracePanic(tool string, raw json.RawMessage, r any) {
	defer func() { _ = recover() }()
	stack := debug.Stack()
	a := parseTraceArgs(raw)
	dir := s.E.ItemProjectDir(a.Item)
	if dir == "" {
		dir = s.E.TraceDir("")
	}
	call := tool + " " + trace.SummarizeArgs(raw)
	p := trace.WriteCrash(dir, s.roleName(), engine.Version, call, r, stack)
	s.flight.Snapshot(dir, "panic")
	s.E.TraceCall(a.Item, a.Project, trace.Line{Kind: trace.KindServer, Event: "panic", Tool: tool, File: p, Error: true, Text: trace.Text(fmt.Sprint(r))})
}

func (s *Server) roleName() string {
	switch {
	case s.builder():
		return "builder"
	case s.reviewer():
		return "reviewer"
	}
	return "lead"
}

// startDebug starts what `ship debug on --deep` asks for and the SIGUSR1 handler of
// `ship debug dump`. It returns a func that stops both.
func (s *Server) startDebug() func() {
	if !s.E.TraceOn("") {
		return func() {}
	}
	if trace.CachedSettings(s.E.Home).Deep(time.Now()) {
		s.flight = trace.StartFlight()
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ch:
				p := trace.WriteGoroutines(s.E.TraceDir(""), "dump-"+s.roleName())
				s.E.Trace("", "", trace.Line{Kind: trace.KindServer, Event: "dump", File: p})
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
		s.flight.Stop()
	}
}

// stopReason names why the server's context ended: the signal, when there was one.
func stopReason(ctx context.Context) string {
	if c := context.Cause(ctx); c != nil && !errors.Is(c, context.Canceled) {
		return c.Error()
	}
	return "context cancelled"
}
