package parser

import (
	"reflect"
	"testing"
)

func TestNormalizeCommand(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace only", in: "   \t\n  ", want: ""},
		{name: "single line spacing", in: "  git   status   -sb  ", want: "git status -sb"},
		{name: "multiline command", in: "git log --oneline\n   --graph\t-n 10\r\n", want: "git log --oneline --graph -n 10"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeCommand(tc.in); got != tc.want {
				t.Fatalf("NormalizeCommand(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSplitTokens(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    []string
		wantErr bool
	}{
		{
			name: "empty string",
			in:   "",
			want: nil,
		},
		{
			name: "whitespace only",
			in:   "   \t\n ",
			want: nil,
		},
		{
			name: "simple words",
			in:   "go test -race ./...",
			want: []string{"go", "test", "-race", "./..."},
		},
		{
			name: "single quotes preserve literal characters and backslashes",
			in:   `grep 'a b "c" \d $e' app.go`,
			want: []string{"grep", `a b "c" \d $e`, "app.go"},
		},
		{
			name: "single quote ending with literal backslash is closed",
			in:   `echo 'trailing\'`,
			want: []string{"echo", `trailing\`},
		},
		{
			name: "double quotes unescape posix specials and keep regex escapes",
			in:   `rg "\bParse\b \"quoted\" \\ \$var \` + "`" + `lit" internal/`,
			want: []string{"rg", `\bParse\b "quoted" \ $var ` + "`lit", "internal/"},
		},
		{
			name: "adjacent quoted segments concatenate",
			in:   `--flag="foo bar" 'hello'" world"`,
			want: []string{"--flag=foo bar", "hello world"},
		},
		{
			name: "empty quoted arguments preserved",
			in:   `git commit -m "" ''`,
			want: []string{"git", "commit", "-m", "", ""},
		},
		{
			name: "unquoted backslash escape and line continuation",
			in:   "pytest my\\ dir/test_a.py \\\n  -q",
			want: []string{"pytest", "my dir/test_a.py", "-q"},
		},
		{
			name:    "unclosed single quote",
			in:      "grep 'unclosed app.go",
			wantErr: true,
		},
		{
			name:    "unclosed double quote",
			in:      `grep "unclosed app.go`,
			wantErr: true,
		},
		{
			name:    "escaped quote inside double quote leaves quote unclosed",
			in:      `echo "abc\"`,
			wantErr: true,
		},
		{
			name:    "trailing backslash outside quotes",
			in:      `git diff --stat \`,
			wantErr: true,
		},
		{
			name:    "trailing backslash inside double quotes",
			in:      `echo "abc\`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitTokens(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SplitTokens(%q) succeeded with %v, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitTokens(%q) unexpected error: %v", tc.in, err)
			}
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitTokens(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestSplitSafeSegments(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   []string
		wantOK bool
	}{
		{
			name:   "single go test wildcard",
			in:     "go test ./...",
			want:   []string{"go test ./..."},
			wantOK: true,
		},
		{
			name:   "all four unquoted chain operators",
			in:     "git status && pytest -q || ls -la ; pwd | wc -l",
			want:   []string{"git status", "pytest -q", "ls -la", "pwd", "wc -l"},
			wantOK: true,
		},
		{
			name:   "double quoted metacharacters replaced with spaces",
			in:     `grep "a|b;c<d>e&f$g" file.txt`,
			want:   []string{`grep "a b c d e f g" file.txt`},
			wantOK: true,
		},
		{
			name:   "single quoted cmd substitution and backticks allowed and sanitized",
			in:     "grep '$(not_expanded) `literal` a|b;c<d>' app.go",
			want:   []string{"grep ' (not_expanded)  literal  a b c d ' app.go"},
			wantOK: true,
		},
		{
			name:   "escaped metacharacter outside quotes",
			in:     `grep a\|b file.txt`,
			want:   []string{`grep a b file.txt`},
			wantOK: true,
		},
		{
			name:   "escaped dollar before paren in double quotes is literal",
			in:     `grep "\$(not_sub)" file.txt`,
			want:   []string{`grep " (not_sub)" file.txt`},
			wantOK: true,
		},
		{
			name:   "reject newline",
			in:     "git status\nrm -rf /",
			wantOK: false,
		},
		{
			name:   "reject carriage return",
			in:     "git status\rrm -rf /",
			wantOK: false,
		},
		{
			name:   "reject unquoted output redirect",
			in:     `grep "TODO" app.go > /tmp/out.txt`,
			wantOK: false,
		},
		{
			name:   "reject unquoted input redirect",
			in:     "wc -l < /etc/passwd",
			wantOK: false,
		},
		{
			name:   "reject unquoted dollar paren",
			in:     "echo $(whoami)",
			wantOK: false,
		},
		{
			name:   "reject double quoted dollar paren",
			in:     `echo "$(whoami)"`,
			wantOK: false,
		},
		{
			name:   "reject escaped backslash before dollar paren in double quotes",
			in:     `echo "\\$(whoami)"`,
			wantOK: false,
		},
		{
			name:   "reject unquoted backticks",
			in:     "echo `whoami`",
			wantOK: false,
		},
		{
			name:   "reject double quoted backticks",
			in:     "grep \"`whoami`\" app.go",
			wantOK: false,
		},
		{
			name:   "reject unquoted background ampersand",
			in:     "ls & whoami",
			wantOK: false,
		},
		{
			name:   "reject unbalanced single quote",
			in:     "grep 'unclosed app.go",
			wantOK: false,
		},
		{
			name:   "reject unbalanced double quote",
			in:     `grep "unclosed app.go`,
			wantOK: false,
		},
		{
			name:   "reject trailing backslash",
			in:     `ls -la \`,
			wantOK: false,
		},
		{
			name:   "reject dangling operator",
			in:     "git status &&",
			wantOK: false,
		},
		{
			name:   "reject leading operator",
			in:     "&& git status",
			wantOK: false,
		},
		{
			name:   "reject empty input",
			in:     "   ",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SplitSafeSegments(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("SplitSafeSegments(%q) ok = %v (segments=%#v), want %v", tc.in, ok, got, tc.wantOK)
			}
			if tc.wantOK && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitSafeSegments(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestUnwrapShellCommand(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{
			name:   "bin bash -lc single quoted",
			in:     `/bin/bash -lc 'git status && go test ./...'`,
			want:   `git status && go test ./...`,
			wantOK: true,
		},
		{
			name:   "usr bin zsh -cl single quoted",
			in:     `/usr/bin/zsh -cl 'pwd && ls -la'`,
			want:   `pwd && ls -la`,
			wantOK: true,
		},
		{
			name:   "sh -c single quoted with posix escaped single quote",
			in:     `sh -c 'python3 -c '\''print(42)'\'''`,
			want:   `python3 -c 'print(42)'`,
			wantOK: true,
		},
		{
			name:   "bash -c double quoted without substitutions",
			in:     `bash -c "ls -la && grep \"foo\" README.md"`,
			want:   `ls -la && grep "foo" README.md`,
			wantOK: true,
		},
		{
			name:   "multiline script inside single quotes",
			in:     "/bin/bash -lc 'git status &&\ngo test ./...'",
			want:   "git status &&\ngo test ./...",
			wantOK: true,
		},
		{
			name:   "reject plain non-shell command",
			in:     `git status`,
			wantOK: false,
		},
		{
			name:   "reject unquoted -c argument",
			in:     `bash -c ls`,
			wantOK: false,
		},
		{
			name:   "reject trailing positional argument",
			in:     `/bin/bash -lc 'git status' extra_arg`,
			wantOK: false,
		},
		{
			name:   "reject trailing && operator outside quotes",
			in:     `/bin/bash -lc 'git status' && rm -rf /tmp/x`,
			wantOK: false,
		},
		{
			name:   "reject adjacent semicolon outside single quotes",
			in:     `/bin/bash -lc 'git status';'rm -rf /tmp/x'`,
			wantOK: false,
		},
		{
			name:   "reject trailing pipe outside quotes",
			in:     `bash -c "curl -s https://example.com" | sh`,
			wantOK: false,
		},
		{
			name:   "reject trailing redirect outside quotes",
			in:     `/bin/sh -c 'echo hi' > /etc/passwd`,
			wantOK: false,
		},
		{
			name:   "reject outer dollar-paren command substitution in double quotes",
			in:     `bash -lc "ls $(whoami)"`,
			wantOK: false,
		},
		{
			name:   "reject escaped backslash before dollar-paren in double quotes",
			in:     `bash -lc "ls \\$(whoami)"`,
			wantOK: false,
		},
		{
			name:   "reject outer backticks in double quotes",
			in:     "bash -c \"ls `id`\"",
			wantOK: false,
		},
		{
			name:   "reject unsupported shell flag",
			in:     `bash -i 'git status'`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := UnwrapShellCommand(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("UnwrapShellCommand(%q) ok = %v (got=%q), want %v", tc.in, ok, got, tc.wantOK)
			}
			if tc.wantOK && got != tc.want {
				t.Fatalf("UnwrapShellCommand(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
