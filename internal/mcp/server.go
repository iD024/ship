// Package mcp is a minimal Model Context Protocol server (JSON-RPC 2.0 over stdio,
// newline-delimited) exposing the engine as ship_* tools. Standard library only.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/trace"
)

const defaultProtocol = "2025-06-18"

// Server serves one stdio connection.
type Server struct {
	E   *engine.Engine
	out io.Writer
	wmu sync.Mutex

	mu      sync.Mutex
	cancels map[string]context.CancelFunc // request id -> cancel
	runs    map[string]*bgRun
	wg      sync.WaitGroup

	flight *trace.Flight // `ship debug on --deep`
}

type bgRun struct {
	done   chan struct{}
	out    *engine.RunOutput
	err    error
	cancel context.CancelFunc
	item   string
	setup  bool // purpose=setup: a long answer says to come back when needed
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// New returns a server for e.
func New(e *engine.Engine) *Server {
	return &Server{E: e, cancels: map[string]context.CancelFunc{}, runs: map[string]*bgRun{}}
}

// ServeContext reads requests from in until EOF or until ctx ends (SIGTERM, SIGINT or SIGHUP
// from the client). Either way every command this server started is stopped and recorded
// before it returns, so a stop never leaves a run open or a process group behind.
func (s *Server) ServeContext(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = out
	stopDebug := s.startDebug()
	defer stopDebug()
	s.traceServer("start", "")
	lines := make(chan string)
	scanErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		scanErr <- sc.Err()
		close(lines)
	}()
	var err error
loop:
	for {
		select {
		case <-ctx.Done():
			s.traceServer("signal", stopReason(ctx))
			s.flight.Snapshot(s.E.TraceDir(""), "stop")
			break loop
		case line, ok := <-lines:
			if !ok {
				err = <-scanErr
				if err != nil {
					s.traceServer("stdin_closed", err.Error())
				} else {
					s.traceServer("stdin_closed", "")
				}
				break loop
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var req request
			if err := json.Unmarshal([]byte(line), &req); err != nil {
				s.send(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
				continue
			}
			s.dispatch(req)
		}
	}
	s.shutdown()
	if err != nil {
		s.traceServer("exit", "exit code 1: "+err.Error())
	} else {
		s.traceServer("exit", "exit code 0")
	}
	return err
}

// shutdown stops every command this server started (no orphans) and waits a few seconds
// for their results to be recorded.
func (s *Server) shutdown() {
	s.mu.Lock()
	for _, r := range s.runs {
		r.cancel()
	}
	for _, c := range s.cancels {
		c()
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
	}
}

func (s *Server) send(r response) {
	b, _ := json.Marshal(r)
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.out.Write(append(b, '\n'))
}

func (s *Server) reply(id json.RawMessage, result any) {
	s.send(response{JSONRPC: "2.0", ID: id, Result: result})
}

func (s *Server) fail(id json.RawMessage, code int, msg string) {
	s.send(response{JSONRPC: "2.0", ID: id, Error: &rpcError{code, msg}})
}

func (s *Server) dispatch(req request) {
	isNotification := len(req.ID) == 0
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := p.ProtocolVersion
		if v == "" {
			v = defaultProtocol
		}
		s.E.RecordServer("initialize", 0)
		s.traceList("initialize", 0)
		s.reply(req.ID, map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": s.name(), "version": engine.Version},
			"instructions":    s.instructions(),
		})
	case "notifications/initialized", "initialized":
	case "ping":
		s.reply(req.ID, map[string]any{})
	case "tools/list":
		tools := s.tools()
		s.E.RecordServer("tools_list", len(tools))
		s.traceList("tools/list", len(tools))
		s.reply(req.ID, map[string]any{"tools": tools})
	case "tools/call":
		ctx, cancel := context.WithCancel(context.Background())
		key := string(req.ID)
		s.mu.Lock()
		s.cancels[key] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.cancels, key)
				s.mu.Unlock()
				cancel()
			}()
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			defer func() {
				if r := recover(); r != nil {
					s.tracePanic(p.Name, p.Arguments, r)
					s.reply(req.ID, toolResult(fmt.Sprintf("internal error: %v", r), true))
				}
			}()
			if err := json.Unmarshal(req.Params, &p); err != nil {
				s.fail(req.ID, -32602, "invalid params")
				return
			}
			start := time.Now()
			stopSlow := s.watchSlow(req.ID, p.Name, p.Arguments)
			text, isErr := s.call(ctx, p.Name, p.Arguments)
			stopSlow()
			d := time.Since(start)
			item := s.callItem(p.Name, p.Arguments, text)
			// The trace line is written before the reply so a client that stops at once
			// still leaves it; it never changes the reply.
			s.traceCall(req.ID, p.Name, p.Arguments, item, text, isErr, d)
			// The call counter is written before the reply too, so nothing touches the
			// item's files after the client has its answer.
			name := p.Name
			if s.builder() { // a Builder's ship_run isn't the Lead's
				name = "builder:" + name
			}
			s.E.RecordCall(item, name, d, isErr)
			s.reply(req.ID, toolResult(text, isErr))
		}()
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		if c, ok := s.cancels[string(p.RequestID)]; ok {
			c()
		}
		s.mu.Unlock()
	default:
		if !isNotification {
			s.fail(req.ID, -32601, "method not found: "+req.Method)
		}
	}
}

// callItem names the item a tool call belonged to, for the per-item call counter.
func (s *Server) callItem(tool string, args json.RawMessage, text string) string {
	var in struct {
		Item   string `json:"item"`
		Packet string `json:"packet"`
		RunID  string `json:"run_id"`
	}
	_ = json.Unmarshal(args, &in)
	switch {
	case in.Item != "":
		return in.Item
	case in.Packet != "" && engine.IsTaskPacket(in.Packet):
		return s.E.ItemOfTaskPacket(in.Packet)
	case in.Packet != "":
		return s.E.ItemOfPacket(in.Packet)
	case in.RunID != "":
		s.mu.Lock()
		defer s.mu.Unlock()
		if br := s.runs[in.RunID]; br != nil {
			return br.item
		}
		return ""
	case tool == "ship_start":
		return engine.ItemIn(text)
	}
	return ""
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

func decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	return d.Decode(v)
}

// reviewerTools are the only tools a `ship mcp --role reviewer` server offers.
var reviewerTools = map[string]bool{"ship_packet": true, "ship_search": true, "ship_report": true}

func (s *Server) reviewer() bool { return s.E.Actor == engine.ActorReviewer }

// builderTools are the only tools a `ship mcp --role builder` server offers.
var builderTools = map[string]bool{"ship_packet": true, "ship_write": true, "ship_edit": true, "ship_run": true, "ship_report": true}

func (s *Server) builder() bool { return s.E.Actor == engine.ActorBuilder }

func (s *Server) name() string {
	if s.builder() {
		return "ship_build"
	}
	if s.reviewer() {
		return "ship_review"
	}
	return "ship"
}

func (s *Server) instructions() string {
	if s.builder() {
		return "SHIP builder server. Fetch your task packet with ship_packet, write files with ship_write and ship_edit, run your criteria's checks with ship_run, report once with ship_report."
	}
	if s.reviewer() {
		return "SHIP reviewer server. Fetch your packet with ship_packet, search the reviewed snapshot with ship_search, report once with ship_report."
	}
	return "SHIP engine. Use ship_start first; run every build/test command with ship_run; only ship_finish can mark work done."
}

// The Lead's server lists seven tools. ship_handoff, ship_run_wait and ship_doctor
// and the reviewer tools stay callable for older skills and clients, but are not listed:
// every listed tool costs the agent a schema read.
func (s *Server) tools() []obj {
	if s.builder() {
		return builderToolList()
	}
	var out []obj
	for _, t := range tools() {
		if reviewerTools[t["name"].(string)] == s.reviewer() {
			out = append(out, t)
		}
	}
	return out
}

// callHook, when set by a test, runs before every tool (0.3.8 fault tests: a panic).
var callHook func(tool string)

// call runs one tool and returns its text.
func (s *Server) call(ctx context.Context, name string, args json.RawMessage) (string, bool) {
	if callHook != nil {
		callHook(name)
	}
	e := s.E
	errOut := func(err error) (string, bool) { return "Error: " + err.Error(), true }
	if s.reviewer() && !reviewerTools[name] {
		return "Error: the reviewer server offers only ship_packet, ship_search and ship_report", true
	}
	if s.builder() {
		return s.callBuilder(ctx, name, args)
	}
	if engine.IsTaskPacket(packetArg(args)) && reviewerTools[name] {
		return "Error: task packets (tk_…) belong to the ship-builder subagent's own server", true
	}
	switch name {
	case "ship_start":
		var in engine.StartInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.Start(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_status":
		var in struct {
			Item, Project string
			Full          bool
		}
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		if in.Full && in.Item != "" {
			b, err := e.Handoff(ctx, in.Item)
			if err != nil {
				return errOut(err)
			}
			return b, false
		}
		b, err := e.Status(ctx, in.Item, in.Project)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_record":
		var in engine.RecordInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.Record(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_run":
		var in struct {
			engine.RunInput
			WaitS  int    `json:"wait_s"`
			RunID  string `json:"run_id"`
			Cancel bool   `json:"cancel"`
		}
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		switch {
		case in.RunID != "":
			return s.waitRun(ctx, in.RunID, in.WaitS, in.Cancel)
		case strings.EqualFold(in.Criterion, engine.AllCriteria):
			if strings.TrimSpace(in.Command) != "" {
				return "Error: criterion=all runs each criterion's own check; leave command out (or name one criterion)", true
			}
			b, err := e.RunCriteria(ctx, in.Item, in.Purpose)
			if err != nil {
				return b + "Error: " + err.Error(), true
			}
			return b, false
		}
		return s.startRun(ctx, in.RunInput, in.WaitS)
	case "ship_run_wait":
		var in struct {
			RunID  string `json:"run_id"`
			WaitS  int    `json:"wait_s"`
			Cancel bool   `json:"cancel"`
		}
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		return s.waitRun(ctx, in.RunID, in.WaitS, in.Cancel)
	case "ship_next":
		var in engine.NextInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		res, err := e.Next(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return nextText(res), false
	case "ship_finish":
		var in engine.FinishInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		res, handoff, err := e.Finish(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return engine.RenderFinish(res, handoff), false
	case "ship_handoff":
		var in struct{ Item string }
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.Handoff(ctx, in.Item)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_doctor":
		return engine.Doctor(ctx, e), false
	case "ship_review_request":
		var in engine.ReviewRequestInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.RequestReview(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return b, strings.HasPrefix(b, "Refused")
	case "ship_packet":
		var in struct{ Packet string }
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.ReviewPacketText(ctx, in.Packet)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_search":
		var in engine.SearchInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.Search(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return b, false
	case "ship_report":
		var in engine.ReportInput
		if err := decode(args, &in); err != nil {
			return errOut(err)
		}
		b, err := e.Report(ctx, in)
		if err != nil {
			return errOut(err)
		}
		return b, false
	}
	return "Error: unknown tool " + name, true
}

func packetArg(args json.RawMessage) string {
	var in struct {
		Packet string `json:"packet"`
	}
	_ = json.Unmarshal(args, &in)
	return in.Packet
}

// callBuilder runs one Builder tool.
func (s *Server) callBuilder(ctx context.Context, name string, args json.RawMessage) (string, bool) {
	e := s.E
	errOut := func(err error) (string, bool) { return "Error: " + err.Error(), true }
	if !builderTools[name] {
		return "Error: the builder server offers only ship_packet, ship_write, ship_edit, ship_run and ship_report", true
	}
	if p := packetArg(args); p != "" && !engine.IsTaskPacket(p) {
		return "Error: " + p + " is a review packet; a Builder takes the tk_… packet id from its message", true
	}
	var b string
	var err error
	switch name {
	case "ship_packet":
		var in struct{ Packet string }
		if err = decode(args, &in); err == nil {
			b, err = e.BuilderPacket(ctx, in.Packet)
		}
	case "ship_write":
		var in struct{ Packet, Path, Content string }
		if err = decode(args, &in); err == nil {
			b, err = e.BuilderWrite(ctx, in.Packet, in.Path, in.Content)
		}
	case "ship_edit":
		var in struct{ Packet, Path, Old, New string }
		if err = decode(args, &in); err == nil {
			b, err = e.BuilderEdit(ctx, in.Packet, in.Path, in.Old, in.New)
		}
	case "ship_run":
		var in engine.BuilderRunInput
		if err = decode(args, &in); err == nil {
			b, err = e.BuilderRun(ctx, in)
		}
	case "ship_report":
		var in engine.BuilderReportInput
		if err = decode(args, &in); err == nil {
			b, err = e.BuilderReport(ctx, in)
		}
	}
	if err != nil {
		return errOut(err)
	}
	return b, false
}

func clampWait(w int) time.Duration {
	if w <= 0 {
		w = 45
	}
	if w > 110 {
		w = 110
	}
	return time.Duration(w) * time.Second
}

// runWait is how long ship_run waits: a look-around run (purpose=explore) with no wait_s
// waits 30 s, everything else 45 s.
func runWait(purpose string, waitS int) time.Duration {
	if waitS <= 0 && purpose == "setup" {
		waitS = 110
	}
	if waitS <= 0 && purpose == "explore" {
		waitS = 30
	}
	return clampWait(waitS)
}

// startRun starts the command in the background and waits up to wait_s for it.
func (s *Server) startRun(reqCtx context.Context, in engine.RunInput, waitS int) (string, bool) {
	runCtx, cancel := context.WithCancel(context.Background())
	br := &bgRun{done: make(chan struct{}), cancel: cancel, item: in.Item, setup: in.Purpose == "setup"}
	started := make(chan string, 1)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(br.done)
		br.out, br.err = s.E.Run(runCtx, in, func(id string) {
			s.mu.Lock()
			s.runs[id] = br
			s.mu.Unlock()
			started <- id
		})
	}()
	return s.await(reqCtx, br, started, runWait(in.Purpose, waitS))
}

func (s *Server) await(reqCtx context.Context, br *bgRun, started chan string, wait time.Duration) (string, bool) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	runID := ""
	for {
		select {
		case id := <-started:
			runID = id
		case <-br.done:
			if br.err != nil {
				return "Error: " + br.err.Error(), true
			}
			return engine.RenderRun(br.out), br.out.Refused != ""
		case <-reqCtx.Done():
			br.cancel()
			<-br.done
			return "Cancelled: the command was stopped (process group killed).", true
		case <-timer.C:
			if runID == "" {
				select {
				case runID = <-started:
				default:
				}
			}
			if br.setup {
				return fmt.Sprintf("Still running (run_id %s). This is a setup step with its own deadline: do other work, and call ship_run with run_id=%s when you're next needed (add cancel=true to stop it). Don't poll and don't start it again.", runID, runID), false
			}
			return fmt.Sprintf("Still running (run_id %s). It keeps running under its deadline. Call ship_run with run_id=%s to wait for the result (add cancel=true to stop it). Don't start it again.", runID, runID), false
		}
	}
}

func (s *Server) waitRun(reqCtx context.Context, runID string, waitS int, cancel bool) (string, bool) {
	s.mu.Lock()
	br := s.runs[runID]
	s.mu.Unlock()
	if br == nil {
		return "Error: no running command with run_id " + runID + " in this session. If it finished, its result is in ship_status.", true
	}
	if cancel {
		br.cancel()
		<-br.done
		if br.out != nil {
			return "Cancelled.\n" + engine.RenderRun(br.out), false
		}
		return "Cancelled.", false
	}
	started := make(chan string, 1)
	started <- runID
	if br.setup && waitS <= 0 {
		waitS = 110
	}
	return s.await(reqCtx, br, started, clampWait(waitS))
}

// nextText is ship_next's reply: the compact JSON of the result, nothing else.
func nextText(r engine.NextResult) string {
	b, err := json.Marshal(r)
	if err != nil {
		return "Error: " + err.Error()
	}
	return string(b)
}
