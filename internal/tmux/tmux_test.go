package tmux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeTmux(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "tmux")
	script := "#!/usr/bin/env bash\nset -euo pipefail\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake tmux: %v", err)
	}
	return bin
}

func TestExecClientListPanes(t *testing.T) {
	bin := writeFakeTmux(t, `
if [[ "$1" == "list-panes" ]]; then
  if [[ "$4" == "missing" ]]; then
    echo "can't find window: missing" >&2
    exit 1
  fi
  printf 'agy:0.0\t%%0\tagy\tmain\t$1:1700000000\n'
  printf 'agy:0.1\t%%1\tswarm-2\tworkers\t$1:1700000000\n'
  exit 0
fi
exit 1
`)
	c := newExecClientWithBin(bin, 2*time.Second)

	panes, err := c.ListPanes("agy")
	if err != nil {
		t.Fatalf("ListPanes error: %v", err)
	}
	if len(panes) != 2 {
		t.Fatalf("expected 2 panes, got %d", len(panes))
	}
	if panes[0].Target != "agy:0.0" || panes[0].ID != "%0" || panes[1].Title != "swarm-2" || panes[0].SessionKey != "$1:1700000000" {
		t.Fatalf("unexpected panes: %+v", panes)
	}

	empty, err := c.ListPanes("missing")
	if err != nil {
		t.Fatalf("expected nil error for missing session, got %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected 0 panes for missing session, got %d", len(empty))
	}
}

func TestExecClientCaptureAndSendKeys(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "args.txt")
	bin := writeFakeTmux(t, `
printf '%s\n' "$*" >> "`+argsLog+`"
if [[ "$1" == "capture-pane" ]]; then
  printf '\033[1;32mRequesting permission for:\033[0m\n  git status\n'
  exit 0
fi
if [[ "$1" == "send-keys" ]]; then
  exit 0
fi
exit 1
`)
	c := newExecClientWithBin(bin, 2*time.Second)

	out, err := c.CapturePane("agy:0.0", 5)
	if err != nil {
		t.Fatalf("CapturePane error: %v", err)
	}
	if strings.Contains(out, "\033[") || !strings.Contains(out, "Requesting permission for:") {
		t.Fatalf("expected ANSI-stripped capture output, got %q", out)
	}

	if err := c.SendKeys("agy:0.0", nil); err == nil {
		t.Fatalf("expected error on empty keys")
	}
	if err := c.SendKeys("agy:0.0", []string{"C-k"}); err != nil {
		t.Fatalf("SendKeys error: %v", err)
	}

	logged, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	text := string(logged)
	if !strings.Contains(text, "capture-pane -t agy:0.0 -p -S -20") {
		t.Fatalf("expected capture-pane minimum -20 lines, got %q", text)
	}
	if !strings.Contains(text, "send-keys -t agy:0.0 C-k") {
		t.Fatalf("expected send-keys C-k, got %q", text)
	}
}

func TestExecClientListSessions(t *testing.T) {
	bin := writeFakeTmux(t, `
if [[ "$1" == "list-sessions" && "$2" == "-F" && "$3" == "#{session_name}" ]]; then
  case "${FAKE_TMUX_MODE:-ok}" in
    ok)
      printf 'agy\ndev\ncodex-work\n'
      exit 0
      ;;
    noserver)
      echo "no server running on /tmp/tmux-1000/default" >&2
      exit 1
      ;;
    nosock)
      echo "error connecting to /tmp/tmux-1000/default (No such file or directory)" >&2
      exit 1
      ;;
    perm)
      echo "error connecting to /tmp/tmux-1000/default (Permission denied)" >&2
      exit 1
      ;;
  esac
fi
exit 1
`)
	c := newExecClientWithBin(bin, 2*time.Second)

	t.Setenv("FAKE_TMUX_MODE", "ok")
	sessions, err := c.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions error: %v", err)
	}
	if len(sessions) != 3 || sessions[0] != "agy" || sessions[1] != "dev" || sessions[2] != "codex-work" {
		t.Fatalf("unexpected sessions: %v", sessions)
	}

	for _, mode := range []string{"noserver", "nosock"} {
		t.Setenv("FAKE_TMUX_MODE", mode)
		empty, err := c.ListSessions()
		if err != nil {
			t.Fatalf("mode %s: expected nil error when no server running, got %v", mode, err)
		}
		if len(empty) != 0 {
			t.Fatalf("mode %s: expected empty slice, got %v", mode, empty)
		}
	}

	t.Setenv("FAKE_TMUX_MODE", "perm")
	if _, err := c.ListSessions(); err == nil {
		t.Fatalf("expected error on permission denied")
	}
}

func TestExecClientTimeout(t *testing.T) {
	bin := writeFakeTmux(t, `sleep 2`)
	c := newExecClientWithBin(bin, 80*time.Millisecond)
	if _, err := c.ListPanes("agy"); err == nil {
		t.Fatalf("expected timeout error")
	}
}
