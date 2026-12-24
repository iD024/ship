package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/engine"
)

// versionLines names the build that made the bundle. The version alone doesn't: several
// builds of one version are tried before a release.
func versionLines() string {
	bi, _ := debug.ReadBuildInfo()
	bin := "this binary can't be read"
	if exe, err := os.Executable(); err == nil {
		if data, err := os.ReadFile(exe); err == nil {
			bin = fmt.Sprintf("%s, sha256 %x", filepath.Base(exe), sha256.Sum256(data))
		}
	}
	return fmt.Sprintf("- ship %s, built from %s\n- %s\n- %s\n- %s/%s\n", engine.Version, buildCommit(bi), bin, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

func buildCommit(bi *debug.BuildInfo) string {
	set := map[string]string{}
	if bi != nil {
		for _, s := range bi.Settings {
			set[s.Key] = s.Value
		}
	}
	switch rev := set["vcs.revision"]; {
	case rev == "":
		return "commit not recorded in this binary"
	case set["vcs.modified"] == "true":
		return "commit " + rev + ", with changes that weren't committed"
	default:
		return "commit " + rev
	}
}

// failingRuns lists the checks that should have passed with their output, and apart from
// them the tests written before their code: those have to fail.
func failingRuns(in *diagnose.Input) string {
	part := map[string]string{}
	for _, it := range in.Items {
		part[it.ID] = it.Part
	}
	var real, red strings.Builder
	for _, f := range in.Failures {
		if f.Purpose == "red" {
			fmt.Fprintf(&red, "- %s `%s` (exit %d): %s\n", strings.TrimSpace(part[f.Item]+" "+f.Criterion), f.Command, f.Exit, f.Verdict)
			continue
		}
		what := "run"
		switch {
		case f.Criterion != "":
			what = "check of " + f.Criterion
		case f.Purpose == "done":
			what = "done check"
		}
		fmt.Fprintf(&real, "### %s %s (%s, exit %d)\n```\n%s\n```\n", strings.TrimSpace(part[f.Item]+" "+f.Item), f.Command, what, f.Exit, lastN(f.Tail, 30))
	}
	if red.Len() == 0 {
		return real.String()
	}
	if real.Len() == 0 {
		real.WriteString("No check failed that should have passed.\n\n")
	}
	return real.String() + "### Expected to fail\n" +
		"Tests written before their code. These runs stopped before a test could fail (the word at the end says how: \"error\" is usually a file that isn't there yet), so SHIP didn't count them as the failing test it wants to see first.\n" + red.String()
}
