package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raph687/NoHITL/internal/types"
)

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
	for _, flagName := range []string{
		"--session", "--rules", "--cache",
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
	if printed.AI.Provider != "codex" || !printed.AI.Enabled || len(printed.ProtectedPatterns) == 0 || len(printed.EnterpriseMarkers) == 0 {
		t.Fatalf("unexpected --print-default-rules content: %+v", printed)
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
