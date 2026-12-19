package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/raph687/NoHITL/internal/supervisor"
)

func main() {
	session := flag.String("s", "", "tmux session name")
	dryRun := flag.Bool("dry-run", false, "classify and log without sending tmux keys")
	flag.Parse()
	if *session == "" && flag.NArg() > 0 {
		*session = flag.Arg(0)
	}

	rulesPath := "examples/claude-assistant/rules.json"
	if _, err := os.Stat("rules.json"); err == nil {
		rulesPath = "rules.json"
	}

	sup, err := supervisor.New(supervisor.Options{
		RulesPath:       rulesPath,
		SessionOverride: *session,
		DryRun:          *dryRun,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "supervisor init: %v\n", err)
		os.Exit(1)
	}
	os.Exit(sup.Run(context.Background()))
}
