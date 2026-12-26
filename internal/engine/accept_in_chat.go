package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/trace"
)

// Accept in chat. The owner may close a reviewed item with a chat reply instead of
// `ship decide ITEM review-accept`. It is the one decision about a review that chat can
// make, and only when an independent Reviewer passed exactly these files.
//
// The agent passes the words on, so this is a weaker safeguard than the terminal. SHIP
// makes up for what it can: the words count only after READY FOR REVIEW was shown for
// these files (review_asked), and they are compared with the conversation when the host
// lets SHIP see it. The PreToolUse hook runs right before the Lead's call and knows the
// conversation, the user's last message and the transcript. What could be checked is
// recorded with the words, and shown wherever the acceptance is.

const (
	proofTranscript = "checked against the conversation"
	proofHook       = "matches the user's last message as the App reported it; its time was not checked"
	proofNone       = "passed on by the agent, not checked"

	acceptSeenFor = 2 * time.Minute // from the hook to the call it announced
	maxTranscript = 64 << 20
)

// ReviewAsk is the event review_asked: READY FOR REVIEW was shown for these files. Only
// words that came later can accept them.
type ReviewAsk struct {
	Snapshot string    `json:"snapshot"`
	Packet   string    `json:"packet"`
	Policy   string    `json:"policy"`
	TS       time.Time `json:"-"`
}

// Acceptance is the owner's acceptance of a review, from the terminal or from chat.
type Acceptance struct {
	Source string `json:"source"` // user_chat, else the terminal
	Text   string `json:"text"`
	Proof  string `json:"proof"`
}

func (a *Acceptance) inChat() bool { return a != nil && a.Source == "user_chat" }

func (a *Acceptance) String() string {
	words := `"` + clip(normSpace(a.Text), 160) + `"`
	switch {
	case a.inChat():
		return "accepted in chat (" + words + "; " + a.Proof + ")"
	case strings.TrimSpace(a.Text) == "":
		return "accepted in the terminal"
	}
	return "accepted in the terminal (" + words + ")"
}

// chatAcceptProblem says why a chat reply can't accept this item's review now, beyond what
// decisionProblem refuses for the terminal too.
func chatAcceptProblem(s *State, snap string) string {
	if s.Mode != "build" && s.Mode != "debug" {
		return "only built work is accepted in chat"
	}
	r := reviewAt(s, "code", snap, s.Updated)
	if f := s.LastFinish; f == nil || f.ReviewPacket == "" || r.Status != "pass" || r.Override != nil || r.Report == nil ||
		!strings.HasPrefix(r.Report.Verdict, "pass") {
		return "no independent review passed for these files"
	} else if r.Report.Actor != ActorReviewer {
		return "the review was reported by the Lead's own SHIP server, not by ship-reviewer's"
	}
	return ""
}

func (s *State) askNow(snap string) ReviewAsk {
	a := ReviewAsk{Snapshot: snap}
	if f := s.LastFinish; f != nil {
		a.Packet, a.Policy = f.ReviewPacket, f.PolicyID
	}
	return a
}

// asked is the review_asked event for what waits now, or nil.
func (s *State) asked(snap string) *ReviewAsk {
	if a := s.ReviewAsked; a != nil {
		now := s.askNow(snap)
		if now.TS = a.TS; now == *a {
			return a
		}
	}
	return nil
}

// askReview is what the owner sees when an item waits for them: what they accept, what the
// Reviewer said, one question; and how the Lead records the reply. It notes that it was
// shown. Both are "" when the item is not acceptable now.
func (h *handle) askReview(ctx context.Context) (show, reply string, err error) {
	s, f := h.st, h.st.LastFinish
	if f == nil || s.Status != StReadyForReview {
		return "", "", nil
	}
	cmd := offer(s, h.charter, f.Snapshot, "review-accept", "")
	if cmd == "" {
		return "", "", nil
	}
	name := cmpOr(s.SpecPart, "this item")
	var b strings.Builder
	if files, err := ownFiles(ctx, h, s); err != nil {
		b.WriteString("Files: could not be listed (" + clip(err.Error(), 160) + ").\n")
	} else {
		fmt.Fprintf(&b, "Files (%d): %s.\n", len(files), cmpOr(strings.Join(firstN(files, 20), ", "), "none"))
	}
	r := reviewAt(s, "code", f.Snapshot, s.Updated)
	first, _, _ := strings.Cut(r.describe(), "\n")
	b.WriteString("Review: " + first)
	if r.Report != nil && r.Report.Summary != "" {
		b.WriteString(": " + strings.TrimRight(statement(clip(normSpace(r.Report.Summary), 300)), "."))
	}
	b.WriteString(".\n")
	caveats := slices.Clone(f.Caveats)
	if len(caveats) == 0 {
		b.WriteString("Caveats: none.\n")
	} else {
		b.WriteString("Caveats, still open:\n")
		for _, c := range caveats {
			b.WriteString("- " + statement(c) + "\n")
		}
	}
	if p := chatAcceptProblem(s, f.Snapshot); p != "" {
		fmt.Fprintf(&b, "Do you accept %s as it is? Say so in your terminal with %s (not in chat: %s), or say here what to change.\n", name, cmd, p)
		return b.String(), "If they want changes, make them and finish again.", nil
	}
	fmt.Fprintf(&b, "Do you accept %s as it is? Answer here, or run %s.\n", name, cmd)
	if s.asked(f.Snapshot) == nil {
		if err := h.append("review_asked", f.Snapshot, s.askNow(f.Snapshot)); err != nil {
			return "", "", err
		}
	}
	return b.String(), "If they accept: " + chatCall(s.Item, "review-accept") + ". The text is their whole message, unchanged. If they want changes, make them and finish again.", nil
}

// statement keeps a quoted text from reading as a second question.
func statement(s string) string { return strings.ReplaceAll(s, "?", ".") }

// acceptInChat performs review-accept from the owner's chat reply.
func (e *Engine) acceptInChat(ctx context.Context, h *handle, d ownerDecision, words string) (string, error) {
	s := h.st
	switch {
	case e.Actor == ActorReviewer:
		return "", errors.New("decision: only the Lead passes on the owner's reply")
	case e.CLI:
		return "", fmt.Errorf("decision: in the terminal the owner accepts a review with `ship decide %s review-accept`; a chat reply is recorded with the Lead's ship_record tool", s.Item)
	case d.target != "" && !strings.EqualFold(d.target, s.SpecPart) && d.target != s.Item:
		return "", fmt.Errorf("decision: ref=%q does not name this item (%s)", d.ref(), cmpOr(s.SpecPart, s.Item))
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	if p := decisionProblem(s, h.charter, snap.ID, "review-accept", ""); p != "" {
		return "", fmt.Errorf("decision: review-accept: %s", p)
	}
	if p := chatAcceptProblem(s, snap.ID); p != "" {
		return "", fmt.Errorf("decision: %s, so the owner accepts it in their terminal: %s", p, offer(s, h.charter, snap.ID, "review-accept", ""))
	}
	show := "ship_finish(item=" + s.Item + ")"
	if s.SpecRole == "part" {
		show = "ship_next"
	}
	ask := s.asked(snap.ID)
	if ask == nil {
		return "", fmt.Errorf("decision: READY FOR REVIEW was not shown for these files yet. Call %s, show the owner what it says, and wait for their reply", show)
	}
	proof, err := e.proveWords(ctx, s, words, ask.TS)
	if err != nil {
		return "", fmt.Errorf("decision: %w. Nothing was accepted. Show the owner what %s says, wait for their reply, and pass on that whole message; or they run %s", err, show, offer(s, h.charter, snap.ID, "review-accept", ""))
	}
	if _, err := h.acceptReview(snap, Acceptance{Source: "user_chat", Text: words, Proof: proof}); err != nil {
		return "", err
	}
	out := cmpOr(s.SpecPart, s.Item) + " " + h.st.Accepted.String() + "."
	if l := h.closeAccepted(ctx); l != "" {
		out += "\n" + l
	}
	return out, nil
}

// landInChat takes a finished spec into the owner's branch after their yes in the chat. It
// only moves the branch to commits that are there; anything else is for ship commit.
func (e *Engine) landInChat(ctx context.Context, h *handle, words string) (string, error) {
	s := h.st
	own := "they run `ship commit --spec " + s.Spec + "` in their own terminal"
	switch {
	case e.Actor == ActorReviewer:
		return "", errors.New("decision: only the Lead passes on the owner's reply")
	case e.CLI:
		return "", errors.New("decision: in the terminal " + own)
	case s.LastStep == nil || s.LastStep.Action != "done":
		return "", errors.New("decision: call ship_next first and show the owner its report")
	}
	if _, err := e.proveWords(ctx, s, words, s.Updated); err != nil {
		return "", fmt.Errorf("decision: %w. Nothing was moved. Ask the owner again, or %s", err, own)
	}
	landed, note, err := e.landBranch(ctx, s.Root, e.specViewOf(s.Project, s.Spec), false)
	if err != nil {
		return "", err
	}
	if landed == "" {
		why, _, _ := strings.Cut(note, ", so ")
		return "", fmt.Errorf("decision: %s. Nothing was moved. To commit the parts anew, %s", cmpOr(strings.TrimSuffix(why, "."), "the run has no branch"), own)
	}
	e.TraceCall("", s.Root, trace.Line{Kind: trace.KindGit, Event: "landed", Spec: s.Spec, Text: trace.Text(landed)})
	return landed, h.append("decision", "", map[string]string{"text": words, "source": "user_chat", "ref": "commit"})
}

// closeAccepted keeps what the owner accepted, and commits a part.
func (h *handle) closeAccepted(ctx context.Context) string {
	h.keepTree(ctx, "finish", h.st.LastFinish.Tree)
	h.closePart(ctx)
	return h.commitLine()
}

// ---------- the proof ----------

// acceptSeen is what the PreToolUse hook saw of a review-accept call.
type acceptSeen struct {
	TS           time.Time `json:"ts"`
	Conversation string    `json:"conversation"`
	Root         string    `json:"root"`
	Words        string    `json:"words"`
	Last         string    `json:"last"`
	Transcript   string    `json:"transcript"`
}

func (e *Engine) acceptSeenPath(item string) string {
	return filepath.Join(e.hooksDir(), "accept", item+".json")
}

// noteAccept keeps what the hook knows about a review-accept or commit call, for the call
// itself. It reports whether the call is one, and comes from a subagent's conversation.
func (e *Engine) noteAccept(in *hookInput) (subagent bool) {
	var args struct {
		ToolName  string
		Arguments struct{ Item, Kind, Ref, Text string }
	}
	if json.Unmarshal(in.ToolCall.Args, &args) != nil || args.ToolName != "ship_record" || args.Arguments.Kind != "decision" {
		return false
	}
	a := args.Arguments
	if d, ok := parseDecision(a.Ref); !ok || d.action != "review-accept" && d.action != "commit" || reItemID.FindString(a.Item) != a.Item || a.Item == "" {
		return false
	}
	seen := acceptSeen{TS: e.Now().UTC(), Conversation: in.ConversationID, Root: in.RootConversationID, Words: a.Text, Last: in.LastUserInput, Transcript: in.TranscriptPath}
	p := e.acceptSeenPath(a.Item)
	if b, err := json.Marshal(seen); err == nil && fsx.MkdirPrivate(filepath.Dir(p)) == nil {
		_ = fsx.WriteFileAtomic(p, b, 0o600)
	}
	return seen.subagent()
}

func (a acceptSeen) subagent() bool { return a.Root != "" && a.Root != a.Conversation }

// takeAccept returns what the hook saw of this call, once.
func (e *Engine) takeAccept(item, words string) *acceptSeen {
	p := e.acceptSeenPath(item)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	_ = os.Remove(p)
	var a acceptSeen
	if json.Unmarshal(b, &a) != nil || e.Now().Sub(a.TS) > acceptSeenFor || !sameWords(a.Words, words) {
		return nil
	}
	return &a
}

// proveWords checks the owner's words with the best proof there is, and says which it was.
func (e *Engine) proveWords(ctx context.Context, s *State, words string, asked time.Time) (string, error) {
	seen := e.takeAccept(s.Item, words)
	if seen != nil && seen.subagent() {
		return "", errors.New("the reply was passed on by a subagent; only the Lead's own conversation counts")
	}
	proof := proofNone
	if seen != nil {
		inLast := sameWords(userWords(seen.Last), words)
		for wait := 0; ; wait++ { // the host may still be writing the message down
			msgs, err := userMessages(seen.Transcript)
			if err != nil || len(msgs) == 0 {
				break
			}
			earlier := false
			for _, m := range msgs {
				if sameWords(m.Words, words) {
					if !m.At.Before(asked) {
						return proofTranscript, nil
					}
					earlier = true
				}
			}
			switch {
			case earlier:
				return "", errors.New("the user wrote that before SHIP showed what it is about")
			case !inLast:
				return "", errors.New("the conversation has no such message of the user")
			case wait < 4:
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(400 * time.Millisecond):
				}
				continue
			}
			break
		}
		if strings.TrimSpace(seen.Last) != "" {
			if !inLast {
				return "", errors.New("that is not the user's last message")
			}
			proof = proofHook
		}
	}
	// Without the message's time, words that were used before may be the old ones.
	if e.wordsUsed(s, words) {
		return "", errors.New("these words were recorded before, for an earlier question, and SHIP can't see when they were written now. A reply that names what it accepts will do")
	}
	return proof, nil
}

// wordsUsed reports whether the user's words already answered something of this spec run.
func (e *Engine) wordsUsed(s *State, words string) bool {
	states := []*State{s}
	if s.Spec != "" {
		v := e.specViewOf(s.Project, s.Spec)
		states = append(append(states, v.all...), v.intakes...)
	}
	for _, st := range states {
		if st.Accepted.inChat() && sameWords(st.Accepted.Text, words) {
			return true
		}
		for _, n := range slices.Concat(st.Notes, st.Waivers) {
			if n.Source == "user_chat" && sameWords(n.Text, words) {
				return true
			}
		}
	}
	return false
}

// sameWords compares two copies of one message: spacing and quotes around it aside.
func sameWords(a, b string) bool {
	norm := func(s string) string { return strings.Trim(normSpace(s), "\"'`“”‘’ ") }
	return norm(a) != "" && norm(a) == norm(b)
}

// userWords is what the user typed, without what the host wraps around it.
func userWords(content string) string {
	const open, end = "<USER_REQUEST>", "</USER_REQUEST>"
	i := strings.Index(content, open)
	if i < 0 {
		return content
	}
	content = content[i+len(open):]
	if j := strings.Index(content, "<ADDITIONAL_METADATA>"); j >= 0 && strings.Contains(content[:j], end) {
		content = content[:j]
	}
	if j := strings.LastIndex(content, end); j >= 0 {
		content = content[:j]
	}
	return content
}

// message is what the user typed, or (Agent) what the agent wrote to them.
type message struct {
	At    time.Time
	Words string
	Agent bool
}

// userMessages reads the user's messages from the host's transcript.
func userMessages(path string) ([]message, error) {
	msgs, err := conversation(path)
	return slices.DeleteFunc(msgs, func(m message) bool { return m.Agent }), err
}

// conversation reads the host's transcript (one JSON object per line). The full transcript
// is preferred: the short one cuts long messages.
func conversation(path string) ([]message, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("no transcript")
	}
	if full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl"); full != path {
		if msgs, err := readMessages(full); err == nil && slices.ContainsFunc(msgs, func(m message) bool { return !m.Agent }) {
			return msgs, nil
		}
	}
	return readMessages(path)
}

func readMessages(path string) ([]message, error) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxTranscript {
		return nil, errors.New("the transcript can't be read")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []message
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, maxTranscript)
	for sc.Scan() {
		if !bytes.Contains(sc.Bytes(), []byte("USER_INPUT")) && !bytes.Contains(sc.Bytes(), []byte("PLANNER_RESPONSE")) {
			if s, ok := host.ClaudeSaid(sc.Bytes()); ok {
				out = append(out, message(s))
			}
			continue
		}
		var l struct {
			Source, Type, Content string
			CreatedAt             time.Time `json:"created_at"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.CreatedAt.IsZero() {
			continue
		}
		switch {
		case l.Source == "USER_EXPLICIT" && l.Type == "USER_INPUT":
			out = append(out, message{At: l.CreatedAt, Words: userWords(l.Content)})
		case l.Source == "MODEL" && l.Type == "PLANNER_RESPONSE" && strings.TrimSpace(l.Content) != "":
			out = append(out, message{At: l.CreatedAt, Words: l.Content, Agent: true})
		}
	}
	return out, sc.Err()
}

// acceptNext is the next step for an item that waits for the owner.
func acceptNext(s *State, c policy.Charter, snap string) string {
	cmd := offer(s, c, snap, "review-accept", "")
	switch {
	case chatAcceptProblem(s, snap) != "":
		return "Waiting for the user's review: they run " + cmd + " (or ask for changes)."
	case s.asked(snap) == nil && s.SpecRole == "part":
		return "Waiting for the user's review: ship_next says what to show them; or they run " + cmd + "."
	case s.asked(snap) == nil:
		return "Waiting for the user's review: ship_finish says what to show them; or they run " + cmd + "."
	}
	return "Waiting for the user's review: they reply here (" + chatCall(s.Item, "review-accept") + ") or run " + cmd + " (or ask for changes)."
}
