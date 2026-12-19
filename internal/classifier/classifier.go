package classifier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/parser"
	"github.com/raph687/NoHITL/internal/types"
)

type patternRule struct {
	raw string
	rx  *regexp.Regexp
}

type Classifier struct {
	mu                sync.RWMutex
	rules             types.Rules
	aiConfig          types.AIConfig
	rulesSavePath     string
	cachePath         string
	allowAI           bool
	analyzer          Analyzer
	enterpriseMarkers []string
	protectedRes      []patternRule
	reviewRes         []patternRule
	safeRes           []*regexp.Regexp
	cache             map[string]types.CacheEntry
}

func New(rules types.Rules, rulesSavePath, cachePath string, allowAI bool, analyzer Analyzer) (*Classifier, error) {
	protectedRes, err := compileCaseInsensitive(rules.ProtectedPatterns)
	if err != nil {
		return nil, fmt.Errorf("protected_patterns: %w", err)
	}
	reviewRes, err := compileCaseInsensitive(rules.ReviewPatterns)
	if err != nil {
		return nil, fmt.Errorf("review_patterns: %w", err)
	}
	safeRes := make([]*regexp.Regexp, 0, len(rules.SafePatterns))
	for _, p := range rules.SafePatterns {
		rx, err := compileSafePattern(p)
		if err != nil {
			return nil, fmt.Errorf("safe_patterns %q: %w", p, err)
		}
		safeRes = append(safeRes, rx)
	}

	cache, err := loadCache(cachePath)
	if err != nil {
		return nil, err
	}

	markers := make([]string, 0, len(rules.EnterpriseMarkers))
	for _, m := range rules.EnterpriseMarkers {
		if m = strings.ToLower(strings.TrimSpace(m)); m != "" {
			markers = append(markers, m)
		}
	}

	aiCfg, err := resolveAIConfig(rules)
	if err != nil {
		return nil, err
	}

	aiEnabled := allowAI && aiCfg.Enabled
	if aiEnabled && analyzer == nil {
		analyzer, err = NewAnalyzer(aiCfg)
		if err != nil {
			return nil, err
		}
	}

	return &Classifier{
		rules:             rules,
		aiConfig:          aiCfg,
		rulesSavePath:     rulesSavePath,
		cachePath:         cachePath,
		allowAI:           aiEnabled,
		analyzer:          analyzer,
		enterpriseMarkers: markers,
		protectedRes:      protectedRes,
		reviewRes:         reviewRes,
		safeRes:           safeRes,
		cache:             cache,
	}, nil
}

func BuildPrefixRegex(tokens []string, prefixLen int) (string, string) {
	if len(tokens) == 0 || prefixLen <= 0 {
		return "", ""
	}
	if prefixLen > len(tokens) {
		prefixLen = len(tokens)
	}
	prefix := tokens[:prefixLen]
	escaped := make([]string, len(prefix))
	for i, tok := range prefix {
		escaped[i] = regexp.QuoteMeta(tok)
	}
	joinedEscaped := strings.Join(escaped, `\s+`)
	preview := strings.Join(prefix, " ")
	if prefixLen < len(tokens) {
		return preview + " *", "^" + joinedEscaped + "(?:\\s+[^|;&><$`]+)?$"
	}
	return preview, "^" + joinedEscaped + "$"
}

func (c *Classifier) MatchesProtected(cmd string) (string, bool) {
	norm := parser.NormalizeCommand(cmd)
	for _, rule := range c.protectedRes {
		if rule.rx.MatchString(norm) {
			return rule.raw, true
		}
	}
	return "", false
}

func (c *Classifier) Classify(ctx context.Context, prompt types.Prompt) types.Classification {
	if marker, ok := c.matchesEnterprise(prompt.RawBlock); ok {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceEnterprise,
			Reason:    fmt.Sprintf("Enterprise-mandated human authorization (%q)", marker),
			AllowAuto: false,
		}
	}

	if prompt.AmbiguousReason != "" {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceFailSafe,
			Reason:    prompt.AmbiguousReason,
			AllowAuto: false,
		}
	}

	normCmd := parser.NormalizeCommand(prompt.Command)
	if normCmd == "" {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceFailSafe,
			Reason:    "Empty command",
			AllowAuto: false,
		}
	}

	if pat, ok := c.MatchesProtected(normCmd); ok {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceProtected,
			Reason:    "Matched protected rule: " + pat,
			AllowAuto: false,
		}
	}

	if pat, ok := c.matchesReview(normCmd); ok {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceLocalReview,
			Reason:    "Matched local review rule: " + pat,
			AllowAuto: false,
		}
	}

	if c.matchesSafe(normCmd) {
		return types.Classification{
			Decision:  types.DecisionSafe,
			Source:    types.SourceLocalSafe,
			Reason:    "Matched local safe rule",
			AllowAuto: true,
		}
	}

	if entry, ok := c.lookupCache(normCmd); ok {
		reason := entry.Reason
		if reason == "" {
			reason = "Cached classification"
		}
		return types.Classification{
			Decision:  entry.Decision,
			Source:    types.SourceCacheHit,
			Reason:    reason,
			AllowAuto: entry.Decision == types.DecisionSafe,
		}
	}

	if !c.allowAI || c.analyzer == nil {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceFailSafe,
			Reason:    "Unfamiliar command and AI assistant disabled",
			AllowAuto: false,
		}
	}

	aiDecision, aiReason, err := c.analyzer.Analyze(ctx, normCmd, prompt.Worker)
	if err != nil || (aiDecision != types.DecisionSafe && aiDecision != types.DecisionReview) {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceFailSafe,
			Reason:    "AI analysis unavailable or invalid -> fail-safe human review",
			AllowAuto: false,
		}
	}

	// Re-check protected rules so an AI result can never bypass them.
	if _, ok := c.MatchesProtected(normCmd); ok {
		return types.Classification{
			Decision:  types.DecisionReview,
			Source:    types.SourceProtected,
			Reason:    "Protected rule enforced over AI result",
			AllowAuto: false,
		}
	}

	if aiReason == "" {
		aiReason = "No reason provided"
	}
	model := c.cacheModel()
	_ = c.storeCacheEntry(normCmd, types.CacheEntry{
		Decision:   aiDecision,
		Reason:     aiReason,
		AnalyzedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Model:      model,
	})

	return types.Classification{
		Decision:  aiDecision,
		Source:    types.SourceCodexAI,
		Reason:    aiReason,
		AllowAuto: aiDecision == types.DecisionSafe,
	}
}

func (c *Classifier) AddCacheSafe(cmd, reason string) (string, error) {
	normCmd := parser.NormalizeCommand(cmd)
	if normCmd == "" {
		return "", errors.New("command is empty")
	}
	if pat, ok := c.MatchesProtected(normCmd); ok {
		return "", fmt.Errorf("refused: matches protected rule %q (protected rules cannot be overridden)", pat)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Manually added by user"
	}
	entry := types.CacheEntry{
		Decision:   types.DecisionSafe,
		Reason:     reason,
		AnalyzedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Model:      "user",
	}
	if err := c.storeCacheEntry(normCmd, entry); err != nil {
		return "", err
	}
	return normCmd, nil
}

func (c *Classifier) AddSafeRule(pattern string) (string, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return "", errors.New("regex pattern is empty")
	}
	compiled, err := compileSafePattern(pattern)
	if err != nil {
		return "", fmt.Errorf("invalid regex: %w", err)
	}
	if pat, ok := c.patternMatchesProtected(pattern, compiled); ok {
		return "", fmt.Errorf("refused: pattern matches protected rule %q", pat)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	alreadyPresent := slices.Contains(c.rules.SafePatterns, pattern)
	if c.rulesSavePath != "" {
		if err := config.AppendSafePattern(c.rulesSavePath, &c.rules, pattern); err != nil {
			return "", err
		}
	} else if !alreadyPresent {
		c.rules.SafePatterns = append(c.rules.SafePatterns, pattern)
	}

	if !alreadyPresent {
		c.safeRes = append(c.safeRes, compiled)
	}
	return pattern, nil
}

func (c *Classifier) matchesEnterprise(rawBlock string) (string, bool) {
	lower := strings.ToLower(rawBlock)
	for _, marker := range c.enterpriseMarkers {
		if strings.Contains(lower, marker) {
			return marker, true
		}
	}
	return "", false
}

func (c *Classifier) matchesReview(normCmd string) (string, bool) {
	for _, rule := range c.reviewRes {
		if rule.rx.MatchString(normCmd) {
			return rule.raw, true
		}
	}
	return "", false
}

func (c *Classifier) matchesSafe(normCmd string) bool {
	segments, ok := parser.SplitSafeSegments(normCmd)
	if !ok || len(segments) == 0 {
		return false
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, seg := range segments {
		matched := false
		for _, rx := range c.safeRes {
			if rx.MatchString(seg) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (c *Classifier) lookupCache(normCmd string) (types.CacheEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.cache[normCmd]
	if !ok {
		return types.CacheEntry{}, false
	}
	if entry.Decision != types.DecisionSafe && entry.Decision != types.DecisionReview {
		return types.CacheEntry{}, false
	}
	return entry, true
}

func (c *Classifier) storeCacheEntry(normCmd string, entry types.CacheEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	next := maps.Clone(c.cache)
	next[normCmd] = entry
	if err := saveCache(c.cachePath, next); err != nil {
		return err
	}
	c.cache = next
	return nil
}

func (c *Classifier) cacheModel() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	provider := c.aiConfig.Provider
	if provider == "" {
		provider = "codex"
	}
	model := strings.TrimSpace(c.aiConfig.Model)
	if provider == "custom" {
		if model != "" {
			return "custom:" + model
		}
		return "custom"
	}
	if model != "" {
		return provider + ":" + model
	}
	return provider + ":default"
}

func (c *Classifier) patternMatchesProtected(pattern string, compiled *regexp.Regexp) (string, bool) {
	if pat, ok := c.MatchesProtected(pattern); ok {
		return pat, true
	}
	if sample := regexSampleCommand(pattern); sample != "" {
		if pat, ok := c.MatchesProtected(sample); ok {
			return pat, true
		}
	}
	for _, probe := range []string{"sudo id", "doas id", "rm -rf /", "terraform destroy"} {
		if compiled.MatchString(probe) {
			if pat, ok := c.MatchesProtected(probe); ok {
				return pat, true
			}
		}
	}
	return "", false
}

func regexSampleCommand(pattern string) string {
	replacer := strings.NewReplacer(
		`(?:\s+[^|;&><$`+"`"+`]+)?`, " ",
		`\s+`, " ",
		`\s*`, " ",
		`\s`, " ",
		`\b`, "",
	)
	s := replacer.Replace(pattern)
	s = strings.TrimPrefix(s, "^")
	s = strings.TrimSuffix(s, "$")

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return parser.NormalizeCommand(b.String())
}

func compileCaseInsensitive(patterns []string) ([]patternRule, error) {
	out := make([]patternRule, 0, len(patterns))
	for _, p := range patterns {
		rx, err := regexp.Compile("(?i)" + p)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", p, err)
		}
		out = append(out, patternRule{raw: p, rx: rx})
	}
	return out, nil
}

func compileSafePattern(pattern string) (*regexp.Regexp, error) {
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, err
	}
	return regexp.Compile("^(?:" + pattern + ")")
}
