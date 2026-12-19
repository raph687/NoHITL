package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/types"
)

func main() {
	session := flag.String("s", "", "supervise live tmux session instead of printing sample classifications")
	flag.Parse()
	if *session == "" && flag.NArg() > 0 {
		*session = flag.Arg(0)
	}

	rulesPath := "examples/team-safeguards/rules.json"
	if _, err := os.Stat("rules.json"); err == nil {
		rulesPath = "rules.json"
	}

	sup, err := supervisor.New(supervisor.Options{
		RulesPath:       rulesPath,
		SessionOverride: *session,
		NoAI:            *session == "",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "supervisor init: %v\n", err)
		os.Exit(1)
	}

	if *session != "" {
		os.Exit(sup.Run(context.Background()))
	}

	ctx := context.Background()
	for _, cmd := range []string{
		"kubectl get pods -n app",
		"terraform plan",
		"kubectl delete pod app-1",
		"terraform apply",
		"terraform destroy",
	} {
		res := sup.Classifier().Classify(ctx, types.Prompt{Worker: "main", Command: cmd, RawBlock: "$ " + cmd})
		fmt.Printf("%-26s -> %-6s (%s)\n", cmd, res.Decision, res.Source)
	}
}
