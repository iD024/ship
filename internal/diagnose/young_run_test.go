package diagnose

import (
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// youngInput is an open item created age ago with 20 Lead turns, one Builder packet and
// a seven-minute silent gap, all inside it.
func youngInput(age time.Duration) *Input {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	created := now.Add(-age)
	in := &Input{Now: now, Packets: map[string]Packet{"tk_1": {ID: "tk_1", Item: "it_A"}}}
	in.Items = []Item{{ID: "it_A", Created: created, Updated: now, Open: true, Role: "part", Part: "P1", Crew: true}}
	add := func(at time.Time, kind, ev, role string) {
		in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at, Kind: kind, Event: ev, Role: role, Item: "it_A"}})
	}
	add(created.Add(time.Second), "event", "started", "")
	for i := 0; i < 20; i++ {
		add(created.Add(time.Duration(10+i)*time.Second), "meter", "turn", "lead")
	}
	add(created.Add(40*time.Second+7*time.Minute), "event", "recorded", "")
	return in
}

func TestM39YoungRunTimeRulesStaySilent(t *testing.T) {
	fs := Diagnose(youngInput(9 * time.Minute))
	if len(findRule(fs, 10)) != 0 || len(findRule(fs, 11)) != 0 {
		t.Fatalf("young run produced time findings: %+v", fs)
	}
}

func TestM39OldRunTimeRulesSpeak(t *testing.T) {
	fs := Diagnose(youngInput(40 * time.Minute))
	if len(findRule(fs, 10)) != 1 || len(findRule(fs, 11)) != 1 {
		t.Fatalf("old run: want a silent gap and a turns finding, got %+v", fs)
	}
	// A step that has ended is judged at once, however young.
	in := youngInput(9 * time.Minute)
	in.Items[0].Open = false
	fs = Diagnose(in)
	if len(findRule(fs, 10)) != 1 || len(findRule(fs, 11)) != 1 {
		t.Fatalf("ended run: got %+v", fs)
	}
}
