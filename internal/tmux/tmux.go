package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/raph687/NoHITL/internal/parser"
	"github.com/raph687/NoHITL/internal/types"
)

const listPanesFormat = "#{session_name}:#{window_index}.#{pane_index}\t#{pane_id}\t#{pane_title}\t#{window_name}\t#{session_id}:#{session_created}"

type Client interface {
	ListSessions() ([]string, error)
	ListPanes(session string) ([]types.Pane, error)
	CapturePane(target string, lines int) (string, error)
	SendKeys(target string, keys []string) error
}

type execClient struct {
	bin     string
	timeout time.Duration
}

func NewExecClient(timeout time.Duration) Client {
	return newExecClientWithBin("tmux", timeout)
}

func newExecClientWithBin(bin string, timeout time.Duration) Client {
	if strings.TrimSpace(bin) == "" {
		bin = "tmux"
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &execClient{bin: bin, timeout: timeout}
}

func (c *execClient) ListSessions() ([]string, error) {
	out, stderr, err := c.run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && isNoServerStderr(stderr) {
			return []string{}, nil
		}
		return nil, wrapCmdErr("list-sessions", stderr, err)
	}

	sessions := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			sessions = append(sessions, name)
		}
	}
	return sessions, nil
}

func isNoServerStderr(stderr string) bool {
	lower := strings.ToLower(strings.TrimSpace(stderr))
	if lower == "" {
		return true
	}
	if strings.Contains(lower, "permission denied") {
		return false
	}
	return strings.Contains(lower, "no server running") ||
		strings.Contains(lower, "error connecting to") ||
		strings.Contains(lower, "failed to connect") ||
		strings.Contains(lower, "no sessions")
}

func (c *execClient) ListPanes(session string) ([]types.Pane, error) {
	out, _, err := c.run("list-panes", "-s", "-t", session, "-F", listPanesFormat)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, nil
		}
		return nil, err
	}

	var panes []types.Pane
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 4 {
			continue
		}
		var sessionKey string
		if len(parts) >= 5 {
			sessionKey = strings.TrimSpace(parts[4])
		}
		panes = append(panes, types.Pane{
			Target:     strings.TrimSpace(parts[0]),
			ID:         strings.TrimSpace(parts[1]),
			Title:      strings.TrimSpace(parts[2]),
			WindowName: strings.TrimSpace(parts[3]),
			SessionKey: sessionKey,
		})
	}
	return panes, nil
}

func (c *execClient) CapturePane(target string, lines int) (string, error) {
	if lines < 20 {
		lines = 20
	}
	out, stderr, err := c.run("capture-pane", "-t", target, "-p", "-S", fmt.Sprintf("-%d", lines))
	if err != nil {
		return "", wrapCmdErr("capture-pane", stderr, err)
	}
	return parser.StripANSI(out), nil
}

func (c *execClient) SendKeys(target string, keys []string) error {
	if len(keys) == 0 {
		return errors.New("no keys specified")
	}
	args := make([]string, 0, 3+len(keys))
	args = append(args, "send-keys", "-t", target)
	args = append(args, keys...)
	_, stderr, err := c.run(args...)
	if err != nil {
		return wrapCmdErr("send-keys", stderr, err)
	}
	return nil
}

func (c *execClient) run(args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 100 * time.Millisecond
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", stderr.String(), fmt.Errorf("tmux %s: %w", firstArg(args), ctx.Err())
	}
	return stdout.String(), stderr.String(), err
}

func wrapCmdErr(subcmd, stderr string, err error) error {
	msg := strings.TrimSpace(stderr)
	if msg != "" {
		return fmt.Errorf("tmux %s: %w (%s)", subcmd, err, msg)
	}
	return fmt.Errorf("tmux %s: %w", subcmd, err)
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
