package parser

import (
	"errors"
	"strings"
)

func NormalizeCommand(cmd string) string {
	return strings.Join(strings.Fields(cmd), " ")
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
