package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/types"
)

func main() {
	session := flag.String("s", "", "supervise live tmux session instead of printing sample classifications")
	flag.Parse()
	if *session == "" && flag.NArg() > 0 {
		*session = flag.Arg(0)
	}

	rulesPath := "examples/offline-strict/rules.json"
	if _, err := os.Stat("rules.json"); err == nil {
		rulesPath = "rules.json"
	}

	if *session != "" {
		sup, err := supervisor.New(supervisor.Options{
			RulesPath:       rulesPath,
			SessionOverride: *session,
			NoAI:            true,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "supervisor init: %v\n", err)
			os.Exit(1)
		}
		os.Exit(sup.Run(context.Background()))
	}

	rules, _, err := config.Load(rulesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load: %v\n", err)
		os.Exit(1)
	}
	cls, err := classifier.New(rules, "", "", false, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "classifier init: %v\n", err)
		os.Exit(1)
	}

	ctx := context.Background()
	for _, cmd := range []string{"git status", "go test ./...", "cargo test", "sudo rm -rf /var/lib/app"} {
		res := cls.Classify(ctx, types.Prompt{Worker: "main", Command: cmd, RawBlock: "$ " + cmd})
		fmt.Printf("%-26s -> %-6s (%s)\n", cmd, res.Decision, res.Source)
	}
}
