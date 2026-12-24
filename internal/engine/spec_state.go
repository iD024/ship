package engine

import (
	"slices"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// What the events of a spec intake do to its state.

func foldSpecRun(s *State, e record.Event) {
	p, ok := decoded[struct {
		Run string `json:"run"`
	}](e)
	if ok {
		s.Run = p.Run
	}
}

func foldSpecSource(s *State, e record.Event) {
	if p, ok := decoded[specSource](e); ok {
		s.SpecSrc = &p
	}
}

func foldSpec(s *State, e record.Event) {
	p, ok := decoded[spec.Plan](e)
	if !ok {
		return
	}
	if s.buildChanged(p) {
		s.SpecEditSeq = e.Seq
	}
	s.SpecPlan = p
}

func foldSpecDesign(s *State, e record.Event) {
	p, ok := decoded[SpecDesign](e)
	if !ok {
		return
	}
	if s.SpecDesign == nil || s.SpecDesign.Text != p.Text {
		s.SpecEditSeq = e.Seq
	}
	s.SpecDesign = &p
}

func foldSpecSetup(s *State, e record.Event) {
	if p, ok := decoded[SpecSetup](e); ok {
		s.SpecSetup = &p
	}
}

func foldSpecReady(s *State, e record.Event) {
	if p, ok := decoded[SpecReady](e); ok {
		p.Session, p.TS = e.Session, e.TS
		s.SpecReady = &p
	}
}

func foldSpecFiles(s *State, e record.Event) {
	if p, ok := decoded[SpecFiles](e); ok {
		s.SpecFiles = &p
	}
}

func foldIntakeFile(s *State, e record.Event) {
	if p, ok := decoded[IntakeFile](e); ok {
		s.IntakeFiles = append(slices.DeleteFunc(s.IntakeFiles, func(f IntakeFile) bool { return f.Path == p.Path }), p)
	}
}

func foldIntakeFilesRemoved(s *State, e record.Event) {
	p, ok := decoded[struct {
		Files []string `json:"files"`
	}](e)
	if !ok {
		return
	}
	for i := range s.IntakeFiles {
		s.IntakeFiles[i].Removed = s.IntakeFiles[i].Removed || slices.Contains(p.Files, s.IntakeFiles[i].Path)
	}
}
