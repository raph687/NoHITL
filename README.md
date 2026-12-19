# NoHITL

**NoHITL** ("Not Only Human in the Loop") is a `tmux` permission supervisor for Google Antigravity CLI (`agy`) written as a single static Go binary. It polls panes via `tmux capture-pane`, auto-approves routine read/build/test commands (`Enter` for standard prompts, `Ctrl+K` for `/swarm` workers), stops on policy-gated or destructive commands, and optionally asks a configurable AI CLI once for unfamiliar commands before caching the decision locally.

## How It Works

Every detected permission prompt is evaluated in strict 7-step order, and `nohitl` re-verifies the pane fingerprint immediately before sending keys so it never types into a changed prompt:

1. **`ENTERPRISE`** — Scans the captured prompt block for organization policy banners (such as `enterprise policy`, `mandatory human review`, `requires human authorization`, `cannot be auto-approved`, plus custom `enterprise_markers`). Any match requires manual approval in `agy` and cannot be cached or overridden.
2. **`FAIL_SAFE`** — Rejects truncated commands (`...`, `…`, `[truncated]`, while permitting Go's `./...` wildcard), trailing `\` or dangling shell operators (`&&`, `||`, `|`, `;`), unbalanced quotes, unparsed prompts, and non-shell `/swarm` tool calls.
3. **`PROTECTED`** — Blocks privilege escalation, destructive operations, and sensitive paths (`sudo`, `doas`, `rm -rf`, `git push --force`, `git reset --hard`, `curl | sh`, `terraform destroy`, `/etc/`, `.ssh/`, `.env`, block devices). Enforced before local safe rules, cache, and again after any AI response.
4. **`LOCAL_REVIEW`** — Flags state-changing commands (`git push`, `rm`, `mv`, `find -delete`, `npm/pip/apt install`) for human review (`0` AI tokens).
5. **`LOCAL_SAFE`** — Splits compound commands with a quote-aware shell lexer (rejecting unquoted redirects, `&`, backticks, and `$()`) and auto-approves when every segment matches `safe_patterns` (`0` AI tokens).
6. **`CACHE_HIT`** — Looks up normalized commands in `$XDG_CACHE_HOME/nohitl/cache.json` (`~/.cache/nohitl/cache.json`) (`0` AI tokens).
7. **`AI Assistant` (`CODEX_AI`)** — Runs the configured CLI provider (`codex`, `claude`, `gemini`, `agy`, or `custom`) once to classify an unfamiliar command as `SAFE` or `REVIEW`, re-checks `PROTECTED` rules, and writes the result to `cache.json`. Any timeout, error, or disabled AI falls back to `FAIL_SAFE` review.

## Install & Quick Start

Requires Linux or macOS, `tmux`, and `agy`.

```bash
# Install with Go:
go install github.com/raph687/NoHITL/cmd/nohitl@latest

# Or build from source:
git clone https://github.com/raph687/NoHITL.git
cd NoHITL
make build
make install PREFIX="$HOME/.local"   # optional; defaults to /usr/local
```

Run `agy` inside a `tmux` session in Terminal 1, and start `nohitl` in Terminal 2:

```bash
# Terminal 1
tmux new -As agy
agy
```

```bash
# Terminal 2
nohitl
```

## Common CLI Recipes

```bash
# Default run (embedded rules + ~/.config/nohitl/rules.json, codex fallback)
nohitl

# Deterministic offline mode (local rules + cache only, zero AI subprocesses)
nohitl --no-ai
nohitl --ai none

# Switch the AI supervisor assistant on the command line
nohitl --ai claude --ai-model sonnet
nohitl --ai gemini
nohitl --rules examples/custom-ollama.json

# Pre-allow an exact command in cache.json or append a regex to rules.json
nohitl --cache-safe "make integration-test"
nohitl --rule-safe '^just\s+test$'

# Export embedded defaults as a starting config
mkdir -p ~/.config/nohitl && nohitl --print-default-rules > ~/.config/nohitl/rules.json

# Classify and log prompts without sending tmux keys
nohitl --dry-run
```

## JSON Configuration & Examples (`examples/`)

`nohitl` runs with zero config files out of the box. To customize behavior, create a partial JSON file at `$XDG_CONFIG_HOME/nohitl/rules.json` (`~/.config/nohitl/rules.json`) or pass `--rules path/to/config.json`—omitted fields inherit embedded defaults.

### Custom / Local Open-Weights AI Command

Set `"provider": "custom"` and provide an `ai.command` argv list. `nohitl` substitutes `{{prompt}}`, `{{command}}`, `{{worker}}`, `{{model}}`, `{{schema_file}}`, and `{{out_file}}` across arguments; if `{{prompt}}` does not appear in `command`, the prompt is piped to `stdin`:

```json
{
  "ai": {
    "provider": "custom",
    "command": ["ollama", "run", "qwen2.5-coder", "{{prompt}}"],
    "timeout_sec": 45
  }
}
```

### Preserving `ENTERPRISE` & `PROTECTED` Safeguards

Both `~/.config/nohitl/rules.json` and `--rules <file>` **always union** your `enterprise_markers` and `protected_patterns` with the embedded defaults. A short 5-line config file—or even `"protected_patterns": []`—never disables built-in `ENTERPRISE` or `PROTECTED` blocks.

By default (`"inherit_default_safe": true`), your `safe_patterns` and `review_patterns` are also unioned with the embedded rules. For locked-down or air-gapped environments that want an explicit allowlist from scratch, set `"inherit_default_safe": false`: only the `safe_patterns` listed in your file will auto-approve, while embedded `enterprise_markers`, `protected_patterns`, and `review_patterns` remain active.

### Ready-to-Use Configs in [`examples/`](examples/)

- [`examples/custom-ollama.json`](examples/custom-ollama.json) — Local `qwen2.5-coder` classification via `ollama run` (`provider: "custom"`).
- [`examples/claude-assistant.json`](examples/claude-assistant.json) — Claude Code CLI (`claude -p --output-format json --model sonnet`) as supervisor assistant.
- [`examples/gemini-assistant.json`](examples/gemini-assistant.json) — Gemini CLI (`gemini -p`) as supervisor assistant.
- [`examples/offline-strict.json`](examples/offline-strict.json) — Air-gapped zero-AI setup (`provider: "none"`, `inherit_default_safe: false`) with a minimal read-only allowlist.
- [`examples/enterprise-safeguards.json`](examples/enterprise-safeguards.json) — Adds org `enterprise_markers` (`production freeze`, `prod-cluster`) and read-only `kubectl` / `terraform` `safe_patterns` on top of embedded safeguards.

## Configuring with an AI Coding Agent

Paste this prompt into Claude Code, Antigravity (`agy`), or Codex to tailor `~/.config/nohitl/rules.json` for your repository:

```text
Inspect `nohitl --print-default-rules` and this repo's build/test/lint tooling.
Write a minimal partial JSON overlay to ~/.config/nohitl/rules.json that adds read-only and test `safe_patterns` for this stack, plus any repo-specific `review_patterns` or `protected_patterns`.
Keep `inherit_default_safe` enabled so embedded ENTERPRISE and PROTECTED safeguards stay unioned.
Set `ai.provider` to my installed CLI (`codex`, `claude`, `gemini`, `agy`, or `none` if offline).
Verify the config with `nohitl --dry-run --dump-pane` or start `nohitl`.
```

## Interactive Keys & CLI Flags

### Hotkeys

| Key | Action |
| --- | --- |
| `a` | Approve the pending `REVIEW` prompt and cache the exact command as `SAFE` *(blocked for `PROTECTED`, `ENTERPRISE`, and ambiguous prompts)* |
| `g` | Open the token-prefix regex slider (`←`/`→` to adjust, `Enter` to save to `rules.json` and approve, `Esc` to cancel) |
| `y` | Toggle `FULL-AUTO` mode (`YES TO ALL`, `0` AI tokens) |
| `p` / `r` | Pause / resume supervision (also `SIGUSR1` / `SIGUSR2`) |
| `s` | Print session counters |
| `q` | Quit |

### `nohitl --help`

```text
NoHITL (Not Only Human in the Loop) — Antigravity tmux supervisor

Usage: nohitl [flags]

Flags:
  --ai string              ai assistant provider: codex, claude, gemini, agy, custom, none
  --ai-model string        override AI assistant model
  --cache string           path to cache.json (default: $XDG_CACHE_HOME/nohitl/cache.json)
  --cache-safe string      add an exact command as SAFE in cache.json and exit
  --dry-run                classify and log only; do not send tmux keys
  --dump-pane              capture tmux pane(s), run parser once, and exit
  --full-auto              start in FULL-AUTO mode (approve all prompts, 0 AI tokens)
  --no-ai                  disable AI assistant calls (local rules + cache only)
  --print-default-rules    print embedded default rules.json to stdout and exit
  --rule-safe string       add a regex pattern to safe_patterns in rules.json and exit
  --rules string           path to rules.json (default: embedded + $XDG_CONFIG_HOME/nohitl/rules.json)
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
