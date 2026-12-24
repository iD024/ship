package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/engine"
)

// cmdDiagnose is `ship diagnose [ITEM] [--spec PATH] [--last] [--since D] [--project DIR]
// [--json]`: it loads the records in scope, applies the diagnosis rules and prints what
// it found. It only reads; it takes no owner guard and says nothing to any agent.
func cmdDiagnose(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("diagnose", flag.ContinueOnError)
	sf := addScopeFlags(fs)
	asJSON := fs.Bool("json", false, "the findings as JSON")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	sc, err := sf.scope(fs)
	if err != nil {
		return err
	}
	sc.Git = true
	in, err := e.DebugInput(sc)
	if err != nil {
		return err
	}
	fs2 := diagnose.Diagnose(in)
	if *asJSON {
		if fs2 == nil {
			fs2 = []diagnose.Finding{}
		}
		return printJSON(fs2)
	}
	fmt.Print(diagnose.RenderFindings(fs2, in))
	return nil
}
