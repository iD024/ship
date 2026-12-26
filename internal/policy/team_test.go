package policy

import "testing"

// Sharing more directories is a relaxation that needs approve-charter; turning Builders off
// is not.
func TestTeamRelaxation(t *testing.T) {
	base := Charter{}
	cases := []struct {
		name  string
		team  Team
		relax bool
	}{
		{"defaults", Team{}, false},
		{"parallel off", Team{Parallel: "off"}, false},
		{"fewer shared dirs", Team{ShareDirs: []string{"node_modules"}}, false},
		{"a new shared dir", Team{ShareDirs: []string{"node_modules", "src"}}, true},
	}
	for _, c := range cases {
		if got := (Charter{Team: c.team}).RequiresApproval(base); got != c.relax {
			t.Errorf("%s: relaxation %v, want %v", c.name, got, c.relax)
		}
	}
	// Keys of older versions are read past.
	if _, err := Parse([]byte(`{"schema":"ship.charter/1","team":{"builder_model":"flash","max_builders":9,"heartbeat_min":15,"builder_deadline_min":30},"conduct":{"max_parallel":2}}`)); err != nil {
		t.Error(err)
	}
}
