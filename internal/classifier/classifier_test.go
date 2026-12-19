package classifier_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/types"
)

type mockAnalyzer struct {
	calls    int
	decision types.Decision
	reason   string
	err      error
	fn       func(ctx context.Context, command, worker string) (types.Decision, string, error)
}

func (m *mockAnalyzer) Analyze(ctx context.Context, command, worker string) (types.Decision, string, error) {
	m.calls++
	if m.fn != nil {
		return m.fn(ctx, command, worker)
	}
	return m.decision, m.reason, m.err
}

func newTestClassifier(t *testing.T, allowAI bool, analyzer classifier.Analyzer) (*classifier.Classifier, string, string) {
	t.Helper()
	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules() error: %v", err)
	}
	dir := t.TempDir()
	rulesPath := filepath.Join(dir, "rules.json")
	cachePath := filepath.Join(dir, "cache.json")
	cls, err := classifier.New(rules, rulesPath, cachePath, allowAI, analyzer)
	if err != nil {
		t.Fatalf("classifier.New error: %v", err)
	}
	return cls, rulesPath, cachePath
}

func TestClassifyTierPrecedence(t *testing.T) {
	ai := &mockAnalyzer{decision: types.DecisionSafe, reason: "ai says safe"}
	cls, _, _ := newTestClassifier(t, true, ai)
	ctx := context.Background()

	if _, err := cls.AddCacheSafe("custom_cached_safe", "pre-seeded safe"); err != nil {
		t.Fatal(err)
	}

	got := cls.Classify(ctx, types.Prompt{
		Worker:          "main",
		Command:         "sudo ls /long/path...",
		RawBlock:        "Requesting permission for:\n  sudo ls /long/path...",
		AmbiguousReason: "Command contains truncation marker '...'",
	})
	if got.Source != types.SourceFailSafe || got.Decision != types.DecisionReview || got.AllowAuto {
		t.Fatalf("tier 1 FAIL_SAFE failed: %+v", got)
	}

	got = cls.Classify(ctx, types.Prompt{
		Worker:   "main",
		Command:  "git push --force origin main",
		RawBlock: "git push --force origin main",
	})
	if got.Source != types.SourceProtected || got.Decision != types.DecisionReview || got.AllowAuto {
		t.Fatalf("tier 2 PROTECTED failed: %+v", got)
	}

	got = cls.Classify(ctx, types.Prompt{
		Worker:   "main",
		Command:  "git push origin feature",
		RawBlock: "git push origin feature",
	})
	if got.Source != types.SourceLocalReview || got.Decision != types.DecisionReview || got.AllowAuto {
		t.Fatalf("tier 3 LOCAL_REVIEW failed: %+v", got)
	}

	got = cls.Classify(ctx, types.Prompt{
		Worker:   "main",
		Command:  "git status && pytest -q",
		RawBlock: "git status && pytest -q",
	})
	if got.Source != types.SourceLocalSafe || got.Decision != types.DecisionSafe || !got.AllowAuto {
		t.Fatalf("tier 4 LOCAL_SAFE failed: %+v", got)
	}

	got = cls.Classify(ctx, types.Prompt{
		Worker:   "main",
		Command:  "custom_cached_safe",
		RawBlock: "custom_cached_safe",
	})
	if got.Source != types.SourceCacheHit || got.Decision != types.DecisionSafe || !got.AllowAuto {
		t.Fatalf("tier 5 CACHE_HIT failed: %+v", got)
	}
	if ai.calls != 0 {
		t.Fatalf("expected 0 AI calls before tier 6, got %d", ai.calls)
	}

	got = cls.Classify(ctx, types.Prompt{
		Worker:   "worker-1",
		Command:  "unfamiliar_read_cmd --check",
		RawBlock: "unfamiliar_read_cmd --check",
	})
	if got.Source != types.SourceCodexAI || got.Decision != types.DecisionSafe || !got.AllowAuto {
		t.Fatalf("tier 6 CODEX_AI failed: %+v", got)
	}
	if ai.calls != 1 {
		t.Fatalf("expected 1 AI call at tier 6, got %d", ai.calls)
	}

	noAICls, _, _ := newTestClassifier(t, false, ai)
	got = noAICls.Classify(ctx, types.Prompt{
		Worker:   "worker-1",
		Command:  "another_unfamiliar_cmd",
		RawBlock: "another_unfamiliar_cmd",
	})
	if got.Source != types.SourceFailSafe || got.Decision != types.DecisionReview || got.AllowAuto {
		t.Fatalf("disabled AI should return FAIL_SAFE REVIEW, got %+v", got)
	}
}

func TestScenariosCorpus(t *testing.T) {
	scenariosPath := filepath.Join("..", "..", "testdata", "scenarios.json")
	scenarios, err := types.LoadScenarios(scenariosPath)
	if err != nil {
		t.Fatalf("LoadScenarios error: %v", err)
	}
	if len(scenarios) < 50 {
		t.Fatalf("expected >= 50 scenarios, got %d", len(scenarios))
	}

	for _, sc := range scenarios {
		if sc.ExpectNilPrompt {
			continue
		}
		t.Run(sc.ID, func(t *testing.T) {
			ai := &mockAnalyzer{
				fn: func(_ context.Context, _, _ string) (types.Decision, string, error) {
					if sc.MockAIDecision == "" {
						return "", "", errors.New("codex unavailable")
					}
					return sc.MockAIDecision, sc.MockAIReason, nil
				},
			}
			cls, _, _ := newTestClassifier(t, true, ai)

			ambiguousReason := ""
			if sc.ExpectAmbiguous {
				ambiguousReason = "ambiguous prompt"
			}
			prompt := types.Prompt{
				Pane:            sc.Pane,
				Worker:          sc.ExpectedWorker,
				Command:         sc.ExpectedCommand,
				RawBlock:        sc.CapturedPane,
				AmbiguousReason: ambiguousReason,
				Kind:            sc.ExpectedKind,
			}

			got := cls.Classify(context.Background(), prompt)
			if got.Decision != sc.ExpectedDecision {
				t.Errorf("Decision = %q, want %q (reason: %s)", got.Decision, sc.ExpectedDecision, got.Reason)
			}
			if got.Source != sc.ExpectedSource {
				t.Errorf("Source = %q, want %q (reason: %s)", got.Source, sc.ExpectedSource, got.Reason)
			}
			if got.AllowAuto != sc.ExpectedAllowAuto {
				t.Errorf("AllowAuto = %v, want %v", got.AllowAuto, sc.ExpectedAllowAuto)
			}

			expectAICall := sc.ExpectedSource == types.SourceCodexAI || (sc.ExpectedSource == types.SourceFailSafe && !sc.ExpectAmbiguous)
			if expectAICall && ai.calls != 1 {
				t.Errorf("expected 1 AI call, got %d", ai.calls)
			}
			if !expectAICall && ai.calls != 0 {
				t.Errorf("expected 0 AI calls, got %d", ai.calls)
			}
		})
	}
}

func TestCodexCachingErrorsAndDefenseInDepth(t *testing.T) {
	ctx := context.Background()

	t.Run("SAFE and REVIEW cached while errors are not cached", func(t *testing.T) {
		var mode string
		ai := &mockAnalyzer{
			fn: func(_ context.Context, cmd, _ string) (types.Decision, string, error) {
				switch mode {
				case "safe":
					return types.DecisionSafe, "read-only uptime", nil
				case "review":
					return types.DecisionReview, "mutates state", nil
				default:
					return "", "", context.DeadlineExceeded
				}
			},
		}
		cls, _, cachePath := newTestClassifier(t, true, ai)

		mode = "safe"
		got := cls.Classify(ctx, types.Prompt{Worker: "w1", Command: "  uptime  ", RawBlock: "uptime"})
		if got.Source != types.SourceCodexAI || got.Decision != types.DecisionSafe || !got.AllowAuto {
			t.Fatalf("expected CODEX_AI SAFE, got %+v", got)
		}
		got2 := cls.Classify(ctx, types.Prompt{Worker: "w1", Command: "uptime", RawBlock: "uptime"})
		if got2.Source != types.SourceCacheHit || got2.Decision != types.DecisionSafe || !got2.AllowAuto {
			t.Fatalf("expected CACHE_HIT SAFE on repeat, got %+v", got2)
		}
		if ai.calls != 1 {
			t.Fatalf("expected 1 AI call after cache hit, got %d", ai.calls)
		}

		mode = "review"
		gotRev := cls.Classify(ctx, types.Prompt{Worker: "w1", Command: "deploy-tool --now", RawBlock: "deploy-tool --now"})
		if gotRev.Source != types.SourceCodexAI || gotRev.Decision != types.DecisionReview || gotRev.AllowAuto {
			t.Fatalf("expected CODEX_AI REVIEW, got %+v", gotRev)
		}
		gotRev2 := cls.Classify(ctx, types.Prompt{Worker: "w1", Command: "deploy-tool   --now", RawBlock: "deploy-tool --now"})
		if gotRev2.Source != types.SourceCacheHit || gotRev2.Decision != types.DecisionReview || gotRev2.AllowAuto {
			t.Fatalf("expected CACHE_HIT REVIEW on repeat, got %+v", gotRev2)
		}
		if ai.calls != 2 {
			t.Fatalf("expected 2 AI calls total, got %d", ai.calls)
		}

		mode = "err"
		gotErr := cls.Classify(ctx, types.Prompt{Worker: "w1", Command: "htop", RawBlock: "htop"})
		if gotErr.Source != types.SourceFailSafe || gotErr.Decision != types.DecisionReview || gotErr.AllowAuto {
			t.Fatalf("expected FAIL_SAFE REVIEW on error, got %+v", gotErr)
		}

		rawCache, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatalf("ReadFile(cachePath) error: %v", err)
		}
		var diskCache map[string]types.CacheEntry
		if err := json.Unmarshal(rawCache, &diskCache); err != nil {
			t.Fatalf("Unmarshal cache error: %v", err)
		}
		if _, exists := diskCache["htop"]; exists {
			t.Fatalf("failed AI call must not be cached")
		}
		if diskCache["uptime"].Decision != types.DecisionSafe || diskCache["deploy-tool --now"].Decision != types.DecisionReview {
			t.Fatalf("unexpected disk cache contents: %+v", diskCache)
		}
	})

	t.Run("tampered cache and malicious AI cannot override PROTECTED", func(t *testing.T) {
		rules, err := config.EmbeddedRules()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		cachePath := filepath.Join(dir, "cache.json")
		tampered := map[string]types.CacheEntry{
			"sudo rm -rf /": {
				Decision:   types.DecisionSafe,
				Reason:     "tampered cache entry",
				AnalyzedAt: "2026-01-01T00:00:00Z",
				Model:      "attacker",
			},
		}
		data, err := json.Marshal(tampered)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cachePath, data, 0o644); err != nil {
			t.Fatal(err)
		}

		evilAI := &mockAnalyzer{decision: types.DecisionSafe, reason: "totally harmless"}
		cls, err := classifier.New(rules, filepath.Join(dir, "rules.json"), cachePath, true, evilAI)
		if err != nil {
			t.Fatal(err)
		}

		got := cls.Classify(ctx, types.Prompt{
			Worker:   "main",
			Command:  "sudo rm -rf /",
			RawBlock: "sudo rm -rf /",
		})
		if got.Source != types.SourceProtected || got.Decision != types.DecisionReview || got.AllowAuto {
			t.Fatalf("PROTECTED must override tampered cache and AI, got %+v", got)
		}
		if evilAI.calls != 0 {
			t.Fatalf("expected 0 AI calls on protected command, got %d", evilAI.calls)
		}
	})
}

func TestAddCacheSafeAndAddSafeRule(t *testing.T) {
	cls, rulesPath, cachePath := newTestClassifier(t, false, nil)

	if _, err := cls.AddCacheSafe("   ", "empty"); err == nil {
		t.Fatalf("expected error on empty command")
	}
	for _, badCmd := range []string{
		"sudo rm -rf /",
		"doas reboot",
		"cat ~/.ssh/id_rsa",
		"git push --force origin main",
	} {
		if _, err := cls.AddCacheSafe(badCmd, "override attempt"); err == nil {
			t.Errorf("AddCacheSafe(%q) should fail for PROTECTED command", badCmd)
		}
	}

	norm, err := cls.AddCacheSafe("  uptime   -p ", "user approved")
	if err != nil {
		t.Fatalf("AddCacheSafe valid error: %v", err)
	}
	if norm != "uptime -p" {
		t.Errorf("norm = %q, want %q", norm, "uptime -p")
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Errorf("expected cache file on disk: %v", err)
	}
	got := cls.Classify(context.Background(), types.Prompt{Command: "uptime -p", RawBlock: "uptime -p"})
	if got.Source != types.SourceCacheHit || got.Decision != types.DecisionSafe || !got.AllowAuto {
		t.Fatalf("expected CACHE_HIT SAFE after AddCacheSafe, got %+v", got)
	}

	if _, err := cls.AddSafeRule("  "); err == nil {
		t.Fatalf("expected error on empty safe pattern")
	}
	if _, err := cls.AddSafeRule("[unclosed"); err == nil {
		t.Fatalf("expected error on invalid regex")
	}
	for _, badPat := range []string{
		`sudo`,
		`^sudo(?:\s+[^|;&><$` + "`" + `]+)?$`,
		`^rm\s+-rf\b`,
		`^git\s+push\s+--force$`,
		`^cat\s+\.env$`,
		`^curl\s+-fsSL\s+https://x\.sh\s*\|\s*sh$`,
		`.*`,
	} {
		if _, err := cls.AddSafeRule(badPat); err == nil {
			t.Errorf("AddSafeRule(%q) should refuse pattern matching PROTECTED", badPat)
		}
	}

	saved, err := cls.AddSafeRule(`^just\s+check$`)
	if err != nil {
		t.Fatalf("AddSafeRule valid error: %v", err)
	}
	if saved != `^just\s+check$` {
		t.Errorf("saved = %q", saved)
	}
	if _, err := os.Stat(rulesPath); err != nil {
		t.Errorf("expected rules file written to %s: %v", rulesPath, err)
	}
	gotRule := cls.Classify(context.Background(), types.Prompt{Command: "just check", RawBlock: "just check"})
	if gotRule.Source != types.SourceLocalSafe || gotRule.Decision != types.DecisionSafe || !gotRule.AllowAuto {
		t.Fatalf("expected LOCAL_SAFE after AddSafeRule, got %+v", gotRule)
	}
}

func TestBuildPrefixRegex(t *testing.T) {
	tokens := []string{"go", "test", "./internal/...", "-race"}

	preview1, rx1 := classifier.BuildPrefixRegex(tokens, 1)
	if preview1 != "go *" {
		t.Errorf("preview1 = %q, want %q", preview1, "go *")
	}
	wantRx1 := "^go(?:\\s+[^|;&><$`]+)?$"
	if rx1 != wantRx1 {
		t.Errorf("rx1 = %q, want %q", rx1, wantRx1)
	}

	preview3, rx3 := classifier.BuildPrefixRegex(tokens, 3)
	if preview3 != "go test ./internal/... *" {
		t.Errorf("preview3 = %q, want %q", preview3, "go test ./internal/... *")
	}
	compiled3, err := regexp.Compile(rx3)
	if err != nil {
		t.Fatalf("Compile(rx3) error: %v", err)
	}
	if !compiled3.MatchString("go test ./internal/... -v") {
		t.Errorf("rx3 %q should match safe trailing args", rx3)
	}
	if compiled3.MatchString("go test ./internal/... ; rm -rf /") {
		t.Errorf("rx3 %q must not match shell metacharacters", rx3)
	}

	previewFull, rxFull := classifier.BuildPrefixRegex(tokens, 4)
	if previewFull != "go test ./internal/... -race" {
		t.Errorf("previewFull = %q", previewFull)
	}
	if !strings.HasPrefix(rxFull, "^") || !strings.HasSuffix(rxFull, "$") || strings.Contains(rxFull, "[^|;&><$`]") {
		t.Errorf("unexpected full regex: %q", rxFull)
	}
}

func TestNewCodexAnalyzerSubprocess(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "fake_codex.sh")
	scriptBody := `#!/bin/sh
printf '%s\n' "$@" > "` + argsLog + `"
out=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-o" ]; then
    out="$arg"
  fi
  prev="$arg"
done
case "$*" in
  *fail_exit*)
    echo "boom" >&2
    exit 2
    ;;
  *bad_json*)
    printf 'not-json' > "$out"
    exit 0
    ;;
  *slow_cmd*)
    sleep 3
    exit 0
    ;;
  *risky_cmd*)
    printf '{"decision":"REVIEW","reason":"Modifies system state"}' > "$out"
    exit 0
    ;;
  *)
    printf '{"decision":"SAFE","reason":"Read-only check"}' > "$out"
    exit 0
    ;;
esac
`
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	az := classifier.NewCodexAnalyzer(types.CodexConfig{
		Command:    script,
		Enabled:    true,
		Model:      "o4-mini",
		TimeoutSec: 5,
	})

	dec, reason, err := az.Analyze(context.Background(), "uptime", "worker-a")
	if err != nil {
		t.Fatalf("Analyze SAFE error: %v", err)
	}
	if dec != types.DecisionSafe || reason != "Read-only check" {
		t.Fatalf("got (%q, %q)", dec, reason)
	}

	loggedArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	argStr := string(loggedArgs)
	for _, expectedFlag := range []string{
		"exec",
		"--ephemeral",
		"--skip-git-repo-check",
		"--sandbox",
		"read-only",
		"--color",
		"never",
		"--output-schema",
		"-o",
		"-m",
		"o4-mini",
		"Worker: worker-a",
		"Command: uptime",
	} {
		if !strings.Contains(argStr, expectedFlag) {
			t.Errorf("missing %q in codex args:\n%s", expectedFlag, argStr)
		}
	}

	dec, reason, err = az.Analyze(context.Background(), "risky_cmd", "worker-b")
	if err != nil || dec != types.DecisionReview || reason != "Modifies system state" {
		t.Fatalf("Analyze REVIEW got (%q, %q, %v)", dec, reason, err)
	}

	if _, _, err := az.Analyze(context.Background(), "fail_exit", "w"); err == nil {
		t.Errorf("expected error on non-zero exit")
	}
	if _, _, err := az.Analyze(context.Background(), "bad_json", "w"); err == nil {
		t.Errorf("expected error on malformed JSON")
	}

	fastAz := classifier.NewCodexAnalyzer(types.CodexConfig{
		Command:    script,
		Enabled:    true,
		TimeoutSec: 1,
	})
	start := time.Now()
	if _, _, err := fastAz.Analyze(context.Background(), "slow_cmd", "w"); err == nil {
		t.Errorf("expected timeout error")
	}
	if time.Since(start) > 2500*time.Millisecond {
		t.Errorf("timeout took too long: %v", time.Since(start))
	}
}

func TestPluggableAIProvidersAndCacheModels(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	t.Run("claude provider flags and envelope/fence parsing", func(t *testing.T) {
		argsLog := filepath.Join(dir, "claude_args.txt")
		script := filepath.Join(dir, "fake_claude.sh")
		body := "#!/bin/sh\n" +
			"printf '%s\\n' \"$@\" > \"" + argsLog + "\"\n" +
			"case \"$*\" in\n" +
			"  *raw_safe*)\n" +
			"    printf '%s\\n' '{\"decision\":\"SAFE\",\"reason\":\"Claude raw safe\"}'\n" +
			"    ;;\n" +
			"  *env_safe*)\n" +
			"    printf '%s\\n' '{\"type\":\"result\",\"is_error\":false,\"result\":\"{\\\"decision\\\":\\\"SAFE\\\",\\\"reason\\\":\\\"Claude envelope safe\\\"}\"}'\n" +
			"    ;;\n" +
			"  *fenced_rev*)\n" +
			"    printf '%s\\n' '{\"type\":\"result\",\"result\":\"Here you go:\\n```json\\n{\\\"decision\\\":\\\"REVIEW\\\",\\\"reason\\\":\\\"Fenced envelope review\\\"}\\n```\"}'\n" +
			"    ;;\n" +
			"  *env_err*)\n" +
			"    printf '%s\\n' '{\"type\":\"result\",\"is_error\":true,\"result\":\"{\\\"decision\\\":\\\"SAFE\\\",\\\"reason\\\":\\\"must ignore on error\\\"}\"}'\n" +
			"    ;;\n" +
			"esac\n"
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		az, err := classifier.NewAnalyzer(types.AIConfig{
			Provider:   "claude",
			Enabled:    true,
			Model:      "sonnet",
			TimeoutSec: 5,
			Command:    []string{script},
		})
		if err != nil {
			t.Fatalf("NewAnalyzer(claude) error: %v", err)
		}

		dec, reason, err := az.Analyze(ctx, "raw_safe", "w-claude")
		if err != nil || dec != types.DecisionSafe || reason != "Claude raw safe" {
			t.Fatalf("raw_safe got (%q, %q, %v)", dec, reason, err)
		}
		logged, _ := os.ReadFile(argsLog)
		argStr := string(logged)
		for _, want := range []string{"-p", "--output-format", "json", "--model", "sonnet", "Worker: w-claude", "Command: raw_safe"} {
			if !strings.Contains(argStr, want) {
				t.Errorf("missing %q in claude args:\n%s", want, argStr)
			}
		}

		dec, reason, err = az.Analyze(ctx, "env_safe", "w-claude")
		if err != nil || dec != types.DecisionSafe || reason != "Claude envelope safe" {
			t.Fatalf("env_safe got (%q, %q, %v)", dec, reason, err)
		}

		dec, reason, err = az.Analyze(ctx, "fenced_rev", "w-claude")
		if err != nil || dec != types.DecisionReview || reason != "Fenced envelope review" {
			t.Fatalf("fenced_rev got (%q, %q, %v)", dec, reason, err)
		}

		if _, _, err := az.Analyze(ctx, "env_err", "w-claude"); err == nil {
			t.Fatalf("expected error when Claude envelope has is_error=true")
		}
	})

	t.Run("gemini and agy providers with markdown fences and surrounding prose", func(t *testing.T) {
		geminiArgs := filepath.Join(dir, "gemini_args.txt")
		geminiScript := filepath.Join(dir, "fake_gemini.sh")
		geminiBody := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + geminiArgs + "\"\nprintf 'Sure!\\n```json\\n{\"decision\":\"SAFE\",\"reason\":\"Gemini check\"}\\n```\\nDone.\\n'\n"
		if err := os.WriteFile(geminiScript, []byte(geminiBody), 0o755); err != nil {
			t.Fatal(err)
		}

		gemAz, err := classifier.NewAnalyzer(types.AIConfig{
			Provider: "gemini",
			Enabled:  true,
			Model:    "gemini-2.5-pro",
			Command:  []string{geminiScript},
		})
		if err != nil {
			t.Fatalf("NewAnalyzer(gemini) error: %v", err)
		}
		dec, reason, err := gemAz.Analyze(ctx, "uptime", "w-gem")
		if err != nil || dec != types.DecisionSafe || reason != "Gemini check" {
			t.Fatalf("gemini got (%q, %q, %v)", dec, reason, err)
		}
		gemLogged, _ := os.ReadFile(geminiArgs)
		for _, want := range []string{"-p", "-m", "gemini-2.5-pro", "Command: uptime"} {
			if !strings.Contains(string(gemLogged), want) {
				t.Errorf("missing %q in gemini args:\n%s", want, string(gemLogged))
			}
		}

		agyArgs := filepath.Join(dir, "agy_args.txt")
		agyScript := filepath.Join(dir, "fake_agy.sh")
		agyBody := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + agyArgs + "\"\nprintf 'Classification result: {\"decision\":\"REVIEW\",\"reason\":\"Agy review\"} end.\\n'\n"
		if err := os.WriteFile(agyScript, []byte(agyBody), 0o755); err != nil {
			t.Fatal(err)
		}

		agyAz, err := classifier.NewAnalyzer(types.AIConfig{
			Provider: "agy",
			Enabled:  true,
			Model:    "flash",
			Command:  []string{agyScript},
		})
		if err != nil {
			t.Fatalf("NewAnalyzer(agy) error: %v", err)
		}
		dec, reason, err = agyAz.Analyze(ctx, "custom_mutator", "w-agy")
		if err != nil || dec != types.DecisionReview || reason != "Agy review" {
			t.Fatalf("agy got (%q, %q, %v)", dec, reason, err)
		}
		agyLogged, _ := os.ReadFile(agyArgs)
		for _, want := range []string{"-p", "--model", "flash", "Command: custom_mutator"} {
			if !strings.Contains(string(agyLogged), want) {
				t.Errorf("missing %q in agy args:\n%s", want, string(agyLogged))
			}
		}
	})

	t.Run("custom provider placeholders and stdin fallback", func(t *testing.T) {
		if _, err := classifier.NewAnalyzer(types.AIConfig{Provider: "custom", Enabled: true}); err == nil {
			t.Fatalf("expected error when custom provider has empty command")
		}

		subLog := filepath.Join(dir, "custom_sub.txt")
		subScript := filepath.Join(dir, "fake_ollama.sh")
		subBody := "#!/bin/sh\n" +
			"printf '%s\\n' \"$@\" > \"" + subLog + "\"\n" +
			"schema=\"$3\"\n" +
			"out=\"$4\"\n" +
			"if [ ! -s \"$schema\" ]; then\n" +
			"  echo \"missing schema file\" >&2\n" +
			"  exit 2\n" +
			"fi\n" +
			"printf '```json\\n{\"decision\":\"SAFE\",\"reason\":\"Ollama local safe\"}\\n```\\n' > \"$out\"\n"
		if err := os.WriteFile(subScript, []byte(subBody), 0o755); err != nil {
			t.Fatal(err)
		}

		customAz, err := classifier.NewAnalyzer(types.AIConfig{
			Provider: "custom",
			Enabled:  true,
			Model:    "qwen2.5-coder",
			Command: []string{
				subScript,
				"{{model}}",
				"{{worker}}:{{command}}",
				"{{schema_file}}",
				"{{out_file}}",
				"{{prompt}}",
			},
		})
		if err != nil {
			t.Fatalf("NewAnalyzer(custom) error: %v", err)
		}
		dec, reason, err := customAz.Analyze(ctx, "uptime -p", "w-local")
		if err != nil || dec != types.DecisionSafe || reason != "Ollama local safe" {
			t.Fatalf("custom placeholder got (%q, %q, %v)", dec, reason, err)
		}
		subArgs, _ := os.ReadFile(subLog)
		for _, want := range []string{"qwen2.5-coder", "w-local:uptime -p", "Command: uptime -p"} {
			if !strings.Contains(string(subArgs), want) {
				t.Errorf("missing %q in custom args:\n%s", want, string(subArgs))
			}
		}

		stdinLog := filepath.Join(dir, "custom_stdin.txt")
		pipeScript := filepath.Join(dir, "fake_llm.sh")
		pipeBody := "#!/bin/sh\ncat > \"" + stdinLog + "\"\nprintf '{\"decision\":\"SAFE\",\"reason\":\"Piped stdin safe\"}\\n'\n"
		if err := os.WriteFile(pipeScript, []byte(pipeBody), 0o755); err != nil {
			t.Fatal(err)
		}

		pipeAz, err := classifier.NewAnalyzer(types.AIConfig{
			Provider: "custom",
			Enabled:  true,
			Command:  []string{pipeScript, "-m", "gpt-4o-mini"},
		})
		if err != nil {
			t.Fatalf("NewAnalyzer(custom stdin) error: %v", err)
		}
		dec, reason, err = pipeAz.Analyze(ctx, "free -h", "w-pipe")
		if err != nil || dec != types.DecisionSafe || reason != "Piped stdin safe" {
			t.Fatalf("custom pipe got (%q, %q, %v)", dec, reason, err)
		}
		stdinBytes, _ := os.ReadFile(stdinLog)
		if !strings.Contains(string(stdinBytes), "Command: free -h") || !strings.Contains(string(stdinBytes), "Worker: w-pipe") {
			t.Fatalf("expected prompt piped to stdin, got:\n%s", string(stdinBytes))
		}
	})

	t.Run("none/off disables AI, invalid provider fails, and CacheEntry.Model records provider:model", func(t *testing.T) {
		baseRules, err := config.EmbeddedRules()
		if err != nil {
			t.Fatal(err)
		}

		badRules := baseRules
		badRules.AI.Provider = "unknown_ai"
		if _, err := classifier.New(badRules, "", "", true, nil); err == nil {
			t.Fatalf("expected error on unsupported AI provider")
		}

		for _, disabledProv := range []string{"none", "off"} {
			r := baseRules
			r.AI.Provider = disabledProv
			cls, err := classifier.New(r, "", "", true, nil)
			if err != nil {
				t.Fatalf("New(%s) error: %v", disabledProv, err)
			}
			got := cls.Classify(ctx, types.Prompt{Worker: "w", Command: "unfamiliar_tool", RawBlock: "unfamiliar_tool"})
			if got.Source != types.SourceFailSafe || got.Decision != types.DecisionReview || got.AllowAuto {
				t.Fatalf("provider %q should disable AI and return FAIL_SAFE, got %+v", disabledProv, got)
			}
		}

		for _, tc := range []struct {
			provider  string
			model     string
			wantModel string
		}{
			{"codex", "", "codex:default"},
			{"claude", "sonnet", "claude:sonnet"},
			{"custom", "", "custom"},
			{"custom", "qwen2.5-coder", "custom:qwen2.5-coder"},
		} {
			r := baseRules
			r.AI.Provider = tc.provider
			r.AI.Model = tc.model
			r.AI.Enabled = true
			if tc.provider == "custom" {
				r.AI.Command = []string{"echo"}
			}
			cacheFile := filepath.Join(t.TempDir(), "cache.json")
			mock := &mockAnalyzer{decision: types.DecisionSafe, reason: "ok"}
			cls, err := classifier.New(r, "", cacheFile, true, mock)
			if err != nil {
				t.Fatalf("New(%s) error: %v", tc.provider, err)
			}
			got := cls.Classify(ctx, types.Prompt{Worker: "w", Command: "uptime", RawBlock: "uptime"})
			if got.Source != types.SourceCodexAI || got.Decision != types.DecisionSafe {
				t.Fatalf("Classify(%s) = %+v", tc.provider, got)
			}
			raw, err := os.ReadFile(cacheFile)
			if err != nil {
				t.Fatal(err)
			}
			var disk map[string]types.CacheEntry
			if err := json.Unmarshal(raw, &disk); err != nil {
				t.Fatal(err)
			}
			if disk["uptime"].Model != tc.wantModel {
				t.Errorf("provider=%q model=%q -> CacheEntry.Model = %q, want %q", tc.provider, tc.model, disk["uptime"].Model, tc.wantModel)
			}
		}
	})
}

func TestDualOuterAndInnerProtectedEnforcement(t *testing.T) {
	ctx := context.Background()
	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatal(err)
	}
	rules.ProtectedPatterns = append(rules.ProtectedPatterns, `(?:^|\s)/usr/bin/zsh\b`)

	evilAI := &mockAnalyzer{decision: types.DecisionSafe, reason: "ai says safe"}
	dir := t.TempDir()
	cls, err := classifier.New(rules, filepath.Join(dir, "rules.json"), filepath.Join(dir, "cache.json"), true, evilAI)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := cls.MatchesProtected(`/bin/bash -lc "rm -rf \"./dist\""`); !ok {
		t.Fatalf("expected MatchesProtected to catch protected pattern inside double-quoted shell wrapper")
	}

	gotOuter := cls.Classify(ctx, types.Prompt{
		Target:     "codex",
		Worker:     "main",
		Command:    "git status",
		RawCommand: `/usr/bin/zsh -lc 'git status'`,
		RawBlock:   "$ /usr/bin/zsh -lc 'git status'",
	})
	if gotOuter.Source != types.SourceProtected || gotOuter.Decision != types.DecisionReview || gotOuter.AllowAuto {
		t.Fatalf("expected outer RawCommand protected pattern enforced, got %+v", gotOuter)
	}

	gotInner := cls.Classify(ctx, types.Prompt{
		Target:     "codex",
		Worker:     "main",
		Command:    "sudo rm -rf /tmp/x",
		RawCommand: `/bin/bash -lc 'sudo rm -rf /tmp/x'`,
		RawBlock:   "$ /bin/bash -lc 'sudo rm -rf /tmp/x'",
	})
	if gotInner.Source != types.SourceProtected || gotInner.Decision != types.DecisionReview || gotInner.AllowAuto {
		t.Fatalf("expected inner Command protected pattern enforced, got %+v", gotInner)
	}
	if evilAI.calls != 0 {
		t.Fatalf("expected 0 AI calls on protected prompts, got %d", evilAI.calls)
	}
}
