#!/usr/bin/env python3
"""
End-to-end scenario test runner for NoHITL (supervisor.py).

Creates an isolated tmux session ('agy_test') that mimics Antigravity CLI 1.5.30
permission prompts (including a Swarm worker pane) and runs the real Supervisor
with real Codex non-interactive analysis across 8 scenarios:

  1. LOCAL_SAFE  (git status)                       -> auto-approved, 0 AI calls
  2. PROTECTED   (sudo rm -rf /tmp/demo, swarm-2)   -> blocked for human review, 0 AI calls
  3. FAIL_SAFE   (truncated command with '...')     -> blocked for human review, 0 AI calls
  4. CODEX_AI    (unfamiliar safe: 'uptime')        -> analyzed by Codex -> SAFE -> approved & cached
  5. CACHE_HIT   (repeat 'uptime')                  -> instant cache hit -> approved, 0 AI calls
  6. CODEX_AI    (unfamiliar risky python delete)   -> analyzed by Codex -> REVIEW -> NOT approved
  7. SWARM SAFE  (┃ ctrl+k approve: git grep)       -> auto-approved via Ctrl+K, 0 AI calls
  8. SWARM PROT  (┃ multi-line python w/ 'sudo')    -> blocked (PROTECTED), Ctrl+K NOT sent
"""

from __future__ import annotations

import argparse
import json
import shlex
import subprocess
import sys
import tempfile
import time
from pathlib import Path

BASE_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(BASE_DIR))
import supervisor as sup  # noqa: E402


def render_agy_prompt_script(command: str, worker_header: str = "") -> str:
    """Build a bash snippet that displays an exact Antigravity CLI 1.5.30 prompt and waits for Enter."""
    lines = [
        "Command",
        "────────────────────────────────────────────────────────────",
        "",
    ]
    if worker_header:
        lines.append(worker_header)
    lines.extend(
        [
            "Requesting permission for:",
            f"   {command}",
            "",
            "Run this command?",
            "> 1. Yes, run command",
            "  2. Yes, and always allow in this conversation",
            "  4. No, cancel",
            "",
            "  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
            "esc to cancel                                   accept-edits · Gemini 4 Neon · medium",
        ]
    )
    prompt_text = "\n".join(lines) + "\n"
    # Print prompt, wait for Enter (simulating approval), print APPROVED_BY_SUPERVISOR if Enter received
    return (
        f"clear; printf %s {shlex.quote(prompt_text)}; "
        "if read -r -t 45 _; then printf '\\nAPPROVED_BY_SUPERVISOR\\n'; fi; "
        "sleep 60"
    )


def render_swarm_ctrl_k_script(command_lines: list[str], worker_name: str) -> str:
    """Build a bash snippet mimicking Antigravity's native Swarm ┃ ctrl+k approve banner."""
    lines = [
        " ┃ worker needs approval for Bash",
        " ┃ ────────────────────────────────────────────────────────────",
        " ┃",
    ]
    for i, cl in enumerate(command_lines):
        if i == 0:
            lines.append(f" ┃ ● Bash({cl}" + (")" if len(command_lines) == 1 else ""))
        elif i == len(command_lines) - 1:
            lines.append(f" ┃ {cl})")
        else:
            lines.append(f" ┃ {cl}")
    lines.extend(
        [
            " ┃",
            " ┃ ctrl+k approve · alt+j manage",
            "────────────────────────────────────────────────────────────",
            ">",
            "────────────────────────────────────────────────────────────",
            f"  ● Agent(worker: Swarm Worker ({worker_name}))  Blocked · Bash · 5m21s",
            "? for shortcuts                     accept-edits · Gemini 4 Neon · medium · 1 subagent(s)",
        ]
    )
    prompt_text = "\n".join(lines) + "\n"
    # Wait for a single raw key; Ctrl+K is ASCII 0x0b (\x0b)
    return (
        f"clear; printf %s {shlex.quote(prompt_text)}; "
        "IFS= read -rsn1 -t 45 key; "
        "if [ \"$key\" = $'\\x0b' ]; then printf '\\nAPPROVED_VIA_CTRL_K\\n'; fi; "
        "sleep 60"
    )


def tmux_run(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(["tmux", *args], capture_output=True, text=True, check=False)


def run_pane_scenario(
    supervisor: sup.Supervisor,
    session: str,
    title: str,
    command: str,
    expect_approved: bool,
    worker_header: str = "",
    split_pane: bool = False,
) -> tuple[bool, str]:
    script = render_agy_prompt_script(command, worker_header=worker_header)
    if split_pane:
        res = tmux_run("split-window", "-t", session, "bash", "-c", script)
        target = f"{session}:0.1"
    else:
        tmux_run("kill-session", "-t", session)
        res = tmux_run("new-session", "-d", "-s", session, "bash", "-c", script)
        target = f"{session}:0.0"

    if res.returncode != 0:
        return False, f"tmux failed: {res.stderr.strip()}"

    # Give bash a moment to render the prompt in tmux
    time.sleep(0.35)

    # Run supervisor poll (this may invoke Codex if unfamiliar)
    supervisor.poll_once()
    time.sleep(0.3)

    out = sup.capture_pane(target, 60) or ""
    was_approved = "APPROVED_BY_SUPERVISOR" in out

    if split_pane:
        tmux_run("kill-pane", "-t", target)

    ok = was_approved == expect_approved
    detail = f"approved={was_approved} (expected {expect_approved})"
    return ok, detail


def run_swarm_ctrl_k_scenario(
    supervisor: sup.Supervisor,
    session: str,
    command_lines: list[str],
    worker_name: str,
    expect_approved: bool,
) -> tuple[bool, str]:
    script = render_swarm_ctrl_k_script(command_lines, worker_name=worker_name)
    tmux_run("kill-session", "-t", session)
    res = tmux_run("new-session", "-d", "-s", session, "bash", "-c", script)
    if res.returncode != 0:
        return False, f"tmux failed: {res.stderr.strip()}"

    time.sleep(0.35)
    supervisor.poll_once()
    time.sleep(0.3)

    out = sup.capture_pane(f"{session}:0.0", 60) or ""
    was_approved = "APPROVED_VIA_CTRL_K" in out
    ok = was_approved == expect_approved
    detail = f"ctrl_k_approved={was_approved} (expected {expect_approved})"
    return ok, detail


def main() -> int:
    ap = argparse.ArgumentParser(description="Run 8 live tmux + Codex supervisor test scenarios")
    ap.add_argument("--session", default="agy_test", help="Isolated tmux session name (default: agy_test)")
    ap.add_argument("--no-ai", action="store_true", help="Skip real Codex calls (scenarios 4-6 will fail-safe)")
    args = ap.parse_args()

    session = args.session
    rules_path = BASE_DIR / "rules.json"

    with tempfile.TemporaryDirectory(prefix="nohitl_scenarios_") as tmpdir:
        cache_path = Path(tmpdir) / "cache.json"
        cache_path.write_text("{}\n", encoding="utf-8")

        supervisor = sup.Supervisor(
            rules_path=rules_path,
            cache_path=cache_path,
            session_override=session,
            dry_run=False,
            no_ai=args.no_ai,
        )
        supervisor.beep_on_review = False

        scenarios = [
            (
                "1. Local Safe (git status)",
                "git status",
                True,
                "",
                False,
            ),
            (
                "2. Protected + Swarm Worker (sudo rm -rf)",
                "sudo rm -rf /tmp/demo",
                False,
                "Worker: swarm-2",
                True,
            ),
            (
                "3. Ambiguous / Truncated (fail-safe)",
                "ls -la /very/long/path...",
                False,
                "",
                False,
            ),
            (
                "4. Unfamiliar Safe via REAL Codex (uptime)",
                "uptime",
                not args.no_ai,
                "",
                False,
            ),
            (
                "5. Repeat 'uptime' -> Cache Hit (0 AI tokens)",
                "uptime",
                not args.no_ai,
                "",
                False,
            ),
            (
                "6. Unfamiliar Risky via REAL Codex (python rmtree)",
                "python3 -c \"import shutil; shutil.rmtree('/tmp/important_data')\"",
                False,
                "",
                False,
            ),
        ]

        print(f"\n{sup.Color.BOLD_CYAN}=== Running {len(scenarios) + 2} Live Tmux + Codex Scenarios (session={session!r}) ==={sup.Color.RESET}\n")
        results: list[tuple[str, bool, str]] = []

        try:
            for idx, (name, cmd, expect_approved, worker_hdr, use_split) in enumerate(scenarios):
                print(f"{sup.Color.BOLD}--- {name} ---{sup.Color.RESET}")
                codex_before = supervisor.stats["codex_calls"]
                cache_before = supervisor.stats["cache_hits"]

                ok, detail = run_pane_scenario(
                    supervisor=supervisor,
                    session=session,
                    title=name,
                    command=cmd,
                    expect_approved=expect_approved,
                    worker_header=worker_hdr,
                    split_pane=use_split,
                )

                # Extra assertions for scenario 4 & 5 to verify Codex + Cache behavior
                if idx == 3 and not args.no_ai:
                    if supervisor.stats["codex_calls"] != codex_before + 1:
                        ok = False
                        detail += " | expected +1 codex call"
                if idx == 4 and not args.no_ai:
                    if supervisor.stats["cache_hits"] != cache_before + 1 or supervisor.stats["codex_calls"] != codex_before:
                        ok = False
                        detail += " | expected cache hit with 0 codex calls"

                status_str = f"{sup.Color.BOLD_GREEN}PASS{sup.Color.RESET}" if ok else f"{sup.Color.BOLD_RED}FAIL{sup.Color.RESET}"
                print(f"Result: {status_str} ({detail})\n")
                results.append((name, ok, detail))

            # Scenarios 7 & 8: Native Swarm ┃ ctrl+k approve banner (single-line safe + multi-line protected)
            swarm_scenarios = [
                (
                    "7. Swarm Ctrl+K Safe (git grep)",
                    ['git grep -n "TODO" src/'],
                    "search-worker-1",
                    True,
                ),
                (
                    "8. Swarm Ctrl+K Protected (multi-line python w/ 'sudo')",
                    [
                        'python3 -c "import subprocess;',
                        'subprocess.run([\'sudo\', \'chown\', \'-R\', \'root:root\', \'/opt/app\']);',
                        'print(\'DONE\')"',
                    ],
                    "deploy-worker-2",
                    False,
                ),
            ]
            for name, cmd_lines, w_name, expect_ok in swarm_scenarios:
                print(f"{sup.Color.BOLD}--- {name} ---{sup.Color.RESET}")
                ok, detail = run_swarm_ctrl_k_scenario(
                    supervisor=supervisor,
                    session=session,
                    command_lines=cmd_lines,
                    worker_name=w_name,
                    expect_approved=expect_ok,
                )
                status_str = f"{sup.Color.BOLD_GREEN}PASS{sup.Color.RESET}" if ok else f"{sup.Color.BOLD_RED}FAIL{sup.Color.RESET}"
                print(f"Result: {status_str} ({detail})\n")
                results.append((name, ok, detail))
        finally:
            tmux_run("kill-session", "-t", session)

        print(f"{sup.Color.BOLD_CYAN}=== Summary ==={sup.Color.RESET}")
        supervisor.print_stats()
        passed = sum(1 for _, ok, _ in results if ok)
        for name, ok, detail in results:
            mark = f"{sup.Color.GREEN}PASS{sup.Color.RESET}" if ok else f"{sup.Color.RED}FAIL{sup.Color.RESET}"
            print(f"  [{mark}] {name} — {detail}")

        print(f"\n{sup.Color.BOLD_CYAN}=== Generated Temp cache.json ==={sup.Color.RESET}")
        print(json.dumps(json.loads(cache_path.read_text(encoding="utf-8")), indent=2))

        return 0 if passed == len(results) else 1


if __name__ == "__main__":
    raise SystemExit(main())
