package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWriteLog(t *testing.T) {
	var buf bytes.Buffer
	ts := time.Date(2026, 12, 17, 14, 5, 9, 0, time.UTC)
	WriteLog(&buf, ts, "STATUS", Cyan, "hello world")
	got := buf.String()
	if !strings.Contains(got, "[14:05:09]") || !strings.Contains(got, "[STATUS      ]") || !strings.Contains(got, "hello world\n") {
		t.Fatalf("unexpected log output: %q", got)
	}
}

func TestKeyReaderSequenceParsing(t *testing.T) {
	input := "aGyPrSq\r\n\x1b[D\x1b[C\x1ba\x1b"
	kr := NewReaderKeySource(strings.NewReader(input))
	defer kr.Close()

	want := []string{"a", "g", "y", "p", "r", "s", "q", "ENTER", "ENTER", "LEFT", "RIGHT", "ESC", "a", "ESC"}
	for i, w := range want {
		got := kr.ReadKey(50 * time.Millisecond)
		if got != w {
			t.Fatalf("step %d: got %q, want %q", i, got, w)
		}
	}
	if extra := kr.ReadKey(10 * time.Millisecond); extra != "" {
		t.Fatalf("expected empty after EOF, got %q", extra)
	}
}

func TestNewKeyReaderNonTTY(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()

	kr, err := NewKeyReader(r)
	if err != nil {
		t.Fatalf("NewKeyReader error: %v", err)
	}
	defer kr.Close()

	if kr.IsTTY() {
		t.Fatalf("expected pipe not to be a TTY")
	}
	if got := kr.ReadKey(10 * time.Millisecond); got != "" {
		t.Fatalf("expected non-TTY ReadKey to return empty, got %q", got)
	}
}

func TestPanelLifecycleAndHeader(t *testing.T) {
	var buf bytes.Buffer
	cols, rows := 80, 24
	panel := NewPanel(&buf, true, func() (int, int) { return cols, rows })

	if panel.Active() {
		t.Fatalf("panel should not start active")
	}
	panel.Setup()
	if !panel.Active() {
		t.Fatalf("panel should be active after Setup")
	}
	if !strings.Contains(buf.String(), "\033[2J\033[5;24r\033[5;1H") {
		t.Fatalf("unexpected setup sequence: %q", buf.String())
	}

	buf.Reset()
	panel.DrawStatus(PanelStatus{
		Session:        "agy",
		ConnectedPanes: 2,
		Approved:       3,
		HumanReview:    1,
		CodexCalls:     2,
		CacheHits:      4,
	})
	drawn := buf.String()
	for _, sub := range []string{
		"NoHITL",
		"session=",
		"agy",
		"CONNECTED (2 panes)",
		"SAFE AUTO",
		"ok:3 rev:1 ai:2 cache:4",
		"Terminal 1:",
		"tmux new -As agy",
		"(then run your coding CLI: agy, claude, codex, ...)",
		"[a]",
		"[g]",
		"[y]",
		"[p]",
		"[r]",
		"[s]",
		"[q]",
		strings.Repeat("─", 80),
	} {
		if !strings.Contains(drawn, sub) {
			t.Fatalf("missing %q in drawn panel: %q", sub, drawn)
		}
	}

	buf.Reset()
	panel.DrawStatus(PanelStatus{Session: "agy", ConnectedPanes: 0, Paused: true})
	waitingDrawn := buf.String()
	if !strings.Contains(waitingDrawn, "WAITING") || !strings.Contains(waitingDrawn, "PAUSED") {
		t.Fatalf("expected WAITING and PAUSED in panel: %q", waitingDrawn)
	}

	buf.Reset()
	cols, rows = 100, 30
	panel.Resize()
	if !strings.Contains(buf.String(), "\0337\033[5;30r\0338") {
		t.Fatalf("unexpected resize sequence: %q", buf.String())
	}

	buf.Reset()
	panel.Teardown()
	if panel.Active() {
		t.Fatalf("panel should be inactive after Teardown")
	}
	if !strings.Contains(buf.String(), "\033[r\033[30;1H\n") {
		t.Fatalf("unexpected teardown sequence: %q", buf.String())
	}
}

func TestRunPrefixSlider(t *testing.T) {
	var out bytes.Buffer
	tokens := []string{"make", "test", "PKG=./..."}

	keys := NewReaderKeySource(strings.NewReader("\x1b[C\x1b[C\x1b[D\r"))
	res, ok := RunPrefixSlider(&out, keys, tokens, func() bool { return true })
	if !ok {
		t.Fatalf("expected slider confirmation")
	}
	if res.PrefixLen != 2 || res.PrefixCmd != "make test" || res.Preview != "make test *" {
		t.Fatalf("unexpected slider result: %+v", res)
	}
	if !strings.HasPrefix(res.Regex, `^make\s+test`) {
		t.Fatalf("unexpected regex: %q", res.Regex)
	}

	cancelKeys := NewReaderKeySource(strings.NewReader("\x1b"))
	if _, ok := RunPrefixSlider(&out, cancelKeys, tokens, nil); ok {
		t.Fatalf("expected ESC to cancel slider")
	}
}
