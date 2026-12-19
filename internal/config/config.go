package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/raph687/NoHITL/internal/types"
)

//go:embed default_rules.json
var defaultRulesJSON []byte

func DefaultRulesPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "nohitl", "rules.json")
	}
	return filepath.Join(homeDir(), ".config", "nohitl", "rules.json")
}

func DefaultCachePath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(xdg, "nohitl", "cache.json")
	}
	return filepath.Join(homeDir(), ".cache", "nohitl", "cache.json")
}

func DefaultRulesJSON() []byte {
	return slices.Clone(defaultRulesJSON)
}

func EmbeddedRules() (types.Rules, error) {
	var rules types.Rules
	if err := json.Unmarshal(defaultRulesJSON, &rules); err != nil {
		return types.Rules{}, err
	}
	return rules, nil
}

func Load(explicitRulesPath string) (types.Rules, string, error) {
	embedded, err := EmbeddedRules()
	if err != nil {
		return types.Rules{}, "", err
	}

	if explicitRulesPath != "" {
		data, err := os.ReadFile(explicitRulesPath)
		if err != nil {
			return types.Rules{}, "", err
		}
		return mergeRules(embedded, explicitRulesPath, data)
	}

	savePath := DefaultRulesPath()
	data, err := os.ReadFile(savePath)
	if errors.Is(err, os.ErrNotExist) {
		return embedded, savePath, nil
	}
	if err != nil {
		return types.Rules{}, "", err
	}
	return mergeRules(embedded, savePath, data)
}

func mergeRules(embedded types.Rules, savePath string, data []byte) (types.Rules, string, error) {
	var rawKeys map[string]json.RawMessage
	if err := decodeObject(data, &rawKeys); err != nil {
		return types.Rules{}, "", fmt.Errorf("%s: %w", savePath, err)
	}

	rules, err := EmbeddedRules()
	if err != nil {
		return types.Rules{}, "", err
	}
	var overlay types.Rules
	if err := decodeObject(data, &rules); err != nil {
		return types.Rules{}, "", fmt.Errorf("%s: %w", savePath, err)
	}
	if err := decodeObject(data, &overlay); err != nil {
		return types.Rules{}, "", fmt.Errorf("%s: %w", savePath, err)
	}

	_, hasAI := rawKeys["ai"]
	_, hasCodex := rawKeys["codex"]
	if hasCodex && !hasAI {
		rules.AI.Provider = "codex"
		rules.AI.Enabled = rules.Codex.Enabled
		rules.AI.Model = rules.Codex.Model
		if rules.Codex.TimeoutSec > 0 {
			rules.AI.TimeoutSec = rules.Codex.TimeoutSec
		}
		if cmd := strings.TrimSpace(rules.Codex.Command); cmd != "" && cmd != "codex" {
			rules.AI.Command = []string{cmd}
		} else {
			rules.AI.Command = []string{}
		}
	} else if hasAI && !hasCodex && (rules.AI.Provider == "" || strings.EqualFold(rules.AI.Provider, "codex")) {
		rules.Codex.Enabled = rules.AI.Enabled
		if rules.AI.Model != "" {
			rules.Codex.Model = rules.AI.Model
		}
		if rules.AI.TimeoutSec > 0 {
			rules.Codex.TimeoutSec = rules.AI.TimeoutSec
		}
		if len(rules.AI.Command) > 0 && strings.TrimSpace(rules.AI.Command[0]) != "" {
			rules.Codex.Command = strings.TrimSpace(rules.AI.Command[0])
		}
	}
	if rules.AI.Command == nil {
		rules.AI.Command = []string{}
	}

	if strings.TrimSpace(rules.Target) == "" {
		rules.Target = embedded.Target
	}
	mergedTargets, err := mergeTargets(embedded.Targets, rawKeys, rules)
	if err != nil {
		return types.Rules{}, "", fmt.Errorf("%s: %w", savePath, err)
	}
	rules.Targets = mergedTargets

	rules.ProtectedPatterns = unionStrings(embedded.ProtectedPatterns, overlay.ProtectedPatterns)

	if rules.InheritDefaultSafe == nil || *rules.InheritDefaultSafe {
		rules.ReviewPatterns = unionStrings(embedded.ReviewPatterns, overlay.ReviewPatterns)
		rules.SafePatterns = unionStrings(embedded.SafePatterns, overlay.SafePatterns)
	} else {
		if _, hasReview := rawKeys["review_patterns"]; hasReview {
			if overlay.ReviewPatterns == nil {
				rules.ReviewPatterns = []string{}
			} else {
				rules.ReviewPatterns = overlay.ReviewPatterns
			}
		} else {
			rules.ReviewPatterns = embedded.ReviewPatterns
		}
		if overlay.SafePatterns == nil {
			rules.SafePatterns = []string{}
		} else {
			rules.SafePatterns = overlay.SafePatterns
		}
	}

	return rules, savePath, nil
}

func AppendSafePattern(savePath string, rules *types.Rules, pattern string) error {
	if rules == nil {
		return errors.New("rules must not be nil")
	}
	if strings.TrimSpace(savePath) == "" {
		return errors.New("save path is empty")
	}
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return errors.New("regex pattern is empty")
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("invalid regex: %w", err)
	}

	next := *rules
	next.SafePatterns = slices.Clone(rules.SafePatterns)
	added := false
	if !slices.Contains(next.SafePatterns, pattern) {
		next.SafePatterns = append(next.SafePatterns, pattern)
		added = true
	}

	_, statErr := os.Stat(savePath)
	if added || errors.Is(statErr, os.ErrNotExist) {
		if err := writeJSONAtomic(savePath, &next); err != nil {
			return err
		}
	}
	rules.SafePatterns = next.SafePatterns
	return nil
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return "."
}

func decodeObject(data []byte, target any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("expected JSON object")
	}
	return json.Unmarshal(trimmed, target)
}

func mergeTargets(base map[string]types.TargetProfile, rawKeys map[string]json.RawMessage, rules types.Rules) (map[string]types.TargetProfile, error) {
	out := make(map[string]types.TargetProfile, len(base))
	for k, v := range base {
		out[k] = cloneTargetProfile(v)
	}

	var agyTargetRaw map[string]json.RawMessage
	if rawTargets, ok := rawKeys["targets"]; ok {
		var rawMap map[string]json.RawMessage
		if err := decodeObject(rawTargets, &rawMap); err != nil {
			return nil, fmt.Errorf("targets: %w", err)
		}
		for name, rawProf := range rawMap {
			prof := out[name]
			if err := decodeObject(rawProf, &prof); err != nil {
				return nil, fmt.Errorf("targets.%s: %w", name, err)
			}
			out[name] = cloneTargetProfile(prof)
			if name == "agy" {
				_ = decodeObject(rawProf, &agyTargetRaw)
			}
		}
	}

	if rawTmux, ok := rawKeys["tmux"]; ok {
		var tmuxFields map[string]json.RawMessage
		if decodeObject(rawTmux, &tmuxFields) == nil {
			agy := out["agy"]
			if _, hasApprove := tmuxFields["approve_keys"]; hasApprove {
				if _, agyHas := agyTargetRaw["approve_keys"]; !agyHas {
					agy.ApproveKeys = slices.Clone(rules.Tmux.ApproveKeys)
				}
			}
			if _, hasSwarm := tmuxFields["swarm_approve_keys"]; hasSwarm {
				if _, agyHas := agyTargetRaw["swarm_approve_keys"]; !agyHas {
					agy.SwarmApproveKeys = slices.Clone(rules.Tmux.SwarmApproveKeys)
				}
			}
			out["agy"] = agy
		}
	}

	if rawParser, ok := rawKeys["parser"]; ok {
		var parserFields map[string]json.RawMessage
		if decodeObject(rawParser, &parserFields) == nil {
			agy := out["agy"]
			if _, hasPref := parserFields["command_prefixes"]; hasPref {
				if _, agyHas := agyTargetRaw["command_prefixes"]; !agyHas {
					agy.CommandPrefixes = slices.Clone(rules.Parser.CommandPrefixes)
				}
			}
			if _, hasTrig := parserFields["prompt_triggers"]; hasTrig {
				if _, agyHas := agyTargetRaw["prompt_triggers"]; !agyHas {
					agy.PromptTriggers = slices.Clone(rules.Parser.PromptTriggers)
				}
			}
			out["agy"] = agy
		}
	}

	return out, nil
}

func cloneTargetProfile(p types.TargetProfile) types.TargetProfile {
	p.ApproveKeys = slices.Clone(p.ApproveKeys)
	p.SwarmApproveKeys = slices.Clone(p.SwarmApproveKeys)
	p.ShellHeaders = slices.Clone(p.ShellHeaders)
	p.NonShellHeaders = slices.Clone(p.NonShellHeaders)
	p.CommandPrefixes = slices.Clone(p.CommandPrefixes)
	p.PromptTriggers = slices.Clone(p.PromptTriggers)
	p.OptionPatterns = slices.Clone(p.OptionPatterns)
	p.FooterPatterns = slices.Clone(p.FooterPatterns)
	p.WorkerPatterns = slices.Clone(p.WorkerPatterns)
	return p
}

func unionStrings(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, s := range base {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
