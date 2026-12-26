package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/trace"
)

func said(in *diagnose.Input) string {
	var b strings.Builder
	for _, s := range in.Talk {
		b.WriteString(s.Who + ": " + s.Text + "\n")
	}
	return b.String()
}

// SHIP's question comes from the trace, the words from the item's log.
func TestBundleHasQuestionsAndRecordedReplies(t *testing.T) {
	t.Parallel()
	bad := twoParts()[:1]
	bad[0]["setup"] = []obj{{"command": "echo oops; exit 3"}}
	f := newConduct(t, parallelCharter, true, bad)
	f.e.knobs.hostConv = func(string, time.Time, time.Time) ([]host.Conversation, string) { return nil, "unknown (no sqlite3)" }
	r := f.next(t, NextInput{})
	if r.Action != "ask" {
		t.Fatalf("it never asked: %+v", r)
	}
	in := debugIn(t, f)
	f.e.BundleFacts(in)
	if want := "SHIP asked: " + trace.Clip(r.Ask, 1500); !strings.Contains(said(in), want) {
		t.Errorf("lacks %q:\n%s", want, said(in))
	}
	if !strings.Contains(said(in), "SHIP recorded: the one yes: ") {
		t.Errorf("no recorded reply:\n%s", said(in))
	}
	if !strings.Contains(in.TalkNote, "your own messages are missing") || !strings.Contains(in.Tokens, "no sqlite3") {
		t.Errorf("nothing says what is missing and why: %q %q", in.TalkNote, in.Tokens)
	}
}

// What the owner really typed, and what the agent had written before it, come from the
// host's conversation, which lies next to its database.
func TestBundleReadsTheConversation(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	f.next(t, NextInput{})
	now, dir := f.e.Now(), t.TempDir()
	for _, d := range []string{"conversations", "brain/c1/.system_generated/logs", "brain/b1/.system_generated/logs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	row := func(source, kind, text string, at time.Duration) string {
		b, _ := json.Marshal(obj{"source": source, "type": kind, "content": text, "created_at": now.Add(at).Format(time.RFC3339Nano)})
		return string(b) + "\n"
	}
	secret := "ghp_" + strings.Repeat("a1B2c3", 6)
	log := row("USER_EXPLICIT", "USER_INPUT", "from another day", -48*time.Hour) +
		row("MODEL", "PLANNER_RESPONSE", "I read the files.", 1*time.Second) +
		row("MODEL", "PLANNER_RESPONSE", "Which price is right?", 2*time.Second) +
		row("MODEL", "PLANNER_RESPONSE", "", 3*time.Second) +
		row("USER_EXPLICIT", "USER_INPUT", "<USER_REQUEST>\n999, key "+secret+"\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nx\n</ADDITIONAL_METADATA>", 4*time.Second) +
		row("MODEL", "PLANNER_RESPONSE", "Open a new conversation.", 5*time.Second)
	write(t, dir, "brain/c1/.system_generated/logs/transcript_full.jsonl", log)
	write(t, dir, "brain/b1/.system_generated/logs/transcript.jsonl", row("USER_EXPLICIT", "USER_INPUT", "Build packet tk_1", 2*time.Second))
	f.e.knobs.hostConv = func(string, time.Time, time.Time) ([]host.Conversation, string) {
		return []host.Conversation{
			{ID: "c1", Path: filepath.Join(dir, "conversations/c1.db"), Created: now, Usage: host.Usage{Input: 1000, CacheRead: 9000, Rows: 2}},
			{ID: "b1", Parent: "c1", Agent: "ship-reviewer", Path: filepath.Join(dir, "conversations/b1.db"), Created: now, Usage: host.Usage{Input: 7, Rows: 1}},
		}, ""
	}
	in := debugIn(t, f)
	f.e.BundleFacts(in)
	got := said(in)
	a, b, c := strings.Index(got, "the agent wrote: Which price is right?"), strings.Index(got, "you wrote: 999"), strings.Index(got, "the agent wrote: Open a new conversation.")
	if a < 0 || b < a || c < b {
		t.Errorf("%d %d %d:\n%s", a, b, c, got)
	}
	for _, no := range []string{"I read the files", "another day", "tk_1", "METADATA", secret} {
		if strings.Contains(got, no) {
			t.Errorf("has %q:\n%s", no, got)
		}
	}
	if in.TalkNote != "" {
		t.Error(in.TalkNote)
	}
	for _, want := range []string{"Lead:    1 conversations; input 1000", "Reviewer: 1 conversations; input 7"} {
		if !strings.Contains(in.Tokens, want) {
			t.Errorf("tokens lack %q:\n%s", want, in.Tokens)
		}
	}
	if strings.Contains(in.Tokens, "Builder") {
		t.Errorf("no Builder ran:\n%s", in.Tokens)
	}
}

func TestPicturesOfAFailedJourneyAreKept(t *testing.T) {
	t.Parallel()
	f, _ := journeyRun(t, noBuild, false)
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", "alpha\n<button>Add to cart</button>\n")
	r := f.next(t, NextInput{Done: "T1"})
	if strings.Contains(r.Do+r.Next+r.Say, ".jpg") {
		t.Errorf("the agent reads about the pictures: %+v", r)
	}
	write(t, f.repo, "page.html", shopP1)
	f.next(t, NextInput{})
	in := debugIn(t, f)
	if len(in.Failures) != 1 || len(in.Failures[0].Shots) != 2 {
		t.Fatalf("%+v", in.Failures)
	}
	for _, p := range in.Failures[0].Shots {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
	if all, _ := filepath.Glob(filepath.Join(f.e.Home, "projects/*/shots/run_*")); len(all) != 1 {
		t.Errorf("pictures of a journey that passed were kept: %v", all)
	}
	if fi, ok := rulesOf(in)[21]; !ok || !strings.Contains(strings.Join(fi.Evidence, "\n"), "J1-360.jpg") {
		t.Errorf("%+v", fi)
	}
}
