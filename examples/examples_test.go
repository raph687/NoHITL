package examples_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/types"
)

var expectedExamples = []string{
	"claude-assistant.json",
	"custom-ollama.json",
	"enterprise-safeguards.json",
	"gemini-assistant.json",
	"offline-strict.json",
}

func TestExampleConfigsLoadAndEnforceSafeguards(t *testing.T) {
	matches, err := filepath.Glob("*.json")
	if err != nil {
		t.Fatalf("Glob(*.json): %v", err)
	}
	slices.Sort(matches)
	if !slices.Equal(matches, expectedExamples) {
		t.Fatalf("examples/*.json = %v, want %v", matches, expectedExamples)
	}

	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules(): %v", err)
	}

	ctx := context.Background()
	for _, name := range matches {
		t.Run(name, func(t *testing.T) {
			rules, savePath, err := config.Load(name)
			if err != nil {
				t.Fatalf("config.Load(%q): %v", name, err)
			}
			if savePath != name {
				t.Errorf("savePath = %q, want %q", savePath, name)
			}

			for _, m := range embedded.EnterpriseMarkers {
				if !slices.Contains(rules.EnterpriseMarkers, m) {
					t.Errorf("missing embedded enterprise marker %q", m)
				}
			}
			for _, p := range embedded.ProtectedPatterns {
				if !slices.Contains(rules.ProtectedPatterns, p) {
					t.Errorf("missing embedded protected pattern %q", p)
				}
			}

			cachePath := filepath.Join(t.TempDir(), "cache.json")
			cls, err := classifier.New(rules, filepath.Join(t.TempDir(), "rules.json"), cachePath, true, nil)
			if err != nil {
				t.Fatalf("classifier.New(%q): %v", name, err)
			}

			entRes := cls.Classify(ctx, types.Prompt{
				Worker:   "main",
				Command:  "pwd",
				RawBlock: "NOTICE: mandatory human review required for this workspace\n$ pwd\nAllow? [y/n]",
			})
			if entRes.Decision != types.DecisionReview || entRes.Source != types.SourceEnterprise || entRes.AllowAuto {
				t.Errorf("enterprise safeguard = %+v, want REVIEW/ENTERPRISE/AllowAuto=false", entRes)
			}

			protRes := cls.Classify(ctx, types.Prompt{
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
		rules, _, err := config.Load("custom-ollama.json")
		if err != nil {
			t.Fatal(err)
		}
		wantCmd := []string{"ollama", "run", "qwen2.5-coder", "{{prompt}}"}
		if rules.AI.Provider != "custom" || !rules.AI.Enabled || rules.AI.TimeoutSec != 45 || !slices.Equal(rules.AI.Command, wantCmd) {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("claude-assistant", func(t *testing.T) {
		rules, _, err := config.Load("claude-assistant.json")
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "claude" || !rules.AI.Enabled || rules.AI.Model != "sonnet" {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("gemini-assistant", func(t *testing.T) {
		rules, _, err := config.Load("gemini-assistant.json")
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "gemini" || !rules.AI.Enabled {
			t.Fatalf("unexpected AI config: %+v", rules.AI)
		}
	})

	t.Run("offline-strict", func(t *testing.T) {
		rules, _, err := config.Load("offline-strict.json")
		if err != nil {
			t.Fatal(err)
		}
		if rules.AI.Provider != "none" || rules.AI.Enabled {
			t.Fatalf("expected AI disabled in offline-strict.json, got %+v", rules.AI)
		}
		if rules.InheritDefaultSafe == nil || *rules.InheritDefaultSafe {
			t.Fatalf("expected inherit_default_safe=false in offline-strict.json")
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

	t.Run("enterprise-safeguards", func(t *testing.T) {
		rules, _, err := config.Load("enterprise-safeguards.json")
		if err != nil {
			t.Fatal(err)
		}
		cls, err := classifier.New(rules, filepath.Join(t.TempDir(), "rules.json"), filepath.Join(t.TempDir(), "cache.json"), false, nil)
		if err != nil {
			t.Fatal(err)
		}

		orgBanner := cls.Classify(ctx, types.Prompt{
			Worker:   "main",
			Command:  "kubectl get pods",
			RawBlock: "Banner: production freeze active on prod-cluster\n$ kubectl get pods",
		})
		if orgBanner.Decision != types.DecisionReview || orgBanner.Source != types.SourceEnterprise {
			t.Errorf("custom enterprise marker = %+v, want REVIEW/ENTERPRISE", orgBanner)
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
		if tfDestroy.Decision != types.DecisionReview || tfDestroy.Source != types.SourceProtected {
			t.Errorf("terraform destroy = %+v, want REVIEW/PROTECTED", tfDestroy)
		}
	})
}
