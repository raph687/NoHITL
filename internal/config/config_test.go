package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/types"
)

func TestDefaultPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")

	wantRules := filepath.Join(home, ".config", "nohitl", "rules.json")
	if got := config.DefaultRulesPath(); got != wantRules {
		t.Fatalf("DefaultRulesPath() = %q, want %q", got, wantRules)
	}

	wantCache := filepath.Join(home, ".cache", "nohitl", "cache.json")
	if got := config.DefaultCachePath(); got != wantCache {
		t.Fatalf("DefaultCachePath() = %q, want %q", got, wantCache)
	}

	xdgCfg := filepath.Join(home, "custom_cfg")
	xdgCache := filepath.Join(home, "custom_cache")
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_CACHE_HOME", xdgCache)

	if got := config.DefaultRulesPath(); got != filepath.Join(xdgCfg, "nohitl", "rules.json") {
		t.Fatalf("DefaultRulesPath() with XDG = %q", got)
	}
	if got := config.DefaultCachePath(); got != filepath.Join(xdgCache, "nohitl", "cache.json") {
		t.Fatalf("DefaultCachePath() with XDG = %q", got)
	}
}

func TestEmbeddedRules(t *testing.T) {
	r1, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules() error: %v", err)
	}
	if r1.Tmux.Session != "agy" {
		t.Errorf("Tmux.Session = %q, want agy", r1.Tmux.Session)
	}
	if !r1.Codex.Enabled || r1.Codex.Command != "codex" || r1.Codex.TimeoutSec != 30 {
		t.Errorf("unexpected Codex config: %+v", r1.Codex)
	}
	if !r1.AI.Enabled || r1.AI.Provider != "codex" || r1.AI.TimeoutSec != 30 || r1.AI.Model != "" || len(r1.AI.Command) != 0 {
		t.Errorf("unexpected AI config: %+v", r1.AI)
	}
	rawDefault := config.DefaultRulesJSON()
	var decodedDefault types.Rules
	if err := json.Unmarshal(rawDefault, &decodedDefault); err != nil {
		t.Fatalf("DefaultRulesJSON() invalid JSON: %v", err)
	}
	if decodedDefault.AI.Provider != "codex" || !decodedDefault.AI.Enabled {
		t.Errorf("DefaultRulesJSON() AI = %+v", decodedDefault.AI)
	}
	if len(r1.ProtectedPatterns) == 0 || len(r1.SafePatterns) == 0 {
		t.Fatalf("expected non-empty embedded rule slices")
	}

	origFirst := r1.ProtectedPatterns[0]
	r1.ProtectedPatterns[0] = "mutated"
	r2, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("second EmbeddedRules() error: %v", err)
	}
	if r2.ProtectedPatterns[0] != origFirst {
		t.Fatalf("EmbeddedRules() returned shared backing slice")
	}
}

func TestLoadZeroConfig(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("HOME", filepath.Join(empty, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(empty, "xdg_cfg"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(empty, "xdg_cache"))

	rules, savePath, err := config.Load("")
	if err != nil {
		t.Fatalf("Load(\"\") error: %v", err)
	}
	wantSave := filepath.Join(empty, "xdg_cfg", "nohitl", "rules.json")
	if savePath != wantSave {
		t.Errorf("savePath = %q, want %q", savePath, wantSave)
	}
	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules() error: %v", err)
	}
	if len(rules.ProtectedPatterns) != len(embedded.ProtectedPatterns) {
		t.Errorf("ProtectedPatterns len = %d, want %d", len(rules.ProtectedPatterns), len(embedded.ProtectedPatterns))
	}
	if _, err := os.Stat(savePath); !os.IsNotExist(err) {
		t.Errorf("Load(\"\") should not write file on read, stat err = %v", err)
	}
}

func TestLoadXDGMergePreservesEmbeddedSecurityRules(t *testing.T) {
	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules() error: %v", err)
	}

	t.Run("partial overrides and unioned lists", func(t *testing.T) {
		xdgCfg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", xdgCfg)

		userPath := filepath.Join(xdgCfg, "nohitl", "rules.json")
		if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
			t.Fatal(err)
		}
		userJSON := `{
			"tmux": {"session": "team-agy", "poll_interval_sec": 1.5},
			"codex": {"enabled": false, "model": "o3-mini"},
			"protected_patterns": ["\\bkubectl\\s+ drain\\b"],
			"review_patterns": ["\\bhelm\\s+upgrade\\b"],
			"safe_patterns": ["^just\\s+test$"]
		}`
		if err := os.WriteFile(userPath, []byte(userJSON), 0o644); err != nil {
			t.Fatal(err)
		}

		rules, savePath, err := config.Load("")
		if err != nil {
			t.Fatalf("Load(\"\") error: %v", err)
		}
		if savePath != userPath {
			t.Errorf("savePath = %q, want %q", savePath, userPath)
		}
		if rules.Tmux.Session != "team-agy" || rules.Tmux.PollIntervalSec != 1.5 {
			t.Errorf("tmux overrides did not apply: %+v", rules.Tmux)
		}
		if rules.Tmux.CaptureLines != embedded.Tmux.CaptureLines || !slices.Equal(rules.Tmux.ApproveKeys, embedded.Tmux.ApproveKeys) {
			t.Errorf("embedded tmux defaults lost: %+v", rules.Tmux)
		}
		if rules.Codex.Enabled || rules.Codex.Model != "o3-mini" || rules.Codex.Command != "codex" || rules.Codex.TimeoutSec != 30 {
			t.Errorf("codex merge unexpected: %+v", rules.Codex)
		}
		if rules.AI.Enabled || rules.AI.Provider != "codex" || rules.AI.Model != "o3-mini" || rules.AI.TimeoutSec != 30 {
			t.Errorf("legacy codex should sync to AI config when ai block omitted: %+v", rules.AI)
		}
		for _, p := range embedded.ProtectedPatterns {
			if !slices.Contains(rules.ProtectedPatterns, p) {
				t.Errorf("missing embedded protected pattern %q", p)
			}
		}
		if !slices.Contains(rules.ProtectedPatterns, `\bkubectl\s+ drain\b`) {
			t.Errorf("missing user protected pattern")
		}
		for _, s := range embedded.SafePatterns {
			if !slices.Contains(rules.SafePatterns, s) {
				t.Errorf("missing embedded safe pattern %q", s)
			}
		}
		if !slices.Contains(rules.SafePatterns, `^just\s+test$`) {
			t.Errorf("missing user safe pattern")
		}
		if !slices.Contains(rules.ReviewPatterns, `\bhelm\s+upgrade\b`) {
			t.Errorf("missing user review pattern")
		}
	})

	t.Run("cannot clear embedded protected rules via XDG", func(t *testing.T) {
		xdgCfg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", xdgCfg)

		userPath := filepath.Join(xdgCfg, "nohitl", "rules.json")
		if err := os.MkdirAll(filepath.Dir(userPath), 0o755); err != nil {
			t.Fatal(err)
		}
		attemptBypass := `{"protected_patterns": []}`
		if err := os.WriteFile(userPath, []byte(attemptBypass), 0o644); err != nil {
			t.Fatal(err)
		}

		rules, _, err := config.Load("")
		if err != nil {
			t.Fatalf("Load(\"\") error: %v", err)
		}
		if !slices.Equal(rules.ProtectedPatterns, embedded.ProtectedPatterns) {
			t.Errorf("ProtectedPatterns = %v, want %v", rules.ProtectedPatterns, embedded.ProtectedPatterns)
		}
	})
}

func TestLoadExplicitRulesPath(t *testing.T) {
	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules() error: %v", err)
	}

	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	if _, _, err := config.Load(missing); err == nil {
		t.Fatalf("expected error for missing explicit rules path")
	}

	badJSON := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSON, []byte(`["not-an-object"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.Load(badJSON); err == nil {
		t.Fatalf("expected error for non-object JSON")
	}

	nullJSON := filepath.Join(dir, "null.json")
	if err := os.WriteFile(nullJSON, []byte(`null`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.Load(nullJSON); err == nil {
		t.Fatalf("expected error for null JSON")
	}

	t.Run("default inherit_default_safe unions safe/review and preserves safeguards", func(t *testing.T) {
		customPath := filepath.Join(dir, "custom.json")
		customContent := `{
			"tmux": {"session": "explicit-sess"},
			"ai": {"provider": "claude", "model": "sonnet"},
			"protected_patterns": ["\\bkubectl\\s+delete\\b"],
			"review_patterns": ["\\bhelm\\s+install\\b"],
			"safe_patterns": ["^echo\\s+hi$"]
		}`
		if err := os.WriteFile(customPath, []byte(customContent), 0o644); err != nil {
			t.Fatal(err)
		}

		rules, savePath, err := config.Load(customPath)
		if err != nil {
			t.Fatalf("Load(customPath) error: %v", err)
		}
		if savePath != customPath {
			t.Errorf("savePath = %q, want %q", savePath, customPath)
		}
		if rules.Tmux.Session != "explicit-sess" {
			t.Errorf("Tmux.Session = %q, want explicit-sess", rules.Tmux.Session)
		}
		if !rules.AI.Enabled || rules.AI.Provider != "claude" || rules.AI.Model != "sonnet" || rules.AI.TimeoutSec != 30 {
			t.Errorf("unexpected AI merge: %+v", rules.AI)
		}
		for _, p := range embedded.ProtectedPatterns {
			if !slices.Contains(rules.ProtectedPatterns, p) {
				t.Errorf("missing embedded protected pattern %q", p)
			}
		}
		if !slices.Contains(rules.ProtectedPatterns, `\bkubectl\s+delete\b`) {
			t.Errorf("missing custom protected pattern")
		}
		for _, r := range embedded.ReviewPatterns {
			if !slices.Contains(rules.ReviewPatterns, r) {
				t.Errorf("missing embedded review pattern %q", r)
			}
		}
		if !slices.Contains(rules.ReviewPatterns, `\bhelm\s+install\b`) {
			t.Errorf("missing custom review pattern")
		}
		for _, s := range embedded.SafePatterns {
			if !slices.Contains(rules.SafePatterns, s) {
				t.Errorf("missing embedded safe pattern %q", s)
			}
		}
		if !slices.Contains(rules.SafePatterns, `^echo\s+hi$`) {
			t.Errorf("missing custom safe pattern")
		}
	})

	t.Run("cannot clear embedded protected rules via explicit --rules", func(t *testing.T) {
		bypassPath := filepath.Join(dir, "bypass.json")
		if err := os.WriteFile(bypassPath, []byte(`{"protected_patterns": [], "inherit_default_safe": true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		rules, _, err := config.Load(bypassPath)
		if err != nil {
			t.Fatalf("Load(bypassPath) error: %v", err)
		}
		if !slices.Equal(rules.ProtectedPatterns, embedded.ProtectedPatterns) {
			t.Errorf("ProtectedPatterns = %v, want %v", rules.ProtectedPatterns, embedded.ProtectedPatterns)
		}
		if !slices.Equal(rules.SafePatterns, embedded.SafePatterns) {
			t.Errorf("SafePatterns should equal embedded when inherit_default_safe is true")
		}
	})

	t.Run("inherit_default_safe false uses only file safe_patterns while keeping safeguards", func(t *testing.T) {
		strictPath := filepath.Join(dir, "strict.json")
		strictContent := `{
			"ai": {"provider": "none", "enabled": false},
			"inherit_default_safe": false,
			"protected_patterns": [],
			"safe_patterns": ["^pwd$", "^echo\\s+hi$"]
		}`
		if err := os.WriteFile(strictPath, []byte(strictContent), 0o644); err != nil {
			t.Fatal(err)
		}
		rules, _, err := config.Load(strictPath)
		if err != nil {
			t.Fatalf("Load(strictPath) error: %v", err)
		}
		if !slices.Equal(rules.SafePatterns, []string{"^pwd$", `^echo\s+hi$`}) {
			t.Errorf("SafePatterns = %v, want only strict file patterns", rules.SafePatterns)
		}
		if !slices.Equal(rules.ProtectedPatterns, embedded.ProtectedPatterns) {
			t.Errorf("ProtectedPatterns = %v, want embedded", rules.ProtectedPatterns)
		}
		if !slices.Equal(rules.ReviewPatterns, embedded.ReviewPatterns) {
			t.Errorf("ReviewPatterns = %v, want embedded when not overridden", rules.ReviewPatterns)
		}

		strictNoSafePath := filepath.Join(dir, "strict_empty.json")
		if err := os.WriteFile(strictNoSafePath, []byte(`{"inherit_default_safe": false, "review_patterns": ["^custom-rev$"]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		rules2, _, err := config.Load(strictNoSafePath)
		if err != nil {
			t.Fatalf("Load(strictNoSafePath) error: %v", err)
		}
		if len(rules2.SafePatterns) != 0 {
			t.Errorf("expected empty SafePatterns when omitted with inherit_default_safe=false, got %v", rules2.SafePatterns)
		}
		if !slices.Equal(rules2.ReviewPatterns, []string{"^custom-rev$"}) {
			t.Errorf("expected overridden ReviewPatterns, got %v", rules2.ReviewPatterns)
		}
	})
}

func TestAppendSafePattern(t *testing.T) {
	dir := t.TempDir()
	savePath := filepath.Join(dir, "nested", "nohitl", "rules.json")

	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatal(err)
	}
	initialCount := len(rules.SafePatterns)

	if err := config.AppendSafePattern(savePath, &rules, "   "); err == nil {
		t.Fatalf("expected error for blank pattern")
	}
	if err := config.AppendSafePattern(savePath, &rules, "[unclosed"); err == nil {
		t.Fatalf("expected error for invalid regex")
	}
	if len(rules.SafePatterns) != initialCount {
		t.Fatalf("failed AppendSafePattern mutated SafePatterns")
	}

	pat := `^just\s+build$`
	if err := config.AppendSafePattern(savePath, &rules, "  "+pat+"  "); err != nil {
		t.Fatalf("AppendSafePattern valid error: %v", err)
	}
	if len(rules.SafePatterns) != initialCount+1 || rules.SafePatterns[len(rules.SafePatterns)-1] != pat {
		t.Fatalf("pattern not appended properly: %v", rules.SafePatterns)
	}

	if err := config.AppendSafePattern(savePath, &rules, pat); err != nil {
		t.Fatalf("AppendSafePattern duplicate error: %v", err)
	}
	if len(rules.SafePatterns) != initialCount+1 {
		t.Fatalf("duplicate pattern increased length to %d", len(rules.SafePatterns))
	}

	data, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("ReadFile(savePath) error: %v", err)
	}
	var diskRules types.Rules
	if err := json.Unmarshal(data, &diskRules); err != nil {
		t.Fatalf("saved JSON invalid: %v", err)
	}
	if !slices.Contains(diskRules.SafePatterns, pat) {
		t.Fatalf("saved JSON missing pattern %q", pat)
	}

	entries, err := os.ReadDir(filepath.Dir(savePath))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "rules.json" {
		t.Fatalf("unexpected files in config dir (temp file leaked?): %v", entries)
	}
}

func TestTargetProfilesEmbeddedAndLayeredMerge(t *testing.T) {
	embedded, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules: %v", err)
	}
	if embedded.Target != "auto" {
		t.Fatalf("embedded.Target = %q, want auto", embedded.Target)
	}
	for _, name := range []string{"agy", "claude", "codex"} {
		if _, ok := embedded.Targets[name]; !ok {
			t.Fatalf("missing embedded target %q", name)
		}
	}

	dir := t.TempDir()
	customPath := filepath.Join(dir, "rules.json")
	customJSON := `{
		"target": "codex",
		"targets": {
			"codex": {
				"approve_keys": ["y"]
			},
			"gemini": {
				"approve_keys": ["Enter"],
				"prompt_triggers": ["(?i)^allow execution of:"]
			}
		}
	}`
	if err := os.WriteFile(customPath, []byte(customJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	merged, _, err := config.Load(customPath)
	if err != nil {
		t.Fatalf("Load(customPath): %v", err)
	}
	if merged.Target != "codex" {
		t.Fatalf("merged.Target = %q, want codex", merged.Target)
	}
	codexProf := merged.Targets["codex"]
	if !slices.Equal(codexProf.ApproveKeys, []string{"y"}) {
		t.Fatalf("codex.ApproveKeys = %v, want [y]", codexProf.ApproveKeys)
	}
	if len(codexProf.ShellHeaders) == 0 || len(codexProf.PromptTriggers) == 0 || !codexProf.UnwrapShell {
		t.Fatalf("codex field-level merge wiped out embedded fields: %+v", codexProf)
	}
	if _, ok := merged.Targets["claude"]; !ok {
		t.Fatalf("expected embedded claude target preserved after merge")
	}
	if _, ok := merged.Targets["agy"]; !ok {
		t.Fatalf("expected embedded agy target preserved after merge")
	}
	if gem, ok := merged.Targets["gemini"]; !ok || len(gem.PromptTriggers) != 1 {
		t.Fatalf("expected custom gemini target merged cleanly, got %+v", gem)
	}
}
