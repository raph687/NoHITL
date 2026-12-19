# NoHITL

**Tired of enterprise-enforced manual confirmation on every single CLI response? Define your own safety rules—auto-approve routine commands and keep a human in the loop only when it matters.**

**NoHITL** ("Not Only Human in the Loop") is a `tmux` permission supervisor for terminal coding agents, shipped as a single static Go binary. It supports Google Antigravity CLI (`agy`, including `/swarm` workers) out of the box and adapts via configurable prompt triggers and approval keys to other coding CLIs (`claude`, `codex`, `gemini`, and custom agents) running in any named `tmux` session (`nohitl -s dev` or `nohitl dev`). It polls panes via `tmux capture-pane`, sends `Enter` (or `Ctrl+K` for `/swarm` prompts, or custom `approve_keys`), pauses for human review on `PROTECTED` or `REVIEW` commands, and optionally queries a local or cloud AI CLI once for unfamiliar commands before caching the decision locally.

![NoHITL supervising a tmux coding session](assets/demo.gif)

## Installation

Requires Linux or macOS and `tmux`.

### 1. Debian / Ubuntu (`apt`)

Install a release `.deb` package (resolves the `tmux` dependency automatically):

```bash
sudo apt install ./nohitl_0.1.0_amd64.deb
```

Or build and install the `.deb` locally from source:

```bash
git clone https://github.com/raph687/NoHITL.git
cd NoHITL
make deb && sudo apt install ./dist/nohitl_0.1.0_amd64.deb
```

### 2. Go Install

```bash
go install github.com/raph687/NoHITL/cmd/nohitl@latest
```

### 3. Build Binary from Source

```bash
git clone https://github.com/raph687/NoHITL.git
cd NoHITL
make build                            # outputs ./bin/nohitl
make install PREFIX="$HOME/.local"    # optional; defaults to /usr/local
```

## Quick Start & Custom `tmux` Sessions

Start your coding CLI inside any named `tmux` session in Terminal 1, and attach `nohitl` to that session in Terminal 2:

```bash
# Terminal 1 — start any named tmux session and launch your coding CLI
tmux new -As dev
agy          # or: claude, codex, gemini, ...
```

```bash
# Terminal 2 — supervise session "dev" (via -s or positional argument)
nohitl -s dev
# equivalent:
nohitl dev
```

If you use the default `agy` session name (`tmux new -As agy`), run `nohitl` with no arguments:

```bash
nohitl
```

List active `tmux` sessions at any time:

```bash
nohitl --list-sessions
```

### Common CLI Recipes

```bash
# Supervise a custom tmux session with local rules + cache only (zero AI calls)
nohitl -s dev --no-ai

# Switch the AI supervisor assistant on the command line
nohitl -s dev --ai claude --ai-model sonnet
nohitl -s dev --ai gemini
nohitl -s dev --rules examples/custom-ollama/rules.json

# Pre-allow an exact command in cache.json or append a regex to rules.json
nohitl --cache-safe "make integration-test"
nohitl --rule-safe '^just\s+test$'

# Export embedded defaults as a starting config
mkdir -p ~/.config/nohitl && nohitl --print-default-rules > ~/.config/nohitl/rules.json

# Classify and log prompts without sending tmux keys
nohitl -s dev --dry-run
```

## How It Works

Every detected permission prompt is evaluated in strict 6-step order, and `nohitl` re-verifies the pane fingerprint immediately before sending keys so it never types into a changed prompt:

1. **`FAIL_SAFE`** — Rejects truncated commands (`...`, `…`, `[truncated]`, while permitting Go's `./...` wildcard), trailing `\` or dangling shell operators (`&&`, `||`, `|`, `;`), unbalanced quotes, unparsed prompts, and non-shell `/swarm` tool calls.
2. **`PROTECTED`** — Blocks privilege escalation, destructive operations, and sensitive paths (`sudo`, `doas`, `rm -rf`, `git push --force`, `git reset --hard`, `curl | sh`, `terraform destroy`, `/etc/`, `.ssh/`, `.env`, block devices). Enforced before local safe rules, cache, and again after any AI response.
3. **`LOCAL_REVIEW`** — Flags state-changing commands (`git push`, `rm`, `mv`, `find -delete`, `npm/pip/apt install`) for human review (`0` AI tokens).
4. **`LOCAL_SAFE`** — Splits compound commands with a quote-aware shell lexer (rejecting unquoted redirects, `&`, backticks, and `$()`) and auto-approves when every segment matches `safe_patterns` (`0` AI tokens).
5. **`CACHE_HIT`** — Looks up normalized commands in `$XDG_CACHE_HOME/nohitl/cache.json` (`~/.cache/nohitl/cache.json`) (`0` AI tokens).
6. **`AI Assistant` (`CODEX_AI`)** — Runs the configured CLI provider (`codex`, `claude`, `gemini`, `agy`, or `custom`) once to classify an unfamiliar command as `SAFE` or `REVIEW`, re-checks `PROTECTED` rules, and writes the result to `cache.json`. Any timeout, error, or disabled AI falls back to `FAIL_SAFE` review.

## Configuration & Examples ([`examples/`](examples/))

`nohitl` runs with zero config files out of the box. Create a partial JSON overlay at `$XDG_CONFIG_HOME/nohitl/rules.json` (`~/.config/nohitl/rules.json`) or pass `--rules path/to/rules.json`—omitted fields inherit embedded defaults, and you can also customize `tmux.session`, `tmux.approve_keys`, and `parser.prompt_triggers` for any coding CLI.

### Example: Local Ollama Supervisor ([`examples/custom-ollama/`](examples/custom-ollama/))

Set `"provider": "custom"` with an `ai.command` argv list (`{{prompt}}`, `{{command}}`, `{{worker}}`, `{{model}}`, `{{schema_file}}`, and `{{out_file}}` placeholders are expanded automatically, or piped via `stdin` when `{{prompt}}` is omitted).

**JSON config** — [`examples/custom-ollama/rules.json`](examples/custom-ollama/rules.json):

```json
{
  "ai": {
    "provider": "custom",
    "command": ["ollama", "run", "qwen2.5-coder", "{{prompt}}"],
    "timeout_sec": 45
  }
}
```

**Programmatic Go usage** — [`examples/custom-ollama/main.go`](examples/custom-ollama/main.go):

```go
sup, err := supervisor.New(supervisor.Options{
	RulesPath:       "examples/custom-ollama/rules.json",
	SessionOverride: "dev",
})
if err != nil {
	log.Fatal(err)
}
os.Exit(sup.Run(context.Background()))
```

### Example Directory

Each folder under [`examples/`](examples/) contains a ready-to-use `rules.json` overlay and a runnable Go `main.go` program (`nohitl --rules examples/<name>/rules.json` or `go run ./examples/<name>`):

| Example | Files | Description |
| --- | --- | --- |
| [`examples/custom-ollama/`](examples/custom-ollama/) | [`rules.json`](examples/custom-ollama/rules.json) · [`main.go`](examples/custom-ollama/main.go) | Local `qwen2.5-coder` classification via `ollama run` (`provider: "custom"`). |
| [`examples/claude-assistant/`](examples/claude-assistant/) | [`rules.json`](examples/claude-assistant/rules.json) · [`main.go`](examples/claude-assistant/main.go) | Claude Code CLI (`claude -p --output-format json --model sonnet`) as supervisor assistant. |
| [`examples/gemini-assistant/`](examples/gemini-assistant/) | [`rules.json`](examples/gemini-assistant/rules.json) · [`main.go`](examples/gemini-assistant/main.go) | Gemini CLI (`gemini -p`) as supervisor assistant. |
| [`examples/offline-strict/`](examples/offline-strict/) | [`rules.json`](examples/offline-strict/rules.json) · [`main.go`](examples/offline-strict/main.go) | Air-gapped zero-AI setup (`provider: "none"`, `inherit_default_safe: false`) with an explicit read-only allowlist. |
| [`examples/team-safeguards/`](examples/team-safeguards/) | [`rules.json`](examples/team-safeguards/rules.json) · [`main.go`](examples/team-safeguards/main.go) | Custom `protected_patterns` (`kubectl delete/drain/cordon`, `terraform apply`) and read-only `kubectl` / `terraform` `safe_patterns` unioned with built-in safeguards. |

### Preserving `PROTECTED` Safeguards

Both `~/.config/nohitl/rules.json` and `--rules <file>` **always union** your `protected_patterns` with the embedded defaults. A short partial config file—or even `"protected_patterns": []`—never disables built-in `PROTECTED` blocks.

By default (`"inherit_default_safe": true`), your `safe_patterns` and `review_patterns` are also unioned with the embedded rules. For locked-down or air-gapped environments that want an explicit allowlist from scratch (see [`examples/offline-strict/rules.json`](examples/offline-strict/rules.json)), set `"inherit_default_safe": false`: only the `safe_patterns` listed in your file will auto-approve, while embedded `protected_patterns` and `review_patterns` remain active.

## Configuring with an AI Coding Agent

Paste this prompt into Antigravity (`agy`), Claude Code, Codex, or Gemini CLI to generate a tailored `~/.config/nohitl/rules.json` for your repository:

```text
Inspect `nohitl --print-default-rules` and this repo's build/test/lint tooling.
Write a minimal partial JSON overlay to ~/.config/nohitl/rules.json that adds read-only and test `safe_patterns` for this stack, plus any repo-specific `review_patterns` or `protected_patterns`.
Keep `inherit_default_safe` enabled so embedded PROTECTED safeguards and default safe rules stay unioned.
Set `ai.provider` to my installed CLI (`codex`, `claude`, `gemini`, `agy`, or `none` if offline).
Verify the config with `nohitl -s dev --dry-run --dump-pane` or start `nohitl -s dev`.
```

## Interactive Controls & CLI Flags

### Interactive Controls

| Key | Action |
| --- | --- |
| `a` | Approve the pending `REVIEW` prompt and cache the exact command as `SAFE` *(blocked for `PROTECTED` and ambiguous prompts)* |
| `g` | Open the token-prefix regex slider (`←`/`→` to adjust, `Enter` to save to `rules.json` and approve, `Esc` to cancel) |
| `y` | Toggle `FULL-AUTO` mode (`YES TO ALL`, `0` AI tokens) |
| `p` / `r` | Pause / resume supervision (also `SIGUSR1` / `SIGUSR2`) |
| `s` | Print session counters |
| `q` | Quit |

### CLI Flags (`nohitl --help`)

```text
NoHITL (Not Only Human in the Loop) — tmux permission supervisor for coding CLIs

Usage: nohitl [flags] [session]

Flags:
  --ai string              ai assistant provider: codex, claude, gemini, agy, custom, none
  --ai-model string        override AI assistant model
  --cache string           path to cache.json (default: $XDG_CACHE_HOME/nohitl/cache.json)
  --cache-safe string      add an exact command as SAFE in cache.json and exit
  --dry-run                classify and log only; do not send tmux keys
  --dump-pane              capture tmux pane(s), run parser once, and exit
  --full-auto              start in FULL-AUTO mode (approve all prompts, 0 AI tokens)
  --list-sessions          list active tmux sessions and exit
  --no-ai                  disable AI assistant calls (local rules + cache only)
  --print-default-rules    print embedded default rules.json to stdout and exit
  --rule-safe string       add a regex pattern to safe_patterns in rules.json and exit
  --rules string           path to rules.json (default: embedded + $XDG_CONFIG_HOME/nohitl/rules.json)
  -s string                shorthand for --session
  --session string         tmux session name (default: from rules.json, 'agy')
  --version                print version and exit
```

## Test

```bash
make test
# or:
go test -race -count=1 ./...
```

## License

MIT — see [LICENSE](LICENSE).
