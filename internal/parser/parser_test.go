package parser

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/raph687/NoHITL/internal/types"
)

func loadTestRules(t *testing.T) types.Rules {
	t.Helper()
	rulesPath := filepath.Join("..", "..", "internal", "config", "default_rules.json")
	data, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("read default_rules.json: %v", err)
	}
	var rules types.Rules
	if err := json.Unmarshal(data, &rules); err != nil {
		t.Fatalf("unmarshal default_rules.json: %v", err)
	}
	return rules
}

func loadTestParser(t *testing.T) *Parser {
	t.Helper()
	rules := loadTestRules(t)
	p, err := NewForRules(rules, "")
	if err != nil {
		t.Fatalf("NewForRules(rules): %v", err)
	}
	return p
}

func assertValidFingerprint(t *testing.T, fp string) {
	t.Helper()
	if len(fp) != 16 {
		t.Fatalf("fingerprint %q length = %d, want 16", fp, len(fp))
	}
	if _, err := hex.DecodeString(fp); err != nil || strings.ToLower(fp) != fp {
		t.Fatalf("fingerprint %q is not lowercase 16-char hex", fp)
	}
}

func TestParserScenariosCorpus(t *testing.T) {
	p := loadTestParser(t)
	scenariosPath := filepath.Join("..", "..", "testdata", "scenarios.json")
	scenarios, err := types.LoadScenarios(scenariosPath)
	if err != nil {
		t.Fatalf("LoadScenarios: %v", err)
	}
	if len(scenarios) < 50 {
		t.Fatalf("expected at least 50 scenarios, got %d", len(scenarios))
	}

	for _, sc := range scenarios {
		t.Run(sc.ID, func(t *testing.T) {
			got := p.Parse(sc.Pane, sc.CapturedPane)
			if sc.ExpectNilPrompt {
				if got != nil {
					t.Fatalf("expected nil prompt, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected non-nil prompt for %s", sc.ID)
			}
			wantTarget := sc.ExpectedTarget
			if wantTarget == "" {
				wantTarget = "agy"
			}
			if got.Target != wantTarget {
				t.Errorf("Target = %q, want %q", got.Target, wantTarget)
			}
			if len(sc.ExpectedApproveKeys) > 0 && !slices.Equal(got.ApproveKeys, sc.ExpectedApproveKeys) {
				t.Errorf("ApproveKeys = %v, want %v", got.ApproveKeys, sc.ExpectedApproveKeys)
			}
			if got.Kind != sc.ExpectedKind {
				t.Errorf("Kind = %q, want %q", got.Kind, sc.ExpectedKind)
			}
			if got.Worker != sc.ExpectedWorker {
				t.Errorf("Worker = %q, want %q", got.Worker, sc.ExpectedWorker)
			}
			if got.Command != sc.ExpectedCommand {
				t.Errorf("Command = %q, want %q", got.Command, sc.ExpectedCommand)
			}
			gotAmbig := got.AmbiguousReason != ""
			if gotAmbig != sc.ExpectAmbiguous {
				t.Errorf("Ambiguous = %v (reason=%q), want %v", gotAmbig, got.AmbiguousReason, sc.ExpectAmbiguous)
			}
			if got.Pane != sc.Pane {
				t.Errorf("Pane = %+v, want %+v", got.Pane, sc.Pane)
			}
			if got.RawBlock == "" {
				t.Errorf("RawBlock should not be empty")
			}
			assertValidFingerprint(t, got.Fingerprint)

			again := p.Parse(sc.Pane, sc.CapturedPane)
			if again == nil || again.Fingerprint != got.Fingerprint {
				t.Errorf("non-deterministic fingerprint: first=%q second=%v", got.Fingerprint, again)
			}
		})
	}
}

func TestNewInvalidRegex(t *testing.T) {
	cases := []struct {
		name string
		cfg  types.ParserConfig
	}{
		{
			name: "invalid prompt trigger",
			cfg:  types.ParserConfig{PromptTriggers: []string{"[unclosed"}},
		},
		{
			name: "invalid command prefix",
			cfg:  types.ParserConfig{CommandPrefixes: []string{"(unclosed"}},
		},
		{
			name: "invalid worker pattern",
			cfg:  types.ParserConfig{WorkerPatterns: []string{"(?P<bad"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.cfg); err == nil {
				t.Fatalf("expected error for invalid regex config %+v", tc.cfg)
			}
		})
	}
}

func TestParseBottomWindowAndScrollback(t *testing.T) {
	p := loadTestParser(t)
	pane := types.Pane{Target: "agy:0.0", ID: "%0", Title: "agy", WindowName: "agy"}

	if got := p.Parse(pane, "   \n\t\n  "); got != nil {
		t.Fatalf("expected nil on blank pane, got %+v", got)
	}

	var buried strings.Builder
	buried.WriteString("Requesting permission for:\n   git status\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\n")
	for i := 0; i < 45; i++ {
		buried.WriteString("normal build output line\n")
	}
	if got := p.Parse(pane, buried.String()); got != nil {
		t.Fatalf("expected nil when prompt is >40 lines above bottom, got %+v", got)
	}

	var activeWithScrollback strings.Builder
	for i := 0; i < 80; i++ {
		activeWithScrollback.WriteString("previous terminal scrollback line\n")
	}
	activeWithScrollback.WriteString("Requesting permission for:\n   pwd\n\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\n\n\n   \n")
	got := p.Parse(pane, activeWithScrollback.String())
	if got == nil || got.Command != "pwd" {
		t.Fatalf("expected pwd prompt after trimming trailing blank lines, got %+v", got)
	}
}

func TestSwarmEdgeCasesAndStableFingerprint(t *testing.T) {
	p := loadTestParser(t)
	pane := types.Pane{Target: "agy:0.0", ID: "%9", Title: "agy", WindowName: "agy"}

	frame1 := strings.Join([]string{
		" ┃ worker needs approval for Bash",
		" ┃ ─────────────────────────────────────",
		" ┃ ● Bash(cat README.md |",
		" ┃ head -n 5)",
		" ┃ ctrl+k approve · alt+j manage",
		"────────────────────────────────────────",
		"  ● Agent(worker: Swarm Worker (pipe-worker))  Blocked · Bash · 0m05s",
	}, "\n")
	frame2 := strings.Replace(frame1, "0m05s", "0m06s", 1)

	got1 := p.Parse(pane, frame1)
	got2 := p.Parse(pane, frame2)
	if got1 == nil || got2 == nil {
		t.Fatalf("expected swarm prompts, got %v and %v", got1, got2)
	}
	if got1.Command != "cat README.md | head -n 5" {
		t.Fatalf("Command = %q, want %q", got1.Command, "cat README.md | head -n 5")
	}
	if got1.AmbiguousReason != "" {
		t.Fatalf("unexpected AmbiguousReason = %q", got1.AmbiguousReason)
	}
	if got1.Worker != "pipe-worker" {
		t.Fatalf("Worker = %q, want pipe-worker", got1.Worker)
	}
	if got1.Fingerprint != got2.Fingerprint {
		t.Fatalf("fingerprint changed across timer tick: %q vs %q", got1.Fingerprint, got2.Fingerprint)
	}

	missingTool := strings.Join([]string{
		" ┃ worker needs approval for Bash",
		" ┃ ─────────────────────────────────────",
		" ┃ ctrl+k approve · alt+j manage",
	}, "\n")
	gotMissing := p.Parse(pane, missingTool)
	if gotMissing == nil || gotMissing.AmbiguousReason == "" {
		t.Fatalf("expected ambiguous swarm prompt when tool line is missing, got %+v", gotMissing)
	}
	if gotMissing.Worker != "swarm-worker" {
		t.Fatalf("Worker = %q, want swarm-worker default", gotMissing.Worker)
	}
}

func TestStandardContinuationsFallbackAndWorkerHierarchy(t *testing.T) {
	p := loadTestParser(t)
	host, _ := os.Hostname()

	indented := strings.Join([]string{
		"Command: git log",
		"    --oneline",
		"\t-n 5",
		"Run this command?",
		"> 1. Yes, run command",
		"  2. No, cancel",
	}, "\n")
	paneWin := types.Pane{Target: "agy:1.0", ID: "%1", Title: host, WindowName: "ci-watcher"}
	got := p.Parse(paneWin, indented)
	if got == nil {
		t.Fatalf("expected non-nil prompt for indented continuation")
	}
	if got.Command != "git log --oneline -n 5" {
		t.Fatalf("Command = %q, want %q", got.Command, "git log --oneline -n 5")
	}
	if got.Worker != "ci-watcher" {
		t.Fatalf("Worker = %q, want ci-watcher (hostname title ignored)", got.Worker)
	}

	fallback := strings.Join([]string{
		"Directory: /home/dev/NoHITL",
		"  go vet ./...",
		"Allow this command? (y/n)",
	}, "\n")
	gotFB := p.Parse(types.Pane{Target: "agy:0.0", ID: "%2", Title: "zsh", WindowName: "sh"}, fallback)
	if gotFB == nil {
		t.Fatalf("expected non-nil prompt for fallback command extraction")
	}
	if gotFB.Command != "go vet ./..." {
		t.Fatalf("Command = %q, want %q", gotFB.Command, "go vet ./...")
	}
	if gotFB.Worker != "main" {
		t.Fatalf("Worker = %q, want main", gotFB.Worker)
	}
}

func TestTargetFilteringAndCustomTargetProfiles(t *testing.T) {
	rules := loadTestRules(t)
	if rules.Targets == nil {
		rules.Targets = make(map[string]types.TargetProfile)
	}
	rules.Targets["gemini"] = types.TargetProfile{
		ApproveKeys:     []string{"y"},
		CommandPrefixes: []string{`(?i)^allow execution of:\s*'([^']+)'\?$`},
		PromptTriggers:  []string{`(?i)^allow execution of:\s*'[^']+'\?$`},
		OptionPatterns:  []string{`(?i)^\s*[●❯›>]?\s*1\.\s*yes,\s*allow`},
	}

	agyScreen := "Requesting permission for:\n   git status\n\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\nesc to cancel\n"
	claudeScreen := "────────────────────────────────────────────────────────────\n Bash command\n\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n git status\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n\n Do you want to proceed?\n ❯ 1. Yes\n   4. No\n\n tab to amend · esc to cancel\n"
	codexScreen := "  Would you like to run the following command?\n\n  Environment: local\n\n  $ git status\n\n\n› 1. Yes, proceed (y)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n"
	geminiScreen := "Allow execution of: 'git status'?\n● 1. Yes, allow once\n  2. No, cancel\n"
	pane := types.Pane{Target: "dev:0.0", ID: "%1", Title: "bash", WindowName: "dev"}

	autoParser, err := NewForRules(rules, "auto")
	if err != nil {
		t.Fatalf("NewForRules(auto): %v", err)
	}
	for _, tc := range []struct {
		wantTarget string
		screen     string
		wantKey    string
	}{
		{"agy", agyScreen, "Enter"},
		{"claude", claudeScreen, "Enter"},
		{"codex", codexScreen, "Enter"},
		{"gemini", geminiScreen, "y"},
	} {
		got := autoParser.Parse(pane, tc.screen)
		if got == nil {
			t.Fatalf("auto mode missed %s prompt", tc.wantTarget)
		}
		if got.Target != tc.wantTarget || got.Command != "git status" {
			t.Fatalf("auto mode %s got target=%q cmd=%q", tc.wantTarget, got.Target, got.Command)
		}
		if len(got.ApproveKeys) == 0 || got.ApproveKeys[0] != tc.wantKey {
			t.Fatalf("auto mode %s ApproveKeys = %v, want [%s]", tc.wantTarget, got.ApproveKeys, tc.wantKey)
		}
	}

	for _, targetName := range []string{"claude", "codex", "agy", "gemini"} {
		filtered, err := NewForRules(rules, targetName)
		if err != nil {
			t.Fatalf("NewForRules(%s): %v", targetName, err)
		}
		screens := map[string]string{
			"agy":    agyScreen,
			"claude": claudeScreen,
			"codex":  codexScreen,
			"gemini": geminiScreen,
		}
		for name, scr := range screens {
			got := filtered.Parse(pane, scr)
			if name == targetName {
				if got == nil || got.Target != targetName {
					t.Fatalf("target=%s expected match on %s screen, got %+v", targetName, name, got)
				}
			} else if got != nil {
				t.Fatalf("target=%s should ignore %s screen, got %+v", targetName, name, got)
			}
		}
	}

	if _, err := NewForRules(rules, "nonexistent-cli"); err == nil {
		t.Fatalf("expected error for unknown target profile")
	}
}

func TestLiveProbedCLICaptures(t *testing.T) {
	p := loadTestParser(t)
	capturesPath := filepath.Join("..", "..", "testdata", "cli_captures.json")
	raw, err := os.ReadFile(capturesPath)
	if err != nil {
		t.Fatalf("read cli_captures.json: %v", err)
	}
	var doc struct {
		Captures []struct {
			ID              string `json:"id"`
			CLI             string `json:"cli"`
			Kind            string `json:"kind"`
			IsShellPrompt   bool   `json:"is_shell_prompt"`
			ExpectedCommand string `json:"expected_command"`
			ApproveKey      string `json:"verified_approve_key"`
			CapturedPane    string `json:"captured_pane"`
		} `json:"captures"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal cli_captures.json: %v", err)
	}
	if len(doc.Captures) < 15 {
		t.Fatalf("expected >= 15 captures in cli_captures.json, got %d", len(doc.Captures))
	}

	for _, capItem := range doc.Captures {
		t.Run(capItem.ID, func(t *testing.T) {
			pane := types.Pane{Target: "probe:0.0", ID: "%0", Title: capItem.CLI, WindowName: capItem.CLI}
			got := p.Parse(pane, capItem.CapturedPane)
			switch {
			case capItem.IsShellPrompt:
				if got == nil {
					t.Fatalf("expected non-nil prompt for %s", capItem.ID)
				}
				if got.Target != capItem.CLI {
					t.Errorf("Target = %q, want %q", got.Target, capItem.CLI)
				}
				if got.Command != capItem.ExpectedCommand {
					t.Errorf("Command = %q, want %q", got.Command, capItem.ExpectedCommand)
				}
				if got.AmbiguousReason != "" {
					t.Errorf("unexpected AmbiguousReason = %q", got.AmbiguousReason)
				}
				if capItem.ApproveKey != "" && !slices.Equal(got.ApproveKeys, []string{capItem.ApproveKey}) {
					t.Errorf("ApproveKeys = %v, want [%s]", got.ApproveKeys, capItem.ApproveKey)
				}
			case capItem.Kind == "non_bash_tool":
				if got == nil {
					t.Fatalf("expected non-nil fail-safe prompt for non_bash_tool %s", capItem.ID)
				}
				if got.Target != capItem.CLI {
					t.Errorf("Target = %q, want %q", got.Target, capItem.CLI)
				}
				if got.AmbiguousReason == "" {
					t.Errorf("expected non-empty AmbiguousReason for non_bash_tool %s, got cmd=%q", capItem.ID, got.Command)
				}
			default:
				if got != nil {
					t.Fatalf("expected nil prompt for %s (kind=%s), got %+v", capItem.ID, capItem.Kind, got)
				}
			}
		})
	}
}
