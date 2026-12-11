package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/record"
)

// M2.5: measure how much work an item cost. The MCP server counts every tool call per
// item in calls.jsonl beside the event log; `ship stats` combines it with the log.

const callsFile = "calls.jsonl"

// maxCallsBytes bounds calls.jsonl; later calls are not counted.
const maxCallsBytes = 1 << 20

type callLine struct {
	TS    time.Time `json:"ts"`
	Tool  string    `json:"tool"`
	MS    int64     `json:"ms"`
	Error bool      `json:"error,omitempty"`
}

var reItemID = regexp.MustCompile(`\bit_[0-9A-Z]{20}\b`)

// ItemIn returns the first item id that appears in text, or "".
func ItemIn(text string) string { return reItemID.FindString(text) }

// RecordCall counts one MCP tool call against an item. It is best-effort: a failure to
// count never affects the call.
func (e *Engine) RecordCall(item, tool string, d time.Duration, isErr bool) {
	if item == "" {
		return
	}
	_, dir, err := e.findItem(item)
	if err != nil {
		return
	}
	p := filepath.Join(dir, callsFile)
	if fi, err := os.Stat(p); err == nil && fi.Size() > maxCallsBytes {
		return
	}
	b, err := json.Marshal(callLine{TS: e.Now().UTC(), Tool: tool, MS: d.Milliseconds(), Error: isErr})
	if err != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

// ItemOfPacket returns the item a review packet belongs to, or "".
func (e *Engine) ItemOfPacket(packet string) string {
	if !rePacket.MatchString(packet) {
		return ""
	}
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "packets", packet+".json"))
	if len(m) == 0 {
		return ""
	}
	b, err := os.ReadFile(m[0])
	if err != nil {
		return ""
	}
	var p struct {
		Item string `json:"item_id"`
	}
	if json.Unmarshal(b, &p) != nil {
		return ""
	}
	return p.Item
}

// Stats summarizes what an item cost: tool calls, commands, review rounds, packet sizes
// and time.
func (e *Engine) Stats(item string) (string, error) {
	pid, dir, err := e.findItem(item)
	if err != nil {
		return "", err
	}
	lg, err := record.Open(dir, item)
	if err != nil {
		return "", err
	}
	evs, _, err := lg.Events()
	if err != nil {
		return "", err
	}
	if len(evs) == 0 {
		return "", fmt.Errorf("item %s has no events", item)
	}
	st := Project(evs)
	kinds := map[string]int{}
	var end time.Time
	for _, ev := range evs {
		kinds[ev.Kind]++
		if ev.Kind == "finish_attempt" || ev.Kind == "review_accepted" {
			end = ev.TS
		}
	}
	if end.IsZero() {
		end = evs[len(evs)-1].TS
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Item %s: %s, mode %s, risk %s.\n", item, st.Status, st.Mode, st.Risk)
	fmt.Fprintf(&b, "Time: %s (first event to last finish).\n", end.Sub(evs[0].TS).Round(time.Second))

	calls, total, errs := readCalls(filepath.Join(dir, callsFile))
	if total > 0 {
		fmt.Fprintf(&b, "SHIP tool calls: %d (%d returned an error): %s.\n", total, errs, countList(calls))
	} else {
		b.WriteString("SHIP tool calls: not counted (the item predates 0.2.5's call counter); estimates from the log follow.\n")
	}
	purposes := map[string]int{}
	for _, r := range st.Runs {
		p := r.Purpose
		if p == "" {
			p = "check"
		}
		purposes[p]++
	}
	fmt.Fprintf(&b, "Commands run: %d: %s.\n", len(st.Runs), countList(purposes))
	rec := map[string]int{}
	for _, k := range []string{"criteria", "plan", "step", "decision", "blocker", "unblocked", "lesson", "dead_end", "note", "mode", "design", "finding_resolved"} {
		if kinds[k] > 0 {
			rec[k] = kinds[k]
		}
	}
	fmt.Fprintf(&b, "Recorded facts: %s.\n", countList(rec))
	reports, rounds := 0, 0
	for _, r := range st.Reviews {
		if st.reportFor(r.Packet) != nil {
			rounds++
		}
	}
	reports = len(st.Reports)
	fmt.Fprintf(&b, "Review requests: %d; rounds with a verdict: %d; reports: %d; rejected reports: %d; carried over cosmetic edits: %d.\n",
		len(st.Reviews), rounds, reports, len(st.Rejected), kinds["review_carried"])
	var sizes []string
	sum := 0
	for _, r := range st.Reviews {
		fi, err := os.Stat(e.packetPath(pid, r.Packet))
		if err != nil {
			continue
		}
		sum += int(fi.Size())
		sizes = append(sizes, fmt.Sprintf("%s %d KB", r.Packet, fi.Size()>>10))
	}
	if len(sizes) > 0 {
		fmt.Fprintf(&b, "Review packets: %d KB in all (%s).\n", sum>>10, strings.Join(sizes, ", "))
	}
	if st.LastFinish != nil {
		fmt.Fprintf(&b, "Finish attempts: %d; last result: %s.\n", kinds["finish_attempt"], st.LastFinish.Status)
	}
	return b.String(), nil
}

func readCalls(p string) (map[string]int, int, int) {
	out := map[string]int{}
	f, err := os.Open(p)
	if err != nil {
		return out, 0, 0
	}
	defer f.Close()
	total, errs := 0, 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var c callLine
		if json.Unmarshal(sc.Bytes(), &c) != nil || c.Tool == "" {
			continue
		}
		out[c.Tool]++
		total++
		if c.Error {
			errs++
		}
	}
	return out, total, errs
}

func countList(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return strings.Join(parts, ", ")
}
