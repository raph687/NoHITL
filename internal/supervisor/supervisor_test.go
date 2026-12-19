package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/tui"
	"github.com/raph687/NoHITL/internal/types"
)

type sentKeysCall struct {
	target string
	keys   []string
}

type fakeTmux struct {
	mu        sync.Mutex
	sessions  []string
	panes     []types.Pane
	captures  map[string]string
	onCapture func(target string, callNum int) string
	callCount map[string]int
	sent      []sentKeysCall
}

func newFakeTmux() *fakeTmux {
	return &fakeTmux{
		captures:  make(map[string]string),
		callCount: make(map[string]int),
	}
}

func (f *fakeTmux) setSinglePane(sessionKey, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.panes = []types.Pane{{
		Target:     "agy:0.0",
		ID:         "%0",
		Title:      "agy",
		WindowName: "main",
		SessionKey: sessionKey,
	}}
	f.captures["agy:0.0"] = content
}

func (f *fakeTmux) ListSessions() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.sessions))
	copy(out, f.sessions)
	return out, nil
}

func (f *fakeTmux) ListPanes(session string) ([]types.Pane, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]types.Pane, len(f.panes))
	copy(out, f.panes)
	return out, nil
}

func (f *fakeTmux) CapturePane(target string, lines int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.callCount[target]++
	if f.onCapture != nil {
		return f.onCapture(target, f.callCount[target]), nil
	}
	return f.captures[target], nil
}

func (f *fakeTmux) SendKeys(target string, keys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]string, len(keys))
	copy(cp, keys)
	f.sent = append(f.sent, sentKeysCall{target: target, keys: cp})
	return nil
}

func (f *fakeTmux) sentCalls() []sentKeysCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sentKeysCall, len(f.sent))
	copy(out, f.sent)
	return out
}

type fakeAnalyzer struct {
	mu       sync.Mutex
	calls    int
	decision types.Decision
	reason   string
	err      error
}

func (a *fakeAnalyzer) Analyze(ctx context.Context, command, worker string) (types.Decision, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	return a.decision, a.reason, a.err
}

func standardPromptScreen(command, extraHeader string) string {
	var b strings.Builder
	b.WriteString("Command\n────────────────────────────────────────\n")
	if extraHeader != "" {
		b.WriteString(extraHeader + "\n")
	}
	b.WriteString("Requesting permission for:\n")
	b.WriteString("  " + command + "\n\n")
	b.WriteString("Run this command?\n")
	b.WriteString("> 1. Yes, run command\n")
	b.WriteString("  2. No, cancel\n")
	b.WriteString("esc to cancel\n")
	return b.String()
}

func swarmPromptScreen(worker, toolCall string) string {
	return fmt.Sprintf(
		" ┃ worker needs approval for Bash\n"+
			" ┃ ────────────────────────────────────────\n"+
			" ┃ ● %s\n"+
			" ┃ ctrl+k approve · alt+j manage\n"+
			"────────────────────────────────────────\n"+
			"  ● Agent(worker: Swarm Worker (%s))  Blocked · Bash · 12s\n",
		toolCall, worker,
	)
}

func newTestSupervisor(t *testing.T, tm *fakeTmux, ai *fakeAnalyzer, nowFn func() time.Time, dryRun, fullAuto bool) (*Supervisor, *bytes.Buffer, string, string) {
	t.Helper()
	dir := t.TempDir()
	rulesPath := filepath.Join(dir, "rules.json")
	cachePath := filepath.Join(dir, "cache.json")
	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules: %v", err)
	}
	rules.Tmux.BeepOnHumanReview = false
	rules.Tmux.PollIntervalSec = 0.02

	var out bytes.Buffer
	sup, err := New(Options{
		Rules:           &rules,
		SavePath:        rulesPath,
		CachePath:       cachePath,
		SessionOverride: "agy",
		DryRun:          dryRun,
		FullAuto:        fullAuto,
		Tmux:            tm,
		Analyzer:        ai,
		Out:             &out,
		Now:             nowFn,
	})
	if err != nil {
		t.Fatalf("New supervisor: %v", err)
	}
	return sup, &out, rulesPath, cachePath
}

func TestStandardEnterVsSwarmCtrlKApproval(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sup, _, _, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	tm.setSinglePane("$1:100", standardPromptScreen("git status", ""))
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce standard: %v", err)
	}

	sent := tm.sentCalls()
	if len(sent) != 1 || len(sent[0].keys) != 1 || sent[0].keys[0] != "Enter" {
		t.Fatalf("expected standard Enter approval, got %+v", sent)
	}

	tm.setSinglePane("$1:100", swarmPromptScreen("parser", `Bash(git grep -n "TODO" internal/)`))
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce swarm: %v", err)
	}

	sent = tm.sentCalls()
	if len(sent) != 2 || len(sent[1].keys) != 1 || sent[1].keys[0] != "C-k" {
		t.Fatalf("expected swarm C-k approval, got %+v", sent)
	}
	if ai.calls != 0 {
		t.Fatalf("expected 0 AI calls for local safe commands, got %d", ai.calls)
	}
	if sup.Stats().Approved != 2 {
		t.Fatalf("expected Approved=2, got %+v", sup.Stats())
	}
}

func TestRecheckBeforeSendSkipsChangedOrGonePromptWithoutWedging(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sup, _, _, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	safePrompt := standardPromptScreen("git status", "")
	tm.setSinglePane("$1:100", safePrompt)

	// Simulate prompt disappearing right before SendKeys on the recheck capture (call #2).
	tm.onCapture = func(target string, callNum int) string {
		if callNum == 1 {
			return safePrompt
		}
		return "$ echo user typing\n"
	}
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce disappeared: %v", err)
	}
	if len(tm.sentCalls()) != 0 {
		t.Fatalf("expected 0 SendKeys when prompt disappeared mid-flight, got %+v", tm.sentCalls())
	}

	// Verify state is NOT wedged: if the exact same safePrompt appears on next poll, it must approve!
	tm.onCapture = nil
	tm.setSinglePane("$1:100", safePrompt)
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce after unwedged: %v", err)
	}
	if len(tm.sentCalls()) != 1 {
		t.Fatalf("expected prompt not to be wedged after skipped send, got %+v", tm.sentCalls())
	}

	// Now simulate fingerprint changing mid-flight from safe command to protected command!
	safePrompt2 := standardPromptScreen("pwd", "")
	dangerPrompt := standardPromptScreen("sudo rm -rf /tmp/critical", "")
	tm.callCount["agy:0.0"] = 0
	tm.onCapture = func(target string, callNum int) string {
		if callNum == 1 {
			return safePrompt2
		}
		return dangerPrompt
	}
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce shifted to danger: %v", err)
	}
	if len(tm.sentCalls()) != 1 {
		t.Fatalf("expected SendKeys NOT called when fingerprint shifted, got %+v", tm.sentCalls())
	}
}

func TestDeduplicationAndWedgedRetryAfterFourSeconds(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "harmless"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sup, _, _, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	tm.setSinglePane("$1:100", standardPromptScreen("uptime", ""))
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("initial PollOnce: %v", err)
	}
	if len(tm.sentCalls()) != 1 || ai.calls != 1 {
		t.Fatalf("expected 1 send and 1 AI call, got sent=%d ai=%d", len(tm.sentCalls()), ai.calls)
	}

	// Unchanged screen at +1s and +3.9s must be deduplicated.
	now = now.Add(1 * time.Second)
	_ = sup.PollOnce(context.Background())
	now = now.Add(2900 * time.Millisecond)
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 1 || ai.calls != 1 {
		t.Fatalf("expected deduplication before 4s, got sent=%d ai=%d", len(tm.sentCalls()), ai.calls)
	}

	// Still wedged at >= 4.0s -> retry approval (hitting cache, 0 extra AI calls).
	now = now.Add(200 * time.Millisecond)
	if err := sup.PollOnce(context.Background()); err != nil {
		t.Fatalf("retry PollOnce: %v", err)
	}
	if len(tm.sentCalls()) != 2 {
		t.Fatalf("expected wedged prompt retry at >=4s, got %d sends", len(tm.sentCalls()))
	}
	if ai.calls != 1 {
		t.Fatalf("expected retry to hit cache with 0 extra AI calls, got %d", ai.calls)
	}
}

func TestSessionRecreationResetsState(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sup, out, _, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	screen := standardPromptScreen("git status", "")
	tm.setSinglePane("$1:100", screen)
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 1 {
		t.Fatalf("expected first session approval")
	}

	// Recreate tmux session with a new SessionKey within <4s and identical screen content.
	now = now.Add(500 * time.Millisecond)
	tm.setSinglePane("$2:200", screen)
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 2 {
		t.Fatalf("expected recreated session to reset state and approve immediately, got %d", len(tm.sentCalls()))
	}
	if strings.Count(out.String(), "[CONNECTED") < 2 {
		t.Fatalf("expected CONNECTED log on session recreation, got %q", out.String())
	}
}

func TestApproveAndCacheLastReview(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionReview, reason: "needs human check"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sup, out, _, cachePath := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	// 1. LOCAL_REVIEW command -> [a] caches and sends Enter.
	reviewScreen := standardPromptScreen("git push origin feature-branch", "")
	tm.setSinglePane("$1:100", reviewScreen)
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 0 {
		t.Fatalf("LOCAL_REVIEW must not auto-approve")
	}
	sup.ApproveAndCacheLastReview()
	if len(tm.sentCalls()) != 1 || tm.sentCalls()[0].keys[0] != "Enter" {
		t.Fatalf("expected [a] to send Enter for LOCAL_REVIEW, got %+v", tm.sentCalls())
	}
	cacheBytes, err := os.ReadFile(cachePath)
	if err != nil || !strings.Contains(string(cacheBytes), "git push origin feature-branch") {
		t.Fatalf("expected command cached in cache.json, got err=%v data=%q", err, string(cacheBytes))
	}

	// 2. CODEX_AI REVIEW when screen already changed before [a] -> caches in cache.json, sends 0 keys.
	aiReviewScreen := standardPromptScreen("custom-deploy --staging", "")
	tm.setSinglePane("$1:100", aiReviewScreen)
	_ = sup.PollOnce(context.Background())
	tm.setSinglePane("$1:100", "$ user already cancelled\n")
	sup.ApproveAndCacheLastReview()
	if len(tm.sentCalls()) != 1 {
		t.Fatalf("expected 0 new SendKeys when screen already changed, got %+v", tm.sentCalls())
	}
	cacheBytes, _ = os.ReadFile(cachePath)
	if !strings.Contains(string(cacheBytes), "custom-deploy --staging") {
		t.Fatalf("expected disappeared CODEX_AI prompt still cached as SAFE, got %q", string(cacheBytes))
	}
	if !strings.Contains(out.String(), "prompt already changed on screen") {
		t.Fatalf("expected screen-changed message, got %q", out.String())
	}

	// 3. Refuses PROTECTED and FAIL_SAFE ambiguous prompts!
	for _, tc := range []struct {
		name   string
		screen string
	}{
		{"protected", standardPromptScreen("sudo rm -rf /var/tmp/x", "")},
		{"ambiguous", standardPromptScreen("ls -la /very/long/truncated/path...", "")},
	} {
		tm.setSinglePane("$1:100", tc.screen)
		_ = sup.PollOnce(context.Background())
		before := len(tm.sentCalls())
		sup.ApproveAndCacheLastReview()
		if len(tm.sentCalls()) != before {
			t.Fatalf("%s: expected [a] to refuse approval, but keys were sent", tc.name)
		}
	}
}

func TestDryRunFullAutoPauseResumeAndRegexBuilder(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Dry-run logs action and sends 0 keys.
	drySup, dryOut, _, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, true, false)
	tm.setSinglePane("$1:100", standardPromptScreen("git status", ""))
	_ = drySup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 0 || !strings.Contains(dryOut.String(), "DRY-RUN: would approve") {
		t.Fatalf("dry-run failed: sent=%v out=%q", tm.sentCalls(), dryOut.String())
	}

	// Normal supervisor: test [p] pause, [r] resume, [y] full-auto toggle, and [g] regex builder.
	sup, out, rulesPath, _ := newTestSupervisor(t, tm, ai, func() time.Time { return now }, false, false)

	// Block on a PROTECTED prompt first, then toggle [y] full-auto: next PollOnce approves with 0 AI calls and logs protected warning!
	tm.setSinglePane("$1:100", standardPromptScreen("sudo systemctl restart nginx", ""))
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 0 {
		t.Fatalf("expected protected blocked before full-auto")
	}

	sup.HandleKey("y", nil)
	if !sup.FullAuto() {
		t.Fatalf("expected FullAuto enabled after [y]")
	}
	_ = sup.PollOnce(context.Background())
	if len(tm.sentCalls()) != 1 || ai.calls != 0 {
		t.Fatalf("expected full-auto to approve with 0 AI calls, sent=%d ai=%d", len(tm.sentCalls()), ai.calls)
	}
	if !strings.Contains(out.String(), "warning: matched protected rule") {
		t.Fatalf("expected protected rule warning in full-auto log, got %q", out.String())
	}

	// Toggle [y] back to safe mode.
	sup.HandleKey("y", nil)
	if sup.FullAuto() {
		t.Fatalf("expected FullAuto disabled after second [y]")
	}

	// Pause [p] and Resume [r].
	sup.HandleKey("p", nil)
	if !sup.Paused() {
		t.Fatalf("expected Paused=true after [p]")
	}
	sup.HandleKey("r", nil)
	if sup.Paused() {
		t.Fatalf("expected Paused=false after [r]")
	}

	// Interactive [g] regex builder on a LOCAL_REVIEW command.
	tm.setSinglePane("$1:100", standardPromptScreen("mv draft.txt final.txt", ""))
	_ = sup.PollOnce(context.Background())
	sliderKeys := tui.NewReaderKeySource(strings.NewReader("\x1b[C\r"))
	sup.HandleKey("g", sliderKeys)
	savedBytes, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("read saved rules: %v", err)
	}
	var savedRules types.Rules
	if err := json.Unmarshal(savedBytes, &savedRules); err != nil {
		t.Fatalf("unmarshal saved rules: %v", err)
	}
	wantPattern := "^mv\\s+draft\\.txt(?:\\s+[^|;&><$`]+)?$"
	if !slices.Contains(savedRules.SafePatterns, wantPattern) {
		t.Fatalf("expected %q in safe_patterns, got %v", wantPattern, savedRules.SafePatterns)
	}

	// DumpPanes returns 0 when panes exist and 1 when empty.
	if rc := sup.DumpPanes(); rc != 0 {
		t.Fatalf("expected DumpPanes=0 with active pane, got %d", rc)
	}
	tm.panes = nil
	if rc := sup.DumpPanes(); rc != 1 {
		t.Fatalf("expected DumpPanes=1 with no panes, got %d", rc)
	}
}

func TestRunLoopQuitKeyAndContextCancel(t *testing.T) {
	tm := newFakeTmux()
	tm.setSinglePane("$1:100", standardPromptScreen("git status", ""))
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	dir := t.TempDir()
	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules: %v", err)
	}
	rules.Tmux.BeepOnHumanReview = false
	rules.Tmux.PollIntervalSec = 0.02

	var out bytes.Buffer
	sup, err := New(Options{
		Rules:           &rules,
		SavePath:        filepath.Join(dir, "rules.json"),
		CachePath:       filepath.Join(dir, "cache.json"),
		SessionOverride: "agy",
		Tmux:            tm,
		Analyzer:        ai,
		Keys:            tui.NewReaderKeySource(strings.NewReader("psr" + "q")),
		Out:             &out,
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if rc := sup.Run(ctx); rc != 0 {
		t.Fatalf("expected Run exit 0, got %d", rc)
	}
	if len(tm.sentCalls()) != 1 {
		t.Fatalf("expected 1 approval before quit, got %d", len(tm.sentCalls()))
	}
	if !strings.Contains(out.String(), "(then run your coding CLI: agy, claude, codex, ...)") {
		t.Fatalf("expected CLI-agnostic TIP log, got %q", out.String())
	}
	if !strings.Contains(out.String(), "[SHUTDOWN") {
		t.Fatalf("expected SHUTDOWN log, got %q", out.String())
	}
}

func TestSignalHandlingPauseResumeResizeAndStop(t *testing.T) {
	tm := newFakeTmux()
	ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "ok"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	dir := t.TempDir()
	rules, err := config.EmbeddedRules()
	if err != nil {
		t.Fatalf("EmbeddedRules: %v", err)
	}
	rules.Tmux.BeepOnHumanReview = false

	var panelBuf bytes.Buffer
	panel := tui.NewPanel(&panelBuf, true, func() (int, int) { return 80, 24 })
	panel.Setup()

	var out bytes.Buffer
	sup, err := New(Options{
		Rules:     &rules,
		SavePath:  filepath.Join(dir, "rules.json"),
		CachePath: filepath.Join(dir, "cache.json"),
		Tmux:      tm,
		Analyzer:  ai,
		Panel:     panel,
		Out:       &out,
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	canceled := false
	cancel := func() { canceled = true }

	sup.applySignal(syscall.SIGUSR1, cancel)
	if !sup.Paused() {
		t.Fatalf("expected paused after SIGUSR1")
	}
	sup.applySignal(syscall.SIGUSR2, cancel)
	if sup.Paused() {
		t.Fatalf("expected resumed after SIGUSR2")
	}
	panelBuf.Reset()
	sup.applySignal(syscall.SIGWINCH, cancel)
	if !strings.Contains(panelBuf.String(), "\033[5;24r") {
		t.Fatalf("expected panel resize on SIGWINCH, got %q", panelBuf.String())
	}
	sup.applySignal(syscall.SIGTERM, cancel)
	if !canceled {
		t.Fatalf("expected cancel called on SIGTERM")
	}
}

func TestAIProviderAndModelOverrides(t *testing.T) {
	tm := newFakeTmux()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	t.Run("AIProvider none disables AI analyzer", func(t *testing.T) {
		dir := t.TempDir()
		ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "should not be called"}
		var out bytes.Buffer
		sup, err := New(Options{
			CachePath:       filepath.Join(dir, "cache.json"),
			SessionOverride: "agy",
			AIProvider:      "none",
			Tmux:            tm,
			Analyzer:        ai,
			Out:             &out,
			Now:             func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("New(AIProvider=none): %v", err)
		}
		tm.setSinglePane("$1:100", standardPromptScreen("uptime", ""))
		if err := sup.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if ai.calls != 0 || len(tm.sentCalls()) != 0 {
			t.Fatalf("expected 0 AI calls and 0 approvals with AIProvider=none, got ai=%d sent=%d", ai.calls, len(tm.sentCalls()))
		}
	})

	t.Run("AIProvider and AIModel recorded in cache and invalid provider rejected", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := New(Options{
			CachePath:  filepath.Join(dir, "cache.json"),
			AIProvider: "bogus",
			Tmux:       tm,
			Out:        &bytes.Buffer{},
		}); err == nil {
			t.Fatalf("expected error on invalid AIProvider")
		}

		cachePath := filepath.Join(dir, "claude_cache.json")
		ai := &fakeAnalyzer{decision: types.DecisionSafe, reason: "claude ok"}
		sup, err := New(Options{
			CachePath:       cachePath,
			SessionOverride: "agy",
			AIProvider:      "claude",
			AIModel:         "sonnet",
			Tmux:            tm,
			Analyzer:        ai,
			Out:             &bytes.Buffer{},
			Now:             func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("New(claude): %v", err)
		}
		tm.setSinglePane("$1:200", standardPromptScreen("uptime", ""))
		if err := sup.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatal(err)
		}
		var entries map[string]types.CacheEntry
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatal(err)
		}
		if entries["uptime"].Model != "claude:sonnet" {
			t.Fatalf("CacheEntry.Model = %q, want claude:sonnet", entries["uptime"].Model)
		}
	})
}

func TestMultiCLITargetAutoModeFilteringAndCustomApproveKeys(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	claudeScreen := "────────────────────────────────────────────────────────────\n Bash command\n\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n git status\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n\n Do you want to proceed?\n ❯ 1. Yes\n   4. No\n\n tab to amend · esc to cancel\n"
	codexScreen := "  Would you like to run the following command?\n\n  Environment: local\n\n  $ /bin/bash -lc 'git status && go test ./...'\n\n\n› 1. Yes, proceed (y)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel\n"
	swarmScreen := swarmPromptScreen("worker-1", `Bash(pwd)`)

	t.Run("auto mode supervises mixed claude codex and agy swarm panes with per-target approve_keys", func(t *testing.T) {
		tm := newFakeTmux()
		tm.panes = []types.Pane{
			{Target: "dev:0.0", ID: "%0", Title: "claude", WindowName: "claude", SessionKey: "$1:1"},
			{Target: "dev:0.1", ID: "%1", Title: "codex", WindowName: "codex", SessionKey: "$1:1"},
			{Target: "dev:0.2", ID: "%2", Title: "agy", WindowName: "agy", SessionKey: "$1:1"},
		}
		tm.captures["dev:0.0"] = claudeScreen
		tm.captures["dev:0.1"] = codexScreen
		tm.captures["dev:0.2"] = swarmScreen

		rules, err := config.EmbeddedRules()
		if err != nil {
			t.Fatal(err)
		}
		rules.Tmux.BeepOnHumanReview = false
		codexProf := rules.Targets["codex"]
		codexProf.ApproveKeys = []string{"y"}
		rules.Targets["codex"] = codexProf

		var out bytes.Buffer
		sup, err := New(Options{
			Rules:           &rules,
			CachePath:       filepath.Join(t.TempDir(), "cache.json"),
			SessionOverride: "dev",
			Tmux:            tm,
			Analyzer:        &fakeAnalyzer{},
			Out:             &out,
			Now:             func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("New(auto): %v", err)
		}
		if sup.Target() != "auto" {
			t.Fatalf("sup.Target() = %q, want auto", sup.Target())
		}

		if err := sup.PollOnce(context.Background()); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		sent := tm.sentCalls()
		if len(sent) != 3 {
			t.Fatalf("expected 3 approvals across mixed panes, got %+v", sent)
		}
		if sent[0].target != "dev:0.0" || !slices.Equal(sent[0].keys, []string{"Enter"}) {
			t.Fatalf("claude pane send = %+v, want dev:0.0 [Enter]", sent[0])
		}
		if sent[1].target != "dev:0.1" || !slices.Equal(sent[1].keys, []string{"y"}) {
			t.Fatalf("codex pane send = %+v, want dev:0.1 [y]", sent[1])
		}
		if sent[2].target != "dev:0.2" || !slices.Equal(sent[2].keys, []string{"C-k"}) {
			t.Fatalf("agy swarm pane send = %+v, want dev:0.2 [C-k]", sent[2])
		}
	})

	t.Run("explicit TargetOverride claude approves claude pane and ignores codex pane", func(t *testing.T) {
		tm := newFakeTmux()
		tm.panes = []types.Pane{
			{Target: "dev:0.0", ID: "%0", Title: "claude", WindowName: "claude", SessionKey: "$1:1"},
			{Target: "dev:0.1", ID: "%1", Title: "codex", WindowName: "codex", SessionKey: "$1:1"},
		}
		tm.captures["dev:0.0"] = claudeScreen
		tm.captures["dev:0.1"] = codexScreen

		sup, _, _, _ := newTestSupervisor(t, tm, &fakeAnalyzer{}, func() time.Time { return now }, false, false)
		_ = sup

		rules, _ := config.EmbeddedRules()
		rules.Tmux.BeepOnHumanReview = false
		filteredSup, err := New(Options{
			Rules:           &rules,
			CachePath:       filepath.Join(t.TempDir(), "cache.json"),
			SessionOverride: "dev",
			TargetOverride:  "claude",
			Tmux:            tm,
			Out:             &bytes.Buffer{},
			Now:             func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("New(target=claude): %v", err)
		}
		if filteredSup.Target() != "claude" {
			t.Fatalf("filteredSup.Target() = %q, want claude", filteredSup.Target())
		}
		if err := filteredSup.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		sent := tm.sentCalls()
		if len(sent) != 1 || sent[0].target != "dev:0.0" {
			t.Fatalf("expected only claude pane dev:0.0 approved, got %+v", sent)
		}
	})

	t.Run("unknown target returns error", func(t *testing.T) {
		if _, err := New(Options{
			CachePath:      filepath.Join(t.TempDir(), "cache.json"),
			TargetOverride: "unknown-target",
			Tmux:           newFakeTmux(),
			Out:            &bytes.Buffer{},
		}); err == nil {
			t.Fatalf("expected error on unknown target")
		}
	})
}
