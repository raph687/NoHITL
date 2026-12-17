# NoHITL — Not Only Human in the Loop

**NoHITL** is a zero-dependency, stdlib-only Python supervisor for **Google Antigravity CLI (`agy`)** running inside `tmux`.

Instead of choosing between tedious manual approval for every harmless `git status` / `pytest` prompt and risky blind auto-approval, **NoHITL** sits alongside your `tmux` session, inspects active permission prompts via `tmux capture-pane` (no screenshots, no OCR), enforces strict safety guardrails first, and optionally consults **Codex CLI** non-interactively only for unfamiliar commands—caching decisions locally so each command is analyzed at most once.

---

## Features

- **Zero External Python Dependencies:** Pure Python 3 standard library (`supervisor.py` + `rules.json`).
- **Strict Layered Safety Precedence:**
  1. **Enterprise Policy Markers** (`ENTERPRISE`) — never overridden, always requires human authorization.
  2. **Fail-Safe Ambiguity Check** (`FAIL_SAFE`) — truncated (`...`), unbalanced quotes, or incomplete commands always stop for human review.
  3. **Protected Rules** (`PROTECTED`) — `sudo`, `rm -rf`, `git push --force`, `git reset --hard`, `curl | sh`, `/etc/`, `.ssh/`, `.env`, `terraform destroy`, etc. Non-overridable by cache or AI.
  4. **Local Review & Safe Rules** (`LOCAL_REVIEW` / `LOCAL_SAFE`) — instant regex evaluation with quote-aware shell splitting (`0` AI tokens).
  5. **Persistent Local Cache** (`CACHE_HIT`) — instant lookup in local `cache.json` (`0` AI tokens).
  6. **Codex CLI Fallback** (`CODEX_AI`) — unfamiliar commands are classified in a read-only ephemeral sandbox (`SAFE` vs `REVIEW`) and cached automatically.
- **Native Antigravity Swarm Support:** Detects both standard permission prompts (`Enter`) and multi-agent `/swarm` worker banners (`Ctrl+K`).
- **Interactive TUI Header & Hotkeys:** Live 4-line pinned status bar with single-key controls, including `[a]` to approve & cache a reviewed command and `[g]` to interactively slide and save a prefix regex rule into `rules.json`.
- **Race-Condition Safe:** Re-verifies the terminal prompt fingerprint right before sending `Enter` or `Ctrl+K` so it never types into an active shell if the screen changed.

---

## Requirements

- Linux / macOS with `tmux` and `python3` (3.10+)
- [Antigravity CLI](https://antigravity.google/) (`agy`)
- *(Optional)* `codex` CLI in `PATH` for AI classification of unfamiliar commands (or run with `--no-ai` for purely deterministic local rules + cache)

---

## Quick Start

**Terminal 1 — Start Antigravity inside `tmux`:**
```bash
tmux new -As agy
agy
```

**Terminal 2 — Start the NoHITL supervisor:**
```bash
git clone https://github.com/raph687/NoHITL.git
cd NoHITL
python3 supervisor.py
```

---

## Interactive Controls

While `supervisor.py` is running:

| Key | Action |
| --- | --- |
| `a` | Approve the pending `REVIEW` prompt and save the exact command as `SAFE` in `cache.json` *(blocked for `PROTECTED` / `ENTERPRISE`)* |
| `g` | Open the interactive **Regex Builder** (`←`/`→` slider) to save a safe prefix pattern to `rules.json` and approve |
| `y` | Toggle **Full-Auto** mode (`YES TO ALL`, `0` AI tokens) on/off |
| `p` / `r` | Pause / Resume supervision (also supports `SIGUSR1` / `SIGUSR2`) |
| `s` | Print live session statistics |
| `q` | Quit cleanly |

---

## CLI Options

```bash
python3 supervisor.py [options]

  --session SESSION     tmux session name to monitor (default: "agy" from rules.json)
  --rules PATH          Path to rules.json
  --cache PATH          Path to cache.json (gitignored locally)
  --dry-run             Classify and log prompts without sending keys to tmux
  --no-ai               Disable Codex CLI calls; rely strictly on rules.json + cache.json
  --full-auto           Start in Full-Auto mode (approve all prompts, 0 AI tokens)
  --dump-pane           Capture active tmux pane(s), test the prompt parser once, and exit
  --cache-safe COMMAND  Pre-populate a command as SAFE in cache.json and exit
  --rule-safe REGEX     Append a safe regex pattern to rules.json and exit
```

---

## Running the End-to-End Test Suite

`test_scenarios.py` spins up an isolated `tmux` session (`agy_test`) simulating Antigravity CLI & Swarm prompts across 8 safety scenarios:

```bash
# Deterministic local + Swarm tests (no Codex CLI required)
python3 test_scenarios.py --no-ai

# Full suite including live Codex CLI classification & caching
python3 test_scenarios.py
```

---

## License

MIT License — see [LICENSE](LICENSE).
