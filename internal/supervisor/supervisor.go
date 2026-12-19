package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/raph687/NoHITL/internal/classifier"
	"github.com/raph687/NoHITL/internal/config"
	"github.com/raph687/NoHITL/internal/parser"
	"github.com/raph687/NoHITL/internal/tmux"
	"github.com/raph687/NoHITL/internal/tui"
	"github.com/raph687/NoHITL/internal/types"
)

const wedgedRetryAfter = 4 * time.Second

type Stats struct {
	PromptsSeen      int
	Approved         int
	HumanReview      int
	ProtectedBlocked int
	LocalHits        int
	CacheHits        int
	CodexCalls       int
}

type Options struct {
	RulesPath       string
	CachePath       string
	SessionOverride string
	TargetOverride  string
	AIProvider      string
	AIModel         string
	DryRun          bool
	NoAI            bool
	FullAuto        bool

	Rules    *types.Rules
	SavePath string
	Tmux     tmux.Client
	Analyzer classifier.Analyzer
	Keys     tui.KeySource
	Panel    *tui.Panel
	Out      io.Writer
	Now      func() time.Time
}

type reviewItem struct {
	prompt types.Prompt
	cls    types.Classification
}

type Supervisor struct {
	rulesSavePath     string
	cachePath         string
	session           string
	target            string
	pollInterval      time.Duration
	captureLines      int
	approveKeys       []string
	swarmApproveKeys  []string
	recheckBeforeSend bool
	beepOnReview      bool
	dryRun            bool
	fullAuto          bool
	paused            bool

	running atomic.Bool

	parser     *parser.Parser
	classifier *classifier.Classifier
	tmux       tmux.Client
	keys       tui.KeySource
	panel      *tui.Panel
	out        io.Writer
	now        func() time.Time

	sessionMissingLogged bool
	hasSessionKey        bool
	currentSessionKey    string
	connectedPanes       int

	paneHashes    map[string]string
	activePrompts map[string]string
	approvedAt    map[string]time.Time
	lastReview    *reviewItem
	stats         Stats
}

func New(opts Options) (*Supervisor, error) {
	var (
		rules    types.Rules
		savePath string
		err      error
	)
	if opts.Rules != nil {
		rules = *opts.Rules
		savePath = opts.SavePath
		if savePath == "" {
			savePath = opts.RulesPath
		}
	} else {
		rules, savePath, err = config.Load(opts.RulesPath)
		if err != nil {
			return nil, err
		}
	}

	if aiProv := strings.TrimSpace(opts.AIProvider); aiProv != "" {
		rules.AI.Provider = aiProv
		if strings.EqualFold(aiProv, "none") || strings.EqualFold(aiProv, "off") {
			rules.AI.Enabled = false
			rules.Codex.Enabled = false
		} else {
			rules.AI.Enabled = true
			rules.Codex.Enabled = true
		}
	}
	if aiMod := strings.TrimSpace(opts.AIModel); aiMod != "" {
		rules.AI.Model = aiMod
		if rules.AI.Provider == "" || strings.EqualFold(rules.AI.Provider, "codex") {
			rules.Codex.Model = aiMod
		}
	}

	cachePath := strings.TrimSpace(opts.CachePath)
	if cachePath == "" {
		cachePath = config.DefaultCachePath()
	}

	target := strings.TrimSpace(opts.TargetOverride)
	if target == "" {
		target = strings.TrimSpace(rules.Target)
	}
	if target == "" {
		target = "auto"
	}

	syncLegacyTmuxKeys(&rules)

	p, err := parser.NewForRules(rules, target)
	if err != nil {
		return nil, err
	}
	c, err := classifier.New(rules, savePath, cachePath, !opts.NoAI, opts.Analyzer)
	if err != nil {
		return nil, err
	}

	session := strings.TrimSpace(opts.SessionOverride)
	if session == "" {
		session = strings.TrimSpace(rules.Tmux.Session)
	}
	if session == "" {
		session = "agy"
	}

	pollSec := rules.Tmux.PollIntervalSec
	if pollSec <= 0 {
		pollSec = 0.5
	}
	captureLines := rules.Tmux.CaptureLines
	if captureLines <= 0 {
		captureLines = 120
	}
	approveKeys := slices.Clone(rules.Tmux.ApproveKeys)
	if len(approveKeys) == 0 {
		approveKeys = []string{"Enter"}
	}
	swarmApproveKeys := slices.Clone(rules.Tmux.SwarmApproveKeys)
	if len(swarmApproveKeys) == 0 {
		swarmApproveKeys = []string{"C-k"}
	}

	tmuxClient := opts.Tmux
	if tmuxClient == nil {
		tmuxClient = tmux.NewExecClient(3 * time.Second)
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	panel := opts.Panel
	if panel == nil {
		if f, ok := out.(*os.File); ok {
			panel = tui.NewStdPanel(f)
		} else {
			panel = tui.NewPanel(out, false, nil)
		}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Supervisor{
		rulesSavePath:     savePath,
		cachePath:         cachePath,
		session:           session,
		target:            target,
		pollInterval:      time.Duration(pollSec * float64(time.Second)),
		captureLines:      captureLines,
		approveKeys:       approveKeys,
		swarmApproveKeys:  swarmApproveKeys,
		recheckBeforeSend: rules.Tmux.RecheckBeforeSend,
		beepOnReview:      rules.Tmux.BeepOnHumanReview,
		dryRun:            opts.DryRun,
		fullAuto:          opts.FullAuto,
		parser:            p,
		classifier:        c,
		tmux:              tmuxClient,
		keys:              opts.Keys,
		panel:             panel,
		out:               out,
		now:               nowFn,
		paneHashes:        make(map[string]string),
		activePrompts:     make(map[string]string),
		approvedAt:        make(map[string]time.Time),
	}, nil
}

func (s *Supervisor) Classifier() *classifier.Classifier { return s.classifier }
func (s *Supervisor) RulesSavePath() string              { return s.rulesSavePath }
func (s *Supervisor) CachePath() string                  { return s.cachePath }
func (s *Supervisor) Session() string                    { return s.session }
func (s *Supervisor) Target() string                     { return s.target }
func (s *Supervisor) Paused() bool                       { return s.paused }
func (s *Supervisor) FullAuto() bool                     { return s.fullAuto }
func (s *Supervisor) Stats() Stats                       { return s.stats }

func (s *Supervisor) PollOnce(ctx context.Context) error {
	panes, err := s.tmux.ListPanes(s.session)
	if err != nil {
		return err
	}
	if len(panes) == 0 {
		s.handleMissingSession()
		return nil
	}

	s.syncSessionState(panes)
	s.pruneStalePanes(panes)

	for _, pane := range panes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.inspectPane(ctx, pane)
	}
	return nil
}

func (s *Supervisor) handleMissingSession() {
	s.connectedPanes = 0
	if !s.sessionMissingLogged {
		s.logLine("WAITING", tui.Yellow, fmt.Sprintf("tmux session %q not found. Waiting...", s.session))
		s.sessionMissingLogged = true
	}
	if s.hasSessionKey || len(s.paneHashes) > 0 || len(s.activePrompts) > 0 {
		s.resetSessionState()
		s.hasSessionKey = false
		s.currentSessionKey = ""
	}
	s.refreshPanel()
}

func (s *Supervisor) syncSessionState(panes []types.Pane) {
	s.connectedPanes = len(panes)
	newKey := panes[0].SessionKey
	if s.sessionMissingLogged || !s.hasSessionKey || s.currentSessionKey != newKey {
		s.resetSessionState()
		s.logLine("CONNECTED", tui.Green, fmt.Sprintf("Connected to tmux session %q (%d pane(s)).", s.session, len(panes)))
		s.sessionMissingLogged = false
	}
	s.hasSessionKey = true
	s.currentSessionKey = newKey
	s.refreshPanel()
}

func (s *Supervisor) pruneStalePanes(panes []types.Pane) {
	live := make(map[string]struct{}, len(panes))
	for _, p := range panes {
		live[p.ID] = struct{}{}
	}
	for id := range s.paneHashes {
		if _, ok := live[id]; !ok {
			delete(s.paneHashes, id)
			delete(s.activePrompts, id)
			delete(s.approvedAt, id)
		}
	}
}

func (s *Supervisor) inspectPane(ctx context.Context, pane types.Pane) {
	captured, err := s.tmux.CapturePane(pane.Target, s.captureLines)
	if err != nil {
		return
	}

	paneHash := sha256Hex(captured)
	now := s.now()
	approvedTime, wasApproved := s.approvedAt[pane.ID]
	retryDue := wasApproved && now.Sub(approvedTime) >= wedgedRetryAfter
	if !retryDue && s.paneHashes[pane.ID] == paneHash {
		return
	}
	s.paneHashes[pane.ID] = paneHash

	prompt := s.parser.Parse(pane, captured)
	if prompt == nil {
		delete(s.activePrompts, pane.ID)
		delete(s.approvedAt, pane.ID)
		if s.lastReview != nil && s.lastReview.prompt.Pane.ID == pane.ID {
			s.lastReview = nil
		}
		return
	}

	if !retryDue && s.activePrompts[pane.ID] == prompt.Fingerprint {
		return
	}
	s.activePrompts[pane.ID] = prompt.Fingerprint

	cls := s.classifyPrompt(ctx, *prompt)
	approved := false
	var action string

	if cls.Decision == types.DecisionSafe && cls.AllowAuto {
		approved, action = s.approvePrompt(pane, *prompt)
	} else {
		delete(s.approvedAt, pane.ID)
		action = "HUMAN REVIEW REQUIRED"
		s.lastReview = &reviewItem{prompt: *prompt, cls: cls}
		if s.beepOnReview {
			_, _ = io.WriteString(s.out, "\a")
		}
	}

	s.updateStats(cls, approved)
	s.logClassification(*prompt, cls, action)
	s.refreshPanel()
}

func (s *Supervisor) classifyPrompt(ctx context.Context, prompt types.Prompt) types.Classification {
	if !s.fullAuto {
		return s.classifier.Classify(ctx, prompt)
	}
	reason := "FULL-AUTO mode (yes to all, 0 AI tokens)"
	if prompt.RawCommand != "" {
		if prot, ok := s.classifier.MatchesProtected(prompt.RawCommand); ok {
			reason = fmt.Sprintf("FULL-AUTO mode (warning: matched protected rule %s)", prot)
		}
	}
	if prompt.Command != "" {
		if prot, ok := s.classifier.MatchesProtected(prompt.Command); ok {
			reason = fmt.Sprintf("FULL-AUTO mode (warning: matched protected rule %s)", prot)
		}
	}
	return types.Classification{
		Decision:  types.DecisionSafe,
		Source:    types.SourceFullAuto,
		Reason:    reason,
		AllowAuto: true,
	}
}

func (s *Supervisor) approvePrompt(pane types.Pane, prompt types.Prompt) (bool, string) {
	if s.dryRun {
		return false, "DRY-RUN: would approve"
	}

	if s.recheckBeforeSend && !s.isPromptStillActive(prompt) {
		delete(s.activePrompts, pane.ID)
		delete(s.paneHashes, pane.ID)
		delete(s.approvedAt, pane.ID)
		return false, "SKIPPED (prompt changed before send)"
	}

	keysToSend := s.keysForPrompt(prompt)
	if err := s.tmux.SendKeys(pane.Target, keysToSend); err != nil {
		delete(s.activePrompts, pane.ID)
		delete(s.paneHashes, pane.ID)
		delete(s.approvedAt, pane.ID)
		return false, fmt.Sprintf("SKIPPED (send-keys failed: %v)", err)
	}

	s.approvedAt[pane.ID] = s.now()
	return true, fmt.Sprintf("APPROVED via %v", keysToSend)
}

func (s *Supervisor) isPromptStillActive(prompt types.Prompt) bool {
	fresh, err := s.tmux.CapturePane(prompt.Pane.Target, s.captureLines)
	if err != nil {
		return false
	}
	freshPrompt := s.parser.Parse(prompt.Pane, fresh)
	return freshPrompt != nil && freshPrompt.Fingerprint == prompt.Fingerprint
}

func (s *Supervisor) keysForPrompt(prompt types.Prompt) []string {
	if len(prompt.ApproveKeys) > 0 {
		return prompt.ApproveKeys
	}
	if prompt.Kind == types.KindSwarm {
		return s.swarmApproveKeys
	}
	return s.approveKeys
}

func (s *Supervisor) ApproveAndCacheLastReview() {
	if s.lastReview == nil {
		s.logLine("INFO", tui.Dim, "No active pending REVIEW prompt to approve.")
		return
	}

	prompt, cls := s.lastReview.prompt, s.lastReview.cls
	if cls.Source == types.SourceProtected {
		s.logLine("BLOCKED", tui.BoldRed, fmt.Sprintf("Cannot cache %s command — approve manually in Terminal 1 if intended.", cls.Source))
		return
	}
	if cls.Source == types.SourceFailSafe && prompt.AmbiguousReason != "" {
		s.logLine("BLOCKED", tui.BoldYellow, fmt.Sprintf("Cannot cache ambiguous/incomplete command (%s) — handle in Terminal 1.", prompt.AmbiguousReason))
		return
	}

	saved, err := s.classifier.AddCacheSafe(prompt.Command, "Approved and cached by user via [a] hotkey")
	if err != nil {
		s.logLine("BLOCKED", tui.BoldRed, err.Error())
		return
	}

	stillValid := s.isPromptStillActive(prompt)
	keysToSend := s.keysForPrompt(prompt)
	if stillValid && !s.dryRun {
		if err := s.tmux.SendKeys(prompt.Pane.Target, keysToSend); err == nil {
			s.stats.Approved++
			s.approvedAt[prompt.Pane.ID] = s.now()
			s.lastReview = nil
			s.logLine("USER_CACHE", tui.BoldGreen, fmt.Sprintf("Cached as SAFE & APPROVED via %v: %s", keysToSend, saved))
			return
		}
	}

	s.lastReview = nil
	if s.dryRun && stillValid {
		s.logLine("USER_CACHE", tui.Cyan, fmt.Sprintf("Cached as SAFE in cache.json (dry-run, no keys sent): %s", saved))
		return
	}
	s.logLine("USER_CACHE", tui.Cyan, fmt.Sprintf("Cached as SAFE in cache.json (prompt already changed on screen): %s", saved))
}

func (s *Supervisor) InteractiveRegexBuilder(keys tui.KeySource) {
	if s.lastReview == nil {
		s.logLine("INFO", tui.Dim, "No active pending REVIEW prompt for regex builder.")
		return
	}

	prompt, cls := s.lastReview.prompt, s.lastReview.cls
	if cls.Source == types.SourceProtected {
		s.logLine("BLOCKED", tui.BoldRed, fmt.Sprintf("Cannot create safe regex for %s command — handle manually in Terminal 1.", cls.Source))
		return
	}
	if cls.Source == types.SourceFailSafe && prompt.AmbiguousReason != "" {
		s.logLine("BLOCKED", tui.BoldYellow, fmt.Sprintf("Cannot create regex for ambiguous/incomplete command (%s).", prompt.AmbiguousReason))
		return
	}

	normCmd := parser.NormalizeCommand(prompt.Command)
	tokens, err := parser.SplitTokens(normCmd)
	if err != nil {
		tokens = strings.Fields(normCmd)
	}
	if len(tokens) == 0 {
		s.logLine("INFO", tui.Yellow, "No tokens found to build regex.")
		return
	}

	var isRunning func() bool
	if s.running.Load() {
		isRunning = s.running.Load
	}
	res, ok := tui.RunPrefixSlider(s.out, keys, tokens, isRunning)
	if !ok {
		s.logLine("CANCELLED", tui.Dim, "Regex builder cancelled.")
		return
	}

	if prot, matched := s.classifier.MatchesProtected(res.PrefixCmd); matched {
		s.logLine("BLOCKED", tui.BoldRed, fmt.Sprintf("Refused: prefix %q matches protected rule %q", res.PrefixCmd, prot))
		return
	}
	saved, err := s.classifier.AddSafeRule(res.Regex)
	if err != nil {
		s.logLine("RULE_ERR", tui.BoldRed, err.Error())
		return
	}

	stillValid := s.isPromptStillActive(prompt)
	keysToSend := s.keysForPrompt(prompt)
	if stillValid && !s.dryRun {
		if err := s.tmux.SendKeys(prompt.Pane.Target, keysToSend); err == nil {
			s.stats.Approved++
			s.approvedAt[prompt.Pane.ID] = s.now()
			s.lastReview = nil
			s.logLine("RULE_ADD", tui.BoldGreen, fmt.Sprintf("Added %q (%s) to rules.json & APPROVED via %v", res.Preview, saved, keysToSend))
			return
		}
	}

	s.lastReview = nil
	s.logLine("RULE_ADD", tui.Cyan, fmt.Sprintf("Added %q (%s) to rules.json (prompt already changed on screen)", res.Preview, saved))
}

func (s *Supervisor) HandleKey(ch string, keys tui.KeySource) bool {
	switch ch {
	case "a":
		s.ApproveAndCacheLastReview()
		s.refreshPanel()
	case "g":
		s.InteractiveRegexBuilder(keys)
		s.refreshPanel()
	case "y":
		s.fullAuto = !s.fullAuto
		if s.fullAuto {
			clear(s.activePrompts)
			clear(s.paneHashes)
			s.lastReview = nil
			s.logLine("FULL_AUTO", tui.BoldYellow, "FULL-AUTO mode ENABLED (yes to all, 0 AI tokens). Press [y] again to return to safe mode.")
		} else {
			s.logLine("SAFE_MODE", tui.BoldGreen, "FULL-AUTO mode DISABLED — back to normal safe classification.")
		}
		s.refreshPanel()
	case "p":
		if !s.paused {
			s.paused = true
			s.logLine("PAUSED", tui.BoldYellow, "Supervision paused. Press [r] to resume.")
			s.refreshPanel()
		}
	case "r":
		if s.paused {
			s.paused = false
			s.logLine("RESUMED", tui.BoldGreen, "Supervision resumed.")
			s.refreshPanel()
		}
	case "s":
		s.PrintStats()
	case "q":
		return true
	}
	return false
}

func (s *Supervisor) PrintStats() {
	state := "ACTIVE"
	if s.paused {
		state = "PAUSED"
	}
	mode := "AUTO-APPROVE SAFE"
	if s.dryRun {
		mode = "DRY-RUN"
	} else if s.fullAuto {
		mode = "FULL-AUTO (YES TO ALL)"
	}
	st := s.stats
	s.logLine(
		"STATUS",
		tui.Cyan,
		fmt.Sprintf(
			"state=%s mode=%s session=%q target=%q | seen=%d approved=%d review=%d protected=%d local=%d cache=%d codex=%d",
			state, mode, s.session, s.target,
			st.PromptsSeen, st.Approved, st.HumanReview,
			st.ProtectedBlocked,
			st.LocalHits, st.CacheHits, st.CodexCalls,
		),
	)
}

func (s *Supervisor) DumpPanes() int {
	panes, err := s.tmux.ListPanes(s.session)
	if err != nil {
		s.logLine("TMUX", tui.BoldRed, fmt.Sprintf("Failed to list tmux panes for session %q: %v", s.session, err))
		return 1
	}
	if len(panes) == 0 {
		s.logLine("TMUX", tui.Yellow, fmt.Sprintf("No active tmux panes found for session %q.", s.session))
		return 1
	}

	for _, pane := range panes {
		text, _ := s.tmux.CapturePane(pane.Target, s.captureLines)
		_, _ = fmt.Fprintf(
			s.out,
			"\n%s=== %s (id=%s, title=%q, win=%q) ===%s\n%s\n",
			tui.BoldCyan, pane.Target, pane.ID, pane.Title, pane.WindowName, tui.Reset, text,
		)
		if detected := s.parser.Parse(pane, text); detected != nil {
			_, _ = fmt.Fprintf(
				s.out,
				"%s>>> PARSER DETECTED:%s target=%q worker=%q kind=%q cmd=%q ambiguous=%q fp=%s\n",
				tui.BoldGreen, tui.Reset,
				detected.Target, detected.Worker, detected.Kind, detected.Command, detected.AmbiguousReason, detected.Fingerprint,
			)
		} else {
			_, _ = fmt.Fprintf(s.out, "%s>>> PARSER: no active permission prompt detected%s\n", tui.Dim, tui.Reset)
		}
	}
	return 0
}

func (s *Supervisor) Run(ctx context.Context) int {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	s.running.Store(true)
	defer s.running.Store(false)

	sigCh := make(chan os.Signal, 8)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH)
	defer signal.Stop(sigCh)

	keys := s.keys
	ownKeys := false
	if keys == nil {
		kr, err := tui.NewKeyReader(os.Stdin)
		if err != nil {
			s.logLine("KEY_WARN", tui.Yellow, fmt.Sprintf("Raw key reader unavailable: %v", err))
			keys = &tui.KeyReader{}
		} else {
			keys = kr
			ownKeys = true
		}
	}
	if ownKeys {
		defer func() { _ = keys.Close() }()
	}

	s.panel.Setup()
	defer s.panel.Teardown()
	s.refreshPanel()

	if !s.panel.Active() {
		modeStr := "ACTIVE (auto-approve SAFE only)"
		if s.dryRun {
			modeStr = "DRY-RUN (no keys sent)"
		} else if s.fullAuto {
			modeStr = "FULL-AUTO (YES TO ALL)"
		}
		s.logLine(
			"START",
			tui.BoldGreen,
			fmt.Sprintf(
				"Monitoring tmux session=%q target=%q | mode=%s | keys: [a]pprove+cache [g]lob/regex [y]full-auto [p]ause [r]esume [s]tats [q]uit",
				s.session, s.target, modeStr,
			),
		)
		s.logLine("TIP", tui.Cyan, fmt.Sprintf("Start/attach in Terminal 1: tmux new -As %s  (then run your coding CLI: agy, claude, codex, ...)", s.session))
	}

	for s.running.Load() && runCtx.Err() == nil {
		s.drainSignals(sigCh, cancel)
		if !s.running.Load() || runCtx.Err() != nil {
			break
		}
		if !s.paused {
			if err := s.PollOnce(runCtx); err != nil && runCtx.Err() == nil {
				s.logLine("POLL_ERR", tui.Yellow, fmt.Sprintf("Transient poll error (will retry): %v", err))
			}
		}

		deadline := time.Now().Add(s.pollInterval)
		for s.running.Load() && runCtx.Err() == nil {
			s.drainSignals(sigCh, cancel)
			if !s.running.Load() || runCtx.Err() != nil {
				break
			}
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			step := min(100*time.Millisecond, remaining)
			if keys != nil && keys.IsTTY() {
				ch := keys.ReadKey(step)
				if ch == "" {
					continue
				}
				if s.HandleKey(ch, keys) {
					s.running.Store(false)
					cancel()
					break
				}
				continue
			}

			timer := time.NewTimer(step)
			select {
			case <-runCtx.Done():
				timer.Stop()
			case sig := <-sigCh:
				timer.Stop()
				s.applySignal(sig, cancel)
			case <-timer.C:
			}
		}
	}

	s.PrintStats()
	s.logLine("SHUTDOWN", tui.Dim, "Supervisor stopped cleanly.")
	return 0
}

func (s *Supervisor) drainSignals(sigCh <-chan os.Signal, cancel context.CancelFunc) {
	for {
		select {
		case sig := <-sigCh:
			s.applySignal(sig, cancel)
		default:
			return
		}
	}
}

func (s *Supervisor) applySignal(sig os.Signal, cancel context.CancelFunc) {
	switch sig {
	case os.Interrupt, syscall.SIGTERM:
		s.running.Store(false)
		cancel()
	case syscall.SIGUSR1:
		if !s.paused {
			s.paused = true
			s.logLine("PAUSED", tui.BoldYellow, "Paused via SIGUSR1.")
			s.refreshPanel()
		}
	case syscall.SIGUSR2:
		if s.paused {
			s.paused = false
			s.logLine("RESUMED", tui.BoldGreen, "Resumed via SIGUSR2.")
			s.refreshPanel()
		}
	case syscall.SIGWINCH:
		s.panel.Resize()
		s.refreshPanel()
	}
}

func (s *Supervisor) resetSessionState() {
	clear(s.paneHashes)
	clear(s.activePrompts)
	clear(s.approvedAt)
	s.lastReview = nil
}

func (s *Supervisor) updateStats(cls types.Classification, approved bool) {
	s.stats.PromptsSeen++
	if approved {
		s.stats.Approved++
	} else if cls.Decision != types.DecisionSafe {
		s.stats.HumanReview++
	}

	switch cls.Source {
	case types.SourceProtected:
		s.stats.ProtectedBlocked++
	case types.SourceLocalSafe, types.SourceLocalReview:
		s.stats.LocalHits++
	case types.SourceCacheHit:
		s.stats.CacheHits++
	case types.SourceCodexAI:
		s.stats.CodexCalls++
	}
}

func (s *Supervisor) logClassification(prompt types.Prompt, cls types.Classification, action string) {
	color := sourceColor(cls.Source)
	decColor := tui.BoldRed
	if cls.Decision == types.DecisionSafe {
		decColor = tui.BoldGreen
	}
	cmdDisplay := strings.TrimSpace(strings.Join(strings.Split(prompt.Command, "\n"), " "))
	if cmdDisplay == "" {
		cmdDisplay = "<unparsed>"
	}
	targetLabel := ""
	if prompt.Target != "" {
		targetLabel = " · target:" + prompt.Target
	}
	_, _ = fmt.Fprintf(
		s.out,
		"%s[%s]%s %s[%-12s]%s %s%s%s · worker:%s%s  ──►  %s%s%s (%s)\n"+
			"           %scmd:   %s %s\n"+
			"           %sreason:%s %s\n",
		tui.Dim, s.now().Format("15:04:05"), tui.Reset,
		color, cls.Source, tui.Reset,
		tui.Cyan, prompt.Pane.Target, targetLabel, prompt.Worker, tui.Reset,
		decColor, cls.Decision, tui.Reset, action,
		tui.Dim, tui.Reset, cmdDisplay,
		tui.Dim, tui.Reset, cls.Reason,
	)
}

func (s *Supervisor) logLine(tag, color, msg string) {
	tui.WriteLog(s.out, s.now(), tag, color, msg)
}

func (s *Supervisor) refreshPanel() {
	if !s.panel.Active() {
		return
	}
	s.panel.DrawStatus(tui.PanelStatus{
		Session:        s.session,
		Target:         s.target,
		ConnectedPanes: s.connectedPanes,
		Paused:         s.paused,
		DryRun:         s.dryRun,
		FullAuto:       s.fullAuto,
		Approved:       s.stats.Approved,
		HumanReview:    s.stats.HumanReview,
		CodexCalls:     s.stats.CodexCalls,
		CacheHits:      s.stats.CacheHits,
	})
}

func sourceColor(src types.Source) string {
	switch src {
	case types.SourceProtected:
		return tui.BoldRed
	case types.SourceFailSafe, types.SourceFullAuto:
		return tui.BoldYellow
	case types.SourceLocalReview:
		return tui.Yellow
	case types.SourceLocalSafe:
		return tui.BoldGreen
	case types.SourceCacheHit:
		return tui.BoldCyan
	case types.SourceCodexAI:
		return tui.BoldMagenta
	default:
		return tui.Blue
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func syncLegacyTmuxKeys(rules *types.Rules) {
	if rules == nil || len(rules.Targets) == 0 {
		return
	}
	agy, ok := rules.Targets["agy"]
	if !ok {
		return
	}
	cloned := mapsCloneTargets(rules.Targets)
	if len(rules.Tmux.ApproveKeys) > 0 && slices.Equal(agy.ApproveKeys, []string{"Enter"}) && !slices.Equal(rules.Tmux.ApproveKeys, []string{"Enter"}) {
		agy.ApproveKeys = slices.Clone(rules.Tmux.ApproveKeys)
	}
	if len(rules.Tmux.SwarmApproveKeys) > 0 && slices.Equal(agy.SwarmApproveKeys, []string{"C-k"}) && !slices.Equal(rules.Tmux.SwarmApproveKeys, []string{"C-k"}) {
		agy.SwarmApproveKeys = slices.Clone(rules.Tmux.SwarmApproveKeys)
	}
	cloned["agy"] = agy
	rules.Targets = cloned
}

func mapsCloneTargets(in map[string]types.TargetProfile) map[string]types.TargetProfile {
	out := make(map[string]types.TargetProfile, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
