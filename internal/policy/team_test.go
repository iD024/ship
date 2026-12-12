package policy

import "testing"

// M3: raising the crew's limits or sharing more directories is a relaxation that needs
// approve-charter; lowering them, or turning parallel off, is not.
func TestTeamRelaxation(t *testing.T) {
	base := Charter{}
	cases := []struct {
		name  string
		team  Team
		relax bool
	}{
		{"defaults", Team{}, false},
		{"parallel off", Team{Parallel: "off"}, false},
		{"one builder", Team{MaxBuilders: 1}, false},
		{"three builders", Team{MaxBuilders: 3}, true},
		{"above the ceiling counts as three", Team{MaxBuilders: 9}, true},
		{"longer deadline", Team{BuilderDeadlineMin: 30}, true},
		{"shorter deadline", Team{BuilderDeadlineMin: 10}, false},
		{"slower stall check", Team{HeartbeatMin: 15}, true},
		{"fewer shared dirs", Team{ShareDirs: []string{"node_modules"}}, false},
		{"a new shared dir", Team{ShareDirs: []string{"node_modules", "src"}}, true},
	}
	for _, c := range cases {
		if got := (Charter{Team: c.team}).RequiresApproval(base); got != c.relax {
			t.Errorf("%s: relaxation %v, want %v", c.name, got, c.relax)
		}
	}
	if (Team{MaxBuilders: 9}).Builders() != CeilingMaxBuilders {
		t.Error("max_builders is capped at the ceiling")
	}
}
