package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raph687/NoHITL/internal/types"
)

type stubTmuxClient struct {
	sessions    []string
	sessionsErr error
	lastSession string
	panes       []types.Pane
	captured    string
}

func (s *stubTmuxClient) ListSessions() ([]string, error) {
	if s.sessionsErr != nil {
		return nil, s.sessionsErr
	}
	return s.sessions, nil
}

func (s *stubTmuxClient) ListPanes(session string) ([]types.Pane, error) {
	s.lastSession = session
	return s.panes, nil
}

func (s *stubTmuxClient) CapturePane(target string, lines int) (string, error) {
	return s.captured, nil
}

func (s *stubTmuxClient) SendKeys(target string, keys []string) error {
	return nil
}

func TestCLIVersionHelpCacheSafeAndRuleSafe(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := run([]string{"--version"}, &stdout, &stderr); rc != 0 {
		t.Fatalf("expected --version exit 0, got %d (stderr=%q)", rc, stderr.String())
	}
	if !strings.Contains(stdout.String(), "dev") {
		t.Fatalf("expected version dev in %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--help"}, &stdout, &stderr); rc != 0 {
		t.Fatalf("expected --help exit 0, got %d", rc)
	}
	helpText := stdout.String() + stderr.String()
	if !strings.Contains(helpText, "NoHITL (Not Only Human in the Loop) — tmux permission supervisor for coding CLIs") {
		t.Fatalf("expected CLI-agnostic header in help output: %q", helpText)
	}
	if !strings.Contains(helpText, "Usage: nohitl [flags] [session]") {
		t.Fatalf("expected positional [session] in usage: %q", helpText)
	}
	for _, flagName := range []string{
		"-s", "--session", "-t", "--target", "--list-sessions", "--rules", "--cache",
		"--ai", "--ai-model", "--print-default-rules",
		"--dry-run", "--full-auto", "--no-ai", "--dump-pane",
		"--cache-safe", "--rule-safe", "--version",
	} {
		if !strings.Contains(helpText, flagName) {
			t.Fatalf("missing %s in help output: %q", flagName, helpText)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--print-default-rules"}, &stdout, &stderr); rc != 0 {
		t.Fatalf("--print-default-rules failed: rc=%d err=%q", rc, stderr.String())
	}
	var printed types.Rules
	if err := json.Unmarshal(stdout.Bytes(), &printed); err != nil {
		t.Fatalf("--print-default-rules invalid JSON: %v\n%s", err, stdout.String())
	}
	if printed.AI.Provider != "codex" || !printed.AI.Enabled || len(printed.ProtectedPatterns) == 0 {
		t.Fatalf("unexpected --print-default-rules content: %+v", printed)
	}
	if printed.Target != "auto" || len(printed.Targets) < 3 {
		t.Fatalf("expected target=auto and >=3 built-in targets in --print-default-rules, got target=%q targets=%d", printed.Target, len(printed.Targets))
	}

	dir := t.TempDir()
	cachePath := filepath.Join(dir, "cache.json")
	rulesPath := filepath.Join(dir, "rules.json")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "xdg-cache"))

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--ai", "invalid-provider", "--cache-safe", "uptime"}, &stdout, &stderr); rc == 0 {
		t.Fatalf("expected invalid --ai provider to fail")
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--ai", "custom", "--cache-safe", "uptime"}, &stdout, &stderr); rc == 0 {
		t.Fatalf("expected --ai custom without ai.command to fail")
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--cache", cachePath, "--cache-safe", "uptime"}, &stdout, &stderr); rc != 0 {
		t.Fatalf("--cache-safe uptime failed: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--cache", cachePath, "--cache-safe", "sudo rm -rf /"}, &stdout, &stderr); rc == 0 {
		t.Fatalf("expected protected --cache-safe to fail with non-zero exit")
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--rule-safe", `^custombuild\s+check$`}, &stdout, &stderr); rc != 0 {
		t.Fatalf("--rule-safe failed: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := run([]string{"--rules", rulesPath, "--rule-safe", `^sudo\b`}, &stdout, &stderr); rc == 0 {
		t.Fatalf("expected protected --rule-safe to fail with non-zero exit")
	}
}

func TestCLISessionShorthandPositionalAndListSessions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg-config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "xdg-cache"))

	var stdout, stderr bytes.Buffer

	// --list-sessions with active sessions
	tm := &stubTmuxClient{sessions: []string{"agy", "dev", "claude-code"}}
	if rc := runWithTmux([]string{"--list-sessions"}, &stdout, &stderr, tm); rc != 0 {
		t.Fatalf("--list-sessions failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if got := stdout.String(); got != "agy\ndev\nclaude-code\n" {
		t.Fatalf("unexpected --list-sessions output: %q", got)
	}

	// --list-sessions with no active sessions
	stdout.Reset()
	stderr.Reset()
	tmEmpty := &stubTmuxClient{sessions: []string{}}
	if rc := runWithTmux([]string{"--list-sessions"}, &stdout, &stderr, tmEmpty); rc != 0 {
		t.Fatalf("--list-sessions empty failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if !strings.Contains(strings.ToLower(stdout.String()), "no active tmux sessions") {
		t.Fatalf("expected informative empty message, got %q", stdout.String())
	}

	// --list-sessions error
	stdout.Reset()
	stderr.Reset()
	tmErr := &stubTmuxClient{sessionsErr: errors.New("socket permission denied")}
	if rc := runWithTmux([]string{"--list-sessions"}, &stdout, &stderr, tmErr); rc != 1 {
		t.Fatalf("expected --list-sessions error rc=1, got %d", rc)
	}

	// -s custom_sess
	stdout.Reset()
	stderr.Reset()
	tmShort := &stubTmuxClient{
		panes:    []types.Pane{{Target: "custom_sess:0.0", ID: "%0", Title: "claude", WindowName: "main"}},
		captured: "$ echo ready\n",
	}
	if rc := runWithTmux([]string{"-s", "custom_sess", "--dump-pane"}, &stdout, &stderr, tmShort); rc != 0 {
		t.Fatalf("-s custom_sess --dump-pane failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if tmShort.lastSession != "custom_sess" {
		t.Fatalf("expected session custom_sess via -s, got %q", tmShort.lastSession)
	}

	// positional session: nohitl [flags] custom_sess
	stdout.Reset()
	stderr.Reset()
	tmPos := &stubTmuxClient{
		panes:    []types.Pane{{Target: "pos_sess:0.0", ID: "%0", Title: "codex", WindowName: "main"}},
		captured: "$ echo ready\n",
	}
	if rc := runWithTmux([]string{"--dump-pane", "pos_sess"}, &stdout, &stderr, tmPos); rc != 0 {
		t.Fatalf("positional session --dump-pane failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if tmPos.lastSession != "pos_sess" {
		t.Fatalf("expected positional session pos_sess, got %q", tmPos.lastSession)
	}

	// >1 positional arguments -> exit code 2
	stdout.Reset()
	stderr.Reset()
	if rc := runWithTmux([]string{"sess1", "sess2"}, &stdout, &stderr, tmPos); rc != 2 {
		t.Fatalf("expected exit code 2 for >1 positional args, got %d", rc)
	}
	if !strings.Contains(stderr.String(), "Usage: nohitl [flags] [session]") {
		t.Fatalf("expected usage on stderr for >1 positional args, got %q", stderr.String())
	}

	// both -s and positional argument -> exit code 2
	stdout.Reset()
	stderr.Reset()
	if rc := runWithTmux([]string{"-s", "sess1", "sess2"}, &stdout, &stderr, tmPos); rc != 2 {
		t.Fatalf("expected exit code 2 when both -s and positional session provided, got %d", rc)
	}

	// -t claude --dump-pane detects claude prompt while -t codex ignores it
	claudeDump := &stubTmuxClient{
		panes:    []types.Pane{{Target: "dev:0.0", ID: "%0", Title: "claude", WindowName: "claude"}},
		captured: "────────────────────────────────────────\n Bash command\n\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n git status\n╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌\n\n Do you want to proceed?\n ❯ 1. Yes\n   4. No\n\n tab to amend · esc to cancel\n",
	}
	stdout.Reset()
	stderr.Reset()
	if rc := runWithTmux([]string{"-t", "claude", "--dump-pane", "dev"}, &stdout, &stderr, claudeDump); rc != 0 {
		t.Fatalf("-t claude --dump-pane failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if !strings.Contains(stdout.String(), `target="claude"`) || !strings.Contains(stdout.String(), `cmd="git status"`) {
		t.Fatalf("expected claude prompt detected with -t claude, got %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runWithTmux([]string{"--target", "codex", "--dump-pane", "dev"}, &stdout, &stderr, claudeDump); rc != 0 {
		t.Fatalf("--target codex --dump-pane failed: rc=%d stderr=%q", rc, stderr.String())
	}
	if !strings.Contains(stdout.String(), "no active permission prompt detected") {
		t.Fatalf("expected claude prompt ignored with --target codex, got %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runWithTmux([]string{"-t", "unknown-cli", "--dump-pane", "dev"}, &stdout, &stderr, claudeDump); rc != 1 {
		t.Fatalf("expected rc=1 for unknown --target, got %d", rc)
	}
}
