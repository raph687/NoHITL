# NoHITL

**Tired of enterprise-enforced manual confirmation on every single CLI response? Define your own safety rules—auto-approve routine commands and keep a human in the loop only when it matters.**

**NoHITL** ("Not Only Human in the Loop") runs alongside **`agy`**, **`claude`**, and **`codex`** inside `tmux`—auto-approving safe commands, checking unfamiliar ones once, and stopping on anything dangerous.

![NoHITL demo](assets/demo.gif)

- **Stay in flow (`0` tokens)** — Routine commands (`ls`, `git status`, `go test`, `grep`) are approved instantly from local rules.
- **Check once, cache forever** — Unfamiliar commands ask `codex`, `claude`, `gemini`, or local `ollama` once, then save to cache (a free-tier account is plenty, or skip AI entirely with `--no-ai`).
- **Teach it in one keystroke** — Press `a` to remember an exact command, or `g` to slide and allow a whole prefix (`docker ps *`).
- **Unbreakable safety floor** — `sudo`, `rm -rf`, `.env`, `.ssh`, and force-pushes always pause for you.

## Quick Start

```bash
# Terminal 1 — start tmux and launch your coding CLI
tmux new -As dev
agy          # or: claude, codex
```

```bash
# Terminal 2 — supervise session "dev"
nohitl dev   # or filter to one CLI: nohitl -t claude dev
```

## Install

```bash
# Debian / Ubuntu (.deb)
curl -fsSLO https://github.com/raph687/NoHITL/releases/latest/download/nohitl_0.1.0_amd64.deb && sudo apt install ./nohitl_0.1.0_amd64.deb

# Go
go install github.com/raph687/NoHITL/cmd/nohitl@latest

# From source
git clone https://github.com/raph687/NoHITL.git && cd NoHITL && make build   # outputs ./bin/nohitl
```

## Customize & Examples

`nohitl` works out of the box with zero configuration; pass `--ai codex|claude|gemini|agy|custom|none` or add a partial overlay in `~/.config/nohitl/rules.json` (built-in `PROTECTED` rules always stay active). If you enable an AI reviewer CLI, make sure it is logged in and able to run non-interactively without approval prompts—since every check is cached locally, a free-tier account (or local Ollama model) is plenty.

**Custom Ollama reviewer** ([`examples/custom-ollama/`](examples/custom-ollama/) — [`rules.json`](examples/custom-ollama/rules.json) · [`main.go`](examples/custom-ollama/main.go)):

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

**Let your AI configure it** — paste into `agy`, `claude`, `codex`, or `gemini`:

```text
Run `nohitl --print-default-rules`, inspect this repo's build/test tools, and write a minimal
~/.config/nohitl/rules.json overlay adding safe read/test patterns for our stack.
Set `ai.provider` to my installed CLI and verify with `nohitl -s dev --dry-run --dump-pane`.
```

## Shortcuts & CLI

| Key | Action |
| --- | --- |
| `a` | Approve the paused command and cache it in `cache.json` *(disabled on `PROTECTED` and unreadable prompts)* |
| `g` | Open the prefix rule slider (`←`/`→` or `h`/`l` to adjust, `Enter` to save to `rules.json`, `Esc`/`q` to cancel) |
| `y` | Toggle `FULL_AUTO` mode (approve all prompts immediately with `0` AI tokens) |
| `p` / `r` | Pause or resume supervision |
| `s` | Print live session stats |
| `q` | Quit |

```bash
nohitl dev                                               # auto-detect agy, claude, and codex panes
nohitl -t claude --no-ai dev                             # target Claude Code only, local rules + cache
nohitl --ai claude --ai-model sonnet dev                 # choose AI reviewer & model
nohitl --dry-run dev                                     # preview decisions without sending keys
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

## Under the Hood

Before sending any keystroke (`Enter`, `y`, or `Ctrl+K`), `nohitl` runs each prompt through a local-first pipeline and re-checks the `tmux` pane right before acting:

```mermaid
flowchart LR
    P(["Prompt in tmux"]) --> B{"PROTECTED / FAIL_SAFE / LOCAL_REVIEW?"}
    B -->|"Yes"| H["Human Review"]
    B -->|"No"| S{"LOCAL_SAFE / CACHE_HIT?"}
    S -->|"SAFE"| A["Auto-Approve"]
    S -->|"REVIEW"| H
    S -->|"Unfamiliar"| AI["CODEX_AI (check once & cache)"]
    AI -->|"SAFE"| A
    AI -->|"REVIEW"| H
```

| Tag | Meaning |
| --- | --- |
| `LOCAL_SAFE` | Matches a safe read/build/test rule (`ls`, `git status`, `go test`, custom `safe_patterns`) — auto-approved (`0` tokens). |
| `CACHE_HIT` | Previously checked by AI or approved with `a` and saved in `cache.json` — handled instantly (`0` tokens). |
| `CODEX_AI` | Unfamiliar command checked once by your configured AI CLI, then cached permanently in `cache.json`. |
| `LOCAL_REVIEW` | State-changing command (`git push`, `npm install`, `mv`, `rm`) — pauses for human confirmation. |
| `PROTECTED` / `FAIL_SAFE` | Hard stop on destructive/sensitive commands (`sudo`, `rm -rf`, `.env`, `.ssh`) or truncated prompts (`...`); never overridable. |
| `FULL_AUTO` | Optional `y` / `--full-auto` sandbox toggle — approves every prompt immediately (`0` tokens) until toggled off. |

Pressing `g` on a paused prompt opens the prefix slider (`←`/`→` or `h`/`l`), saving a scoped regex rule to `~/.config/nohitl/rules.json` that allows future flags while still blocking shell chaining and `PROTECTED` commands:

```text
[REGEX BUILDER] ←/→ (or h/l) slide · Enter save to rules.json & approve · Esc/q cancel
  [docker] [ps] * --format table   ==> docker ps *
```

## License

[MIT](LICENSE)
