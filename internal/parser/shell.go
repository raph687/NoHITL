package parser

import (
	"errors"
	"strings"
)

func NormalizeCommand(cmd string) string {
	return strings.Join(strings.Fields(cmd), " ")
}

func UnwrapShellCommand(cmd string) (string, bool) {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return "", false
	}

	shellBin, rest, ok := nextPlainShellToken(s)
	if !ok || !isSupportedShellBin(shellBin) {
		return "", false
	}
	flagTok, rest, ok := nextPlainShellToken(rest)
	if !ok || !isSupportedShellExecFlag(flagTok) {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	if len(rest) < 2 {
		return "", false
	}

	switch rest[0] {
	case '\'':
		return unwrapSingleQuotedArg(rest)
	case '"':
		return unwrapDoubleQuotedArg(rest)
	default:
		return "", false
	}
}

func nextPlainShellToken(s string) (string, string, bool) {
	s = strings.TrimLeft(s, " \t")
	i := 0
	for i < len(s) && s[i] != ' ' && s[i] != '\t' {
		if strings.IndexByte("'\"\\|;&><$`\n\r", s[i]) >= 0 {
			return "", "", false
		}
		i++
	}
	if i == 0 || i >= len(s) {
		return "", "", false
	}
	return s[:i], strings.TrimLeft(s[i:], " \t"), true
}

func isSupportedShellBin(tok string) bool {
	switch tok {
	case "sh", "bash", "zsh", "/bin/sh", "/bin/bash", "/bin/zsh", "/usr/bin/sh", "/usr/bin/bash", "/usr/bin/zsh":
		return true
	default:
		return false
	}
}

func isSupportedShellExecFlag(tok string) bool {
	switch tok {
	case "-c", "-lc", "-cl":
		return true
	default:
		return false
	}
}

func unwrapSingleQuotedArg(s string) (string, bool) {
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return "", false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		if s[i] != '\'' {
			b.WriteByte(s[i])
			continue
		}
		if i == len(s)-1 {
			return b.String(), true
		}
		if i+3 < len(s) && s[i:i+4] == `'\''` {
			b.WriteByte('\'')
			i += 3
			continue
		}
		return "", false
	}
	return "", false
}

func unwrapDoubleQuotedArg(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			if i+1 >= len(s) {
				return "", false
			}
			nxt := s[i+1]
			i++
			switch nxt {
			case '\n':
			case '"', '\\', '$', '`':
				b.WriteByte(nxt)
			default:
				b.WriteByte('\\')
				b.WriteByte(nxt)
			}
			continue
		}
		if ch == '"' {
			if i == len(s)-1 {
				return b.String(), true
			}
			return "", false
		}
		if ch == '`' {
			return "", false
		}
		if ch == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{') {
			return "", false
		}
		b.WriteByte(ch)
	}
	return "", false
}

func SplitTokens(cmd string) ([]string, error) {
	var (
		tokens   []string
		cur      strings.Builder
		hasToken bool
		inSingle bool
		inDouble bool
	)

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]

		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			continue
		}

		if inDouble {
			if ch == '"' {
				inDouble = false
				continue
			}
			if ch == '\\' {
				if i+1 >= len(cmd) {
					return nil, errors.New("trailing backslash in double quotes")
				}
				nxt := cmd[i+1]
				i++
				switch nxt {
				case '\n':
				case '"', '\\', '$', '`':
					cur.WriteByte(nxt)
				default:
					cur.WriteByte('\\')
					cur.WriteByte(nxt)
				}
				continue
			}
			cur.WriteByte(ch)
			continue
		}

		switch ch {
		case ' ', '\t', '\n', '\r':
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		case '\\':
			if i+1 >= len(cmd) {
				return nil, errors.New("trailing backslash")
			}
			nxt := cmd[i+1]
			i++
			if nxt == '\n' {
				continue
			}
			hasToken = true
			cur.WriteByte(nxt)
		default:
			hasToken = true
			cur.WriteByte(ch)
		}
	}

	if inSingle {
		return nil, errors.New("unclosed single quote")
	}
	if inDouble {
		return nil, errors.New("unclosed double quote")
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

// SplitSafeSegments splits a command on unquoted &&, ||, ;, and | while rejecting
// newlines, unquoted redirects/backgrounding, and command substitutions outside single quotes.
// Quoted metacharacters are replaced with spaces so safe_patterns regexes match quoted arguments.
func SplitSafeSegments(cmd string) ([]string, bool) {
	if strings.ContainsAny(cmd, "\n\r") {
		return nil, false
	}

	var (
		segments []string
		cur      strings.Builder
		inSingle bool
		inDouble bool
	)

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]

		if inSingle {
			if ch == '\'' {
				inSingle = false
				cur.WriteByte(ch)
			} else {
				cur.WriteByte(maskQuotedMeta(ch))
			}
			continue
		}

		if inDouble {
			if ch == '\\' {
				if i+1 >= len(cmd) {
					return nil, false
				}
				cur.WriteByte(maskQuotedMeta(cmd[i+1]))
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
				cur.WriteByte(ch)
				continue
			}
			if ch == '`' || (ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
				return nil, false
			}
			cur.WriteByte(maskQuotedMeta(ch))
			continue
		}

		if ch == '\\' {
			if i+1 >= len(cmd) {
				return nil, false
			}
			cur.WriteByte(maskQuotedMeta(cmd[i+1]))
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			cur.WriteByte(ch)
			continue
		}
		if ch == '<' || ch == '>' || ch == '`' || (ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
			return nil, false
		}
		if i+1 < len(cmd) && (cmd[i:i+2] == "&&" || cmd[i:i+2] == "||") {
			seg := strings.TrimSpace(cur.String())
			if seg == "" {
				return nil, false
			}
			segments = append(segments, seg)
			cur.Reset()
			i++
			continue
		}
		if ch == '&' {
			return nil, false
		}
		if ch == ';' || ch == '|' {
			seg := strings.TrimSpace(cur.String())
			if seg == "" {
				return nil, false
			}
			segments = append(segments, seg)
			cur.Reset()
			continue
		}

		cur.WriteByte(ch)
	}

	if inSingle || inDouble {
		return nil, false
	}
	seg := strings.TrimSpace(cur.String())
	if seg == "" {
		return nil, false
	}
	segments = append(segments, seg)
	return segments, true
}

func maskQuotedMeta(b byte) byte {
	if strings.IndexByte("|;&><$`", b) >= 0 {
		return ' '
	}
	return b
}
