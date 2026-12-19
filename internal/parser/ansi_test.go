package parser

import "testing"

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "plain text and utf8 box runes",
			in:   " ┃ ● Bash(go test ./...) ─ ❯ …",
			want: " ┃ ● Bash(go test ./...) ─ ❯ …",
		},
		{
			name: "sgr colors and styles",
			in:   "\x1b[1;36mAgent: frontend-1\x1b[0m\n\x1b[38;5;208mCommand:\x1b[m \x1b[38;2;0;255;128mls -la\x1b[0m",
			want: "Agent: frontend-1\nCommand: ls -la",
		},
		{
			name: "csi cursor and dec private modes",
			in:   "\x1b[?2004h\x1b[2K\x1b[1G> 1. Yes, run command\x1b[?25l",
			want: "> 1. Yes, run command",
		},
		{
			name: "osc title terminated by bel",
			in:   "\x1b]0;Antigravity CLI\x07Requesting permission for:",
			want: "Requesting permission for:",
		},
		{
			name: "multiple osc hyperlinks terminated by st on one line",
			in:   "See \x1b]8;;https://example.com/a\x1b\\doc-a\x1b]8;;\x1b\\ and \x1b]8;;https://example.com/b\x1b\\doc-b\x1b]8;;\x1b\\ now",
			want: "See doc-a and doc-b now",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripANSI(tc.in); got != tc.want {
				t.Fatalf("StripANSI(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
