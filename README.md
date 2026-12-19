# NoHITL

**Tired of enterprise-enforced manual confirmation on every single CLI response? Define your own safety rules—auto-approve routine commands and keep a human in the loop only when it matters.**

**NoHITL** ("Not Only Human in the Loop") watches your terminal coding CLI inside `tmux`—with first-class out-of-the-box support for **`agy`** (Google Antigravity, including `/swarm`), **`claude` (Claude Code)**, and **`codex` (Codex CLI)**, plus custom JSON target profiles. By default (`--target auto`), it supervises any mix of CLIs across panes (or filter with `-t claude`, `-t codex`, or `-t agy`), approves routine read and test commands automatically, pauses when a command changes state or touches something sensitive, and remembers what you allow.

![NoHITL supervising a tmux coding session](assets/demo.gif)

## How It Works

`nohitl` watches active `tmux` panes and re-checks the prompt right before sending keys, so it never approves a command that changed underneath it.

| Command type | What `nohitl` does |
| --- | --- |
| **Routine read & test commands** (`ls`, `git status`, `go test`, `pytest`, `grep`) | **Approved automatically** (`Enter`, or `Ctrl+K` for `/swarm`). |
| **State-changing commands** (`git push`, `rm`, `mv`, `npm/pip install`) | **Pauses for you** — press `a` to approve & remember, or `g` to allow a command prefix. |
| **Unfamiliar commands** | **Checked once by your AI CLI** (`codex`, `claude`, `gemini`, `ollama`, or disabled with `--no-ai`), then cached locally so it never asks twice. |
| **Dangerous or cut-off commands** (`sudo`, `rm -rf`, `.env`, `.ssh`, force-push, or truncated `...` prompts) | **Always blocked for manual review.** Built-in safety rules cannot be overridden by config, cache, or AI. |

## Quick Start

Start your coding CLI inside a named `tmux` session in Terminal 1, then supervise it from Terminal 2:

```bash
# Terminal 1 — start tmux and launch your coding CLI(s)
tmux new -As dev
agy          # or: claude, codex
```

```bash
# Terminal 2 — supervise session "dev" (auto-detects agy, claude, codex; or pass -t claude)
nohitl dev   # or: nohitl -s dev (defaults to session "agy")
```

## Install

Requires Linux or macOS and `tmux`.

**Debian / Ubuntu (`apt`)**

```bash
sudo apt install ./nohitl_0.1.0_amd64.deb
# or build from source:
make deb && sudo apt install ./dist/nohitl_0.1.0_amd64.deb
```

**Go**

```bash
go install github.com/raph687/NoHITL/cmd/nohitl@latest
```

**From source**

```bash
git clone https://github.com/raph687/NoHITL.git && cd NoHITL
make build                            # outputs ./bin/nohitl
make install PREFIX="$HOME/.local"    # optional (defaults to /usr/local)
```

## Customize Rules & AI Assistant

`nohitl` works out of the box with zero configuration (`--target auto` supervises `agy`, `claude`, and `codex` across panes, or pass `-t claude` / `-t codex` / `-t agy` to filter). To customize target CLI profiles, safety rules, or your AI reviewer, switch providers on the CLI (`--ai claude|gemini|codex|none`) or drop a partial overlay in `~/.config/nohitl/rules.json`—built-in safety blocks always stay active, and you can set `"inherit_default_safe": false` if you want a strict custom allowlist.

**Local Ollama example** ([`examples/custom-ollama/`](examples/custom-ollama/) — [`rules.json`](examples/custom-ollama/rules.json) · [`main.go`](examples/custom-ollama/main.go)):

```json
{
  "ai": {
    "provider": "custom",
    "command": ["ollama", "run", "qwen2.5-coder", "{{prompt}}"],
    "timeout_sec": 45
  }
}
```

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

**Ready-to-run [`examples/`](examples/)** (`nohitl --rules examples/<name>/rules.json` or `go run ./examples/<name>`):

| Example | Files | What it shows |
| --- | --- | --- |
| [`custom-ollama/`](examples/custom-ollama/) | [`rules.json`](examples/custom-ollama/rules.json) · [`main.go`](examples/custom-ollama/main.go) | Local `qwen2.5-coder` reviewer via `ollama run` |
| [`claude-assistant/`](examples/claude-assistant/) | [`rules.json`](examples/claude-assistant/rules.json) · [`main.go`](examples/claude-assistant/main.go) | Claude Code CLI (`claude -p --model sonnet`) as reviewer |
| [`gemini-assistant/`](examples/gemini-assistant/) | [`rules.json`](examples/gemini-assistant/rules.json) · [`main.go`](examples/gemini-assistant/main.go) | Gemini CLI (`gemini -p`) as reviewer |
| [`multi-cli-targets/`](examples/multi-cli-targets/) | [`rules.json`](examples/multi-cli-targets/rules.json) · [`main.go`](examples/multi-cli-targets/main.go) | Supervise `claude`, `codex`, `agy`, and custom JSON target profiles |
| [`offline-strict/`](examples/offline-strict/) | [`rules.json`](examples/offline-strict/rules.json) · [`main.go`](examples/offline-strict/main.go) | Offline zero-AI setup (`inherit_default_safe: false`) with an explicit allowlist |
| [`team-safeguards/`](examples/team-safeguards/) | [`rules.json`](examples/team-safeguards/rules.json) · [`main.go`](examples/team-safeguards/main.go) | Extra Kubernetes & Terraform guardrails merged with built-in protections |

**Let your AI agent configure it** — paste into `agy`, `claude`, `codex`, or `gemini`:

```text
Run `nohitl --print-default-rules`, inspect this repo's build/test tools, and write a minimal
~/.config/nohitl/rules.json overlay adding safe read/test patterns for our stack.
Set `ai.provider` to my installed CLI and verify with `nohitl -s dev --dry-run --dump-pane`.
```

## Keyboard Shortcuts

| Key | Action |
| --- | --- |
| `a` | Approve the paused command and cache it for next time *(disabled on dangerous prompts)* |
| `g` | Allow a command prefix (`←`/`→` to adjust tokens, `Enter` to save to `rules.json`, `Esc` to cancel) |
| `y` | Toggle full-auto mode (approve all prompts without AI calls) |
| `p` / `r` | Pause or resume supervision |
| `s` | Show session stats |
| `q` | Quit |

## CLI Reference

```bash
nohitl dev                                          # auto-detect agy, claude, and codex panes
nohitl dev -t claude --no-ai                        # target Claude Code only, local rules + cache
nohitl dev --ai claude --ai-model sonnet            # choose AI assistant & model
nohitl dev --rules examples/multi-cli-targets/rules.json
nohitl dev --dry-run                                # preview decisions without sending keys
nohitl --list-sessions                              # list active tmux sessions
```

<details>
<summary>All CLI flags (<code>nohitl --help</code>)</summary>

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
  -t string                shorthand for --target
  --target string          target CLI profile: auto, agy, claude, codex, or custom profile name (default "auto")
  --version                print version and exit
```

</details>

## License

[MIT](LICENSE)
