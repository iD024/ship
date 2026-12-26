package engine

import (
	"path/filepath"
	"slices"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/host"
	"github.com/iD024/ship/internal/trace"
)

// What `ship debug bundle` shows beside the timeline: the questions and the replies, the
// tokens, and the pictures of failed journeys. It is for the owner; no agent reads it.

// maxSaid is the most of one message that is kept.
const maxSaid = 1500

func (e *Engine) shotsDir(pid, runID string) string {
	return filepath.Join(e.projectDir(pid), "shots", runID)
}

// BundleFacts adds to in what comes from the host's conversations.
func (e *Engine) BundleFacts(in *diagnose.Input) {
	convs, note := e.hostConversations(in.Root, in.From, in.To)
	var win []partWindow
	for _, it := range in.Items {
		if it.Part != "" {
			win = append(win, partWindow{it.Part, it.Created, it.Updated})
		}
	}
	if in.Tokens = tokenSection(convs, win); in.Tokens == "" {
		in.Tokens = note
	}
	for _, l := range in.Lines {
		if l.Kind == trace.KindConduct && l.Event == "ask" {
			in.Talk = append(in.Talk, diagnose.Said{TS: l.TS, Who: "SHIP asked", Text: l.Text})
		}
	}
	read := false
	for _, c := range convs {
		if c.Parent == "" {
			said := chat(c, in)
			in.Talk, read = append(in.Talk, said...), read || len(said) > 0
		}
	}
	if !read {
		in.TalkNote = "SHIP found no conversation of Antigravity or Claude Code to read, so your own messages are missing here."
	}
	slices.SortStableFunc(in.Talk, func(a, b diagnose.Said) int { return a.TS.Compare(b.TS) })
}

// chat is the user's side of a conversation, with the last thing the agent wrote before each
// message and at the end. The transcript lies in brain/<id>, beside the database's folder.
func chat(c host.Conversation, in *diagnose.Input) (out []diagnose.Said) {
	brain := filepath.Join(filepath.Dir(filepath.Dir(c.Path)), "brain", c.ID)
	var msgs []message
	if c.Claude {
		msgs, _ = conversation(c.Path)
	}
	for _, deep := range []string{"", ".system_generated/logs", "*", "*/*"} {
		found, _ := filepath.Glob(filepath.Join(brain, deep, "transcript*.jsonl"))
		if len(found) > 0 {
			msgs, _ = conversation(found[0])
			break
		}
	}
	for i, m := range msgs {
		if m.At.Before(in.From) || m.At.After(in.To) {
			continue
		}
		who := "you wrote"
		if m.Agent {
			if i+1 < len(msgs) && msgs[i+1].Agent {
				continue // it went on working
			}
			who = "the agent wrote"
		}
		out = append(out, diagnose.Said{TS: m.At, Who: who, Text: trace.Clip(m.Words, maxSaid)})
	}
	return out
}

// recordedWords are the user's words as they were recorded for an item, with what they answer.
func recordedWords(s *State) (out []diagnose.Said) {
	for _, n := range s.Notes {
		if n.Source != "user_chat" {
			continue
		}
		about := n.Ref
		if q := s.SpecPlan.Question(n.Ref); q != nil {
			about += " (" + clip(q.Text, 200) + ")"
		}
		if about == "" {
			about = "no question named"
			if s.SpecRole == "intake" {
				about = "the one yes"
			}
		}
		out = append(out, diagnose.Said{TS: n.TS, Who: "SHIP recorded", Text: about + ": " + trace.Clip(n.Text, maxSaid)})
	}
	return out
}
