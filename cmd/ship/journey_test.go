package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iD024/ship/internal/engine"
)

const planJSON = `{"parts":[{"id":"P1"}],"app":{"static":"."},"journeys":[
{"id":"J1","title":"a","after":"P1","steps":["open /","see \"x\""]},{"id":"J2","title":"b","after":"P1","steps":["open /","see \"x\""]}]}`

func TestReadJourneys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(p, []byte(planJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if app, js, err := readJourneys(p, nil); err != nil || app.Static != "." || len(js) != 2 {
		t.Errorf("%v %v %v", app, js, err)
	}
	if _, js, err := readJourneys(p, []string{"J2"}); err != nil || len(js) != 1 || js[0].ID != "J2" {
		t.Errorf("%v %v", js, err)
	}
	if _, _, err := readJourneys(p, []string{"J9"}); err == nil {
		t.Error("J9 found")
	}
}

// Without a browser the command must be neither a pass nor a failure.
func TestJourneyWithoutABrowser(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(p, []byte(planJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdJourney(context.Background(), engine.New(t.TempDir(), "user"), []string{p}); err != notChecked {
		t.Fatalf("%v", err)
	}
}
