package engine

import (
	"time"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// What the events of a spec's parts and of the conductor (ship_next) do to a part's state.

func foldConductStep(s *State, e record.Event) {
	p, _ := decoded[ConductStep](e)
	s.LastStep = &p
	s.AskedNewConv = s.AskedNewConv || p.NewConv
	switch p.Action {
	case "did":
		s.Did++
	case "ask":
		clear(s.Handed)
	}
	for _, id := range p.Packets {
		s.Issued[id] = true
		s.Handed[id] = append(s.Handed[id], e.TS)
	}
}

func foldPartBuilder(s *State, e record.Event) {
	p, ok := decoded[PartBuilder](e)
	if !ok {
		return
	}
	p.Session, p.TS = e.Session, e.TS
	if len(p.Waves) == 0 && s.PartBuilder != nil {
		p.Waves = s.PartBuilder.Waves
	}
	s.PartBuilder = &p
}

func foldBuilderReinvoke(s *State, e record.Event) {
	p, ok := decoded[struct {
		Packet string `json:"packet"`
	}](e)
	if !ok || p.Packet == "" {
		return
	}
	if s.Reinvoked == nil {
		s.Reinvoked = map[string][]time.Time{}
	}
	s.Reinvoked[p.Packet] = append(s.Reinvoked[p.Packet], e.TS)
}

func foldLeadTakeover(s *State, e record.Event) {
	if p, ok := decoded[Takeover](e); ok {
		s.Takeovers = append(s.Takeovers, p)
	}
}

func foldFixGrant(s *State, e record.Event) {
	if p, ok := decoded[FixGrant](e); ok {
		s.FixGrants = append(s.FixGrants, p)
	}
}

func foldRunAssets(s *State, e record.Event) {
	p, ok := decoded[struct {
		Assets []string `json:"assets"`
	}](e)
	if ok {
		s.RunAssets = p.Assets
	}
}

func foldRunChecks(s *State, e record.Event) {
	p, ok := decoded[struct {
		Checks []spec.DoneCheck `json:"checks"`
	}](e)
	if ok {
		s.RunChecks = p.Checks
	}
}

func foldSetupRun(s *State, e record.Event) {
	p, _ := decoded[SetupRun](e)
	s.SetupRuns = append(s.SetupRuns, p)
}

func foldPartSummary(s *State, e record.Event) {
	p, _ := decoded[struct{ Text string }](e)
	s.PartSummary = p.Text
}

func foldBranchCommit(s *State, e record.Event) {
	p, _ := decoded[BranchCommit](e)
	s.BranchCommit = &p
}
