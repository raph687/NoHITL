package tui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/raph687/NoHITL/internal/classifier"
)

type SliderResult struct {
	PrefixLen int
	PrefixCmd string
	Preview   string
	Regex     string
}

func RenderSliderLine(tokens []string, k int) (string, string, string) {
	preview, regex := classifier.BuildPrefixRegex(tokens, k)
	if preview == "" {
		return "", "", ""
	}
	if k > len(tokens) {
		k = len(tokens)
	}

	selected := make([]string, k)
	for i := 0; i < k; i++ {
		selected[i] = fmt.Sprintf("%s[%s]%s", BoldGreen, tokens[i], Reset)
	}
	leftPart := strings.Join(selected, " ")

	restRaw := strings.Join(tokens[k:], " ")
	if len(restRaw) > 48 {
		restRaw = restRaw[:45] + "..."
	}
	var rightPart string
	if restRaw != "" {
		rightPart = Dim + restRaw + Reset
	}

	bar := leftPart
	if k < len(tokens) {
		bar = strings.TrimSpace(fmt.Sprintf("%s %s*%s %s", leftPart, BoldYellow, Reset, rightPart))
	}
	line := fmt.Sprintf("\r\033[K  %s   %s==> %s%s", bar, Cyan, preview, Reset)
	return line, preview, regex
}

func RunPrefixSlider(out io.Writer, keys KeySource, tokens []string, isRunning func() bool) (SliderResult, bool) {
	if len(tokens) == 0 || keys == nil {
		return SliderResult{}, false
	}

	prefixLen := 1
	_, _ = fmt.Fprintf(
		out,
		"\n%s[REGEX BUILDER]%s %s←/→ (or h/l) slide · Enter save to rules.json & approve · Esc/q cancel%s\n",
		BoldCyan, Reset, Dim, Reset,
	)

	line, preview, regex := RenderSliderLine(tokens, prefixLen)
	_, _ = io.WriteString(out, line)

	for isRunning == nil || isRunning() {
		ev := keys.ReadKey(100 * time.Millisecond)
		if ev == "" {
			if !keys.IsTTY() {
				_, _ = io.WriteString(out, "\n")
				return SliderResult{}, false
			}
			continue
		}
		switch ev {
		case "RIGHT", "l", "+":
			if prefixLen < len(tokens) {
				prefixLen++
				line, preview, regex = RenderSliderLine(tokens, prefixLen)
				_, _ = io.WriteString(out, line)
			}
		case "LEFT", "h", "-":
			if prefixLen > 1 {
				prefixLen--
				line, preview, regex = RenderSliderLine(tokens, prefixLen)
				_, _ = io.WriteString(out, line)
			}
		case "ESC", "q":
			_, _ = io.WriteString(out, "\n")
			return SliderResult{}, false
		case "ENTER":
			_, _ = io.WriteString(out, "\n")
			return SliderResult{
				PrefixLen: prefixLen,
				PrefixCmd: strings.Join(tokens[:prefixLen], " "),
				Preview:   preview,
				Regex:     regex,
			}, true
		}
	}

	_, _ = io.WriteString(out, "\n")
	return SliderResult{}, false
}
