# NoHITL

**Tired of enterprise-enforced manual confirmation on every single CLI response? Define your own safety rules—auto-approve routine commands and keep a human in the loop only when it matters.**

**NoHITL** ("Not Only Human in the Loop") supervises terminal coding agents inside `tmux`—with first-class out-of-the-box support for **`agy`** (Google Antigravity, including `/swarm`), **`claude`** (Claude Code), **`codex`** (Codex CLI), and custom CLI target profiles. By default (`--target auto`), it watches any mix of coding CLIs across panes (or filters with `-t claude`, `-t codex`, or `-t agy`), approves routine read and test commands automatically, and pauses only when a command changes state or touches something sensitive. Right before pressing a key, `nohitl` re-captures the `tmux` pane to confirm the prompt has not changed underneath it.

![NoHITL supervising a tmux coding session](assets/demo.gif)

## How It Works

Every time a permission prompt appears in `tmux`, `nohitl` walks through a strict local-first checklist before sending any keystroke (`Enter`, `y`, or `Ctrl+K` for `/swarm`):

```mermaid
flowchart TD
    Prompt(["Permission prompt detected in tmux"]) --> FullAuto{"Is FULL_AUTO on?"}
    FullAuto -->|Yes| AutoFA["FULL_AUTO: Auto-approve (0 tokens)"]
    FullAuto -->|No| FailSafe{"Is prompt cut off or unreadable?"}

    FailSafe -->|Yes| StopFS["FAIL_SAFE: Human Review (0 tokens)"]
    FailSafe -->|No| Protected{"Matches PROTECTED rule? (sudo, rm -rf, .env, .ssh)"}

    Protected -->|Yes| StopProt["PROTECTED: Hard block for Human Review (0 tokens)"]
    Protected -->|No| LocalReview{"Matches LOCAL_REVIEW? (git push, npm install, rm)"}

    LocalReview -->|Yes| StopRev["LOCAL_REVIEW: Human Review (0 tokens)"]
    LocalReview -->|No| LocalSafe{"Matches LOCAL_SAFE regex? (ls, git status, go test)"}

    LocalSafe -->|Yes| AutoSafe["LOCAL_SAFE: Auto-approve (0 tokens)"]
    LocalSafe -->|No| Cache{"Already in cache.json? (CACHE_HIT)"}

    Cache -->|SAFE| AutoCache["CACHE_HIT: Auto-approve (0 tokens)"]
    Cache -->|REVIEW| StopCache["CACHE_HIT: Human Review (0 tokens)"]
    Cache -->|Unfamiliar command| AI["CODEX_AI: Ask AI Reviewer once"]

    AI --> SaveCache["Save verdict to cache.json"]
    SaveCache -->|SAFE| AutoAI["Auto-approve in tmux"]
    SaveCache -->|REVIEW| StopAI["HUMAN REVIEW: Pause and alert you"]
```

### Decision Tags & Modes on Screen

- **`LOCAL_SAFE` (Safe Rule — `0` tokens):** Routine read, build, and test commands (`git status`, `ls`, `go test`, `pytest`, `grep`, plus any pattern you add) are approved immediately without calling any AI.
- **`CACHE_HIT` (Saved Memory — `0` tokens):** Commands already checked once by the AI reviewer—or approved by you with `a`—are remembered in `cache.json` and handled instantly with zero tokens (`SAFE` auto-approves; `REVIEW` pauses for you).
- **`CODEX_AI` (AI Reviewer — called once, then cached):** Only when a command is completely unfamiliar, `nohitl` asks your configured AI CLI (`codex`, `claude`, `gemini`, `agy`, or a `custom` command such as `ollama`) whether it is safe, then saves the verdict in `cache.json` so it never asks twice.
- **`LOCAL_REVIEW` & `HUMAN REVIEW`:** State-changing commands (`git push`, `npm install`, `pip install`, `mv`, `rm`) pause supervision (`HUMAN REVIEW REQUIRED`) and alert you so you can decide whether to confirm in your coding terminal, press `a` to approve and cache that exact command, or press `g` to allow a command pattern.
- **`PROTECTED` & `FAIL_SAFE` (Hard Guardrails — never overridable):** Destructive or sensitive commands (`sudo`, `rm -rf`, `.env`, `.ssh`, force-push) trigger `PROTECTED`, while cut-off or unreadable prompts (`...`)—or unfamiliar commands when `--no-ai` is set or the AI call fails—trigger `FAIL_SAFE`. Both always stop for manual confirmation in your coding terminal; neither `cache.json`, custom rules, `a`/`g`, nor AI can override `PROTECTED` rules.
- **`FULL_AUTO` (`y` key or `--full-auto` — `0` tokens):** Optional "yes to all" toggle when working inside a disposable container or sandbox and you want every prompt approved immediately without rule checks or AI calls. Press `y` again anytime to return to safe mode.

## Allowing Command Families with Regex Rules (`[a]` vs `[g]`)

When `nohitl` pauses on a safe command that is not built in yet, you can teach it either **one exact command** or an **entire command family** without writing regular expressions by hand:

- **Press `a` — Remember one exact command:** Approves the paused prompt and saves that exact command string (for example, `docker ps --format table`) as `SAFE` in `cache.json`.
- **Press `g` — Allow a command family with the Prefix Rule Slider:** Opens an interactive token slider right in your terminal. Use `←` / `→` (or `h` / `l`) to choose the command prefix and press `Enter`:

```text
[REGEX BUILDER] ←/→ (or h/l) slide · Enter save to rules.json & approve · Esc/q cancel
  [docker] [ps] * --format table   ==> docker ps *
```

`nohitl` generates a safe regex rule for `docker ps *` and appends it to `safe_patterns` in `~/.config/nohitl/rules.json`—automatically allowing future flags and arguments while still blocking shell command chaining, redirects, and `PROTECTED` commands. You can also add custom regexes directly via `nohitl --rule-safe "<pattern>"` or under `"safe_patterns"` in `rules.json`.

## Quick Start

Start your coding CLI inside a named `tmux` session in Terminal 1, then supervise it from Terminal 2:

```bash
# Terminal 1 — start tmux and launch your coding CLI(s)
tmux new -As dev
agy          # or: claude, codex
```

```bash
# Terminal 2 — supervise session "dev" (auto-detects agy, claude, and codex across panes)
nohitl dev             # or filter to one CLI: nohitl -t claude dev
```

*(If no session name is given, `nohitl` defaults to session `agy`, or pass `-s dev`.)*

## Install

Requires Linux or macOS and `tmux`.

**Debian / Ubuntu (`apt`)**

```bash
curl -fsSLO https://github.com/raph687/NoHITL/releases/latest/download/nohitl_0.1.0_amd64.deb && sudo apt install ./nohitl_0.1.0_amd64.deb
# or build the .deb locally from source:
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

## AI Reviewer Setup & Examples

`nohitl` works out of the box with zero configuration. To switch which AI CLI reviews unfamiliar commands, pass `--ai codex|claude|gemini|agy|custom|none` (and optional `--ai-model`) or drop a partial overlay in `~/.config/nohitl/rules.json`. Built-in `PROTECTED` rules always stay active, and you can set `"inherit_default_safe": false` if you want a strict custom allowlist.

Two practical tips when enabling an AI reviewer:

1. **Must run unattended (non-interactively):** Whichever AI CLI reviews unfamiliar commands (`codex`, `claude`, `gemini`, `agy`, or a `custom` command) is invoked by `nohitl` in headless, non-interactive read-only mode (for example, `codex exec --sandbox read-only`, `claude -p`, or `gemini -p`). Make sure that CLI is already authenticated and able to answer a prompt automatically without interactive login or approval gates—or run `nohitl --no-ai` if you prefer local rules and cache only.
2. **A free account is plenty:** Because `LOCAL_SAFE`, `PROTECTED`, and `CACHE_HIT` handle almost everything locally (`0` tokens) and every AI check is cached permanently in `cache.json`, a **free-tier account** (or a small local Ollama model) is more than enough for daily work.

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

## Keyboard Shortcuts & CLI Reference

| Key | Action |
| --- | --- |
| `a` | Approve the paused command and cache it in `cache.json` *(disabled on `PROTECTED` and unreadable prompts)* |
| `g` | Open the Prefix Rule Slider (`←`/`→` or `h`/`l` to adjust tokens, `Enter` to save to `rules.json`, `Esc`/`q` to cancel) |
| `y` | Toggle `FULL_AUTO` mode (approve all prompts immediately with `0` AI tokens) |
| `p` / `r` | Pause or resume supervision |
| `s` | Print live session stats |
| `q` | Quit |

```bash
nohitl dev                                               # auto-detect agy, claude, and codex panes
nohitl -t claude --no-ai dev                             # target Claude Code only, local rules + cache
nohitl --ai claude --ai-model sonnet dev                 # choose AI reviewer & model
nohitl --rules examples/multi-cli-targets/rules.json dev # load custom target/rule overlay
nohitl --dry-run dev                                     # preview decisions without sending keys
nohitl --list-sessions                                   # list active tmux sessions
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
