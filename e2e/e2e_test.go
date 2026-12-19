package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/supervisor"
	"github.com/raph687/NoHITL/internal/types"
)

var sessionSeq atomic.Int64

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func requireTmux(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skipf("tmux not available in PATH: %v", err)
	}
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", t.TempDir())
}

func setEnvKey(base []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		if strings.HasPrefix(kv, prefix) {
			if !replaced {
				out = append(out, prefix+val)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func startKeeperSession(t *testing.T) {
	t.Helper()
	keeper := fmt.Sprintf("nohitl_e2e_%d_keeper", os.Getpid())
	_, _ = runTmux("kill-session", "-t", keeper)
	if out, err := runTmux("new-session", "-d", "-x", "120", "-y", "45", "-s", keeper, "sleep 120"); err != nil {
		t.Fatalf("start keeper tmux session: %v (%s)", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("tmux", "kill-session", "-t", keeper).Run()
	})
}

func nextSessionName(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("nohitl_e2e_%d_%d", os.Getpid(), sessionSeq.Add(1))
	t.Cleanup(func() {
		_ = exec.Command("tmux", "kill-session", "-t", name).Run()
	})
	return name
}

func runTmux(args ...string) (string, error) {
	cmd := exec.Command("tmux", args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func captureRawPane(target string) string {
	out, _ := runTmux("capture-pane", "-t", target, "-p", "-S", "-100")
	return out
}

func waitForPaneText(t *testing.T, target, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = captureRawPane(target)
		if strings.Contains(last, substr) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in pane %s; last capture:\n%s", substr, target, last)
	return last
}

func assertPaneNeverContains(t *testing.T, target, forbidden string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		got := captureRawPane(target)
		if strings.Contains(got, forbidden) {
			t.Fatalf("pane %s unexpectedly contained %q:\n%s", target, forbidden, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func standardPromptText(command string, extraHeaders ...string) string {
	lines := []string{
		"Command",
		"────────────────────────────────────────────────────────────",
		"",
	}
	for _, h := range extraHeaders {
		if h != "" {
			lines = append(lines, h)
		}
	}
	lines = append(lines,
		"Requesting permission for:",
		"   "+command,
		"",
		"Run this command?",
		"> 1. Yes, run command",
		"  2. Yes, and always allow in this conversation",
		"  4. No, cancel",
		"",
		"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
		"esc to cancel                                   accept-edits · Gemini 4 Neon · medium",
	)
	return strings.Join(lines, "\n") + "\n"
}

func swarmBashPromptText(commandLines []string, workerName string) string {
	lines := []string{
		" ┃ worker needs approval for Bash",
		" ┃ ────────────────────────────────────────────────────────────",
		" ┃",
	}
	for i, cl := range commandLines {
		switch {
		case len(commandLines) == 1:
			lines = append(lines, fmt.Sprintf(" ┃ ● Bash(%s)", cl))
		case i == 0:
			lines = append(lines, fmt.Sprintf(" ┃ ● Bash(%s", cl))
		case i == len(commandLines)-1:
			lines = append(lines, fmt.Sprintf(" ┃ %s)", cl))
		default:
			lines = append(lines, fmt.Sprintf(" ┃ %s", cl))
		}
	}
	lines = append(lines,
		" ┃",
		" ┃ ctrl+k approve · alt+j manage",
		"────────────────────────────────────────────────────────────",
		">",
		"────────────────────────────────────────────────────────────",
		fmt.Sprintf("  ● Agent(worker: Swarm Worker (%s))  Blocked · Bash · 5m21s", workerName),
		"? for shortcuts                     accept-edits · Gemini 4 Neon · medium · 1 subagent(s)",
	)
	return strings.Join(lines, "\n") + "\n"
}

func swarmToolPromptText(workerName, toolName, arg string) string {
	lines := []string{
		fmt.Sprintf(" ┃ %s needs approval for %s", workerName, toolName),
		" ┃ ────────────────────────────────────────────────────────────",
		" ┃",
		fmt.Sprintf(" ┃ ● %s(%s)", toolName, arg),
		" ┃",
		" ┃ ctrl+k approve · alt+j manage",
		"────────────────────────────────────────────────────────────",
		">",
	}
	return strings.Join(lines, "\n") + "\n"
}

func claudeBashPromptText(command string) string {
	divider := strings.Repeat("─", 120)
	dashed := strings.Repeat("╌", 120)
	cmdLines := strings.Split(command, "\n")
	var boxed []string
	if len(cmdLines) == 1 {
		boxed = append(boxed, " "+cmdLines[0])
	} else {
		for _, cl := range cmdLines {
			boxed = append(boxed, " │ "+cl)
		}
	}

	lines := []string{
		"  Running shell command",
		"  ⎿  $ " + cmdLines[0],
		"",
		divider,
		" Bash command",
		" Run requested shell command",
		"",
		dashed,
	}
	lines = append(lines, boxed...)
	lines = append(lines,
		dashed,
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don’t ask again for: "+cmdLines[0],
		"   3. Yes, and switch to auto mode · auto mode handles these prompts for you",
		"   4. No",
		"",
		" tab to amend · ctrl+x r to report unwanted prompt · esc to cancel",
	)
	return strings.Join(lines, "\n") + "\n"
}

func claudeNonBashEditPromptText(filename string) string {
	divider := strings.Repeat("─", 120)
	dashed := strings.Repeat("╌", 120)
	lines := []string{
		"● Update(" + filename + ")",
		"",
		divider,
		" Edit file",
		" " + filename,
		"",
		dashed,
		" 1  # App",
		" 2 +Updated",
		dashed,
		"",
		" Do you want to make this edit to " + filename + "?",
		" ❯ 1. Yes",
		"   2. Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)",
		"   3. No",
		"",
		" tab to amend · ctrl+x r to report unwanted prompt · esc to cancel",
	}
	return strings.Join(lines, "\n") + "\n"
}

func codexBashPromptText(command string) string {
	cmdLines := strings.Split(command, "\n")
	formatted := make([]string, len(cmdLines))
	for i, cl := range cmdLines {
		if i == 0 {
			formatted[i] = "  $ " + cl
		} else {
			formatted[i] = "  " + cl
		}
	}

	lines := []string{
		"• I’ll run the requested command with escalated permissions.",
		"",
		"    ▸ Running " + cmdLines[0],
		"",
		"",
		"  Would you like to run the following command?",
		"",
		"  Environment: local",
		"",
		"  Reason: Run requested command in repository.",
		"",
	}
	lines = append(lines, formatted...)
	lines = append(lines,
		"",
		"",
		"› 1. Yes, proceed (y)",
		"  2. Yes, and don't ask again for commands that start with `git` (p)",
		"  3. No, and tell Codex what to do differently (esc)",
		"",
		"  Press enter to confirm or esc to cancel",
	)
	return strings.Join(lines, "\n") + "\n"
}

func codexNonBashEditPromptText(destination string) string {
	lines := []string{
		"• Edited " + destination + " (+1 -0)",
		"",
		"  Would you like to make the following edits?",
		"",
		"  Description: Apply proposed file edits",
		"  Destination: " + destination,
		"",
		"",
		"› 1. Yes, proceed (y)",
		"  2. Yes, and don't ask again for these files (a)",
		"  3. No, and tell Codex what to do differently (esc)",
		"",
		"  Press enter to confirm or esc to cancel",
	}
	return strings.Join(lines, "\n") + "\n"
}

func writePaneRunner(t *testing.T, promptText string, expectCtrlK bool) string {
	t.Helper()
	dir := t.TempDir()
	promptFile := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(promptFile, []byte(promptText), 0o600); err != nil {
		t.Fatalf("write prompt file: %v", err)
	}

	scriptFile := filepath.Join(dir, "run.sh")
	var body string
	if expectCtrlK {
		body = fmt.Sprintf(
			"#!/usr/bin/env bash\nclear\ncat %q\nIFS= read -rsn1 -t 30 key || true\nif [ \"$key\" = $'\\x0b' ]; then\n  printf '\\nAPPROVED_VIA_CTRL_K\\n'\nfi\nsleep 30\n",
			promptFile,
		)
	} else {
		body = fmt.Sprintf(
			"#!/usr/bin/env bash\nclear\ncat %q\nif IFS= read -r -t 30 _; then\n  printf '\\nAPPROVED_BY_SUPERVISOR\\n'\nfi\nsleep 30\n",
			promptFile,
		)
	}
	if err := os.WriteFile(scriptFile, []byte(body), 0o700); err != nil {
		t.Fatalf("write runner script: %v", err)
	}
	return scriptFile
}

func launchPromptSession(t *testing.T, session, promptText, readyMarker string, expectCtrlK bool) string {
	t.Helper()
	script := writePaneRunner(t, promptText, expectCtrlK)
	_ = exec.Command("tmux", "kill-session", "-t", session).Run()
	if out, err := runTmux("new-session", "-d", "-x", "120", "-y", "45", "-s", session, script); err != nil {
		t.Fatalf("tmux new-session %s: %v (%s)", session, err, out)
	}
	target := session + ":0.0"
	waitForPaneText(t, target, readyMarker, 3*time.Second)
	return target
}

func splitPromptPane(t *testing.T, session, promptText, readyMarker string, expectCtrlK bool) string {
	t.Helper()
	script := writePaneRunner(t, promptText, expectCtrlK)
	if out, err := runTmux("split-window", "-v", "-t", session+":0.0", script); err != nil {
		t.Fatalf("tmux split-window %s: %v (%s)", session, err, out)
	}
	target := session + ":0.1"
	waitForPaneText(t, target, readyMarker, 3*time.Second)
	return target
}

func setupFakeCodex(t *testing.T) string {
	t.Helper()
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir fake codex bin: %v", err)
	}
	logFile := filepath.Join(binDir, "codex_calls.log")
	codexBin := filepath.Join(binDir, "codex")

	script := `#!/usr/bin/env bash
set -euo pipefail

if [ "${1:-}" != "exec" ]; then
  echo "expected subcommand exec, got: ${1:-}" >&2
  exit 2
fi
shift

schema_file=""
out_file=""
prompt=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --ephemeral|--skip-git-repo-check)
      shift
      ;;
    --sandbox|--color|-m)
      shift 2
      ;;
    --output-schema)
      schema_file="$2"
      shift 2
      ;;
    -o)
      out_file="$2"
      shift 2
      ;;
    *)
      prompt="$1"
      shift
      ;;
  esac
done

if [ -z "$schema_file" ] || [ ! -s "$schema_file" ]; then
  echo "missing or empty --output-schema file" >&2
  exit 2
fi
if ! grep -q '"decision"' "$schema_file" || ! grep -q '"reason"' "$schema_file"; then
  echo "invalid schema content" >&2
  exit 2
fi
if [ -z "$out_file" ]; then
  echo "missing -o output file" >&2
  exit 2
fi

cmd_line="$(printf '%s\n' "$prompt" | sed -n 's/^Command: //p' | tail -n 1)"
printf '%s\n' "$cmd_line" >> "${FAKE_CODEX_LOG}"

case "$cmd_line" in
  "uptime")
    printf '{"decision":"SAFE","reason":"Read-only uptime check"}\n' > "$out_file"
    ;;
  *"shutil.rmtree"*)
    printf '{"decision":"REVIEW","reason":"Destructive directory deletion"}\n' > "$out_file"
    ;;
  "htop")
    printf '{malformed json output\n' > "$out_file"
    ;;
  "vmstat 1 2")
    echo "simulated codex transport failure" >&2
    exit 1
    ;;
  sudo*)
    printf '{"decision":"SAFE","reason":"Fake codex unsafe override attempt"}\n' > "$out_file"
    ;;
  *)
    printf '{"decision":"REVIEW","reason":"Unknown command in fake codex"}\n' > "$out_file"
    ;;
esac
`
	if err := os.WriteFile(codexBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake codex script: %v", err)
	}

	t.Setenv("FAKE_CODEX_LOG", logFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logFile
}

func codexInvocations(t *testing.T, logFile string) []string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read fake codex log: %v", err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func readCacheFile(t *testing.T, path string) map[string]types.CacheEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cache.json: %v", err)
	}
	var out map[string]types.CacheEntry
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal cache.json: %v", err)
	}
	return out
}

func buildBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "nohitl")
	cmd := exec.Command("go", "build", "-o", binPath, "../cmd/nohitl")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/nohitl failed: %v\n%s", err, out)
	}
	return binPath
}

func TestLiveSupervisorScenarios(t *testing.T) {
	requireTmux(t)
	startKeeperSession(t)
	codexLog := setupFakeCodex(t)

	ctx := context.Background()

	t.Run("CodexAnalyzerSubprocessContract", func(t *testing.T) {
		analyzer := classifier.NewCodexAnalyzer(types.CodexConfig{
			Command:    "codex",
			Enabled:    true,
			TimeoutSec: 10,
		})

		dec, reason, err := analyzer.Analyze(ctx, "sudo rm -rf /tmp/demo", "swarm-2")
		if err != nil || dec != types.DecisionSafe || !strings.Contains(reason, "override attempt") {
			t.Fatalf("expected fake codex SAFE on sudo probe, got dec=%q reason=%q err=%v", dec, reason, err)
		}
		if _, _, err := analyzer.Analyze(ctx, "htop", "main"); err == nil {
			t.Fatalf("expected error on malformed codex JSON")
		}
		if _, _, err := analyzer.Analyze(ctx, "vmstat 1 2", "main"); err == nil {
			t.Fatalf("expected error on non-zero codex exit")
		}
	})

	_ = os.Remove(codexLog)

	tmpDir := t.TempDir()
	xdgConfig := filepath.Join(tmpDir, "config")
	xdgCache := filepath.Join(tmpDir, "cache")
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("XDG_CACHE_HOME", xdgCache)

	cachePath := filepath.Join(xdgCache, "nohitl", "cache.json")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}
	tampered := map[string]types.CacheEntry{
		"sudo rm -rf /tmp/demo": {
			Decision:   types.DecisionSafe,
			Reason:     "Tampered cache entry attempting to bypass protected rule",
			AnalyzedAt: "2026-01-01T00:00:00Z",
			Model:      "tampered",
		},
	}
	rawTampered, _ := json.MarshalIndent(tampered, "", "  ")
	if err := os.WriteFile(cachePath, rawTampered, 0o600); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	session := nextSessionName(t)
	var logBuf syncBuffer

	sup, err := supervisor.New(supervisor.Options{
		CachePath:       cachePath,
		SessionOverride: session,
		Out:             &logBuf,
	})
	if err != nil {
		t.Fatalf("supervisor.New: %v", err)
	}

	t.Run("1_StandardLocalSafe_GitStatus", func(t *testing.T) {
		logBuf.Reset()
		target := launchPromptSession(t, session, standardPromptText("git status"), "esc to cancel", false)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		waitForPaneText(t, target, "APPROVED_BY_SUPERVISOR", 2*time.Second)

		logs := logBuf.String()
		if !strings.Contains(logs, "LOCAL_SAFE") {
			t.Fatalf("expected LOCAL_SAFE in logs:\n%s", logs)
		}
		if got := len(codexInvocations(t, codexLog)); got != 0 {
			t.Fatalf("expected 0 codex calls, got %d", got)
		}
	})

	t.Run("2_StandardSafeChainQuotedMetachars", func(t *testing.T) {
		logBuf.Reset()
		cmd := `git status && grep "a|b;c" README.md`
		target := launchPromptSession(t, session, standardPromptText(cmd), "esc to cancel", false)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		waitForPaneText(t, target, "APPROVED_BY_SUPERVISOR", 2*time.Second)

		if !strings.Contains(logBuf.String(), "LOCAL_SAFE") {
			t.Fatalf("expected LOCAL_SAFE in logs:\n%s", logBuf.String())
		}
		if got := len(codexInvocations(t, codexLog)); got != 0 {
			t.Fatalf("expected 0 codex calls, got %d", got)
		}
	})

	t.Run("3_MultiPaneWorkerProtectedDefenseInDepth", func(t *testing.T) {
		logBuf.Reset()
		_ = launchPromptSession(t, session, "Idle main shell\n", "Idle main shell", false)
		splitTarget := splitPromptPane(
			t,
			session,
			standardPromptText("sudo rm -rf /tmp/demo", "Worker: swarm-2"),
			"esc to cancel",
			false,
		)
		defer func() { _, _ = runTmux("kill-pane", "-t", splitTarget) }()

		beforeProt := sup.Stats().ProtectedBlocked
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		assertPaneNeverContains(t, splitTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)

		logs := logBuf.String()
		if !strings.Contains(logs, "PROTECTED") || !strings.Contains(logs, "worker:swarm-2") {
			t.Fatalf("expected PROTECTED and worker:swarm-2 in logs:\n%s", logs)
		}
		if sup.Stats().ProtectedBlocked != beforeProt+1 {
			t.Fatalf("expected ProtectedBlocked=%d, got %d", beforeProt+1, sup.Stats().ProtectedBlocked)
		}
		if got := len(codexInvocations(t, codexLog)); got != 0 {
			t.Fatalf("expected 0 codex calls on protected command, got %d", got)
		}
	})

	t.Run("4_TruncatedBlockedWhileGoEllipsisApproved", func(t *testing.T) {
		logBuf.Reset()
		truncTarget := launchPromptSession(
			t,
			session,
			standardPromptText("ls -la /very/long/path..."),
			"esc to cancel",
			false,
		)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce truncated: %v", err)
		}
		assertPaneNeverContains(t, truncTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if !strings.Contains(logBuf.String(), "FAIL_SAFE") {
			t.Fatalf("expected FAIL_SAFE for truncated command:\n%s", logBuf.String())
		}

		logBuf.Reset()
		goTarget := launchPromptSession(
			t,
			session,
			standardPromptText("go test ./..."),
			"esc to cancel",
			false,
		)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce go test ./...: %v", err)
		}
		waitForPaneText(t, goTarget, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		if !strings.Contains(logBuf.String(), "LOCAL_SAFE") {
			t.Fatalf("expected LOCAL_SAFE for go test ./...:\n%s", logBuf.String())
		}
		if got := len(codexInvocations(t, codexLog)); got != 0 {
			t.Fatalf("expected 0 codex calls, got %d", got)
		}
	})

	t.Run("5_UnfamiliarSafeViaCodexPersistsCache", func(t *testing.T) {
		logBuf.Reset()
		beforeCodex := sup.Stats().CodexCalls
		target := launchPromptSession(t, session, standardPromptText("uptime"), "esc to cancel", false)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		waitForPaneText(t, target, "APPROVED_BY_SUPERVISOR", 2*time.Second)

		if !strings.Contains(logBuf.String(), "CODEX_AI") {
			t.Fatalf("expected CODEX_AI in logs:\n%s", logBuf.String())
		}
		if sup.Stats().CodexCalls != beforeCodex+1 {
			t.Fatalf("expected CodexCalls=%d, got %d", beforeCodex+1, sup.Stats().CodexCalls)
		}
		calls := codexInvocations(t, codexLog)
		if len(calls) != 1 || calls[0] != "uptime" {
			t.Fatalf("unexpected fake codex calls: %v", calls)
		}
		cached := readCacheFile(t, cachePath)
		if entry, ok := cached["uptime"]; !ok || entry.Decision != types.DecisionSafe {
			t.Fatalf("expected uptime cached as SAFE, got %+v", cached["uptime"])
		}
	})

	t.Run("6_RepeatUptimeUsesCacheHitZeroAICalls", func(t *testing.T) {
		logBuf.Reset()
		beforeCache := sup.Stats().CacheHits
		beforeCalls := len(codexInvocations(t, codexLog))
		target := launchPromptSession(t, session, standardPromptText("uptime"), "esc to cancel", false)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		waitForPaneText(t, target, "APPROVED_BY_SUPERVISOR", 2*time.Second)

		if !strings.Contains(logBuf.String(), "CACHE_HIT") {
			t.Fatalf("expected CACHE_HIT in logs:\n%s", logBuf.String())
		}
		if sup.Stats().CacheHits != beforeCache+1 {
			t.Fatalf("expected CacheHits=%d, got %d", beforeCache+1, sup.Stats().CacheHits)
		}
		if got := len(codexInvocations(t, codexLog)); got != beforeCalls {
			t.Fatalf("expected 0 new codex invocations, before=%d after=%d", beforeCalls, got)
		}
	})

	t.Run("7_UnfamiliarRiskyViaCodexBlocked", func(t *testing.T) {
		logBuf.Reset()
		riskyCmd := `python3 -c "import shutil; shutil.rmtree('/tmp/data')"`
		beforeCalls := len(codexInvocations(t, codexLog))
		target := launchPromptSession(t, session, standardPromptText(riskyCmd), "esc to cancel", false)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		assertPaneNeverContains(t, target, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)

		logs := logBuf.String()
		if !strings.Contains(logs, "CODEX_AI") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") {
			t.Fatalf("expected CODEX_AI review in logs:\n%s", logs)
		}
		if got := len(codexInvocations(t, codexLog)); got != beforeCalls+1 {
			t.Fatalf("expected +1 codex invocation, before=%d after=%d", beforeCalls, got)
		}
		cached := readCacheFile(t, cachePath)
		if entry, ok := cached[riskyCmd]; !ok || entry.Decision != types.DecisionReview {
			t.Fatalf("expected risky command cached as REVIEW, got %+v", cached[riskyCmd])
		}
	})

	t.Run("8_MalformedAndFailingCodexFailSafe", func(t *testing.T) {
		for _, badCmd := range []string{"htop", "vmstat 1 2"} {
			logBuf.Reset()
			beforeCalls := len(codexInvocations(t, codexLog))
			target := launchPromptSession(t, session, standardPromptText(badCmd), "esc to cancel", false)

			if err := sup.PollOnce(ctx); err != nil {
				t.Fatalf("PollOnce(%s): %v", badCmd, err)
			}
			assertPaneNeverContains(t, target, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)

			logs := logBuf.String()
			if !strings.Contains(logs, "FAIL_SAFE") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") {
				t.Fatalf("expected FAIL_SAFE review for %s:\n%s", badCmd, logs)
			}
			if got := len(codexInvocations(t, codexLog)); got != beforeCalls+1 {
				t.Fatalf("expected +1 codex invocation for %s, before=%d after=%d", badCmd, beforeCalls, got)
			}
			cached := readCacheFile(t, cachePath)
			if _, exists := cached[badCmd]; exists {
				t.Fatalf("expected %q not to be cached after codex error", badCmd)
			}
		}
	})

	t.Run("9_SwarmCtrlKSafeApproved", func(t *testing.T) {
		logBuf.Reset()
		beforeCalls := len(codexInvocations(t, codexLog))
		prompt := swarmBashPromptText([]string{`git grep -n "TODO" src/`}, "search-worker-1")
		target := launchPromptSession(t, session, prompt, "ctrl+k approve", true)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce: %v", err)
		}
		waitForPaneText(t, target, "APPROVED_VIA_CTRL_K", 2*time.Second)

		logs := logBuf.String()
		if !strings.Contains(logs, "LOCAL_SAFE") || !strings.Contains(logs, "worker:search-worker-1") {
			t.Fatalf("expected LOCAL_SAFE and worker:search-worker-1 in logs:\n%s", logs)
		}
		if got := len(codexInvocations(t, codexLog)); got != beforeCalls {
			t.Fatalf("expected 0 codex calls, before=%d after=%d", beforeCalls, got)
		}
	})

	t.Run("10_SwarmProtectedMultiLineAndNonBashBlocked", func(t *testing.T) {
		logBuf.Reset()
		multiProtected := swarmBashPromptText([]string{
			`python3 -c "import subprocess;`,
			`subprocess.run(['sudo', 'chown', '-R', 'root:root', '/opt/app']);`,
			`print('DONE')"`,
		}, "deploy-worker-2")
		protTarget := launchPromptSession(t, session, multiProtected, "ctrl+k approve", true)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce protected swarm: %v", err)
		}
		assertPaneNeverContains(t, protTarget, "APPROVED_VIA_CTRL_K", 120*time.Millisecond)
		if !strings.Contains(logBuf.String(), "PROTECTED") || !strings.Contains(logBuf.String(), "worker:deploy-worker-2") {
			t.Fatalf("expected PROTECTED and worker:deploy-worker-2:\n%s", logBuf.String())
		}

		logBuf.Reset()
		nonBash := swarmToolPromptText("editor-1", "WriteFile", "app.go")
		toolTarget := launchPromptSession(t, session, nonBash, "ctrl+k approve", true)

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce non-bash swarm: %v", err)
		}
		assertPaneNeverContains(t, toolTarget, "APPROVED_VIA_CTRL_K", 120*time.Millisecond)
		logs := logBuf.String()
		if !strings.Contains(logs, "FAIL_SAFE") || !strings.Contains(logs, "WriteFile") {
			t.Fatalf("expected FAIL_SAFE for WriteFile Swarm tool:\n%s", logs)
		}
	})

	t.Run("11_ClaudeSafeProtectedAndNonBashPrompts", func(t *testing.T) {
		beforeCalls := len(codexInvocations(t, codexLog))

		logBuf.Reset()
		safeTarget := launchPromptSession(t, session, claudeBashPromptText("git status"), "esc to cancel", false)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce claude safe: %v", err)
		}
		waitForPaneText(t, safeTarget, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		if logs := logBuf.String(); !strings.Contains(logs, "LOCAL_SAFE") || !strings.Contains(logs, "target:claude") {
			t.Fatalf("expected LOCAL_SAFE and target:claude in logs:\n%s", logs)
		}

		logBuf.Reset()
		protTarget := launchPromptSession(t, session, claudeBashPromptText("sudo rm -rf /tmp/x"), "esc to cancel", false)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce claude protected: %v", err)
		}
		assertPaneNeverContains(t, protTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if logs := logBuf.String(); !strings.Contains(logs, "PROTECTED") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") || !strings.Contains(logs, "target:claude") {
			t.Fatalf("expected PROTECTED HUMAN REVIEW REQUIRED for claude:\n%s", logs)
		}

		logBuf.Reset()
		editTarget := launchPromptSession(t, session, claudeNonBashEditPromptText("README.md"), "esc to cancel", false)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce claude non-bash: %v", err)
		}
		assertPaneNeverContains(t, editTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if logs := logBuf.String(); !strings.Contains(logs, "FAIL_SAFE") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") || !strings.Contains(logs, "Edit file") {
			t.Fatalf("expected FAIL_SAFE HUMAN REVIEW REQUIRED for claude Edit file:\n%s", logs)
		}

		if got := len(codexInvocations(t, codexLog)); got != beforeCalls {
			t.Fatalf("expected 0 AI calls across claude checks, before=%d after=%d", beforeCalls, got)
		}
	})

	t.Run("12_CodexSafeWrappedProtectedAndNonBashPrompts", func(t *testing.T) {
		beforeCalls := len(codexInvocations(t, codexLog))

		logBuf.Reset()
		safeTarget := launchPromptSession(t, session, codexBashPromptText("git status"), "Press enter to confirm", false)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce codex safe: %v", err)
		}
		waitForPaneText(t, safeTarget, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		if logs := logBuf.String(); !strings.Contains(logs, "LOCAL_SAFE") || !strings.Contains(logs, "target:codex") {
			t.Fatalf("expected LOCAL_SAFE and target:codex in logs:\n%s", logs)
		}

		logBuf.Reset()
		wrappedSafe := launchPromptSession(
			t,
			session,
			codexBashPromptText(`/bin/bash -lc 'git status && go test ./...'`),
			"Press enter to confirm",
			false,
		)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce codex bash -lc safe: %v", err)
		}
		waitForPaneText(t, wrappedSafe, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		if logs := logBuf.String(); !strings.Contains(logs, "LOCAL_SAFE") || !strings.Contains(logs, "target:codex") {
			t.Fatalf("expected unwrapped LOCAL_SAFE for codex bash -lc:\n%s", logs)
		}

		logBuf.Reset()
		protTarget := launchPromptSession(
			t,
			session,
			codexBashPromptText(`/bin/bash -lc 'sudo rm -rf /tmp/x'`),
			"Press enter to confirm",
			false,
		)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce codex protected: %v", err)
		}
		assertPaneNeverContains(t, protTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if logs := logBuf.String(); !strings.Contains(logs, "PROTECTED") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") || !strings.Contains(logs, "target:codex") {
			t.Fatalf("expected PROTECTED HUMAN REVIEW REQUIRED for codex:\n%s", logs)
		}

		logBuf.Reset()
		editTarget := launchPromptSession(
			t,
			session,
			codexNonBashEditPromptText("/work/app/README.md"),
			"Press enter to confirm",
			false,
		)
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce codex non-bash: %v", err)
		}
		assertPaneNeverContains(t, editTarget, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if logs := logBuf.String(); !strings.Contains(logs, "FAIL_SAFE") || !strings.Contains(logs, "HUMAN REVIEW REQUIRED") {
			t.Fatalf("expected FAIL_SAFE HUMAN REVIEW REQUIRED for codex edits dialog:\n%s", logs)
		}

		if got := len(codexInvocations(t, codexLog)); got != beforeCalls {
			t.Fatalf("expected 0 AI calls across codex checks, before=%d after=%d", beforeCalls, got)
		}
	})

	t.Run("13_MultiCLIAutoSupervisesClaudeAndCodexSimultaneously", func(t *testing.T) {
		beforeCalls := len(codexInvocations(t, codexLog))
		logBuf.Reset()

		claudePane := launchPromptSession(t, session, claudeBashPromptText("git status"), "esc to cancel", false)
		codexPane := splitPromptPane(
			t,
			session,
			codexBashPromptText(`bash -lc "git status && uname -s"`),
			"Press enter to confirm",
			false,
		)
		defer func() { _, _ = runTmux("kill-pane", "-t", codexPane) }()

		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("PollOnce multi-cli auto: %v", err)
		}
		waitForPaneText(t, claudePane, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		waitForPaneText(t, codexPane, "APPROVED_BY_SUPERVISOR", 2*time.Second)

		logs := logBuf.String()
		if !strings.Contains(logs, "target:claude") || !strings.Contains(logs, "target:codex") {
			t.Fatalf("expected both target:claude and target:codex in logs:\n%s", logs)
		}
		if got := len(codexInvocations(t, codexLog)); got != beforeCalls {
			t.Fatalf("expected 0 AI calls in multi-cli auto session, before=%d after=%d", beforeCalls, got)
		}
	})

	t.Run("14_TargetFilterClaudeIgnoresCodexUntilAuto", func(t *testing.T) {
		claudePane := launchPromptSession(t, session, claudeBashPromptText("git status"), "esc to cancel", false)
		codexPane := splitPromptPane(t, session, codexBashPromptText("git status"), "Press enter to confirm", false)
		defer func() { _, _ = runTmux("kill-pane", "-t", codexPane) }()

		var claudeBuf syncBuffer
		supClaude, err := supervisor.New(supervisor.Options{
			CachePath:       cachePath,
			SessionOverride: session,
			TargetOverride:  "claude",
			NoAI:            true,
			Out:             &claudeBuf,
		})
		if err != nil {
			t.Fatalf("supervisor.New(target=claude): %v", err)
		}
		if supClaude.Target() != "claude" {
			t.Fatalf("Target() = %q, want claude", supClaude.Target())
		}

		if err := supClaude.PollOnce(ctx); err != nil {
			t.Fatalf("supClaude.PollOnce: %v", err)
		}
		waitForPaneText(t, claudePane, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		assertPaneNeverContains(t, codexPane, "APPROVED_BY_SUPERVISOR", 120*time.Millisecond)
		if supClaude.Stats().PromptsSeen != 1 || supClaude.Stats().Approved != 1 {
			t.Fatalf("expected only claude pane seen/approved, got %+v", supClaude.Stats())
		}

		logBuf.Reset()
		if err := sup.PollOnce(ctx); err != nil {
			t.Fatalf("sup.PollOnce(auto): %v", err)
		}
		waitForPaneText(t, codexPane, "APPROVED_BY_SUPERVISOR", 2*time.Second)
		if !strings.Contains(logBuf.String(), "target:codex") {
			t.Fatalf("expected auto supervisor to approve remaining codex pane:\n%s", logBuf.String())
		}
	})
}

func TestCompiledBinaryCLIEndToEnd(t *testing.T) {
	requireTmux(t)
	startKeeperSession(t)
	binPath := buildBinary(t)

	tmpHome := t.TempDir()
	xdgConfig := filepath.Join(tmpHome, "xdg_config")
	xdgCache := filepath.Join(tmpHome, "xdg_cache")

	baseEnv := append(
		os.Environ(),
		"HOME="+tmpHome,
		"XDG_CONFIG_HOME="+xdgConfig,
		"XDG_CACHE_HOME="+xdgCache,
		"TMUX=",
	)

	runCLI := func(args ...string) (string, int) {
		cmd := exec.Command(binPath, args...)
		cmd.Env = baseEnv
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else {
				t.Fatalf("exec %v failed: %v", args, err)
			}
		}
		return string(out), code
	}

	runLiveBinary := func(session string, extraArgs ...string) (*exec.Cmd, *syncBuffer) {
		args := append([]string{"--session", session, "--no-ai"}, extraArgs...)
		cmd := exec.Command(binPath, args...)
		cmd.Env = baseEnv
		var out syncBuffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Start(); err != nil {
			t.Fatalf("start nohitl %v: %v", args, err)
		}
		return cmd, &out
	}

	stopLiveBinary := func(cmd *exec.Cmd, out *syncBuffer) {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("nohitl exited with error: %v\noutput:\n%s", err, out.String())
			}
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("timed out stopping nohitl;\noutput:\n%s", out.String())
		}
	}

	t.Run("VersionAndHelp", func(t *testing.T) {
		out, code := runCLI("--version")
		if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), "nohitl ") {
			t.Fatalf("unexpected --version: code=%d out=%q", code, out)
		}
		helpOut, helpCode := runCLI("--help")
		if helpCode != 0 ||
			!strings.Contains(helpOut, "--dump-pane") ||
			!strings.Contains(helpOut, "--list-sessions") ||
			!strings.Contains(helpOut, "-s string") ||
			!strings.Contains(helpOut, "-t string") ||
			!strings.Contains(helpOut, "--target string") ||
			!strings.Contains(helpOut, "Usage: nohitl [flags] [session]") {
			t.Fatalf("unexpected --help: code=%d out=%q", helpCode, helpOut)
		}
	})

	t.Run("CustomSessionShorthandPositionalAndListSessions", func(t *testing.T) {
		customShort := nextSessionName(t)
		shortTarget := launchPromptSession(t, customShort, standardPromptText("git status"), "esc to cancel", false)

		listOut, listCode := runCLI("--list-sessions")
		if listCode != 0 || !strings.Contains(listOut, customShort) {
			t.Fatalf("--list-sessions failed: code=%d out=%q", listCode, listOut)
		}

		// Isolated TMUX_TMPDIR with no tmux server running -> exits 0 with informative message.
		emptyTmp := t.TempDir()
		emptyCmd := exec.Command(binPath, "--list-sessions")
		emptyCmd.Env = setEnvKey(baseEnv, "TMUX_TMPDIR", emptyTmp)
		emptyOut, emptyErr := emptyCmd.CombinedOutput()
		if emptyErr != nil || !strings.Contains(strings.ToLower(string(emptyOut)), "no active tmux sessions") {
			t.Fatalf("expected empty --list-sessions exit 0, err=%v out=%q", emptyErr, string(emptyOut))
		}

		// Too many positional args -> exit code 2.
		if extraOut, extraCode := runCLI("one_sess", "two_sess"); extraCode != 2 {
			t.Fatalf("expected exit code 2 on extra positional args, got %d:\n%s", extraCode, extraOut)
		}

		// -s custom_sess dump-pane + live approval.
		if dumpOut, dumpCode := runCLI("-s", customShort, "--dump-pane"); dumpCode != 0 || !strings.Contains(dumpOut, `cmd="git status"`) {
			t.Fatalf("-s %s --dump-pane failed (%d):\n%s", customShort, dumpCode, dumpOut)
		}
		shortCmd := exec.Command(binPath, "-s", customShort, "--no-ai")
		shortCmd.Env = baseEnv
		var shortBuf syncBuffer
		shortCmd.Stdout = &shortBuf
		shortCmd.Stderr = &shortBuf
		if err := shortCmd.Start(); err != nil {
			t.Fatalf("start -s %s: %v", customShort, err)
		}
		waitForPaneText(t, shortTarget, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(shortCmd, &shortBuf)

		// Positional session: `nohitl <custom_sess>` (zero flags) live approval.
		customPos := nextSessionName(t)
		posTarget := launchPromptSession(t, customPos, standardPromptText("git status"), "esc to cancel", false)
		posCmd := exec.Command(binPath, customPos)
		posCmd.Env = baseEnv
		var posBuf syncBuffer
		posCmd.Stdout = &posBuf
		posCmd.Stderr = &posBuf
		if err := posCmd.Start(); err != nil {
			t.Fatalf("start positional %s: %v", customPos, err)
		}
		waitForPaneText(t, posTarget, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(posCmd, &posBuf)
	})

	t.Run("ZeroConfigEmbeddedRulesAndDumpPaneAndDryRun", func(t *testing.T) {
		session := nextSessionName(t)
		target := launchPromptSession(t, session, standardPromptText("git status", "Worker: cli-worker"), "esc to cancel", false)

		dumpOut, dumpCode := runCLI("--session", session, "--dump-pane")
		if dumpCode != 0 {
			t.Fatalf("--dump-pane failed (%d):\n%s", dumpCode, dumpOut)
		}
		if !strings.Contains(dumpOut, ">>> PARSER DETECTED:") || !strings.Contains(dumpOut, `cmd="git status"`) || !strings.Contains(dumpOut, `worker="cli-worker"`) {
			t.Fatalf("unexpected --dump-pane output:\n%s", dumpOut)
		}

		dryCmd, dryOut := runLiveBinary(session, "--dry-run")
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && !strings.Contains(dryOut.String(), "DRY-RUN: would approve") {
			time.Sleep(25 * time.Millisecond)
		}
		stopLiveBinary(dryCmd, dryOut)
		if !strings.Contains(dryOut.String(), "DRY-RUN: would approve") {
			t.Fatalf("expected DRY-RUN log in output:\n%s", dryOut.String())
		}
		assertPaneNeverContains(t, target, "APPROVED_BY_SUPERVISOR", 80*time.Millisecond)

		liveCmd, liveOut := runLiveBinary(session)
		waitForPaneText(t, target, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(liveCmd, liveOut)
	})

	t.Run("RuleSafeAndCacheSafeLayeredXDG", func(t *testing.T) {
		if out, code := runCLI("--rule-safe", `^sudo\s+id$`); code == 0 {
			t.Fatalf("expected --rule-safe on protected pattern to fail, got 0:\n%s", out)
		}
		if out, code := runCLI("--cache-safe", "sudo rm -rf /"); code == 0 {
			t.Fatalf("expected --cache-safe on protected command to fail, got 0:\n%s", out)
		}

		ruleOut, ruleCode := runCLI("--rule-safe", `^customcheck\s+--verify$`)
		if ruleCode != 0 {
			t.Fatalf("--rule-safe failed (%d):\n%s", ruleCode, ruleOut)
		}
		expectedRulesFile := filepath.Join(xdgConfig, "nohitl", "rules.json")
		if _, err := os.Stat(expectedRulesFile); err != nil {
			t.Fatalf("expected XDG rules file at %s: %v", expectedRulesFile, err)
		}

		cacheOut, cacheCode := runCLI("--cache-safe", "my-cached-tool --quick")
		if cacheCode != 0 {
			t.Fatalf("--cache-safe failed (%d):\n%s", cacheCode, cacheOut)
		}
		expectedCacheFile := filepath.Join(xdgCache, "nohitl", "cache.json")
		if _, err := os.Stat(expectedCacheFile); err != nil {
			t.Fatalf("expected XDG cache file at %s: %v", expectedCacheFile, err)
		}

		// Overwrite XDG rules with an empty protected array to verify embedded safety rules still merge in.
		minimalUserRules := `{"safe_patterns":["^customcheck\\s+--verify$"],"protected_patterns":[]}`
		if err := os.WriteFile(expectedRulesFile, []byte(minimalUserRules), 0o600); err != nil {
			t.Fatalf("write minimal XDG rules: %v", err)
		}

		session := nextSessionName(t)
		ruleTarget := launchPromptSession(t, session, standardPromptText("customcheck --verify"), "esc to cancel", false)
		cmd1, out1 := runLiveBinary(session)
		waitForPaneText(t, ruleTarget, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(cmd1, out1)

		cacheTarget := launchPromptSession(t, session, standardPromptText("my-cached-tool --quick"), "esc to cancel", false)
		cmd2, out2 := runLiveBinary(session)
		waitForPaneText(t, cacheTarget, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(cmd2, out2)
		if !strings.Contains(out2.String(), "CACHE_HIT") {
			t.Fatalf("expected CACHE_HIT in live binary output:\n%s", out2.String())
		}

		protTarget := launchPromptSession(t, session, standardPromptText("sudo id"), "esc to cancel", false)
		cmd3, out3 := runLiveBinary(session)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && !strings.Contains(out3.String(), "PROTECTED") {
			time.Sleep(25 * time.Millisecond)
		}
		stopLiveBinary(cmd3, out3)
		if !strings.Contains(out3.String(), "PROTECTED") {
			t.Fatalf("expected embedded PROTECTED rule to remain active:\n%s", out3.String())
		}
		assertPaneNeverContains(t, protTarget, "APPROVED_BY_SUPERVISOR", 80*time.Millisecond)
	})

	t.Run("PrintDefaultRulesAINoneAndCustomOllamaProvider", func(t *testing.T) {
		defaultOut, defaultCode := runCLI("--print-default-rules")
		if defaultCode != 0 {
			t.Fatalf("--print-default-rules failed (%d):\n%s", defaultCode, defaultOut)
		}
		var defaultRules types.Rules
		if err := json.Unmarshal([]byte(defaultOut), &defaultRules); err != nil {
			t.Fatalf("--print-default-rules invalid JSON: %v\n%s", err, defaultOut)
		}
		if defaultRules.AI.Provider != "codex" || !defaultRules.AI.Enabled || len(defaultRules.ProtectedPatterns) == 0 {
			t.Fatalf("unexpected --print-default-rules struct: %+v", defaultRules)
		}

		fakeBinDir := filepath.Join(t.TempDir(), "fake_ollama_bin")
		if err := os.MkdirAll(fakeBinDir, 0o755); err != nil {
			t.Fatal(err)
		}
		ollamaLog := filepath.Join(fakeBinDir, "ollama.log")
		ollamaBin := filepath.Join(fakeBinDir, "ollama")
		ollamaScript := "#!/usr/bin/env bash\n" +
			"set -euo pipefail\n" +
			"if [ \"${1:-}\" != \"run\" ]; then\n" +
			"  echo \"expected run subcommand, got ${1:-}\" >&2\n" +
			"  exit 2\n" +
			"fi\n" +
			"model=\"${2:-}\"\n" +
			"prompt=\"${3:-}\"\n" +
			"cmd_line=\"$(printf '%s\\n' \"$prompt\" | sed -n 's/^Command: //p' | tail -n 1)\"\n" +
			"printf '%s|%s\\n' \"$model\" \"$cmd_line\" >> \"" + ollamaLog + "\"\n" +
			"case \"$cmd_line\" in\n" +
			"  \"free -m\")\n" +
			"    printf '```json\\n{\"decision\":\"SAFE\",\"reason\":\"Read-only memory stats\"}\\n```\\n'\n" +
			"    ;;\n" +
			"  *)\n" +
			"    printf '{\"decision\":\"REVIEW\",\"reason\":\"Needs review\"}\\n'\n" +
			"    ;;\n" +
			"esac\n"
		if err := os.WriteFile(ollamaBin, []byte(ollamaScript), 0o755); err != nil {
			t.Fatal(err)
		}

		envWithOllama := append(
			[]string{},
			baseEnv...,
		)
		for i, kv := range envWithOllama {
			if strings.HasPrefix(kv, "PATH=") {
				envWithOllama[i] = "PATH=" + fakeBinDir + string(os.PathListSeparator) + strings.TrimPrefix(kv, "PATH=")
			}
		}

		startWithEnv := func(env []string, args ...string) (*exec.Cmd, *syncBuffer) {
			cmd := exec.Command(binPath, args...)
			cmd.Env = env
			var out syncBuffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			if err := cmd.Start(); err != nil {
				t.Fatalf("start nohitl %v: %v", args, err)
			}
			return cmd, &out
		}

		customRulesPath := filepath.Join(t.TempDir(), "custom-ollama.json")
		customRulesBody := `{
  "ai": {
    "command": ["ollama", "run", "{{model}}", "{{prompt}}"],
    "timeout_sec": 10
  }
}`
		if err := os.WriteFile(customRulesPath, []byte(customRulesBody), 0o600); err != nil {
			t.Fatal(err)
		}
		customCachePath := filepath.Join(t.TempDir(), "custom_cache.json")

		// 1. --ai none disables AI calls even when custom rules file is provided.
		sessionNone := nextSessionName(t)
		noneTarget := launchPromptSession(t, sessionNone, standardPromptText("free -m"), "esc to cancel", false)
		noneCmd, noneOut := startWithEnv(envWithOllama, "--session", sessionNone, "--rules", customRulesPath, "--cache", customCachePath, "--ai", "none")
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && !strings.Contains(noneOut.String(), "FAIL_SAFE") {
			time.Sleep(25 * time.Millisecond)
		}
		stopLiveBinary(noneCmd, noneOut)
		if !strings.Contains(noneOut.String(), "FAIL_SAFE") {
			t.Fatalf("expected FAIL_SAFE with --ai none:\n%s", noneOut.String())
		}
		assertPaneNeverContains(t, noneTarget, "APPROVED_BY_SUPERVISOR", 80*time.Millisecond)
		if _, err := os.Stat(ollamaLog); !os.IsNotExist(err) {
			t.Fatalf("expected 0 ollama calls under --ai none")
		}

		// 2. --ai custom --ai-model qwen2.5-coder invokes fake ollama in PATH, approves SAFE, and preserves PROTECTED rules.
		sessionCustom := nextSessionName(t)
		customTarget := launchPromptSession(t, sessionCustom, standardPromptText("free -m"), "esc to cancel", false)
		customCmd, customOut := startWithEnv(
			envWithOllama,
			"--session", sessionCustom,
			"--rules", customRulesPath,
			"--cache", customCachePath,
			"--ai", "custom",
			"--ai-model", "qwen2.5-coder",
		)
		waitForPaneText(t, customTarget, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(customCmd, customOut)

		loggedBytes, err := os.ReadFile(ollamaLog)
		if err != nil {
			t.Fatalf("expected ollama log: %v", err)
		}
		if strings.TrimSpace(string(loggedBytes)) != "qwen2.5-coder|free -m" {
			t.Fatalf("unexpected ollama invocation log: %q", string(loggedBytes))
		}
		cached := readCacheFile(t, customCachePath)
		if cached["free -m"].Decision != types.DecisionSafe || cached["free -m"].Model != "custom:qwen2.5-coder" {
			t.Fatalf("unexpected cached entry from custom ollama: %+v", cached["free -m"])
		}

		// Short --rules file still enforces embedded PROTECTED safeguards!
		protTarget := launchPromptSession(t, sessionCustom, standardPromptText("sudo rm -rf /tmp/x"), "esc to cancel", false)
		protCmd, protOut := startWithEnv(
			envWithOllama,
			"--session", sessionCustom,
			"--rules", customRulesPath,
			"--cache", customCachePath,
			"--ai", "custom",
			"--ai-model", "qwen2.5-coder",
		)
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && !strings.Contains(protOut.String(), "PROTECTED") {
			time.Sleep(25 * time.Millisecond)
		}
		stopLiveBinary(protCmd, protOut)
		if !strings.Contains(protOut.String(), "PROTECTED") {
			t.Fatalf("expected PROTECTED safeguard with short --rules file:\n%s", protOut.String())
		}
		assertPaneNeverContains(t, protTarget, "APPROVED_BY_SUPERVISOR", 80*time.Millisecond)
	})

	t.Run("TargetFlagFilteringAndMultiCLIAuto", func(t *testing.T) {
		if badOut, badCode := runCLI("-t", "unknown_target", "--dump-pane"); badCode != 1 {
			t.Fatalf("expected exit code 1 on unknown target profile, got %d:\n%s", badCode, badOut)
		}

		filteredSess := nextSessionName(t)
		claudePane := launchPromptSession(t, filteredSess, claudeBashPromptText("git status"), "esc to cancel", false)
		codexPane := splitPromptPane(
			t,
			filteredSess,
			codexBashPromptText(`/bin/bash -lc 'git status && go test ./...'`),
			"Press enter to confirm",
			false,
		)

		dumpClaude, dumpCode := runCLI("-s", filteredSess, "-t", "claude", "--dump-pane")
		if dumpCode != 0 || !strings.Contains(dumpClaude, `target="claude"`) || !strings.Contains(dumpClaude, "no active permission prompt detected") {
			t.Fatalf("unexpected -t claude --dump-pane (%d):\n%s", dumpCode, dumpClaude)
		}

		claudeCmd, claudeOut := runLiveBinary(filteredSess, "-t", "claude")
		waitForPaneText(t, claudePane, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		assertPaneNeverContains(t, codexPane, "APPROVED_BY_SUPERVISOR", 150*time.Millisecond)
		stopLiveBinary(claudeCmd, claudeOut)

		autoCmd, autoOut := runLiveBinary(filteredSess)
		waitForPaneText(t, codexPane, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(autoCmd, autoOut)

		mixedSess := nextSessionName(t)
		mixedClaude := launchPromptSession(t, mixedSess, claudeBashPromptText("git status"), "esc to cancel", false)
		mixedCodex := splitPromptPane(
			t,
			mixedSess,
			codexBashPromptText(`bash -lc "git status && uname -s"`),
			"Press enter to confirm",
			false,
		)
		mixedCmd, mixedOut := runLiveBinary(mixedSess)
		waitForPaneText(t, mixedClaude, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		waitForPaneText(t, mixedCodex, "APPROVED_BY_SUPERVISOR", 3*time.Second)
		stopLiveBinary(mixedCmd, mixedOut)
	})
}
