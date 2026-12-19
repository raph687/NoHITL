package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/parser"
	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/types"
)

func main() {
	session := flag.String("s", "", "supervise live tmux session instead of printing sample target detections")
	target := flag.String("t", "", "target CLI profile override: auto, agy, claude, codex, gemini")
	dryRun := flag.Bool("dry-run", false, "classify and log without sending tmux keys")
	flag.Parse()
	if *session == "" && flag.NArg() > 0 {
		*session = flag.Arg(0)
	}

	rulesPath := "examples/multi-cli-targets/rules.json"
	if _, err := os.Stat("rules.json"); err == nil {
		rulesPath = "rules.json"
	}

	sup, err := supervisor.New(supervisor.Options{
		RulesPath:       rulesPath,
		SessionOverride: *session,
		TargetOverride:  *target,
		DryRun:          *dryRun,
		NoAI:            *session == "",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "supervisor init: %v\n", err)
		os.Exit(1)
	}

	if *session != "" {
		os.Exit(sup.Run(context.Background()))
	}

	rules, _, err := config.Load(rulesPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config load: %v\n", err)
		os.Exit(1)
	}
	p, err := parser.NewForRules(rules, sup.Target())
	if err != nil {
		fmt.Fprintf(os.Stderr, "parser init: %v\n", err)
		os.Exit(1)
	}

	samples := []struct {
		name string
		text string
	}{
		{
			name: "claude",
			text: "────────────────────────\n Bash command\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n git status\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n Do you want to proceed?\n ❯ 1. Yes\n   4. No\n esc to cancel\n",
		},
		{
			name: "codex",
			text: "  Would you like to run the following command?\n\n  $ /bin/bash -lc 'go test ./...'\n\n› 1. Yes, proceed (y)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n",
		},
		{
			name: "agy",
			text: "Command\n────────────────────────\nRequesting permission for:\n   git diff --stat\n\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\nesc to cancel\n",
		},
		{
			name: "gemini",
			text: "╭────────────────────────╮\n│ Shell Command Execution │\n│ $ pytest -q            │\n│ Allow execution of: 'pytest'? │\n│ ❯ 1. Yes, allow once   │\n│   3. No, suggest changes (esc) │\n╰────────────────────────╯\n",
		},
	}

	ctx := context.Background()
	for i, sample := range samples {
		pane := types.Pane{Target: fmt.Sprintf("dev:0.%d", i), ID: fmt.Sprintf("%%%d", i)}
		detected := p.Parse(pane, sample.text)
		if detected == nil {
			fmt.Printf("%-8s -> ignored (active target=%s)\n", sample.name, sup.Target())
			continue
		}
		cls := sup.Classifier().Classify(ctx, *detected)
		fmt.Printf("%-8s -> target=%-6s keys=%v cmd=%q -> %s (%s)\n", sample.name, detected.Target, detected.ApproveKeys, detected.Command, cls.Decision, cls.Source)
	}
}
