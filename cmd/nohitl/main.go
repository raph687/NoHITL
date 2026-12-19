package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/tmux"
	"github.com/raph687/NoHITL/internal/tui"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	return runWithTmux(args, stdout, stderr, nil)
}

func runWithTmux(args []string, stdout, stderr io.Writer, tmuxClient tmux.Client) int {
	fs := flag.NewFlagSet("nohitl", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		session           string
		target            string
		rulesPath         string
		cachePath         string
		aiProvider        string
		aiModel           string
		dryRun            bool
		fullAuto          bool
		noAI              bool
		dumpPane          bool
		listSessions      bool
		cacheSafe         string
		ruleSafe          string
		printDefaultRules bool
		showVersion       bool
	)

	fs.StringVar(&session, "session", "", "tmux session name (default: from rules.json, 'agy')")
	fs.StringVar(&session, "s", "", "shorthand for --session")
	fs.StringVar(&target, "target", "", "target CLI profile: auto, agy, claude, codex, or custom profile name (default \"auto\")")
	fs.StringVar(&target, "t", "", "shorthand for --target")
	fs.StringVar(&rulesPath, "rules", "", "path to rules.json (default: embedded + $XDG_CONFIG_HOME/nohitl/rules.json)")
	fs.StringVar(&cachePath, "cache", "", "path to cache.json (default: $XDG_CACHE_HOME/nohitl/cache.json)")
	fs.StringVar(&aiProvider, "ai", "", "ai assistant provider: codex, claude, gemini, agy, custom, none")
	fs.StringVar(&aiModel, "ai-model", "", "override AI assistant model")
	fs.BoolVar(&dryRun, "dry-run", false, "classify and log only; do not send tmux keys")
	fs.BoolVar(&fullAuto, "full-auto", false, "start in FULL-AUTO mode (approve all prompts, 0 AI tokens)")
	fs.BoolVar(&noAI, "no-ai", false, "disable AI assistant calls (local rules + cache only)")
	fs.BoolVar(&dumpPane, "dump-pane", false, "capture tmux pane(s), run parser once, and exit")
	fs.BoolVar(&listSessions, "list-sessions", false, "list active tmux sessions and exit")
	fs.StringVar(&cacheSafe, "cache-safe", "", "add an exact command as SAFE in cache.json and exit")
	fs.StringVar(&ruleSafe, "rule-safe", "", "add a regex pattern to safe_patterns in rules.json and exit")
	fs.BoolVar(&printDefaultRules, "print-default-rules", false, "print embedded default rules.json to stdout and exit")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(stdout, fs)
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "error: %v\n\n", err)
		printUsage(stderr, fs)
		return 2
	}

	var hasSessionFlag, hasCacheSafe, hasRuleSafe bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "session", "s":
			hasSessionFlag = true
		case "cache-safe":
			hasCacheSafe = true
		case "rule-safe":
			hasRuleSafe = true
		}
	})

	if fs.NArg() > 1 {
		_, _ = fmt.Fprintf(stderr, "error: unexpected arguments: %v\n\n", fs.Args()[1:])
		printUsage(stderr, fs)
		return 2
	}
	if fs.NArg() == 1 {
		if hasSessionFlag {
			_, _ = fmt.Fprintln(stderr, "error: session specified both via flag and positional argument")
			_, _ = fmt.Fprintln(stderr)
			printUsage(stderr, fs)
			return 2
		}
		session = fs.Arg(0)
	}

	if showVersion {
		_, _ = fmt.Fprintf(stdout, "nohitl %s\n", version)
		return 0
	}

	if printDefaultRules {
		raw := config.DefaultRulesJSON()
		_, _ = stdout.Write(raw)
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			_, _ = fmt.Fprintln(stdout)
		}
		return 0
	}

	if listSessions {
		tc := tmuxClient
		if tc == nil {
			tc = tmux.NewExecClient(3 * time.Second)
		}
		sessions, err := tc.ListSessions()
		if err != nil {
			tui.WriteLog(stderr, time.Now(), "TMUX", tui.BoldRed, fmt.Sprintf("Failed to list tmux sessions: %v", err))
			return 1
		}
		if len(sessions) == 0 {
			_, _ = fmt.Fprintln(stdout, "No active tmux sessions found.")
			return 0
		}
		for _, name := range sessions {
			_, _ = fmt.Fprintln(stdout, name)
		}
		return 0
	}

	sup, err := supervisor.New(supervisor.Options{
		RulesPath:       rulesPath,
		CachePath:       cachePath,
		SessionOverride: session,
		TargetOverride:  target,
		AIProvider:      aiProvider,
		AIModel:         aiModel,
		DryRun:          dryRun,
		NoAI:            noAI,
		FullAuto:        fullAuto,
		Tmux:            tmuxClient,
		Out:             stdout,
	})
	if err != nil {
		tui.WriteLog(stderr, time.Now(), "ERROR", tui.BoldRed, fmt.Sprintf("Failed to initialize supervisor: %v", err))
		return 1
	}

	if hasCacheSafe {
		msg, err := sup.Classifier().AddCacheSafe(cacheSafe, "Manually added by user via --cache-safe")
		if err != nil {
			tui.WriteLog(stderr, time.Now(), "CACHE_ERR", tui.BoldRed, err.Error())
			return 1
		}
		tui.WriteLog(stdout, time.Now(), "CACHE_ADD", tui.BoldGreen, fmt.Sprintf("Saved as SAFE in %s: %s", sup.CachePath(), msg))
		return 0
	}

	if hasRuleSafe {
		msg, err := sup.Classifier().AddSafeRule(ruleSafe)
		if err != nil {
			tui.WriteLog(stderr, time.Now(), "RULE_ERR", tui.BoldRed, err.Error())
			return 1
		}
		tui.WriteLog(stdout, time.Now(), "RULE_ADD", tui.BoldGreen, fmt.Sprintf("Saved regex to safe_patterns in %s: %s", sup.RulesSavePath(), msg))
		return 0
	}

	if dumpPane {
		return sup.DumpPanes()
	}

	return sup.Run(context.Background())
}

func printUsage(w io.Writer, fs *flag.FlagSet) {
	_, _ = fmt.Fprintln(w, "NoHITL (Not Only Human in the Loop) — tmux permission supervisor for coding CLIs")
	_, _ = fmt.Fprintln(w, "\nUsage: nohitl [flags] [session]")
	_, _ = fmt.Fprintln(w, "\nFlags:")
	fs.VisitAll(func(f *flag.Flag) {
		name, usage := flag.UnquoteUsage(f)
		prefix := "--"
		if len(f.Name) == 1 {
			prefix = "-"
		}
		label := prefix + f.Name
		if name != "" {
			label += " " + name
		}
		_, _ = fmt.Fprintf(w, "  %-24s %s\n", label, usage)
	})
}
