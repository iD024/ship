package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/journey"
)

// exitCode is an error whose exit code says more than "it failed".
type exitCode int

func (c exitCode) Error() string {
	if c == notChecked {
		return "not checked in a browser"
	}
	return "a journey failed"
}

const (
	journeyFailed exitCode = 1
	notChecked    exitCode = 3
)

func cmdJourney(ctx context.Context, e *engine.Engine, args []string) error {
	fs := newFlags("journey")
	shots := fs.String("shots", "", "folder for a picture of each journey's last page")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: ship journey PLAN.json [J1 …] [--shots DIR] [--project DIR]")
	}
	app, js, err := readJourneys(fs.Arg(0), fs.Args()[1:])
	if err != nil {
		return err
	}
	b, err := journey.Find(e.Home)
	if err != nil {
		fmt.Printf("NOT CHECKED: %v\n", err)
		return notChecked
	}
	journey.Use(e.Home, engine.Version)
	var worst error
	for _, j := range js {
		r, err := journey.Run(ctx, fs.repo(), app, j, b, *shots)
		if err != nil {
			return err
		}
		fmt.Print(r)
		switch {
		case r.Outcome == journey.Failed:
			worst = journeyFailed
		case r.Outcome == journey.Unavailable && worst == nil:
			worst = notChecked
		}
	}
	return worst
}

// readJourneys reads the app and the named journeys (none = all) from a plan's JSON file.
func readJourneys(path string, ids []string) (journey.App, []journey.Journey, error) {
	var p struct {
		App      journey.App       `json:"app"`
		Journeys []journey.Journey `json:"journeys"`
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return p.App, nil, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p.App, nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(ids) == 0 {
		if len(p.Journeys) == 0 {
			return p.App, nil, fmt.Errorf("%s has no journeys", path)
		}
		return p.App, p.Journeys, nil
	}
	var out []journey.Journey
	for _, id := range ids {
		i := slices.IndexFunc(p.Journeys, func(j journey.Journey) bool { return j.ID == id })
		if i < 0 {
			return p.App, nil, fmt.Errorf("%s has no journey %s", path, id)
		}
		out = append(out, p.Journeys[i])
	}
	return p.App, out, nil
}
