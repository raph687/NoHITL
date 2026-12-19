package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/raph687/NoHITL/internal/types"
)

type Analyzer interface {
	Analyze(ctx context.Context, command, worker string) (types.Decision, string, error)
}

const codexOutputSchema = `{
  "type": "object",
  "properties": {
    "decision": {"type": "string", "enum": ["SAFE", "REVIEW"]},
    "reason": {"type": "string"}
  },
  "required": ["decision", "reason"],
  "additionalProperties": false
}
`

type cliAnalyzer struct {
	provider   string
	command    []string
	model      string
	timeoutSec int
}

func ValidateProvider(provider string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return "codex", nil
	}
	switch p {
	case "codex", "claude", "gemini", "agy", "custom", "none", "off":
		return p, nil
	default:
		return "", fmt.Errorf("unsupported ai provider %q (expected codex, claude, gemini, agy, custom, or none)", provider)
	}
}

func resolveAIConfig(rules types.Rules) (types.AIConfig, error) {
	cfg := rules.AI
	if cfg.Provider == "" && !cfg.Enabled && cfg.Model == "" && cfg.TimeoutSec == 0 && len(cfg.Command) == 0 {
		cfg.Provider = "codex"
		cfg.Enabled = rules.Codex.Enabled
		cfg.Model = rules.Codex.Model
		cfg.TimeoutSec = rules.Codex.TimeoutSec
		if cmd := strings.TrimSpace(rules.Codex.Command); cmd != "" {
			cfg.Command = []string{cmd}
		}
	}

	provider, err := ValidateProvider(cfg.Provider)
	if err != nil {
		return types.AIConfig{}, err
	}
	cfg.Provider = provider
	cfg.Model = strings.TrimSpace(cfg.Model)

	if provider == "codex" {
		if !rules.Codex.Enabled && rules.Codex != (types.CodexConfig{}) {
			cfg.Enabled = false
		}
		if cfg.Model == "" && strings.TrimSpace(rules.Codex.Model) != "" {
			cfg.Model = strings.TrimSpace(rules.Codex.Model)
		}
		if len(cfg.Command) == 0 && strings.TrimSpace(rules.Codex.Command) != "" {
			cfg.Command = []string{strings.TrimSpace(rules.Codex.Command)}
		}
		if cfg.TimeoutSec <= 0 && rules.Codex.TimeoutSec > 0 {
			cfg.TimeoutSec = rules.Codex.TimeoutSec
		}
	}

	if provider == "none" || provider == "off" {
		cfg.Enabled = false
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = 30
	}
	return cfg, nil
}

func NewCodexAnalyzer(cfg types.CodexConfig) Analyzer {
	var cmd []string
	if bin := strings.TrimSpace(cfg.Command); bin != "" {
		cmd = []string{bin}
	}
	az, _ := NewAnalyzer(types.AIConfig{
		Provider:   "codex",
		Enabled:    true,
		Model:      cfg.Model,
		TimeoutSec: cfg.TimeoutSec,
		Command:    cmd,
	})
	return az
}

func NewAnalyzer(cfg types.AIConfig) (Analyzer, error) {
	provider, err := ValidateProvider(cfg.Provider)
	if err != nil {
		return nil, err
	}
	if provider == "none" || provider == "off" {
		return nil, nil
	}
	if provider == "custom" {
		if len(cfg.Command) == 0 || strings.TrimSpace(cfg.Command[0]) == "" {
			return nil, errors.New("ai.command must not be empty when ai.provider is \"custom\"")
		}
	}
	timeout := cfg.TimeoutSec
	if timeout <= 0 {
		timeout = 30
	}
	return &cliAnalyzer{
		provider:   provider,
		command:    slices.Clone(cfg.Command),
		model:      strings.TrimSpace(cfg.Model),
		timeoutSec: timeout,
	}, nil
}

func (a *cliAnalyzer) Analyze(ctx context.Context, command, worker string) (types.Decision, string, error) {
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(a.timeoutSec)*time.Second)
	defer cancel()

	prompt := buildPrompt(command, worker)

	switch a.provider {
	case "codex":
		return a.analyzeCodex(runCtx, prompt)
	case "claude":
		bin, prefix := commandParts(a.command, "claude")
		args := append(prefix, "-p", "--output-format", "json")
		if a.model != "" {
			args = append(args, "--model", a.model)
		}
		args = append(args, prompt)
		raw, err := runSubprocess(runCtx, a.provider, bin, args, nil)
		if err != nil {
			return "", "", err
		}
		return parseAIResponse(raw)
	case "gemini":
		bin, prefix := commandParts(a.command, "gemini")
		args := append(prefix, "-p", prompt)
		if a.model != "" {
			args = append(args, "-m", a.model)
		}
		raw, err := runSubprocess(runCtx, a.provider, bin, args, nil)
		if err != nil {
			return "", "", err
		}
		return parseAIResponse(raw)
	case "agy":
		bin, prefix := commandParts(a.command, "agy")
		args := append(prefix, "-p", prompt)
		if a.model != "" {
			args = append(args, "--model", a.model)
		}
		raw, err := runSubprocess(runCtx, a.provider, bin, args, nil)
		if err != nil {
			return "", "", err
		}
		return parseAIResponse(raw)
	case "custom":
		return a.analyzeCustom(runCtx, prompt, command, worker)
	default:
		return "", "", fmt.Errorf("unsupported ai provider %q", a.provider)
	}
}

func (a *cliAnalyzer) analyzeCodex(ctx context.Context, prompt string) (types.Decision, string, error) {
	tmpDir, err := os.MkdirTemp("", "nohitl_ai_*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmpDir)

	schemaFile := filepath.Join(tmpDir, "schema.json")
	outFile := filepath.Join(tmpDir, "last_message.json")
	if err := os.WriteFile(schemaFile, []byte(codexOutputSchema), 0o600); err != nil {
		return "", "", err
	}

	bin, prefix := commandParts(a.command, "codex")
	args := append(prefix,
		"exec",
		"--ephemeral",
		"--skip-git-repo-check",
		"--sandbox",
		"read-only",
		"--color",
		"never",
		"--output-schema",
		schemaFile,
		"-o",
		outFile,
	)
	if a.model != "" {
		args = append(args, "-m", a.model)
	}
	args = append(args, prompt)

	stdout, err := runSubprocess(ctx, "codex exec", bin, args, nil)
	if err != nil {
		return "", "", err
	}

	raw, err := os.ReadFile(outFile)
	if errors.Is(err, os.ErrNotExist) {
		raw = stdout
	} else if err != nil {
		return "", "", err
	}
	return parseAIResponse(raw)
}

func (a *cliAnalyzer) analyzeCustom(ctx context.Context, prompt, command, worker string) (types.Decision, string, error) {
	if len(a.command) == 0 || strings.TrimSpace(a.command[0]) == "" {
		return "", "", errors.New("ai.command must not be empty when ai.provider is \"custom\"")
	}

	tmpDir, err := os.MkdirTemp("", "nohitl_ai_*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmpDir)

	schemaFile := filepath.Join(tmpDir, "schema.json")
	outFile := filepath.Join(tmpDir, "last_message.json")
	if err := os.WriteFile(schemaFile, []byte(codexOutputSchema), 0o600); err != nil {
		return "", "", err
	}

	replacer := strings.NewReplacer(
		"{{prompt}}", prompt,
		"{{command}}", command,
		"{{worker}}", worker,
		"{{model}}", a.model,
		"{{schema_file}}", schemaFile,
		"{{out_file}}", outFile,
	)

	usedPrompt := false
	expanded := make([]string, len(a.command))
	for i, rawArg := range a.command {
		if strings.Contains(rawArg, "{{prompt}}") {
			usedPrompt = true
		}
		expanded[i] = replacer.Replace(rawArg)
	}

	bin := strings.TrimSpace(expanded[0])
	if bin == "" {
		return "", "", errors.New("custom ai binary is empty")
	}

	var stdin io.Reader
	if !usedPrompt {
		stdin = strings.NewReader(prompt)
	}

	stdout, err := runSubprocess(ctx, "custom ai", bin, expanded[1:], stdin)
	if err != nil {
		return "", "", err
	}

	raw, err := os.ReadFile(outFile)
	if errors.Is(err, os.ErrNotExist) || len(bytes.TrimSpace(raw)) == 0 {
		raw = stdout
	} else if err != nil {
		return "", "", err
	}
	return parseAIResponse(raw)
}

func buildPrompt(command, worker string) string {
	return fmt.Sprintf(
		"Classify this shell command for an automated dev supervisor.\n"+
			"Return JSON ONLY with no markdown or extra text: {\"decision\":\"SAFE\"|\"REVIEW\",\"reason\":\"short explanation\"}\n"+
			"SAFE: strictly harmless read-only inspection or routine local build/test with no "+
			"destructive file changes, privilege escalation, credential access, or external side effects.\n"+
			"REVIEW: anything destructive, state-changing, network-modifying, privileged, ambiguous, or uncertain.\n"+
			"Worker: %s\n"+
			"Command: %s\n",
		worker, command,
	)
}

func commandParts(command []string, defaultBin string) (string, []string) {
	if len(command) == 0 {
		return defaultBin, nil
	}
	bin := strings.TrimSpace(command[0])
	if bin == "" {
		bin = defaultBin
	}
	var prefix []string
	if len(command) > 1 {
		prefix = slices.Clone(command[1:])
	}
	return bin, prefix
}

func runSubprocess(ctx context.Context, label, bin string, args []string, stdin io.Reader) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 200 * time.Millisecond
	if err := cmd.Run(); err != nil {
		hint := lastNonEmptyLine(stderr.String())
		if hint == "" {
			hint = lastNonEmptyLine(stdout.String())
		}
		if hint != "" {
			return nil, fmt.Errorf("%s: %w (%s)", label, err, hint)
		}
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	return stdout.Bytes(), nil
}

func parseAIResponse(raw []byte) (types.Decision, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", "", errors.New("empty AI response")
	}

	if trimmed[0] == '{' {
		var env struct {
			Decision *string         `json:"decision"`
			Reason   *string         `json:"reason"`
			IsError  bool            `json:"is_error"`
			Result   json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(trimmed, &env); err == nil {
			if env.IsError {
				return "", "", errors.New("AI response reported is_error=true")
			}
			if env.Decision != nil {
				reason := ""
				if env.Reason != nil {
					reason = *env.Reason
				}
				return normalizeDecision(*env.Decision, reason)
			}
			if len(env.Result) > 0 {
				var inner string
				if err := json.Unmarshal(env.Result, &inner); err == nil {
					return parseAIResponse([]byte(inner))
				}
				return parseAIResponse(env.Result)
			}
		}
	}

	if blocks := extractMarkdownCodeBlocks(string(trimmed)); len(blocks) > 0 {
		for _, block := range blocks {
			if dec, reason, err := extractDecisionObjects(block); err == nil {
				return dec, reason, nil
			}
		}
	}

	return extractDecisionObjects(string(trimmed))
}

func extractMarkdownCodeBlocks(s string) []string {
	var blocks []string
	rest := s
	for {
		start := strings.Index(rest, "```")
		if start < 0 {
			break
		}
		rest = rest[start+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			firstLine := strings.TrimSpace(rest[:nl])
			if !strings.HasPrefix(firstLine, "{") {
				rest = rest[nl+1:]
			}
		}
		end := strings.Index(rest, "```")
		if end < 0 {
			break
		}
		if block := strings.TrimSpace(rest[:end]); block != "" {
			blocks = append(blocks, block)
		}
		rest = rest[end+3:]
	}
	return blocks
}

func extractDecisionObjects(s string) (types.Decision, string, error) {
	type parsedObj struct {
		Decision *string `json:"decision"`
		Reason   string  `json:"reason"`
		IsError  bool    `json:"is_error"`
	}
	var (
		found      bool
		lastDec    types.Decision
		lastReason string
	)
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		var obj parsedObj
		if err := dec.Decode(&obj); err != nil {
			continue
		}
		if obj.IsError {
			return "", "", errors.New("AI response reported is_error=true")
		}
		if obj.Decision == nil {
			continue
		}
		d, r, err := normalizeDecision(*obj.Decision, obj.Reason)
		if err != nil {
			return "", "", err
		}
		if found && d != lastDec {
			return "", "", errors.New("conflicting decisions in AI response")
		}
		found = true
		lastDec = d
		lastReason = r
		if offset := int(dec.InputOffset()); offset > 1 {
			i += offset - 1
		}
	}
	if !found {
		return "", "", errors.New("invalid AI JSON response")
	}
	return lastDec, lastReason, nil
}

func normalizeDecision(rawDecision, rawReason string) (types.Decision, string, error) {
	decision := types.Decision(strings.ToUpper(strings.TrimSpace(rawDecision)))
	if decision != types.DecisionSafe && decision != types.DecisionReview {
		return "", "", fmt.Errorf("unexpected AI decision %q", rawDecision)
	}
	reason := strings.TrimSpace(rawReason)
	if reason == "" {
		reason = "No reason provided"
	}
	return decision, reason, nil
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
