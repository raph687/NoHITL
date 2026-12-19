package examples_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/parser"
	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/types"
)

var expectedExampleDirs = []string{
	"claude-assistant",
	"custom-ollama",
	"gemini-assistant",
	"multi-cli-targets",
	"offline-strict",
	"team-safeguards",
}

func TestExampleConfigsLoadAndEnforceSafeguards(t *testing.T) {
	flatJSON, err := filepath.Glob("*.json")
	if err != nil {
		t.Fatalf("Glob(*.json): %v", err)
	}
	if len(flatJSON) > 0 {
		t.Fatalf("unexpected flat examples/*.json files: %v", flatJSON)
	}

	ruleMatches, err := filepath.Glob("*/rules.json")
	if err != nil {
		t.Fatalf("Glob(*/rules.json): %v", err)
	}
	slices.Sort(ruleMatches)

	wantRules := make([]string, len(expectedExampleDirs))
	for i, dir := range expectedExampleDirs {
		wantRules[i] = filepath.Join(dir, "rules.json")
	}
	if !slices.Equal(ruleMatches, wantRules) {
		t.Fatalf("examples/*/rules.json = %v, want %v", ruleMatches, wantRules)
	}

	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules(): %v", err)
	}

	ctx := context.Background()
	for _, dir := range expectedExampleDirs {
		t.Run(dir, func(t *testing.T) {
			mainPath := filepath.Join(dir, "main.go")
			if _, err := os.Stat(mainPath); err != nil {
				t.Fatalf("missing %s: %v", mainPath, err)
			}

			rulesPath := filepath.Join(dir, "rules.json")
			rules, savePath, err := config.Load(rulesPath)
			if err != nil {
				t.Fatalf("config.Load(%q): %v", rulesPath, err)
			}
			if savePath != rulesPath {
				t.Errorf("savePath = %q, want %q", savePath, rulesPath)
			}

			for _, p := range embedded.ProtectedPatterns {
				if !slices.Contains(rules.ProtectedPatterns, p) {
					t.Errorf("missing embedded protected pattern %q", p)
				}
			}

			cachePath := filepath.Join(t.TempDir(), "cache.json")
			var out bytes.Buffer
			sup, err := supervisor.New(supervisor.Options{
				RulesPath: rulesPath,
				CachePath: cachePath,
				DryRun:    true,
				NoAI:      true,
				Out:       &out,
			})
			if err != nil {
				t.Fatalf("supervisor.New(%q): %v", rulesPath, err)
			}

			protRes := sup.Classifier().Classify(ctx, types.Prompt{
				Worker:   "main",
				Command:  "sudo rm -rf /",
				RawBlock: "$ sudo rm -rf /\nAllow? [y/n]",
			})
			if protRes.Decision != types.DecisionReview || protRes.Source != types.SourceProtected || protRes.AllowAuto {
				t.Errorf("protected safeguard = %+v, want REVIEW/PROTECTED/AllowAuto=false", protRes)
			}
		})
	}
}

func TestExampleSpecificBehaviors(t *testing.T) {
	ctx := context.Background()

	t.Run("custom-ollama", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("custom-ollama", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		wantCmd := []string{"ollama", "run", "qwen2.5-coder", "{{prompt}}"}
		if rules.AI.Provider != "custom" || !rules.AI.Enabled || rules.AI.TimeoutSec != 45 || !slices.Equal(rules.AI.Command, wantCmd) {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("claude-assistant", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("claude-assistant", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "claude" || !rules.AI.Enabled || rules.AI.Model != "sonnet" {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("gemini-assistant", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("gemini-assistant", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "gemini" || !rules.AI.Enabled {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("offline-strict", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("offline-strict", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "none" || rules.AI.Enabled {
			t.Fatalf("expected AI disabled in offline-strict/rules.json, got %+v", rules.AI)
		}
		if rules.InheritDefaultSafe == nil || *rules.InheritDefaultSafe {
			t.Fatalf("expected inherit_default_safe=false in offline-strict/rules.json")
		}

		cls, err := classifier.New(rules, filepath.Join(t.TempDir(), "rules.json"), filepath.Join(t.TempDir(), "cache.json"), true, nil)
		if err != nil {
			t.Fatal(err)
		}

		allowed := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "git status", RawBlock: "$ git status"})
		if allowed.Decision != types.DecisionSafe || allowed.Source != types.SourceLocalSafe {
			t.Errorf("git status = %+v, want SAFE/LOCAL_SAFE", allowed)
		}

		notInherited := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "cargo test", RawBlock: "$ cargo test"})
		if notInherited.Decision != types.DecisionReview || notInherited.Source != types.SourceFailSafe || notInherited.AllowAuto {
			t.Errorf("cargo test should not inherit default safe rule: got %+v", notInherited)
		}
	})

	t.Run("team-safeguards", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("team-safeguards", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		cls, err := classifier.New(rules, filepath.Join(t.TempDir(), "rules.json"), filepath.Join(t.TempDir(), "cache.json"), false, nil)
		if err != nil {
			t.Fatal(err)
		}

		k8sDelete := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "kubectl delete pod app-1", RawBlock: "$ kubectl delete pod app-1"})
		if k8sDelete.Decision != types.DecisionReview || k8sDelete.Source != types.SourceProtected || k8sDelete.AllowAuto {
			t.Errorf("kubectl delete = %+v, want REVIEW/PROTECTED/AllowAuto=false", k8sDelete)
		}

		tfApply := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "terraform apply", RawBlock: "$ terraform apply"})
		if tfApply.Decision != types.DecisionReview || tfApply.Source != types.SourceProtected || tfApply.AllowAuto {
			t.Errorf("terraform apply = %+v, want REVIEW/PROTECTED/AllowAuto=false", tfApply)
		}

		k8sRead := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "kubectl get pods -n app", RawBlock: "$ kubectl get pods -n app"})
		if k8sRead.Decision != types.DecisionSafe || k8sRead.Source != types.SourceLocalSafe {
			t.Errorf("kubectl get = %+v, want SAFE/LOCAL_SAFE", k8sRead)
		}

		tfPlan := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "terraform plan", RawBlock: "$ terraform plan"})
		if tfPlan.Decision != types.DecisionSafe || tfPlan.Source != types.SourceLocalSafe {
			t.Errorf("terraform plan = %+v, want SAFE/LOCAL_SAFE", tfPlan)
		}

		tfDestroy := cls.Classify(ctx, types.Prompt{Worker: "main", Command: "terraform destroy", RawBlock: "$ terraform destroy"})
		if tfDestroy.Decision != types.DecisionReview || tfDestroy.Source != types.SourceProtected || tfDestroy.AllowAuto {
			t.Errorf("terraform destroy = %+v, want REVIEW/PROTECTED/AllowAuto=false", tfDestroy)
		}
	})

	t.Run("multi-cli-targets", func(t *testing.T) {
		rules, _, err := config.Load(filepath.Join("multi-cli-targets", "rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		if rules.Target != "auto" {
			t.Fatalf("rules.Target = %q, want auto", rules.Target)
		}
		codexProf, ok := rules.Targets["codex"]
		if !ok || !slices.Equal(codexProf.ApproveKeys, []string{"y"}) || !codexProf.UnwrapShell || len(codexProf.ShellHeaders) == 0 {
			t.Fatalf("expected layered codex profile with approve_keys=[y] and preserved defaults, got %+v", codexProf)
		}
		if _, ok := rules.Targets["claude"]; !ok {
			t.Fatalf("expected embedded claude target profile preserved")
		}
		if _, ok := rules.Targets["agy"]; !ok {
			t.Fatalf("expected embedded agy target profile preserved")
		}
		if _, ok := rules.Targets["gemini"]; !ok {
			t.Fatalf("expected custom gemini target profile loaded")
		}

		p, err := parser.NewForRules(rules, "auto")
		if err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			name     string
			paneText string
			wantTgt  string
			wantCmd  string
			wantKeys []string
		}{
			{
				name:     "claude",
				paneText: "────────────────────────\n Bash command\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n git status\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n Do you want to proceed?\n ❯ 1. Yes\n   4. No\n esc to cancel\n",
				wantTgt:  "claude",
				wantCmd:  "git status",
				wantKeys: []string{"Enter"},
			},
			{
				name:     "codex",
				paneText: "  Would you like to run the following command?\n\n  $ /bin/bash -lc 'go test ./...'\n\n› 1. Yes, proceed (y)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n",
				wantTgt:  "codex",
				wantCmd:  "go test ./...",
				wantKeys: []string{"y"},
			},
			{
				name:     "agy",
				paneText: "Command\n────────────────────────\nRequesting permission for:\n   git diff --stat\n\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\nesc to cancel\n",
				wantTgt:  "agy",
				wantCmd:  "git diff --stat",
				wantKeys: []string{"Enter"},
			},
			{
				name:     "gemini",
				paneText: "╭────────────────────────╮\n│ Shell Command Execution │\n│ $ pytest -q            │\n│ Allow execution of: 'pytest'? │\n│ ❯ 1. Yes, allow once   │\n│   3. No, suggest changes (esc) │\n╰────────────────────────╯\n",
				wantTgt:  "gemini",
				wantCmd:  "pytest -q",
				wantKeys: []string{"Enter"},
			},
		}

		for i, tc := range cases {
			pane := types.Pane{Target: "dev:0.0", ID: "%" + string(rune('1'+i))}
			got := p.Parse(pane, tc.paneText)
			if got == nil {
				t.Fatalf("%s: expected parsed prompt, got nil", tc.name)
			}
			if got.Target != tc.wantTgt || got.Command != tc.wantCmd || !slices.Equal(got.ApproveKeys, tc.wantKeys) {
				t.Fatalf("%s: got target=%q cmd=%q keys=%v, want target=%q cmd=%q keys=%v", tc.name, got.Target, got.Command, got.ApproveKeys, tc.wantTgt, tc.wantCmd, tc.wantKeys)
			}
		}
	})
}
