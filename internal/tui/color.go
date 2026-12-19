package tui

import (
	"fmt"
	"io"
	"time"
)

const (
	Reset       = "\033[0m"
	Bold        = "\033[1m"
	Dim         = "\033[2m"
	Red         = "\033[31m"
	Green       = "\033[32m"
	Yellow      = "\033[33m"
	Blue        = "\033[34m"
	Magenta     = "\033[35m"
	Cyan        = "\033[36m"
	BoldRed     = "\033[1;31m"
	BoldGreen   = "\033[1;32m"
	BoldYellow  = "\033[1;33m"
	BoldCyan    = "\033[1;36m"
	BoldMagenta = "\033[1;35m"
)

func WriteLog(w io.Writer, now time.Time, tag, color, message string) {
	_, _ = fmt.Fprintf(
		w,
		"%s[%s]%s %s[%-12s]%s %s\n",
		Dim,
		now.Format("15:04:05"),
		Reset,
		color,
		tag,
		Reset,
		message,
	)
}
