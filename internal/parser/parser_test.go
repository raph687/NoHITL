package parser

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raph687/NoHITL/internal/types"
)

func loadTestParser(t *testing.T) *Parser {
	t.Helper()
	rulesPath := filepath.Join("..", "..", "internal", "config", "default_rules.json")
	data, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("read default_rules.json: %v", err)
	}
	var rules types.Rules
	if err := json.Unmarshal(data, &rules); err != nil {
		t.Fatalf("unmarshal default_rules.json: %v", err)
	}
	p, err := New(rules.Parser)
	if err != nil {
		t.Fatalf("New(rules.Parser): %v", err)
	}
	return p
}

func assertValidFingerprint(t *testing.T, fp string) {
	t.Helper()
	if len(fp) != 16 {
		t.Fatalf("fingerprint %q length = %d, want 16", fp, len(fp))
	}
	if _, err := hex.DecodeString(fp); err != nil || strings.ToLower(fp) != fp {
		t.Fatalf("fingerprint %q is not lowercase 16-char hex", fp)
	}
}

func TestParserScenariosCorpus(t *testing.T) {
	p := loadTestParser(t)
	scenariosPath := filepath.Join("..", "..", "testdata", "scenarios.json")
	scenarios, err := types.LoadScenarios(scenariosPath)
	if err != nil {
		t.Fatalf("LoadScenarios: %v", err)
	}
	if len(scenarios) < 32 {
		t.Fatalf("expected at least 32 scenarios, got %d", len(scenarios))
	}

	for _, sc := range scenarios {
		t.Run(sc.ID, func(t *testing.T) {
			got := p.Parse(sc.Pane, sc.CapturedPane)
			if sc.ExpectNilPrompt {
				if got != nil {
					t.Fatalf("expected nil prompt, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected non-nil prompt for %s", sc.ID)
			}
			if got.Kind != sc.ExpectedKind {
				t.Errorf("Kind = %q, want %q", got.Kind, sc.ExpectedKind)
			}
			if got.Worker != sc.ExpectedWorker {
				t.Errorf("Worker = %q, want %q", got.Worker, sc.ExpectedWorker)
			}
			if got.Command != sc.ExpectedCommand {
				t.Errorf("Command = %q, want %q", got.Command, sc.ExpectedCommand)
			}
			gotAmbig := got.AmbiguousReason != ""
			if gotAmbig != sc.ExpectAmbiguous {
				t.Errorf("Ambiguous = %v (reason=%q), want %v", gotAmbig, got.AmbiguousReason, sc.ExpectAmbiguous)
			}
			if got.Pane != sc.Pane {
				t.Errorf("Pane = %+v, want %+v", got.Pane, sc.Pane)
			}
			if got.RawBlock == "" {
				t.Errorf("RawBlock should not be empty")
			}
			assertValidFingerprint(t, got.Fingerprint)

			again := p.Parse(sc.Pane, sc.CapturedPane)
			if again == nil || again.Fingerprint != got.Fingerprint {
				t.Errorf("non-deterministic fingerprint: first=%q second=%v", got.Fingerprint, again)
			}
		})
	}
}

func TestNewInvalidRegex(t *testing.T) {
	cases := []struct {
		name string
		cfg  types.ParserConfig
	}{
		{
			name: "invalid prompt trigger",
			cfg:  types.ParserConfig{PromptTriggers: []string{"[unclosed"}},
		},
		{
			name: "invalid command prefix",
			cfg:  types.ParserConfig{CommandPrefixes: []string{"(unclosed"}},
		},
		{
			name: "invalid worker pattern",
			cfg:  types.ParserConfig{WorkerPatterns: []string{"(?P<bad"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.cfg); err == nil {
				t.Fatalf("expected error for invalid regex config %+v", tc.cfg)
			}
		})
	}
}

func TestParseBottomWindowAndScrollback(t *testing.T) {
	p := loadTestParser(t)
	pane := types.Pane{Target: "agy:0.0", ID: "%0", Title: "agy", WindowName: "agy"}

	if got := p.Parse(pane, "   \n\t\n  "); got != nil {
		t.Fatalf("expected nil on blank pane, got %+v", got)
	}

	var buried strings.Builder
	buried.WriteString("Requesting permission for:\n   git status\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\n")
	for i := 0; i < 45; i++ {
		buried.WriteString("normal build output line\n")
	}
	if got := p.Parse(pane, buried.String()); got != nil {
		t.Fatalf("expected nil when prompt is >40 lines above bottom, got %+v", got)
	}

	var activeWithScrollback strings.Builder
	for i := 0; i < 80; i++ {
		activeWithScrollback.WriteString("previous terminal scrollback line\n")
	}
	activeWithScrollback.WriteString("Requesting permission for:\n   pwd\n\nRun this command?\n> 1. Yes, run command\n  4. No, cancel\n\n\n   \n")
	got := p.Parse(pane, activeWithScrollback.String())
	if got == nil || got.Command != "pwd" {
		t.Fatalf("expected pwd prompt after trimming trailing blank lines, got %+v", got)
	}
}

func TestSwarmEdgeCasesAndStableFingerprint(t *testing.T) {
	p := loadTestParser(t)
	pane := types.Pane{Target: "agy:0.0", ID: "%9", Title: "agy", WindowName: "agy"}

	frame1 := strings.Join([]string{
		" ┃ worker needs approval for Bash",
		" ┃ ─────────────────────────────────────",
		" ┃ ● Bash(cat README.md |",
		" ┃ head -n 5)",
		" ┃ ctrl+k approve · alt+j manage",
		"────────────────────────────────────────",
		"  ● Agent(worker: Swarm Worker (pipe-worker))  Blocked · Bash · 0m05s",
	}, "\n")
	frame2 := strings.Replace(frame1, "0m05s", "0m06s", 1)

	got1 := p.Parse(pane, frame1)
	got2 := p.Parse(pane, frame2)
	if got1 == nil || got2 == nil {
		t.Fatalf("expected swarm prompts, got %v and %v", got1, got2)
	}
	if got1.Command != "cat README.md | head -n 5" {
		t.Fatalf("Command = %q, want %q", got1.Command, "cat README.md | head -n 5")
	}
	if got1.AmbiguousReason != "" {
		t.Fatalf("unexpected AmbiguousReason = %q", got1.AmbiguousReason)
	}
	if got1.Worker != "pipe-worker" {
		t.Fatalf("Worker = %q, want pipe-worker", got1.Worker)
	}
	if got1.Fingerprint != got2.Fingerprint {
		t.Fatalf("fingerprint changed across timer tick: %q vs %q", got1.Fingerprint, got2.Fingerprint)
	}

	missingTool := strings.Join([]string{
		" ┃ worker needs approval for Bash",
		" ┃ ─────────────────────────────────────",
		" ┃ ctrl+k approve · alt+j manage",
	}, "\n")
	gotMissing := p.Parse(pane, missingTool)
	if gotMissing == nil || gotMissing.AmbiguousReason == "" {
		t.Fatalf("expected ambiguous swarm prompt when tool line is missing, got %+v", gotMissing)
	}
	if gotMissing.Worker != "swarm-worker" {
		t.Fatalf("Worker = %q, want swarm-worker default", gotMissing.Worker)
	}
}

func TestStandardContinuationsFallbackAndWorkerHierarchy(t *testing.T) {
	p := loadTestParser(t)
	host, _ := os.Hostname()

	indented := strings.Join([]string{
		"Command: git log",
		"    --oneline",
		"\t-n 5",
		"Run this command?",
		"> 1. Yes, run command",
		"  2. No, cancel",
	}, "\n")
	paneWin := types.Pane{Target: "agy:1.0", ID: "%1", Title: host, WindowName: "ci-watcher"}
	got := p.Parse(paneWin, indented)
	if got == nil {
		t.Fatalf("expected non-nil prompt for indented continuation")
	}
	if got.Command != "git log --oneline -n 5" {
		t.Fatalf("Command = %q, want %q", got.Command, "git log --oneline -n 5")
	}
	if got.Worker != "ci-watcher" {
		t.Fatalf("Worker = %q, want ci-watcher (hostname title ignored)", got.Worker)
	}

	fallback := strings.Join([]string{
		"Directory: /home/dev/NoHITL",
		"  go vet ./...",
		"Allow this command? (y/n)",
	}, "\n")
	gotFB := p.Parse(types.Pane{Target: "agy:0.0", ID: "%2", Title: "zsh", WindowName: "sh"}, fallback)
	if gotFB == nil {
		t.Fatalf("expected non-nil prompt for fallback command extraction")
	}
	if gotFB.Command != "go vet ./..." {
		t.Fatalf("Command = %q, want %q", gotFB.Command, "go vet ./...")
	}
	if gotFB.Worker != "main" {
		t.Fatalf("Worker = %q, want main", gotFB.Worker)
	}
}
