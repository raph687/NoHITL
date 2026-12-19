package types_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/raph687/NoHITL/internal/types"
)

func TestScenariosCorpus(t *testing.T) {
	corpusPath := filepath.Join("..", "..", "testdata", "scenarios.json")
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatalf("read scenarios.json: %v", err)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var strict []types.Scenario
	if err := dec.Decode(&strict); err != nil {
		t.Fatalf("strict decode scenarios.json: %v", err)
	}

	scenarios, err := types.LoadScenarios(corpusPath)
	if err != nil {
		t.Fatalf("LoadScenarios: %v", err)
	}
	if len(scenarios) < 50 {
		t.Fatalf("expected at least 50 scenarios, got %d", len(scenarios))
	}

	validSources := map[types.Source]bool{
		types.SourceFailSafe:    true,
		types.SourceProtected:   true,
		types.SourceLocalReview: true,
		types.SourceLocalSafe:   true,
		types.SourceCacheHit:    true,
		types.SourceCodexAI:     true,
		types.SourceFullAuto:    true,
	}

	seen := make(map[string]bool, len(scenarios))
	for i, sc := range scenarios {
		if sc.ID == "" {
			t.Fatalf("scenario[%d] has empty id", i)
		}
		if seen[sc.ID] {
			t.Fatalf("duplicate scenario id %q", sc.ID)
		}
		seen[sc.ID] = true

		if sc.Pane.Target == "" || sc.Pane.ID == "" {
			t.Errorf("scenario %q missing pane target or id", sc.ID)
		}
		if sc.CapturedPane == "" {
			t.Errorf("scenario %q has empty captured_pane", sc.ID)
		}

		if sc.ExpectNilPrompt {
			if sc.ExpectedAllowAuto {
				t.Errorf("scenario %q expects nil prompt but expected_allow_auto is true", sc.ID)
			}
			continue
		}

		if sc.ExpectedKind != types.KindStandard && sc.ExpectedKind != types.KindSwarm {
			t.Errorf("scenario %q has invalid expected_kind %q", sc.ID, sc.ExpectedKind)
		}
		if sc.ExpectedWorker == "" {
			t.Errorf("scenario %q has empty expected_worker", sc.ID)
		}
		if sc.ExpectedCommand == "" {
			t.Errorf("scenario %q has empty expected_command", sc.ID)
		}
		if sc.ExpectedDecision != types.DecisionSafe && sc.ExpectedDecision != types.DecisionReview {
			t.Errorf("scenario %q has invalid expected_decision %q", sc.ID, sc.ExpectedDecision)
		}
		if !validSources[sc.ExpectedSource] {
			t.Errorf("scenario %q has invalid expected_source %q", sc.ID, sc.ExpectedSource)
		}
		if sc.ExpectedAllowAuto != (sc.ExpectedDecision == types.DecisionSafe) {
			t.Errorf("scenario %q has expected_allow_auto=%v for decision %q", sc.ID, sc.ExpectedAllowAuto, sc.ExpectedDecision)
		}
	}
}

func TestDefaultRulesUnmarshalAndCompile(t *testing.T) {
	rulesPath := filepath.Join("..", "config", "default_rules.json")
	raw, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("read default_rules.json: %v", err)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var rules types.Rules
	if err := dec.Decode(&rules); err != nil {
		t.Fatalf("unmarshal default_rules.json: %v", err)
	}

	if rules.Codex.Command == "" || rules.Codex.TimeoutSec <= 0 {
		t.Fatalf("unexpected codex config: %+v", rules.Codex)
	}
	if rules.Tmux.Session == "" || rules.Tmux.CaptureLines <= 0 || rules.Tmux.PollIntervalSec <= 0 {
		t.Fatalf("unexpected tmux config: %+v", rules.Tmux)
	}
	if len(rules.Parser.TruncationMarkers) == 0 {
		t.Fatal("expected non-empty truncation_markers")
	}
	if rules.Target != "auto" {
		t.Fatalf("rules.Target = %q, want auto", rules.Target)
	}
	for _, wantTarget := range []string{"agy", "claude", "codex"} {
		prof, ok := rules.Targets[wantTarget]
		if !ok {
			t.Fatalf("missing built-in target profile %q in default_rules.json", wantTarget)
		}
		if len(prof.ApproveKeys) == 0 {
			t.Errorf("target %q missing approve_keys", wantTarget)
		}
		for _, pat := range prof.ShellHeaders {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q shell_header %q failed to compile: %v", wantTarget, pat, err)
			}
		}
		for _, pat := range prof.NonShellHeaders {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q non_shell_header %q failed to compile: %v", wantTarget, pat, err)
			}
		}
		for _, pat := range []string{prof.CommandBlockStart, prof.CommandBlockEnd} {
			if pat != "" {
				if _, err := regexp.Compile(pat); err != nil {
					t.Errorf("target %q command_block %q failed to compile: %v", wantTarget, pat, err)
				}
			}
		}
		for _, pat := range prof.CommandPrefixes {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q command_prefix %q failed to compile: %v", wantTarget, pat, err)
			}
		}
		for _, pat := range prof.PromptTriggers {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q prompt_trigger %q failed to compile: %v", wantTarget, pat, err)
			}
		}
		for _, pat := range prof.OptionPatterns {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q option_pattern %q failed to compile: %v", wantTarget, pat, err)
			}
		}
		for _, pat := range prof.FooterPatterns {
			if _, err := regexp.Compile(pat); err != nil {
				t.Errorf("target %q footer_pattern %q failed to compile: %v", wantTarget, pat, err)
			}
		}
	}

	groups := []struct {
		name            string
		patterns        []string
		caseInsensitive bool
	}{
		{name: "parser.command_prefixes", patterns: rules.Parser.CommandPrefixes},
		{name: "parser.prompt_triggers", patterns: rules.Parser.PromptTriggers},
		{name: "parser.worker_patterns", patterns: rules.Parser.WorkerPatterns},
		{name: "protected_patterns", patterns: rules.ProtectedPatterns, caseInsensitive: true},
		{name: "review_patterns", patterns: rules.ReviewPatterns, caseInsensitive: true},
		{name: "safe_patterns", patterns: rules.SafePatterns},
	}

	for _, g := range groups {
		if len(g.patterns) == 0 {
			t.Errorf("%s is empty", g.name)
		}
		for _, pat := range g.patterns {
			expr := pat
			if g.caseInsensitive {
				expr = "(?i)" + pat
			}
			if _, err := regexp.Compile(expr); err != nil {
				t.Errorf("%s pattern %q failed to compile: %v", g.name, pat, err)
			}
		}
	}
}
