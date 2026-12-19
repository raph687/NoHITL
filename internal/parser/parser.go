package parser

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"

	"github.com/raph687/NoHITL/internal/types"
)

var (
	boxEdgeRe      = regexp.MustCompile(`^[\s│┃|┌┐└┘├┤┬┴┼╭╮╰╯─━═+\-]+$`)
	optionLineRe   = regexp.MustCompile(`(?i)^\s*(?:[❯›>●•*]\s*)?(?:\[?\d+\]?[.)]\s*)?(?:allow|yes|approve|deny|no|reject|cancel|skip|always|once)\b`)
	activeFooterRe = regexp.MustCompile(`(?i)^(?:use\s+arrow|press\s+enter|esc\s+to\s+cancel|↑/↓|enter\s+to\s+confirm|\?\s+for\s+shortcuts|[●•*]\s*(?:Swarm|Agent)\(|>\s*$)`)
	ctrlKApproveRe = regexp.MustCompile(`(?i)ctrl\+k\s+approve`)
	swarmHeaderRe  = regexp.MustCompile(`(?i)^([a-zA-Z0-9._-]+)\s+needs\s+approval\s+for\s+(\S+)`)
	swarmBlockedRe = regexp.MustCompile(`Swarm Worker \(([^)]+)\)\)\s+Blocked`)
	swarmToolRe    = regexp.MustCompile(`^[●•*]?\s*([A-Za-z0-9_-]+)\((.*)$`)
	reqPermRe      = regexp.MustCompile(`(?i)requesting permission for\s*:\s*$`)
	metaHeaderRe   = regexp.MustCompile(`(?i)^(?:worker|agent|swarm|tool|directory|cwd|path|reason)\s*:`)
	shellLikeRe    = regexp.MustCompile(`^[a-zA-Z0-9_./-]+(?:\s+.+)?$`)
	danglingOpRe   = regexp.MustCompile(`(?:&&|\|\||\||;)\s*$`)
)

type Parser struct {
	triggers          []*regexp.Regexp
	cmdPrefixes       []*regexp.Regexp
	workerPatterns    []*regexp.Regexp
	truncationMarkers []string
	hostname          string
}

func New(cfg types.ParserConfig) (*Parser, error) {
	triggers, err := compileRegexes(cfg.PromptTriggers)
	if err != nil {
		return nil, fmt.Errorf("compile prompt_triggers: %w", err)
	}
	cmdPrefixes, err := compileRegexes(cfg.CommandPrefixes)
	if err != nil {
		return nil, fmt.Errorf("compile command_prefixes: %w", err)
	}
	workerPatterns, err := compileRegexes(cfg.WorkerPatterns)
	if err != nil {
		return nil, fmt.Errorf("compile worker_patterns: %w", err)
	}

	markers := make([]string, len(cfg.TruncationMarkers))
	copy(markers, cfg.TruncationMarkers)

	host, _ := os.Hostname()
	return &Parser{
		triggers:          triggers,
		cmdPrefixes:       cmdPrefixes,
		workerPatterns:    workerPatterns,
		truncationMarkers: markers,
		hostname:          host,
	}, nil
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

	if prompt, ok := p.parseSwarm(pane, tail); ok {
		return prompt
	}
	return p.parseStandard(pane, tail)
}

func (p *Parser) parseSwarm(pane types.Pane, tail []string) (*types.Prompt, bool) {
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

	var command, ambiguousReason string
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
	fp := shortSHA256(fmt.Sprintf("swarm|%s|%s|%s|%s", pane.ID, worker, normCmd, rawBlock))

	return &types.Prompt{
		Pane:            pane,
		Worker:          worker,
		Command:         command,
		RawBlock:        rawBlock,
		Fingerprint:     fp,
		AmbiguousReason: ambiguousReason,
		Kind:            types.KindSwarm,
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

func (p *Parser) parseStandard(pane types.Pane, tail []string) *types.Prompt {
	minIdx := 0
	if len(tail) > 24 {
		minIdx = len(tail) - 24
	}

	triggerIdx := -1
	for idx := len(tail) - 1; idx >= minIdx; idx-- {
		cleaned := cleanLine(tail[idx])
		if cleaned == "" || boxEdgeRe.MatchString(tail[idx]) {
			continue
		}
		if p.matchesTrigger(cleaned) && p.isActiveMenuBelow(tail[idx+1:]) {
			triggerIdx = idx
			break
		}
	}
	if triggerIdx < 0 {
		return nil
	}

	startIdx := 0
	if triggerIdx > 16 {
		startIdx = triggerIdx - 16
	}
	blockLines := tail[startIdx:]
	rawBlock := strings.Join(blockLines, "\n")
	worker := p.detectWorker(pane, blockLines)
	command := strings.TrimSpace(p.extractCommand(blockLines, triggerIdx-startIdx))
	ambiguousReason := p.checkAmbiguity(command)

	normCmd := NormalizeCommand(command)
	if normCmd == "" {
		normCmd = "<unparsed>"
	}
	fp := shortSHA256(fmt.Sprintf("%s|%s|%s|%s", pane.ID, worker, normCmd, lastRunes(rawBlock, 200)))

	return &types.Prompt{
		Pane:            pane,
		Worker:          worker,
		Command:         command,
		RawBlock:        rawBlock,
		Fingerprint:     fp,
		AmbiguousReason: ambiguousReason,
		Kind:            types.KindStandard,
	}
}

func (p *Parser) isActiveMenuBelow(below []string) bool {
	lastOptRel := -1
	for i, raw := range below {
		if optionLineRe.MatchString(cleanLine(raw)) {
			lastOptRel = i
		}
	}

	afterMenu := below
	if lastOptRel >= 0 {
		afterMenu = below[lastOptRel+1:]
	}

	for _, raw := range afterMenu {
		cleaned := cleanLine(raw)
		if cleaned == "" || boxEdgeRe.MatchString(raw) || optionLineRe.MatchString(cleaned) {
			continue
		}
		if p.matchesTrigger(cleaned) || activeFooterRe.MatchString(cleaned) {
			continue
		}
		return false
	}
	return true
}

func (p *Parser) detectWorker(pane types.Pane, blockLines []string) string {
	for i := len(blockLines) - 1; i >= 0; i-- {
		cleaned := cleanLine(blockLines[i])
		for _, rx := range p.workerPatterns {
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
	case "agy", "bash", "zsh", "sh":
		return true
	}
	return p.hostname != "" && title == p.hostname
}

func (p *Parser) extractCommand(blockLines []string, triggerRelIdx int) string {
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
				if boxEdgeRe.MatchString(rawJ) || optionLineRe.MatchString(cleanJ) || p.matchesTrigger(cleanJ) {
					break
				}
				cmdLines = append(cmdLines, cleanJ)
			}
			if len(cmdLines) > 0 {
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
		for _, rx := range p.cmdPrefixes {
			m := rx.FindStringSubmatch(cleaned)
			if len(m) < 2 {
				continue
			}
			cmd := strings.TrimSpace(m[1])
			for nextIdx := idx + 1; nextIdx < triggerRelIdx; nextIdx++ {
				nxtRaw := blockLines[nextIdx]
				nxtClean := cleanLine(nxtRaw)
				if nxtClean == "" || boxEdgeRe.MatchString(nxtRaw) || optionLineRe.MatchString(nxtClean) || p.matchesTrigger(nxtClean) {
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
		if cleaned == "" || boxEdgeRe.MatchString(raw) || optionLineRe.MatchString(cleaned) || p.matchesTrigger(cleaned) {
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

func (p *Parser) matchesTrigger(s string) bool {
	for _, rx := range p.triggers {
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
