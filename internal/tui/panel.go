package tui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

const HeaderRows = 4

type PanelStatus struct {
	Session        string
	Target         string
	ConnectedPanes int
	Paused         bool
	DryRun         bool
	FullAuto       bool
	Approved       int
	HumanReview    int
	CodexCalls     int
	CacheHits      int
}

type Panel struct {
	out     io.Writer
	enabled bool
	active  bool
	sizeFn  func() (int, int)
}

func NewPanel(out io.Writer, enabled bool, sizeFn func() (int, int)) *Panel {
	return &Panel{
		out:     out,
		enabled: enabled,
		sizeFn:  sizeFn,
	}
}

func NewStdPanel(f *os.File) *Panel {
	if f == nil {
		return &Panel{}
	}
	fd := int(f.Fd())
	enabled := term.IsTerminal(fd)
	return &Panel{
		out:     f,
		enabled: enabled,
		sizeFn: func() (int, int) {
			cols, rows, err := term.GetSize(fd)
			if err != nil {
				return 100, 30
			}
			return cols, rows
		},
	}
}

func (p *Panel) Active() bool {
	return p != nil && p.active
}

func (p *Panel) Setup() {
	if p == nil || !p.enabled || p.out == nil {
		return
	}
	_, rows := p.termSize()
	_, _ = fmt.Fprintf(p.out, "\033[2J\033[%d;%dr\033[%d;1H", HeaderRows+1, rows, HeaderRows+1)
	p.active = true
}

func (p *Panel) Resize() {
	if p == nil || !p.active || p.out == nil {
		return
	}
	_, rows := p.termSize()
	_, _ = fmt.Fprintf(p.out, "\0337\033[%d;%dr\0338", HeaderRows+1, rows)
}

func (p *Panel) Draw(line1, line2, line3 string) {
	if p == nil || !p.active || p.out == nil {
		return
	}
	cols, _ := p.termSize()
	divider := strings.Repeat("─", cols)
	_, _ = fmt.Fprintf(
		p.out,
		"\0337\033[1;1H\033[2K%s\033[2;1H\033[2K%s\033[3;1H\033[2K%s\033[4;1H\033[2K%s%s%s\0338",
		line1,
		line2,
		line3,
		Dim,
		divider,
		Reset,
	)
}

func (p *Panel) DrawStatus(st PanelStatus) {
	if p == nil || !p.active {
		return
	}
	var connStr string
	if st.ConnectedPanes > 0 {
		word := "panes"
		if st.ConnectedPanes == 1 {
			word = "pane"
		}
		connStr = fmt.Sprintf("%sCONNECTED (%d %s)%s", BoldGreen, st.ConnectedPanes, word, Reset)
	} else {
		connStr = fmt.Sprintf("%sWAITING (session %q not found)%s", BoldYellow, st.Session, Reset)
	}

	var modeStr string
	switch {
	case st.Paused:
		modeStr = BoldYellow + "PAUSED" + Reset
	case st.DryRun:
		modeStr = Cyan + "DRY-RUN" + Reset
	case st.FullAuto:
		modeStr = BoldYellow + "FULL-AUTO (YES TO ALL)" + Reset
	default:
		modeStr = BoldGreen + "SAFE AUTO" + Reset
	}

	targetSegment := ""
	if st.Target != "" {
		targetSegment = fmt.Sprintf(" · target=%s%s%s", Cyan, st.Target, Reset)
	}
	line1 := fmt.Sprintf(
		"%sNoHITL%s · session=%s%s%s%s · %s · mode=%s · %sok:%d rev:%d ai:%d cache:%d%s",
		Bold, Reset,
		Cyan, st.Session, Reset,
		targetSegment,
		connStr,
		modeStr,
		Dim, st.Approved, st.HumanReview, st.CodexCalls, st.CacheHits, Reset,
	)
	line2 := fmt.Sprintf(
		"%sTerminal 1:%s %stmux new -As %s%s  %s(then run your coding CLI: agy, claude, codex, ...)%s",
		Dim, Reset,
		Cyan, st.Session, Reset,
		Dim, Reset,
	)
	line3 := fmt.Sprintf(
		"%sKeys:%s %s[a]%spprove+cache  %s[g]%slob/regex  %s[y]%sfull-auto  %s[p]%sause  %s[r]%sesume  %s[s]%stats  %s[q]%suit",
		Dim, Reset,
		Bold, Reset,
		Bold, Reset,
		Bold, Reset,
		Bold, Reset,
		Bold, Reset,
		Bold, Reset,
		Bold, Reset,
	)
	p.Draw(line1, line2, line3)
}

func (p *Panel) Teardown() {
	if p == nil || !p.active || p.out == nil {
		return
	}
	_, rows := p.termSize()
	_, _ = fmt.Fprintf(p.out, "\033[r\033[%d;1H\n", rows)
	p.active = false
}

func (p *Panel) termSize() (int, int) {
	cols, rows := 100, 30
	if p.sizeFn != nil {
		cols, rows = p.sizeFn()
	}
	if cols < 40 {
		cols = 40
	}
	if rows < 10 {
		rows = 10
	}
	return cols, rows
}
