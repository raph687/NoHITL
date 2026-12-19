package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/raph687/NoHITL/internal/types"
)

var (
	boxEdgeRe      = regexp.MustCompile(`^[\s│┃|┌┐└┘├┤┬┴┼╭╮╰╯─━═╌╍┄┅┈┉+\-]+$`)
	optionLineRe   = regexp.MustCompile(`(?i)^\s*(?:[❯›>●•*]\s*)?(?:\[?\d+\]?[.)]\s*)?(?:allow|yes|approve|deny|no|reject|cancel|skip|always|once)\b`)
	activeFooterRe = regexp.MustCompile(`(?i)(?:^(?:use\s+arrow|press\s+enter|esc\s+to\s+cancel|↑/↓|enter\s+to\s+confirm|tab\s+to\s+amend|\?\s+for\s+shortcuts|[●•*]\s*(?:Swarm|Agent)\(|>\s*$)|[·•|]\s*(?:esc\s+to\s+cancel|enter\s+to\s+confirm))`)
	ctrlKApproveRe = regexp.MustCompile(`(?i)ctrl\+k\s+approve`)
	swarmHeaderRe  = regexp.MustCompile(`(?i)^([a-zA-Z0-9._-]+)\s+needs\s+approval\s+for\s+(\S+)`)
	swarmBlockedRe = regexp.MustCompile(`Swarm Worker \(([^)]+)\)\)\s+Blocked`)
	swarmToolRe    = regexp.MustCompile(`^[●•*]?\s*([A-Za-z0-9_-]+)\((.*)$`)
	reqPermRe      = regexp.MustCompile(`(?i)requesting permission for\s*:\s*$`)
	destinationRe  = regexp.MustCompile(`(?i)^destination\s*:\s*(.+)$`)
	metaHeaderRe   = regexp.MustCompile(`(?i)^(?:worker|agent|swarm|tool|directory|cwd|path|reason|environment|description|destination)\s*:`)
	shellLikeRe    = regexp.MustCompile(`^[a-zA-Z0-9_./-]+(?:\s+.+)?$`)
	danglingOpRe   = regexp.MustCompile(`(?:&&|\|\||\||;)\s*$`)
	blockKeyEndRe  = regexp.MustCompile(`(?:;\s*|\b(?:do|then|else)\s*|[{(]\s*)$`)
)

type compiledProfile struct {
	name              string
	approveKeys       []string
	swarmApproveKeys  []string
	enableSwarm       bool
	unwrapShell       bool
	multilineCommands bool
	shellHeaders      []*regexp.Regexp
	nonShellHeaders   []*regexp.Regexp
	cmdBlockStart     *regexp.Regexp
	cmdBlockEnd       *regexp.Regexp
	cmdPrefixes       []*regexp.Regexp
	triggers          []*regexp.Regexp
	optionPatterns    []*regexp.Regexp
	footerPatterns    []*regexp.Regexp
	workerPatterns    []*regexp.Regexp
}

type Parser struct {
	activeTarget      string
	profiles          []*compiledProfile
	profileByName     map[string]*compiledProfile
	workerPatterns    []*regexp.Regexp
	truncationMarkers []string
	hostname          string
}

func New(cfg types.ParserConfig) (*Parser, error) {
	return NewForRules(types.Rules{
		Parser:  cfg,
		Target:  "auto",
		Targets: defaultTargetProfiles(cfg),
	}, "auto")
}

func NewForRules(rules types.Rules, targetOverride string) (*Parser, error) {
	if _, err := compileRegexes(rules.Parser.PromptTriggers); err != nil {
		return nil, fmt.Errorf("compile prompt_triggers: %w", err)
	}
	if _, err := compileRegexes(rules.Parser.CommandPrefixes); err != nil {
		return nil, fmt.Errorf("compile command_prefixes: %w", err)
	}
	workerPatterns, err := compileRegexes(rules.Parser.WorkerPatterns)
	if err != nil {
		return nil, fmt.Errorf("compile worker_patterns: %w", err)
	}

	activeTarget := strings.TrimSpace(targetOverride)
	if activeTarget == "" {
		activeTarget = strings.TrimSpace(rules.Target)
	}
	if activeTarget == "" {
		activeTarget = "auto"
	}

	defaults := defaultTargetProfiles(rules.Parser)
	targetMap := make(map[string]types.TargetProfile, max(len(defaults), len(rules.Targets)))
	if len(rules.Targets) == 0 {
		for k, v := range defaults {
			targetMap[k] = v
		}
	} else {
		for k, v := range rules.Targets {
			targetMap[k] = v
		}
		if agy, ok := targetMap["agy"]; ok {
			if len(agy.CommandPrefixes) == 0 {
				agy.CommandPrefixes = slices.Clone(rules.Parser.CommandPrefixes)
			}
			if len(agy.PromptTriggers) == 0 {
				agy.PromptTriggers = slices.Clone(rules.Parser.PromptTriggers)
			}
			targetMap["agy"] = agy
		}
	}

	if activeTarget != "auto" {
		if _, ok := targetMap[activeTarget]; !ok {
			return nil, fmt.Errorf("unknown target profile %q", activeTarget)
		}
	}

	byName := make(map[string]*compiledProfile, len(targetMap))
	for name, prof := range targetMap {
		cp, err := compileProfile(name, prof)
		if err != nil {
			return nil, fmt.Errorf("target %q: %w", name, err)
		}
		byName[name] = cp
	}

	ordered := orderProfiles(byName)
	markers := slices.Clone(rules.Parser.TruncationMarkers)
	host, _ := os.Hostname()

	return &Parser{
		activeTarget:      activeTarget,
		profiles:          ordered,
		profileByName:     byName,
		workerPatterns:    workerPatterns,
		truncationMarkers: markers,
		hostname:          host,
	}, nil
}

func defaultTargetProfiles(cfg types.ParserConfig) map[string]types.TargetProfile {
	agyPrefixes := cfg.CommandPrefixes
	if len(agyPrefixes) == 0 {
		agyPrefixes = []string{
			`(?i)^\s*(?:command|cmd|run|bash|shell|exec)\s*:\s*(.+)$`,
			`^\s*[│|]?\s*\$\s+(.+)$`,
		}
	}
	agyTriggers := cfg.PromptTriggers
	if len(agyTriggers) == 0 {
		agyTriggers = []string{
			`(?i)^run this command\??$`,
			`(?i)(allow|approve|permit|confirm|run)\s+(this\s+)?(command|tool|action|shell)`,
			`(?i)\b(yes,\s*run command|allow once|allow always|yes,\s*allow|approve command)\b`,
			`(?i)\[\s*y\s*/\s*n\s*\]|\(\s*y\s*/\s*n\s*\)`,
		}
	}
	return map[string]types.TargetProfile{
		"agy": {
			ApproveKeys:      []string{"Enter"},
			SwarmApproveKeys: []string{"C-k"},
			EnableSwarm:      true,
			CommandPrefixes:  slices.Clone(agyPrefixes),
			PromptTriggers:   slices.Clone(agyTriggers),
		},
		"claude": {
			ApproveKeys:       []string{"Enter"},
			UnwrapShell:       true,
			ShellHeaders:      []string{`(?i)^(?:bash|powershell|shell)\s+command$`},
			NonShellHeaders:   []string{`(?i)^(?:(?:edit|create|write|read|delete)\s+file|webfetch|fetch|mcp\b|notebookedit|tool\b).*`},
			CommandBlockStart: `^[\s╌╍┄┅┈┉]{8,}$`,
			CommandBlockEnd:   `^[\s╌╍┄┅┈┉]{8,}$`,
			PromptTriggers:    []string{`(?i)^do you want to .+\?$`},
			OptionPatterns:    []string{`(?i)^\s*(?:[❯›>●•*]\s*)?1[.)]\s*yes\b`},
			FooterPatterns:    []string{`(?i)esc\s+to\s+cancel`},
		},
		"codex": {
			ApproveKeys:       []string{"Enter"},
			UnwrapShell:       true,
			MultilineCommands: true,
			ShellHeaders:      []string{`(?i)^would you like to run the following command\?$`},
			NonShellHeaders:   []string{`(?i)^would you like to .+\?$`},
			CommandPrefixes:   []string{`^\s*\$\s+(.+)$`},
			PromptTriggers:    []string{`(?i)^\s*[❯›>●]?\s*1\.\s*yes,\s*proceed\b`},
			OptionPatterns:    []string{`(?i)^\s*(?:[❯›>●]\s*)?[1-9][.)]\s*(?:yes|no)\b`},
			FooterPatterns:    []string{`(?i)press\s+enter\s+to\s+confirm\s+or\s+esc\s+to\s+cancel`},
		},
	}
}

func compileProfile(name string, prof types.TargetProfile) (*compiledProfile, error) {
	shellHeaders, err := compileRegexes(prof.ShellHeaders)
	if err != nil {
		return nil, fmt.Errorf("shell_headers: %w", err)
	}
	nonShellHeaders, err := compileRegexes(prof.NonShellHeaders)
	if err != nil {
		return nil, fmt.Errorf("non_shell_headers: %w", err)
	}
	var blockStart, blockEnd *regexp.Regexp
	if prof.CommandBlockStart != "" {
		blockStart, err = regexp.Compile(prof.CommandBlockStart)
		if err != nil {
			return nil, fmt.Errorf("command_block_start: %w", err)
		}
	}
	if prof.CommandBlockEnd != "" {
		blockEnd, err = regexp.Compile(prof.CommandBlockEnd)
		if err != nil {
			return nil, fmt.Errorf("command_block_end: %w", err)
		}
	}
	cmdPrefixes, err := compileRegexes(prof.CommandPrefixes)
	if err != nil {
		return nil, fmt.Errorf("command_prefixes: %w", err)
	}
	triggers, err := compileRegexes(prof.PromptTriggers)
	if err != nil {
		return nil, fmt.Errorf("prompt_triggers: %w", err)
	}
	options, err := compileRegexes(prof.OptionPatterns)
	if err != nil {
		return nil, fmt.Errorf("option_patterns: %w", err)
	}
	footers, err := compileRegexes(prof.FooterPatterns)
	if err != nil {
		return nil, fmt.Errorf("footer_patterns: %w", err)
	}
	workers, err := compileRegexes(prof.WorkerPatterns)
	if err != nil {
		return nil, fmt.Errorf("worker_patterns: %w", err)
	}

	return &compiledProfile{
		name:              name,
		approveKeys:       slices.Clone(prof.ApproveKeys),
		swarmApproveKeys:  slices.Clone(prof.SwarmApproveKeys),
		enableSwarm:       prof.EnableSwarm,
		unwrapShell:       prof.UnwrapShell,
		multilineCommands: prof.MultilineCommands,
		shellHeaders:      shellHeaders,
		nonShellHeaders:   nonShellHeaders,
		cmdBlockStart:     blockStart,
		cmdBlockEnd:       blockEnd,
		cmdPrefixes:       cmdPrefixes,
		triggers:          triggers,
		optionPatterns:    options,
		footerPatterns:    footers,
		workerPatterns:    workers,
	}, nil
}

func orderProfiles(byName map[string]*compiledProfile) []*compiledProfile {
	var customNames []string
	for name := range byName {
		switch name {
		case "claude", "codex", "agy":
		default:
			customNames = append(customNames, name)
		}
	}
	sort.Strings(customNames)

	out := make([]*compiledProfile, 0, len(byName))
	for _, name := range customNames {
		out = append(out, byName[name])
	}
	for _, builtin := range []string{"claude", "codex", "agy"} {
		if prof, ok := byName[builtin]; ok {
			out = append(out, prof)
		}
	}
	return out
}

func compileRegexes(patterns []string) ([]*regexp.Regexp, error) {
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, pat := range patterns {
		rx, err := regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
		out = append(out, rx)
	}
	return out, nil
}

func (p *Parser) Parse(pane types.Pane, captured string) *types.Prompt {
	clean := strings.ReplaceAll(StripANSI(captured), "\r\n", "\n")
	rawLines := strings.Split(clean, "\n")
	lines := make([]string, len(rawLines))
	for i, ln := range rawLines {
		lines[i] = strings.TrimRightFunc(ln, unicode.IsSpace)
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil
	}

	tail := lines
	if len(tail) > 40 {
		tail = tail[len(tail)-40:]
	}

	if p.activeTarget == "auto" {
		for _, prof := range p.profiles {
			if prompt, handled := p.parseWithProfile(pane, tail, prof); handled {
				return prompt
			}
		}
		return nil
	}

	prof, ok := p.profileByName[p.activeTarget]
	if !ok {
		return nil
	}
	if p.activeTarget == "agy" {
		for _, other := range p.profiles {
			if other.name == "agy" {
				continue
			}
			if _, handled := p.parseWithProfile(pane, tail, other); handled {
				return nil
			}
		}
	}
	prompt, _ := p.parseWithProfile(pane, tail, prof)
	return prompt
}

func (p *Parser) parseWithProfile(pane types.Pane, tail []string, prof *compiledProfile) (*types.Prompt, bool) {
	if prof.enableSwarm {
		if prompt, ok := p.parseSwarm(pane, tail, prof); ok {
			return prompt, true
		}
	}
	if prompt := p.parseDialog(pane, tail, prof); prompt != nil {
		return prompt, true
	}
	return nil, false
}

func (p *Parser) parseSwarm(pane types.Pane, tail []string, prof *compiledProfile) (*types.Prompt, bool) {
	ctrlKIdx := -1
	for i := len(tail) - 1; i >= 0; i-- {
		if ctrlKApproveRe.MatchString(tail[i]) {
			ctrlKIdx = i
			break
		}
	}
	if ctrlKIdx < 0 {
		return nil, false
	}

	startIdx := ctrlKIdx
	for startIdx > 0 && strings.Contains(tail[startIdx-1], "┃") {
		startIdx--
	}

	blockLines := tail[startIdx : ctrlKIdx+1]
	cleanedLines := make([]string, len(blockLines))
	for i, ln := range blockLines {
		cleanedLines[i] = cleanLine(ln)
	}
	rawBlock := strings.Join(blockLines, "\n")

	worker := extractSwarmWorker(cleanedLines, tail[ctrlKIdx+1:])
	toolName, bodyParts, foundTool := extractSwarmTool(cleanedLines)

	var command, rawCommand, ambiguousReason string
	switch {
	case !foundTool:
		ambiguousReason = "Could not extract tool/command from Swarm approval banner"
	case toolName == "RunCommand" && isEmptyCallBody(bodyParts):
		return nil, true
	case !isShellTool(toolName):
		joined := strings.TrimSpace(strings.Join(bodyParts, " "))
		command = fmt.Sprintf("%s(%s)", toolName, strings.TrimSuffix(joined, ")"))
		ambiguousReason = fmt.Sprintf("Non-shell Swarm tool %q requires human review", toolName)
	default:
		joined := strings.TrimSpace(strings.Join(bodyParts, " "))
		if strings.HasSuffix(joined, ")") {
			command = strings.TrimSpace(joined[:len(joined)-1])
			if prof.unwrapShell {
				if inner, unwrapped := UnwrapShellCommand(command); unwrapped {
					rawCommand = command
					command = strings.TrimSpace(inner)
				}
			}
			ambiguousReason = p.checkAmbiguity(command)
		} else {
			command = joined
			ambiguousReason = "Swarm Bash command appears truncated (missing closing ')')"
		}
	}

	normCmd := NormalizeCommand(command)
	if normCmd == "" {
		normCmd = "<unparsed>"
	}
	fp := shortSHA256(fmt.Sprintf("swarm|%s|%s|%s|%s|%s", prof.name, pane.ID, worker, normCmd, rawBlock))

	return &types.Prompt{
		Pane:            pane,
		Target:          prof.name,
		Worker:          worker,
		Command:         command,
		RawCommand:      rawCommand,
		RawBlock:        rawBlock,
		Fingerprint:     fp,
		AmbiguousReason: ambiguousReason,
		Kind:            types.KindSwarm,
		ApproveKeys:     slices.Clone(prof.swarmApproveKeys),
	}, true
}

func extractSwarmWorker(cleanedLines, belowBanner []string) string {
	for _, cl := range cleanedLines {
		if m := swarmHeaderRe.FindStringSubmatch(cl); m != nil {
			if !strings.EqualFold(m[1], "worker") {
				return m[1]
			}
			break
		}
	}
	for _, ln := range belowBanner {
		if m := swarmBlockedRe.FindStringSubmatch(ln); m != nil {
			if w := strings.TrimSpace(m[1]); w != "" {
				return w
			}
		}
	}
	return "swarm-worker"
}

func extractSwarmTool(cleanedLines []string) (string, []string, bool) {
	var (
		toolName  string
		bodyParts []string
		capturing bool
	)
	for _, cl := range cleanedLines {
		if cl == "" || boxEdgeRe.MatchString(cl) || ctrlKApproveRe.MatchString(cl) {
			if capturing {
				break
			}
			continue
		}
		if !capturing {
			if m := swarmToolRe.FindStringSubmatch(cl); m != nil {
				toolName = m[1]
				bodyParts = append(bodyParts, strings.TrimSpace(m[2]))
				capturing = true
			}
			continue
		}
		bodyParts = append(bodyParts, strings.TrimSpace(cl))
	}
	return toolName, bodyParts, capturing
}

func isEmptyCallBody(parts []string) bool {
	joined := strings.TrimSpace(strings.Join(parts, ""))
	return joined == "" || joined == ")"
}

func isShellTool(name string) bool {
	switch strings.ToLower(name) {
	case "bash", "shell", "command", "run_command":
		return true
	default:
		return false
	}
}

func (p *Parser) parseDialog(pane types.Pane, tail []string, prof *compiledProfile) *types.Prompt {
	minIdx := max(0, len(tail)-24)

	triggerIdx := -1
	for idx := len(tail) - 1; idx >= minIdx; idx-- {
		cleaned := cleanLine(tail[idx])
		if cleaned == "" || boxEdgeRe.MatchString(tail[idx]) {
			continue
		}
		if matchesAny(prof.triggers, cleaned) && p.isActiveMenu(tail, idx, prof) {
			triggerIdx = idx
			break
		}
	}
	if triggerIdx < 0 {
		return nil
	}

	var (
		dialogStartIdx  int
		command         string
		rawCommand      string
		ambiguousReason string
	)

	switch {
	case prof.cmdBlockStart != nil:
		ok := false
		dialogStartIdx, command, ambiguousReason, ok = p.extractFencedDialog(tail, triggerIdx, prof)
		if !ok {
			return nil
		}
	case len(prof.shellHeaders) > 0 || len(prof.nonShellHeaders) > 0:
		ok := false
		dialogStartIdx, command, ambiguousReason, ok = p.extractHeaderDialog(tail, triggerIdx, prof)
		if !ok {
			return nil
		}
	default:
		dialogStartIdx = max(0, triggerIdx-16)
		blockLines := tail[dialogStartIdx:]
		command = strings.TrimSpace(p.extractCommandFromBlock(blockLines, triggerIdx-dialogStartIdx, prof))
	}

	blockLines := tail[dialogStartIdx:]
	rawBlock := strings.Join(blockLines, "\n")
	worker := p.detectWorker(pane, blockLines, prof)

	if ambiguousReason == "" && prof.unwrapShell && command != "" {
		if inner, unwrapped := UnwrapShellCommand(command); unwrapped {
			rawCommand = command
			command = strings.TrimSpace(inner)
		}
	}
	if ambiguousReason == "" {
		ambiguousReason = p.checkAmbiguity(command)
	}

	normCmd := NormalizeCommand(command)
	if normCmd == "" {
		normCmd = "<unparsed>"
	}
	fp := shortSHA256(fmt.Sprintf("%s|%s|%s|%s|%s", prof.name, pane.ID, worker, normCmd, lastRunes(rawBlock, 200)))

	return &types.Prompt{
		Pane:            pane,
		Target:          prof.name,
		Worker:          worker,
		Command:         command,
		RawCommand:      rawCommand,
		RawBlock:        rawBlock,
		Fingerprint:     fp,
		AmbiguousReason: ambiguousReason,
		Kind:            types.KindStandard,
		ApproveKeys:     slices.Clone(prof.approveKeys),
	}
}

func (p *Parser) extractFencedDialog(tail []string, triggerIdx int, prof *compiledProfile) (int, string, string, bool) {
	lookback := max(0, triggerIdx-28)
	endFence := prof.cmdBlockEnd
	if endFence == nil {
		endFence = prof.cmdBlockStart
	}

	cmdStartIdx, cmdEndIdx := -1, -1
	for i := triggerIdx - 1; i >= lookback; i-- {
		if cmdEndIdx < 0 {
			if endFence.MatchString(tail[i]) {
				cmdEndIdx = i
			}
			continue
		}
		if prof.cmdBlockStart.MatchString(tail[i]) {
			cmdStartIdx = i
			break
		}
	}
	if cmdStartIdx < 0 {
		cmdEndIdx = -1
	}

	divSearchFrom := triggerIdx - 1
	if cmdStartIdx >= 0 {
		divSearchFrom = cmdStartIdx - 1
	}
	dialogStartIdx := lookback
	headerSearchStart := lookback
	for i := divSearchFrom; i >= lookback; i-- {
		if boxEdgeRe.MatchString(tail[i]) && !prof.cmdBlockStart.MatchString(tail[i]) {
			dialogStartIdx = i
			headerSearchStart = i + 1
			break
		}
	}

	headerLimit := triggerIdx
	if cmdStartIdx >= 0 {
		headerLimit = cmdStartIdx
	}

	var header, subtitle string
	for i := headerSearchStart; i < headerLimit; i++ {
		if boxEdgeRe.MatchString(tail[i]) {
			continue
		}
		cl := cleanLine(tail[i])
		if cl == "" {
			continue
		}
		if header == "" {
			header = cl
		} else if subtitle == "" {
			subtitle = cl
			break
		}
	}
	if header == "" {
		return 0, "", "", false
	}

	if matchesAny(prof.shellHeaders, header) {
		if cmdStartIdx >= 0 && cmdEndIdx > cmdStartIdx {
			cmd := strings.TrimSpace(extractFencedCommand(tail[cmdStartIdx+1 : cmdEndIdx]))
			return dialogStartIdx, cmd, "", true
		}
		sub := tail[headerSearchStart : triggerIdx+1]
		cmd := strings.TrimSpace(p.extractCommandFromBlock(sub, len(sub)-1, prof))
		return dialogStartIdx, cmd, "", true
	}

	if cmdStartIdx >= 0 || matchesAny(prof.nonShellHeaders, header) {
		label := header
		if subtitle != "" {
			label = header + ": " + subtitle
		}
		reason := fmt.Sprintf("Non-shell %s prompt %q requires human review", prof.name, header)
		return dialogStartIdx, label, reason, true
	}

	return 0, "", "", false
}

func (p *Parser) extractHeaderDialog(tail []string, triggerIdx int, prof *compiledProfile) (int, string, string, bool) {
	lookback := max(0, triggerIdx-28)
	for hIdx := triggerIdx - 1; hIdx >= lookback; hIdx-- {
		if boxEdgeRe.MatchString(tail[hIdx]) {
			continue
		}
		hClean := cleanLine(tail[hIdx])
		if hClean == "" {
			continue
		}
		if matchesAny(prof.shellHeaders, hClean) {
			sub := tail[hIdx+1 : triggerIdx+1]
			cmd := strings.TrimSpace(p.extractCommandFromBlock(sub, len(sub)-1, prof))
			return hIdx, cmd, "", true
		}
		if matchesAny(prof.nonShellHeaders, hClean) {
			label := hClean
			for j := hIdx + 1; j < triggerIdx; j++ {
				if m := destinationRe.FindStringSubmatch(cleanLine(tail[j])); len(m) > 1 {
					label = fmt.Sprintf("%s (%s)", hClean, strings.TrimSpace(m[1]))
					break
				}
			}
			reason := fmt.Sprintf("Non-shell %s prompt %q requires human review", prof.name, hClean)
			return hIdx, label, reason, true
		}
	}
	return 0, "", "", false
}

func extractFencedCommand(boxLines []string) string {
	var out []string
	for _, raw := range boxLines {
		trimmedLeft := strings.TrimLeft(raw, " \t")
		if strings.HasPrefix(trimmedLeft, "│") {
			afterBar := strings.TrimPrefix(trimmedLeft, "│")
			content := strings.TrimSpace(afterBar)
			if content == "" {
				continue
			}
			if len(out) > 0 && strings.HasPrefix(afterBar, "  ") && !blockKeyEndRe.MatchString(out[len(out)-1]) {
				out[len(out)-1] += " " + content
			} else {
				out = append(out, content)
			}
			continue
		}
		content := strings.TrimSpace(raw)
		if content != "" {
			out = append(out, content)
		}
	}
	return strings.Join(out, "\n")
}

func (p *Parser) isActiveMenu(tail []string, triggerIdx int, prof *compiledProfile) bool {
	if len(prof.optionPatterns) > 0 {
		foundOpt := false
		for _, raw := range tail[triggerIdx:] {
			if matchesAny(prof.optionPatterns, cleanLine(raw)) {
				foundOpt = true
				break
			}
		}
		if !foundOpt {
			return false
		}
	}

	below := tail[triggerIdx+1:]
	lastOptRel := -1
	for i, raw := range below {
		cl := cleanLine(raw)
		if optionLineRe.MatchString(cl) || matchesAny(prof.optionPatterns, cl) {
			lastOptRel = i
		}
	}

	afterMenu := below
	if lastOptRel >= 0 {
		afterMenu = below[lastOptRel+1:]
	}

	for _, raw := range afterMenu {
		cleaned := cleanLine(raw)
		if cleaned == "" || boxEdgeRe.MatchString(raw) || optionLineRe.MatchString(cleaned) || matchesAny(prof.optionPatterns, cleaned) {
			continue
		}
		if matchesAny(prof.triggers, cleaned) || activeFooterRe.MatchString(cleaned) || matchesAny(prof.footerPatterns, cleaned) {
			continue
		}
		return false
	}
	return true
}

func (p *Parser) detectWorker(pane types.Pane, blockLines []string, prof *compiledProfile) string {
	patterns := prof.workerPatterns
	if len(patterns) == 0 {
		patterns = p.workerPatterns
	}
	for i := len(blockLines) - 1; i >= 0; i-- {
		cleaned := cleanLine(blockLines[i])
		for _, rx := range patterns {
			if m := rx.FindStringSubmatch(cleaned); len(m) > 1 && m[1] != "" {
				return m[1]
			}
		}
	}
	if pane.Title != "" && !p.isIgnoredTitle(pane.Title) {
		return pane.Title
	}
	if pane.WindowName != "" && !p.isIgnoredTitle(pane.WindowName) {
		return pane.WindowName
	}
	return "main"
}

func (p *Parser) isIgnoredTitle(title string) bool {
	switch title {
	case "agy", "claude", "codex", "gemini", "bash", "zsh", "sh", "fish":
		return true
	}
	return p.hostname != "" && title == p.hostname
}

func (p *Parser) extractCommandFromBlock(blockLines []string, triggerRelIdx int, prof *compiledProfile) string {
	limit := triggerRelIdx
	if limit >= len(blockLines) {
		limit = len(blockLines) - 1
	}

	for idx := limit; idx >= 0; idx-- {
		if reqPermRe.MatchString(cleanLine(blockLines[idx])) {
			var cmdLines []string
			for j := idx + 1; j < triggerRelIdx; j++ {
				rawJ := blockLines[j]
				cleanJ := cleanLine(rawJ)
				if cleanJ == "" {
					if len(cmdLines) > 0 {
						break
					}
					continue
				}
				if boxEdgeRe.MatchString(rawJ) || optionLineRe.MatchString(cleanJ) || matchesAny(prof.triggers, cleanJ) {
					break
				}
				cmdLines = append(cmdLines, cleanJ)
			}
			if len(cmdLines) > 0 {
				return strings.Join(cmdLines, "\n")
			}
		}
	}

	if prof.multilineCommands {
		for idx := 0; idx <= limit; idx++ {
			raw := blockLines[idx]
			cleaned := cleanLine(raw)
			if cleaned == "" || boxEdgeRe.MatchString(raw) {
				continue
			}
			for _, rx := range prof.cmdPrefixes {
				m := rx.FindStringSubmatch(cleaned)
				if len(m) < 2 {
					continue
				}
				cmdLines := []string{strings.TrimSpace(m[1])}
				for nextIdx := idx + 1; nextIdx < triggerRelIdx; nextIdx++ {
					nxtRaw := blockLines[nextIdx]
					nxtClean := cleanLine(nxtRaw)
					if nxtClean == "" || boxEdgeRe.MatchString(nxtRaw) || optionLineRe.MatchString(nxtClean) || matchesAny(prof.optionPatterns, nxtClean) || matchesAny(prof.triggers, nxtClean) {
						break
					}
					if strings.HasPrefix(nxtRaw, "  ") {
						cmdLines = append(cmdLines, strings.TrimRightFunc(nxtRaw[2:], unicode.IsSpace))
					} else {
						cmdLines = append(cmdLines, nxtClean)
					}
				}
				return strings.Join(cmdLines, "\n")
			}
		}
	}

	for idx := limit; idx >= 0; idx-- {
		raw := blockLines[idx]
		cleaned := cleanLine(raw)
		if cleaned == "" || boxEdgeRe.MatchString(raw) {
			continue
		}
		for _, rx := range prof.cmdPrefixes {
			m := rx.FindStringSubmatch(cleaned)
			if len(m) < 2 {
				continue
			}
			cmd := strings.TrimSpace(m[1])
			for nextIdx := idx + 1; nextIdx < triggerRelIdx; nextIdx++ {
				nxtRaw := blockLines[nextIdx]
				nxtClean := cleanLine(nxtRaw)
				if nxtClean == "" || boxEdgeRe.MatchString(nxtRaw) || optionLineRe.MatchString(nxtClean) || matchesAny(prof.triggers, nxtClean) {
					break
				}
				if strings.HasSuffix(cmd, `\`) {
					cmd = strings.TrimRightFunc(cmd[:len(cmd)-1], unicode.IsSpace) + " " + nxtClean
				} else if strings.HasPrefix(nxtRaw, "    ") || strings.HasPrefix(nxtRaw, "\t") {
					cmd = cmd + " " + nxtClean
				} else {
					break
				}
			}
			return cmd
		}
	}

	for idx := triggerRelIdx - 1; idx >= 0; idx-- {
		raw := blockLines[idx]
		cleaned := cleanLine(raw)
		if cleaned == "" || boxEdgeRe.MatchString(raw) || optionLineRe.MatchString(cleaned) || matchesAny(prof.triggers, cleaned) {
			continue
		}
		if metaHeaderRe.MatchString(cleaned) {
			continue
		}
		if hasIndentOrBox(raw) || shellLikeRe.MatchString(cleaned) {
			return cleaned
		}
	}

	return ""
}

func (p *Parser) checkAmbiguity(command string) string {
	stripped := strings.TrimSpace(command)
	if stripped == "" {
		return "Empty or missing command text"
	}
	for _, marker := range p.truncationMarkers {
		if marker == "" {
			continue
		}
		if marker == "..." {
			if hasTruncationEllipsis(command) {
				return fmt.Sprintf("Command appears truncated (contains %q)", marker)
			}
		} else if strings.Contains(command, marker) {
			return fmt.Sprintf("Command appears truncated (contains %q)", marker)
		}
	}
	if strings.HasSuffix(stripped, `\`) {
		return "Command ends with line continuation backslash (incomplete)"
	}
	if danglingOpRe.MatchString(stripped) {
		return "Command ends with dangling shell operator (incomplete)"
	}
	tokens, err := SplitTokens(stripped)
	if err != nil {
		return fmt.Sprintf("Unbalanced quotes or incomplete shell syntax (%v)", err)
	}
	if len(tokens) == 0 {
		return "No executable tokens parsed"
	}
	return ""
}

func matchesAny(rxs []*regexp.Regexp, s string) bool {
	for _, rx := range rxs {
		if rx.MatchString(s) {
			return true
		}
	}
	return false
}

// hasTruncationEllipsis allows Go's "./..." package wildcard while flagging other "..." sequences.
func hasTruncationEllipsis(cmd string) bool {
	for i := 0; i+3 <= len(cmd); i++ {
		if cmd[i:i+3] == "..." && (i == 0 || cmd[i-1] != '/') {
			return true
		}
	}
	return false
}

func cleanLine(line string) string {
	trimmed := strings.TrimSpace(line)
	for _, border := range []string{"│", "┃", "|"} {
		if strings.HasPrefix(trimmed, border) {
			inner := strings.TrimPrefix(trimmed, border)
			inner = strings.TrimSuffix(inner, border)
			return strings.TrimSpace(inner)
		}
	}
	return trimmed
}

func hasIndentOrBox(raw string) bool {
	if strings.HasPrefix(raw, "  ") || strings.HasPrefix(raw, "\t") {
		return true
	}
	trimmed := strings.TrimSpace(raw)
	return strings.HasPrefix(trimmed, "│") || strings.HasPrefix(trimmed, "|")
}

func lastRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}

func shortSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
