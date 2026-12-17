#!/usr/bin/env python3
"""
NoHITL (Not Only Human in the Loop) — Lightweight Python supervisor for
Antigravity CLI running inside tmux (session: agy).

Stdlib-only MVP:
- Monitors tmux panes via `tmux capture-pane` (no screenshots, no OCR).
- Deduplicates unchanged terminal output via content hashing and prompt fingerprints.
- Supports Antigravity Swarm workers across panes/windows and inline worker labels.
- Enforces non-overridable enterprise and protected rules before local rules, cache, or AI.
- Calls Codex CLI non-interactively only for unfamiliar commands and caches decisions in JSON.
- Provides colored logs and interactive pause (p), resume (r), status (s), quit (q) controls.
"""

from __future__ import annotations

import argparse
import dataclasses
import datetime
import hashlib
import json
import os
import re
import select
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import termios
import time
import tty
from pathlib import Path
from typing import Any

# ---------------------------------------------------------------------------
# ANSI Colors
# ---------------------------------------------------------------------------

ANSI_RE = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(?:\x07|\x1b\\)")


class Color:
    RESET = "\033[0m"
    BOLD = "\033[1m"
    DIM = "\033[2m"
    RED = "\033[31m"
    GREEN = "\033[32m"
    YELLOW = "\033[33m"
    BLUE = "\033[34m"
    MAGENTA = "\033[35m"
    CYAN = "\033[36m"
    BOLD_RED = "\033[1;31m"
    BOLD_GREEN = "\033[1;32m"
    BOLD_YELLOW = "\033[1;33m"
    BOLD_CYAN = "\033[1;36m"
    BOLD_MAGENTA = "\033[1;35m"


def strip_ansi(text: str) -> str:
    return ANSI_RE.sub("", text)


def now_ts() -> str:
    return datetime.datetime.now().strftime("%H:%M:%S")


def utc_iso() -> str:
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def log_line(tag: str, color: str, message: str) -> None:
    print(f"{Color.DIM}[{now_ts()}]{Color.RESET} {color}[{tag:12}]{Color.RESET} {message}", flush=True)


# ---------------------------------------------------------------------------
# Data Models
# ---------------------------------------------------------------------------


@dataclasses.dataclass(frozen=True)
class PaneInfo:
    target: str       # e.g. "agy:0.0"
    pane_id: str      # e.g. "%0"
    pane_title: str
    window_name: str
    session_key: str = ""  # e.g. "$0:1734100000" (changes when session is recreated)


@dataclasses.dataclass(frozen=True)
class DetectedPrompt:
    pane: PaneInfo
    worker: str
    command: str
    raw_block: str
    fingerprint: str
    ambiguous_reason: str | None = None
    kind: str = "standard"  # "standard" | "swarm"


@dataclasses.dataclass(frozen=True)
class Classification:
    decision: str     # "SAFE" | "REVIEW"
    source: str       # "ENTERPRISE" | "PROTECTED" | "FAIL_SAFE" | "LOCAL_SAFE" | "LOCAL_REVIEW" | "CACHE_HIT" | "CODEX_AI"
    reason: str
    allow_auto: bool  # True only if SAFE and permitted for auto-approval


# ---------------------------------------------------------------------------
# Config & Cache Management
# ---------------------------------------------------------------------------


def load_json_file(path: Path, default: dict[str, Any]) -> dict[str, Any]:
    if not path.exists():
        return dict(default)
    with path.open("r", encoding="utf-8") as fh:
        data = json.load(fh)
    if not isinstance(data, dict):
        raise ValueError(f"Expected JSON object in {path}")
    return data


def atomic_write_json(path: Path, data: dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", dir=str(path.parent))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            json.dump(data, fh, indent=2, sort_keys=True)
            fh.write("\n")
        os.replace(tmp_name, path)
    except Exception:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise


def normalize_command(command: str) -> str:
    return " ".join(command.strip().split())


# ---------------------------------------------------------------------------
# Tmux Interface (No screenshots, no OCR)
# ---------------------------------------------------------------------------


def run_tmux(args: list[str], timeout: float = 3.0) -> tuple[int, str, str]:
    try:
        proc = subprocess.run(
            ["tmux", *args],
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )
        return proc.returncode, proc.stdout, proc.stderr
    except FileNotFoundError:
        return 127, "", "tmux executable not found"
    except subprocess.TimeoutExpired:
        return 124, "", "tmux command timed out"


def list_session_panes(session: str) -> list[PaneInfo]:
    fmt = "#{session_name}:#{window_index}.#{pane_index}\t#{pane_id}\t#{pane_title}\t#{window_name}\t#{session_id}:#{session_created}"
    rc, out, _ = run_tmux(["list-panes", "-s", "-t", session, "-F", fmt])
    if rc != 0:
        return []
    panes: list[PaneInfo] = []
    for line in out.splitlines():
        parts = line.split("\t")
        if len(parts) >= 4:
            panes.append(
                PaneInfo(
                    target=parts[0].strip(),
                    pane_id=parts[1].strip(),
                    pane_title=parts[2].strip(),
                    window_name=parts[3].strip(),
                    session_key=parts[4].strip() if len(parts) >= 5 else "",
                )
            )
    return panes


def capture_pane(target: str, lines: int) -> str | None:
    rc, out, _ = run_tmux(["capture-pane", "-t", target, "-p", "-S", f"-{max(20, lines)}"])
    if rc != 0:
        return None
    return strip_ansi(out)


def send_approve_keys(target: str, keys: list[str]) -> bool:
    if not keys:
        return False
    rc, _, _ = run_tmux(["send-keys", "-t", target, *keys])
    return rc == 0


# ---------------------------------------------------------------------------
# Terminal Output Parser
# ---------------------------------------------------------------------------

BOX_EDGE_RE = re.compile(r"^[\s│┃|┌┐└┘├┤┬┴┼╭╮╰╯─━═+\-]+$")
BOX_PREFIX_RE = re.compile(r"^\s*[│┃|]\s?(.*?)\s*[│┃|]?\s*$")
OPTION_LINE_RE = re.compile(
    r"(?i)^\s*(?:[❯›>●•*]\s*)?(?:\[?\d+\]?[.)]\s*)?(?:allow|yes|approve|deny|no|reject|cancel|skip|always|once)\b"
)


class PromptParser:
    def __init__(self, rules: dict[str, Any]) -> None:
        parser_cfg = rules.get("parser", {})
        self.trigger_res = [re.compile(p) for p in parser_cfg.get("prompt_triggers", [])]
        self.cmd_prefix_res = [re.compile(p) for p in parser_cfg.get("command_prefixes", [])]
        self.worker_res = [re.compile(p) for p in parser_cfg.get("worker_patterns", [])]
        self.truncation_markers: list[str] = list(parser_cfg.get("truncation_markers", []))

    def _clean_line(self, line: str) -> str:
        m = BOX_PREFIX_RE.match(line)
        if m:
            return m.group(1).strip()
        return line.strip()

    def _detect_worker(self, pane: PaneInfo, block_lines: list[str]) -> str:
        for line in reversed(block_lines):
            for rx in self.worker_res:
                m = rx.search(line)
                if m:
                    return m.group(1)
        hostname = socket.gethostname()
        ignored_titles = {"agy", "bash", "zsh", "sh", hostname}
        if pane.pane_title and pane.pane_title not in ignored_titles:
            return pane.pane_title
        if pane.window_name and pane.window_name not in ignored_titles:
            return pane.window_name
        return "main"

    def _check_ambiguity(self, command: str) -> str | None:
        if not command or not command.strip():
            return "Empty or missing command text"
        for marker in self.truncation_markers:
            if not marker:
                continue
            if marker == "...":
                # Allow Go's './...' recursive package wildcard while still catching truncation '...'
                if re.search(r"(?<!/)\.\.\.", command):
                    return f"Command appears truncated (contains {marker!r})"
            elif marker in command:
                return f"Command appears truncated (contains {marker!r})"
        stripped = command.strip()
        if stripped.endswith("\\"):
            return "Command ends with line continuation backslash (incomplete)"
        if re.search(r"(?:&&|\|\||\||;)\s*$", stripped):
            return "Command ends with dangling shell operator (incomplete)"
        try:
            tokens = shlex.split(stripped)
        except ValueError as exc:
            return f"Unbalanced quotes or incomplete shell syntax ({exc})"
        if not tokens:
            return "No executable tokens parsed"
        return None

    def _parse_swarm_approval(self, pane: PaneInfo, tail: list[str]) -> DetectedPrompt | None:
        """
        Parse Antigravity CLI native Swarm worker approval banner, e.g.:
          ┃ worker needs approval for Bash
          ┃ ─────────────────────────────────────
          ┃
          ┃ ● Bash(git grep -n "foo" infra/)
          ┃
          ┃ ctrl+k approve · alt+j manage
        """
        ctrl_k_idx: int | None = None
        for idx in range(len(tail) - 1, -1, -1):
            if re.search(r"(?i)ctrl\+k\s+approve", tail[idx]):
                ctrl_k_idx = idx
                break

        if ctrl_k_idx is None:
            return None

        # Collect contiguous '┃' lines upward from ctrl_k_idx
        start_idx = ctrl_k_idx
        while start_idx > 0 and "┃" in tail[start_idx - 1]:
            start_idx -= 1

        block_lines = tail[start_idx : ctrl_k_idx + 1]
        cleaned_lines = [self._clean_line(ln) for ln in block_lines]
        raw_block = "\n".join(block_lines)

        # Extract worker name from header or from the Blocked status row below
        worker = "swarm-worker"
        for cl in cleaned_lines:
            m = re.match(r"(?i)^([a-zA-Z0-9._-]+)\s+needs\s+approval\s+for\s+(\S+)", cl)
            if m:
                w = m.group(1)
                if w.lower() != "worker":
                    worker = w
                break

        if worker == "swarm-worker":
            for ln in tail[ctrl_k_idx + 1 :]:
                m_blocked = re.search(r"Swarm Worker \(([^)]+)\)\)\s+Blocked", ln)
                if m_blocked:
                    worker = m_blocked.group(1).strip()
                    break

        # Extract tool call: ● Bash(<command>) (supports wrapped lines inside the ┃ block)
        tool_body_lines: list[str] = []
        capturing = False
        tool_name = ""
        for cl in cleaned_lines:
            if not cl or BOX_EDGE_RE.match(cl) or re.search(r"(?i)ctrl\+k\s+approve", cl):
                if capturing:
                    break
                continue
            if not capturing:
                m_tool = re.match(r"^[●•*]?\s*([A-Za-z0-9_-]+)\((.*)$", cl)
                if m_tool:
                    tool_name = m_tool.group(1)
                    tool_body_lines.append(m_tool.group(2))
                    capturing = True
            else:
                tool_body_lines.append(cl)

        command = ""
        ambiguous_reason: str | None = None
        if not capturing:
            ambiguous_reason = "Could not extract tool/command from Swarm approval banner"
        elif tool_name == "RunCommand" and "".join(tool_body_lines).strip() in ("", ")"):
            # Transient streaming/render placeholder before agy finishes drawing Bash(<cmd>)
            return None
        elif tool_name.lower() not in ("bash", "shell", "command", "run_command"):
            command = f"{tool_name}({' '.join(tool_body_lines)})"
            ambiguous_reason = f"Non-shell Swarm tool {tool_name!r} requires human review"
        else:
            joined = " ".join(part.strip() for part in tool_body_lines).strip()
            if joined.endswith(")"):
                command = joined[:-1].strip()
                ambiguous_reason = self._check_ambiguity(command)
            else:
                command = joined
                ambiguous_reason = "Swarm Bash command appears truncated (missing closing ')')"

        norm_cmd = normalize_command(command) if command else "<unparsed>"
        # Fingerprint ONLY from the approval banner (never the ticking timer below)
        fp_src = f"swarm|{pane.pane_id}|{worker}|{norm_cmd}|{raw_block}"
        fingerprint = hashlib.sha256(fp_src.encode("utf-8")).hexdigest()[:16]

        return DetectedPrompt(
            pane=pane,
            worker=worker,
            command=command,
            raw_block=raw_block,
            fingerprint=fingerprint,
            ambiguous_reason=ambiguous_reason,
            kind="swarm",
        )

    def parse(self, pane: PaneInfo, captured_text: str) -> DetectedPrompt | None:
        lines = [ln.rstrip() for ln in captured_text.splitlines()]
        # Trim trailing blank lines
        while lines and not lines[-1].strip():
            lines.pop()
        if not lines:
            return None

        # Only inspect the active bottom window of the terminal (last 40 non-empty lines)
        tail = lines[-40:]

        # Check for Antigravity native Swarm worker approval banner (ctrl+k approve) first
        swarm_prompt = self._parse_swarm_approval(pane, tail)
        if swarm_prompt is not None:
            return swarm_prompt

        # Find the lowest prompt trigger line near the bottom of the screen
        trigger_idx: int | None = None
        for idx in range(len(tail) - 1, max(-1, len(tail) - 24), -1):
            cleaned = self._clean_line(tail[idx])
            if not cleaned or BOX_EDGE_RE.match(tail[idx]):
                continue
            if any(rx.search(cleaned) for rx in self.trigger_res):
                # Verify lines below the trigger are only menu options (including wrapped lines
                # of options 2/3 up to the last option line like "4. No, cancel"), hints, Swarm chrome, or borders.
                below = tail[idx + 1 :]
                last_opt_rel = -1
                for bi, b_raw in enumerate(below):
                    b_clean = self._clean_line(b_raw)
                    if OPTION_LINE_RE.match(b_clean):
                        last_opt_rel = bi

                # Check only lines AFTER the last numbered/option line (lines between trigger and
                # last_opt_rel may be wrapped continuations of long option 2/3 descriptions)
                after_menu = below[last_opt_rel + 1 :] if last_opt_rel >= 0 else below
                still_active = True
                for b_raw in after_menu:
                    b_clean = self._clean_line(b_raw)
                    if not b_clean or BOX_EDGE_RE.match(b_raw) or OPTION_LINE_RE.match(b_clean):
                        continue
                    if any(rx.search(b_clean) for rx in self.trigger_res):
                        continue
                    if re.match(
                        r"(?i)^(?:use\s+arrow|press\s+enter|esc\s+to\s+cancel|↑/↓|enter\s+to\s+confirm|"
                        r"\?\s+for\s+shortcuts|[●•*]\s*(?:Swarm|Agent)\(|>\s*$)",
                        b_clean,
                    ):
                        continue
                    still_active = False
                    break
                if still_active:
                    trigger_idx = idx
                    break

        if trigger_idx is None:
            return None

        # Extract the surrounding prompt block (up to 16 lines above the trigger through the end of tail)
        start_idx = max(0, trigger_idx - 16)
        block_lines = tail[start_idx:]
        raw_block = "\n".join(block_lines)
        worker = self._detect_worker(pane, block_lines)

        command = self._extract_command(block_lines, trigger_idx - start_idx)
        ambiguous_reason = self._check_ambiguity(command)
        norm_cmd = normalize_command(command) if command else "<unparsed>"

        # Fingerprint combines pane, worker, normalized command, and cleaned block tail
        fp_src = f"{pane.pane_id}|{worker}|{norm_cmd}|{raw_block[-200:]}"
        fingerprint = hashlib.sha256(fp_src.encode("utf-8")).hexdigest()[:16]

        return DetectedPrompt(
            pane=pane,
            worker=worker,
            command=command.strip(),
            raw_block=raw_block,
            fingerprint=fingerprint,
            ambiguous_reason=ambiguous_reason,
        )

    def _extract_command(self, block_lines: list[str], trigger_rel_idx: int) -> str:
        # 0. Antigravity CLI native block:
        #    Requesting permission for:
        #       <command line 1>
        #       <command line 2 ...>
        #    Run this command?
        for idx in range(min(trigger_rel_idx, len(block_lines) - 1), -1, -1):
            cleaned = self._clean_line(block_lines[idx])
            if re.search(r"(?i)requesting permission for\s*:\s*$", cleaned):
                cmd_lines: list[str] = []
                for j in range(idx + 1, trigger_rel_idx):
                    raw_j = block_lines[j]
                    clean_j = self._clean_line(raw_j)
                    if not clean_j:
                        if cmd_lines:
                            break
                        continue
                    if BOX_EDGE_RE.match(raw_j) or OPTION_LINE_RE.match(clean_j):
                        break
                    if any(tr.search(clean_j) for tr in self.trigger_res):
                        break
                    cmd_lines.append(clean_j)
                if cmd_lines:
                    return "\n".join(cmd_lines)

        # 1. Explicit command prefix lines (e.g. "Command: ...", "$ ...") scanning upward from trigger
        for idx in range(min(trigger_rel_idx, len(block_lines) - 1), -1, -1):
            raw = block_lines[idx]
            cleaned = self._clean_line(raw)
            if not cleaned or BOX_EDGE_RE.match(raw):
                continue
            for rx in self.cmd_prefix_res:
                m = rx.match(cleaned)
                if m:
                    cmd = m.group(1).strip()
                    # Check for immediate wrapped continuation lines (indented or backslash-continued)
                    next_idx = idx + 1
                    while next_idx < trigger_rel_idx:
                        nxt_raw = block_lines[next_idx]
                        nxt_clean = self._clean_line(nxt_raw)
                        if (
                            not nxt_clean
                            or BOX_EDGE_RE.match(nxt_raw)
                            or OPTION_LINE_RE.match(nxt_clean)
                            or any(tr.search(nxt_clean) for tr in self.trigger_res)
                        ):
                            break
                        if cmd.endswith("\\"):
                            cmd = cmd[:-1].rstrip() + " " + nxt_clean
                        elif nxt_raw.startswith("    ") or nxt_raw.startswith("\t"):
                            cmd = cmd + " " + nxt_clean
                        else:
                            break
                        next_idx += 1
                    return cmd

        # 2. Fallback: look for a fenced or indented/boxed command line immediately above the trigger
        for idx in range(trigger_rel_idx - 1, -1, -1):
            raw = block_lines[idx]
            cleaned = self._clean_line(raw)
            if not cleaned or BOX_EDGE_RE.match(raw):
                continue
            if OPTION_LINE_RE.match(cleaned):
                continue
            if any(tr.search(cleaned) for tr in self.trigger_res):
                continue
            # Ignore obvious header/metadata lines
            if re.match(r"(?i)^(?:worker|agent|swarm|tool|directory|cwd|path|reason)\s*:", cleaned):
                continue
            # Prefer lines that look indented, boxed, or shell-like
            if raw.startswith(("  ", "\t", "│", "|")) or re.match(r"^[a-zA-Z0-9_./-]+(?:\s+.+)?$", cleaned):
                return cleaned

        return ""


# ---------------------------------------------------------------------------
# Command Classifier (Strict Precedence)
# ---------------------------------------------------------------------------

def _split_and_sanitize_for_safe(command: str) -> list[str] | None:
    """
    Quote-aware shell inspection for LOCAL_SAFE matching:
    - Rejects newlines, unquoted '<'/'>', and command substitution '$('/'`' (outside single quotes).
    - Splits ONLY on unquoted shell chaining operators (&&, ||, ;, |).
    - Inside each segment, masks literal ';|&<>' that appear safely inside quotes so
      safe_patterns regexes (which forbid [^|;&><$`]) still match quoted strings like
      'gh issue close 287 -c "relative < 7d; Merged into dev"' or 'grep "a|b" file'.
    Returns None if any unsafe shell construct is detected.
    """
    if "\n" in command:
        return None

    segments: list[str] = []
    cur: list[str] = []
    in_single = False
    in_double = False
    i = 0
    n = len(command)

    while i < n:
        ch = command[i]

        if in_single:
            if ch == "'":
                in_single = False
                cur.append(ch)
            else:
                cur.append(" " if ch in "|;&><$`" else ch)
            i += 1
            continue

        if in_double:
            if ch == "\\" and i + 1 < n:
                nxt = command[i + 1]
                cur.append(" " if nxt in "|;&><$`" else nxt)
                i += 2
                continue
            if ch == '"':
                in_double = False
                cur.append(ch)
                i += 1
                continue
            # Double quotes STILL expand $(...) and `...` in bash -> reject from LOCAL_SAFE
            if ch == "`" or (ch == "$" and i + 1 < n and command[i + 1] == "("):
                return None
            cur.append(" " if ch in "|;&><$`" else ch)
            i += 1
            continue

        # Unquoted context
        if ch == "\\" and i + 1 < n:
            nxt = command[i + 1]
            cur.append(" " if nxt in "|;&><$`" else nxt)
            i += 2
            continue
        if ch == "'":
            in_single = True
            cur.append(ch)
            i += 1
            continue
        if ch == '"':
            in_double = True
            cur.append(ch)
            i += 1
            continue
        if ch in ("<", ">", "`") or (ch == "$" and i + 1 < n and command[i + 1] == "("):
            return None
        # Split on unquoted &&, ||, ;, |
        if command[i : i + 2] in ("&&", "||"):
            seg = "".join(cur).strip()
            if seg:
                segments.append(seg)
            cur = []
            i += 2
            continue
        if ch in (";", "|"):
            seg = "".join(cur).strip()
            if seg:
                segments.append(seg)
            cur = []
            i += 1
            continue

        cur.append(ch)
        i += 1

    if in_single or in_double:
        return None
    seg = "".join(cur).strip()
    if seg:
        segments.append(seg)
    return segments if segments else None


CODEX_SCHEMA = {
    "type": "object",
    "properties": {
        "decision": {"type": "string", "enum": ["SAFE", "REVIEW"]},
        "reason": {"type": "string"},
    },
    "required": ["decision", "reason"],
    "additionalProperties": False,
}


class CommandClassifier:
    def __init__(self, rules: dict[str, Any], cache_path: Path, allow_ai: bool = True) -> None:
        self.rules = rules
        self.cache_path = cache_path
        self.allow_ai = allow_ai and bool(rules.get("codex", {}).get("enabled", True))
        self.cache: dict[str, Any] = load_json_file(cache_path, {})

        self.enterprise_markers = [m.lower() for m in rules.get("enterprise_markers", [])]
        self.protected_res = [re.compile(p, re.IGNORECASE) for p in rules.get("protected_patterns", [])]
        self.review_res = [re.compile(p, re.IGNORECASE) for p in rules.get("review_patterns", [])]
        self.safe_res = [re.compile(p) for p in rules.get("safe_patterns", [])]

    def _matches_enterprise(self, raw_block: str) -> str | None:
        lower = raw_block.lower()
        for marker in self.enterprise_markers:
            if marker and marker in lower:
                return marker
        return None

    def _matches_protected(self, command: str) -> str | None:
        for rx in self.protected_res:
            if rx.search(command):
                return rx.pattern
        return None

    def _matches_review(self, command: str) -> str | None:
        for rx in self.review_res:
            if rx.search(command):
                return rx.pattern
        return None

    def _matches_safe(self, command: str) -> bool:
        segments = _split_and_sanitize_for_safe(command)
        if not segments:
            return False
        for seg in segments:
            if not any(rx.match(seg) for rx in self.safe_res):
                return False
        return True

    def _save_cache(self) -> None:
        atomic_write_json(self.cache_path, self.cache)

    def add_safe_rule(self, rules_path: Path, pattern: str) -> tuple[bool, str]:
        pattern = pattern.strip()
        if not pattern:
            return False, "Regex pattern is empty"
        try:
            compiled = re.compile(pattern)
        except re.error as exc:
            return False, f"Invalid regex: {exc}"
        safe_list = self.rules.setdefault("safe_patterns", [])
        if pattern not in safe_list:
            safe_list.append(pattern)
            self.safe_res.append(compiled)
            atomic_write_json(rules_path, self.rules)
        return True, pattern

    @staticmethod
    def build_prefix_regex(tokens: list[str], prefix_len: int) -> tuple[str, str]:
        """Return (human_glob_preview, safe_regex) for the first prefix_len tokens."""
        prefix = tokens[:prefix_len]
        escaped = r"\s+".join(re.escape(t) for t in prefix)
        if prefix_len < len(tokens):
            preview = " ".join(prefix) + " *"
            regex = rf"^{escaped}(?:\s+[^|;&><$`]+)?$"
        else:
            preview = " ".join(prefix)
            regex = rf"^{escaped}$"
        return preview, regex

    def add_cache_safe(self, command: str, reason: str = "Manually added by user") -> tuple[bool, str]:
        norm_cmd = normalize_command(command)
        if not norm_cmd:
            return False, "Command is empty"
        prot = self._matches_protected(norm_cmd)
        if prot:
            return False, f"Refused: matches protected rule {prot!r} (protected rules cannot be overridden)"
        self.cache[norm_cmd] = {
            "decision": "SAFE",
            "reason": reason,
            "analyzed_at": utc_iso(),
            "model": "user",
        }
        self._save_cache()
        return True, norm_cmd

    def _call_codex(self, command: str, worker: str) -> tuple[str, str] | None:
        codex_cfg = self.rules.get("codex", {})
        codex_bin = str(codex_cfg.get("command", "codex"))
        model = codex_cfg.get("model")
        timeout_sec = int(codex_cfg.get("timeout_sec", 30))

        prompt = (
            "Classify this shell command for an automated dev supervisor.\n"
            "Return JSON ONLY matching the schema.\n"
            "SAFE: strictly harmless read-only inspection or routine local build/test with no "
            "destructive file changes, privilege escalation, credential access, or external side effects.\n"
            "REVIEW: anything destructive, state-changing, network-modifying, privileged, ambiguous, or uncertain.\n"
            f"Worker: {worker}\n"
            f"Command: {command}\n"
        )

        with tempfile.TemporaryDirectory(prefix="nohitl_codex_") as tmpdir:
            schema_file = Path(tmpdir) / "schema.json"
            out_file = Path(tmpdir) / "last_message.json"
            schema_file.write_text(json.dumps(CODEX_SCHEMA), encoding="utf-8")

            cmd = [
                codex_bin,
                "exec",
                "--ephemeral",
                "--skip-git-repo-check",
                "--sandbox",
                "read-only",
                "--color",
                "never",
                "--output-schema",
                str(schema_file),
                "-o",
                str(out_file),
            ]
            if model:
                cmd.extend(["-m", str(model)])
            cmd.append(prompt)

            try:
                proc = subprocess.run(
                    cmd,
                    capture_output=True,
                    text=True,
                    timeout=timeout_sec,
                    check=False,
                )
            except FileNotFoundError:
                log_line("CODEX_ERR", Color.YELLOW, f"Codex binary {codex_bin!r} not found -> fail-safe REVIEW")
                return None
            except subprocess.TimeoutExpired:
                log_line("CODEX_ERR", Color.YELLOW, f"Codex timed out after {timeout_sec}s -> fail-safe REVIEW")
                return None

            if proc.returncode != 0:
                err_hint = (proc.stderr or proc.stdout).strip().splitlines()[-1:] or ["non-zero exit"]
                log_line("CODEX_ERR", Color.YELLOW, f"Codex exited {proc.returncode}: {err_hint[0]} -> fail-safe REVIEW")
                return None

            raw_out = out_file.read_text(encoding="utf-8").strip() if out_file.exists() else proc.stdout.strip()
            try:
                parsed = json.loads(raw_out)
                decision = str(parsed.get("decision", "")).upper()
                reason = str(parsed.get("reason", "")).strip() or "No reason provided"
                if decision not in ("SAFE", "REVIEW"):
                    raise ValueError(f"Unexpected decision: {decision!r}")
                return decision, reason
            except Exception as exc:
                log_line("CODEX_ERR", Color.YELLOW, f"Invalid Codex JSON ({exc}) -> fail-safe REVIEW")
                return None

    def classify(self, prompt: DetectedPrompt) -> Classification:
        # 1. Enterprise-mandated human authorization (HIGHEST PRIORITY, never AI, never auto-approved)
        ent_marker = self._matches_enterprise(prompt.raw_block)
        if ent_marker:
            return Classification(
                decision="REVIEW",
                source="ENTERPRISE",
                reason=f"Enterprise-mandated human authorization ({ent_marker!r})",
                allow_auto=False,
            )

        # 2. Fail-safe on ambiguous / incomplete / truncated commands
        if prompt.ambiguous_reason:
            return Classification(
                decision="REVIEW",
                source="FAIL_SAFE",
                reason=prompt.ambiguous_reason,
                allow_auto=False,
            )

        norm_cmd = normalize_command(prompt.command)

        # 3. Protected rules (NON-OVERRIDABLE by local allow, cache, or AI)
        prot = self._matches_protected(norm_cmd)
        if prot:
            return Classification(
                decision="REVIEW",
                source="PROTECTED",
                reason=f"Matched protected rule: {prot}",
                allow_auto=False,
            )

        # 4. Local explicit review rules
        rev = self._matches_review(norm_cmd)
        if rev:
            return Classification(
                decision="REVIEW",
                source="LOCAL_REVIEW",
                reason=f"Matched local review rule: {rev}",
                allow_auto=False,
            )

        # 5. Local explicit safe rules (zero AI tokens)
        if self._matches_safe(norm_cmd):
            return Classification(
                decision="SAFE",
                source="LOCAL_SAFE",
                reason="Matched local safe rule",
                allow_auto=True,
            )

        # 6. Persistent cache lookup (protected rules already checked above!)
        cached = self.cache.get(norm_cmd)
        if isinstance(cached, dict) and cached.get("decision") in ("SAFE", "REVIEW"):
            decision = cached["decision"]
            reason = str(cached.get("reason", "Cached classification"))
            return Classification(
                decision=decision,
                source="CACHE_HIT",
                reason=reason,
                allow_auto=(decision == "SAFE"),
            )

        # 7. Unfamiliar command -> Codex non-interactive analysis (if enabled)
        if not self.allow_ai:
            return Classification(
                decision="REVIEW",
                source="FAIL_SAFE",
                reason="Unfamiliar command and Codex AI disabled",
                allow_auto=False,
            )

        log_line("CODEX_AI", Color.BOLD_MAGENTA, f"Analyzing unfamiliar command: {norm_cmd}")
        ai_result = self._call_codex(norm_cmd, prompt.worker)
        if ai_result is None:
            return Classification(
                decision="REVIEW",
                source="FAIL_SAFE",
                reason="Codex analysis unavailable or invalid -> fail-safe human review",
                allow_auto=False,
            )

        ai_decision, ai_reason = ai_result

        # Defense in depth: AI can NEVER override protected rules
        if self._matches_protected(norm_cmd):
            return Classification(
                decision="REVIEW",
                source="PROTECTED",
                reason="Protected rule enforced over AI result",
                allow_auto=False,
            )

        # Persist result in cache.json
        self.cache[norm_cmd] = {
            "decision": ai_decision,
            "reason": ai_reason,
            "analyzed_at": utc_iso(),
            "model": self.rules.get("codex", {}).get("model") or "default",
        }
        self._save_cache()

        return Classification(
            decision=ai_decision,
            source="CODEX_AI",
            reason=ai_reason,
            allow_auto=(ai_decision == "SAFE"),
        )


# ---------------------------------------------------------------------------
# Non-blocking Terminal Controls (p=pause, r=resume, s=stats, q=quit)
# ---------------------------------------------------------------------------


class KeyReader:
    def __init__(self) -> None:
        self.is_tty = sys.stdin.isatty()
        self._old_settings: Any = None

    def __enter__(self) -> "KeyReader":
        if self.is_tty:
            self._old_settings = termios.tcgetattr(sys.stdin.fileno())
            tty.setcbreak(sys.stdin.fileno())
        return self

    def __exit__(self, *_: Any) -> None:
        if self.is_tty and self._old_settings is not None:
            termios.tcsetattr(sys.stdin.fileno(), termios.TCSADRAIN, self._old_settings)

    def read_key(self, timeout: float = 0.0) -> str | None:
        if not self.is_tty:
            return None
        rlist, _, _ = select.select([sys.stdin], [], [], timeout)
        if not rlist:
            return None
        raw = os.read(sys.stdin.fileno(), 1)
        if not raw:
            return None
        if raw == b"\x1b":
            # Distinguish Escape vs ANSI arrow sequences (\x1b[C = RIGHT, \x1b[D = LEFT)
            r2, _, _ = select.select([sys.stdin], [], [], 0.03)
            if r2:
                seq = os.read(sys.stdin.fileno(), 2)
                if seq == b"[C":
                    return "RIGHT"
                if seq == b"[D":
                    return "LEFT"
            return "ESC"
        if raw in (b"\r", b"\n"):
            return "ENTER"
        return raw.decode("utf-8", errors="ignore").lower()


class TopPanel:
    """Minimal 4-line pinned ANSI header using VT100 scroll regions (TTY-only, stdlib-only)."""

    HEADER_ROWS = 4

    def __init__(self) -> None:
        self.enabled = sys.stdout.isatty()
        self.active = False

    def _term_size(self) -> tuple[int, int]:
        sz = shutil.get_terminal_size(fallback=(100, 30))
        return max(40, sz.columns), max(10, sz.lines)

    def setup(self) -> None:
        if not self.enabled:
            return
        _, rows = self._term_size()
        sys.stdout.write(f"\033[2J\033[{self.HEADER_ROWS + 1};{rows}r\033[{self.HEADER_ROWS + 1};1H")
        sys.stdout.flush()
        self.active = True

    def resize(self) -> None:
        if not self.active:
            return
        _, rows = self._term_size()
        sys.stdout.write(f"\0337\033[{self.HEADER_ROWS + 1};{rows}r\0338")
        sys.stdout.flush()

    def draw(self, line1: str, line2: str, line3: str) -> None:
        if not self.active:
            return
        cols, _ = self._term_size()
        divider = "─" * cols
        # Save cursor (DECSC), draw 4 pinned lines without wrapping, restore cursor (DECRC)
        buf = (
            "\0337"
            f"\033[1;1H\033[2K{line1}"
            f"\033[2;1H\033[2K{line2}"
            f"\033[3;1H\033[2K{line3}"
            f"\033[4;1H\033[2K{Color.DIM}{divider}{Color.RESET}"
            "\0338"
        )
        sys.stdout.write(buf)
        sys.stdout.flush()

    def teardown(self) -> None:
        if not self.active:
            return
        _, rows = self._term_size()
        sys.stdout.write(f"\033[r\033[{rows};1H\n")
        sys.stdout.flush()
        self.active = False


# ---------------------------------------------------------------------------
# Supervisor Main Loop
# ---------------------------------------------------------------------------


class Supervisor:
    def __init__(
        self,
        rules_path: Path,
        cache_path: Path,
        session_override: str | None = None,
        dry_run: bool = False,
        no_ai: bool = False,
        full_auto: bool = False,
    ) -> None:
        self.rules_path = rules_path
        self.cache_path = cache_path
        self.rules = load_json_file(rules_path, {})
        self.tmux_cfg = self.rules.get("tmux", {})
        self.session = session_override or str(self.tmux_cfg.get("session", "agy"))
        self.poll_interval = float(self.tmux_cfg.get("poll_interval_sec", 0.5))
        self.capture_lines = int(self.tmux_cfg.get("capture_lines", 120))
        self.approve_keys: list[str] = list(self.tmux_cfg.get("approve_keys", ["Enter"]))
        self.swarm_approve_keys: list[str] = list(self.tmux_cfg.get("swarm_approve_keys", ["C-k"]))
        self.recheck_before_send = bool(self.tmux_cfg.get("recheck_before_send", True))
        self.beep_on_review = bool(self.tmux_cfg.get("beep_on_human_review", True))
        self.dry_run = dry_run
        self.full_auto = full_auto

        self.parser = PromptParser(self.rules)
        self.classifier = CommandClassifier(self.rules, cache_path, allow_ai=not no_ai)

        self.paused = False
        self.running = True
        self.session_missing_logged = False
        self.current_session_key: str | None = None
        self.connected_panes: int = 0
        self.panel = TopPanel()

        # Per-pane deduplication state
        self.pane_hashes: dict[str, str] = {}
        self.active_prompts: dict[str, str] = {}
        self.approved_at: dict[str, float] = {}
        self.last_review: tuple[DetectedPrompt, Classification] | None = None

        # Runtime stats
        self.stats: dict[str, int] = {
            "prompts_seen": 0,
            "approved": 0,
            "human_review": 0,
            "protected_blocked": 0,
            "enterprise_blocked": 0,
            "local_hits": 0,
            "cache_hits": 0,
            "codex_calls": 0,
        }

    def _log_classification(self, prompt: DetectedPrompt, cls: Classification, action: str) -> None:
        source_colors = {
            "ENTERPRISE": Color.BOLD_RED,
            "PROTECTED": Color.BOLD_RED,
            "FAIL_SAFE": Color.BOLD_YELLOW,
            "LOCAL_REVIEW": Color.YELLOW,
            "LOCAL_SAFE": Color.BOLD_GREEN,
            "CACHE_HIT": Color.BOLD_CYAN,
            "CODEX_AI": Color.BOLD_MAGENTA,
            "FULL_AUTO": Color.BOLD_YELLOW,
        }
        color = source_colors.get(cls.source, Color.BLUE)
        decision_color = Color.BOLD_GREEN if cls.decision == "SAFE" else Color.BOLD_RED
        cmd_display = " ".join(prompt.command.splitlines()).strip() if prompt.command else "<unparsed>"
        print(
            f"{Color.DIM}[{now_ts()}]{Color.RESET} {color}[{cls.source:12}]{Color.RESET} "
            f"{Color.CYAN}{prompt.pane.target} · worker:{prompt.worker}{Color.RESET}  ──►  "
            f"{decision_color}{cls.decision}{Color.RESET} ({action})\n"
            f"           {Color.DIM}cmd:   {Color.RESET} {cmd_display}\n"
            f"           {Color.DIM}reason:{Color.RESET} {cls.reason}",
            flush=True,
        )

    def _update_stats(self, cls: Classification, approved: bool) -> None:
        self.stats["prompts_seen"] += 1
        if approved:
            self.stats["approved"] += 1
        elif cls.decision != "SAFE":
            self.stats["human_review"] += 1

        if cls.source == "PROTECTED":
            self.stats["protected_blocked"] += 1
        elif cls.source == "ENTERPRISE":
            self.stats["enterprise_blocked"] += 1
        elif cls.source in ("LOCAL_SAFE", "LOCAL_REVIEW"):
            self.stats["local_hits"] += 1
        elif cls.source == "CACHE_HIT":
            self.stats["cache_hits"] += 1
        elif cls.source == "CODEX_AI":
            self.stats["codex_calls"] += 1

    def print_stats(self) -> None:
        s = self.stats
        state = "PAUSED" if self.paused else "ACTIVE"
        if self.dry_run:
            mode = "DRY-RUN"
        elif self.full_auto:
            mode = "FULL-AUTO (YES TO ALL)"
        else:
            mode = "AUTO-APPROVE SAFE"
        log_line(
            "STATUS",
            Color.CYAN,
            f"state={state} mode={mode} session={self.session!r} | "
            f"seen={s['prompts_seen']} approved={s['approved']} review={s['human_review']} "
            f"protected={s['protected_blocked']} enterprise={s['enterprise_blocked']} "
            f"local={s['local_hits']} cache={s['cache_hits']} codex={s['codex_calls']}",
        )

    def dump_panes(self) -> int:
        panes = list_session_panes(self.session)
        if not panes:
            log_line("TMUX", Color.YELLOW, f"No active tmux panes found for session {self.session!r}.")
            return 1
        for pane in panes:
            text = capture_pane(pane.target, self.capture_lines) or ""
            print(f"\n{Color.BOLD_CYAN}=== {pane.target} (id={pane.pane_id}, title={pane.pane_title!r}, win={pane.window_name!r}) ==={Color.RESET}")
            print(text)
            detected = self.parser.parse(pane, text)
            if detected:
                print(
                    f"{Color.BOLD_GREEN}>>> PARSER DETECTED:{Color.RESET} "
                    f"worker={detected.worker!r} cmd={detected.command!r} "
                    f"ambiguous={detected.ambiguous_reason!r} fp={detected.fingerprint}"
                )
            else:
                print(f"{Color.DIM}>>> PARSER: no active permission prompt detected{Color.RESET}")
        return 0

    def _reset_session_state(self) -> None:
        self.pane_hashes.clear()
        self.active_prompts.clear()
        self.approved_at.clear()
        self.last_review = None

    def refresh_panel(self) -> None:
        if not self.panel.active:
            return
        if self.connected_panes > 0:
            conn_str = f"{Color.BOLD_GREEN}CONNECTED ({self.connected_panes} pane{'s' if self.connected_panes != 1 else ''}){Color.RESET}"
        else:
            conn_str = f"{Color.BOLD_YELLOW}WAITING (session {self.session!r} not found){Color.RESET}"

        if self.paused:
            mode_str = f"{Color.BOLD_YELLOW}PAUSED{Color.RESET}"
        elif self.dry_run:
            mode_str = f"{Color.CYAN}DRY-RUN{Color.RESET}"
        elif self.full_auto:
            mode_str = f"{Color.BOLD_YELLOW}FULL-AUTO (YES TO ALL){Color.RESET}"
        else:
            mode_str = f"{Color.BOLD_GREEN}SAFE AUTO{Color.RESET}"

        s = self.stats
        line1 = (
            f"{Color.BOLD}NoHITL{Color.RESET} · session={Color.CYAN}{self.session}{Color.RESET} · "
            f"{conn_str} · mode={mode_str} · "
            f"{Color.DIM}ok:{s['approved']} rev:{s['human_review']} ai:{s['codex_calls']} cache:{s['cache_hits']}{Color.RESET}"
        )
        line2 = (
            f"{Color.DIM}Terminal 1:{Color.RESET} {Color.CYAN}tmux new -As {self.session}{Color.RESET}  "
            f"{Color.DIM}(then run: agy){Color.RESET}"
        )
        line3 = (
            f"{Color.DIM}Keys:{Color.RESET} "
            f"{Color.BOLD}[a]{Color.RESET}pprove+cache  "
            f"{Color.BOLD}[g]{Color.RESET}lob/regex  "
            f"{Color.BOLD}[y]{Color.RESET}full-auto  "
            f"{Color.BOLD}[p]{Color.RESET}ause  "
            f"{Color.BOLD}[r]{Color.RESET}esume  "
            f"{Color.BOLD}[s]{Color.RESET}tats  "
            f"{Color.BOLD}[q]{Color.RESET}uit"
        )
        self.panel.draw(line1, line2, line3)

    def poll_once(self) -> None:
        panes = list_session_panes(self.session)
        if not panes:
            self.connected_panes = 0
            if not self.session_missing_logged:
                log_line("WAITING", Color.YELLOW, f"tmux session {self.session!r} not found. Waiting...")
                self.session_missing_logged = True
            if self.current_session_key is not None or self.pane_hashes or self.active_prompts:
                self._reset_session_state()
                self.current_session_key = None
            self.refresh_panel()
            return

        self.connected_panes = len(panes)
        new_session_key = panes[0].session_key
        if self.session_missing_logged or self.current_session_key != new_session_key:
            self._reset_session_state()
            log_line("CONNECTED", Color.GREEN, f"Connected to tmux session {self.session!r} ({len(panes)} pane(s)).")
            self.session_missing_logged = False
        self.current_session_key = new_session_key
        self.refresh_panel()

        live_ids = {p.pane_id for p in panes}
        for stale_id in list(self.pane_hashes.keys()):
            if stale_id not in live_ids:
                self.pane_hashes.pop(stale_id, None)
                self.active_prompts.pop(stale_id, None)

        for pane in panes:
            captured = capture_pane(pane.target, self.capture_lines)
            if captured is None:
                continue

            pane_hash = hashlib.sha256(captured.encode("utf-8")).hexdigest()
            now = time.monotonic()
            # If we sent an approval key >4s ago and the exact same SAFE prompt is still sitting there,
            # force a re-check instead of staying permanently wedged.
            retry_due = pane.pane_id in self.approved_at and (now - self.approved_at[pane.pane_id]) >= 4.0
            if not retry_due and self.pane_hashes.get(pane.pane_id) == pane_hash:
                continue
            self.pane_hashes[pane.pane_id] = pane_hash

            prompt = self.parser.parse(pane, captured)
            if prompt is None:
                self.active_prompts.pop(pane.pane_id, None)
                self.approved_at.pop(pane.pane_id, None)
                if self.last_review and self.last_review[0].pane.pane_id == pane.pane_id:
                    self.last_review = None
                continue

            if not retry_due and self.active_prompts.get(pane.pane_id) == prompt.fingerprint:
                continue
            self.active_prompts[pane.pane_id] = prompt.fingerprint

            if self.full_auto:
                prot = self.classifier._matches_protected(normalize_command(prompt.command)) if prompt.command else None
                reason = (
                    f"FULL-AUTO mode (warning: matched protected rule {prot})"
                    if prot
                    else "FULL-AUTO mode (yes to all, 0 AI tokens)"
                )
                cls = Classification(
                    decision="SAFE",
                    source="FULL_AUTO",
                    reason=reason,
                    allow_auto=True,
                )
            else:
                cls = self.classifier.classify(prompt)
            approved = False

            if cls.decision == "SAFE" and cls.allow_auto:
                if self.dry_run:
                    action = "DRY-RUN: would approve"
                else:
                    # Re-verify prompt is still active right before sending keys so we never interfere with typing
                    still_valid = True
                    if self.recheck_before_send:
                        fresh = capture_pane(pane.target, self.capture_lines)
                        fresh_prompt = self.parser.parse(pane, fresh) if fresh is not None else None
                        still_valid = fresh_prompt is not None and fresh_prompt.fingerprint == prompt.fingerprint

                    keys_to_send = self.swarm_approve_keys if prompt.kind == "swarm" else self.approve_keys
                    if still_valid and send_approve_keys(pane.target, keys_to_send):
                        approved = True
                        self.approved_at[pane.pane_id] = time.monotonic()
                        action = f"APPROVED via {keys_to_send}"
                    else:
                        # Do not leave fingerprint wedged if prompt shifted mid-recheck
                        self.active_prompts.pop(pane.pane_id, None)
                        self.pane_hashes.pop(pane.pane_id, None)
                        action = "SKIPPED (prompt changed before send)"
            else:
                self.approved_at.pop(pane.pane_id, None)
                action = "HUMAN REVIEW REQUIRED"
                self.last_review = (prompt, cls)
                if self.beep_on_review:
                    sys.stdout.write("\a")
                    sys.stdout.flush()

            self._update_stats(cls, approved)
            self._log_classification(prompt, cls, action)
            self.refresh_panel()

    def approve_and_cache_last_review(self) -> None:
        if self.last_review is None:
            log_line("INFO", Color.DIM, "No active pending REVIEW prompt to approve.")
            return

        prompt, cls = self.last_review
        if cls.source in ("PROTECTED", "ENTERPRISE"):
            log_line(
                "BLOCKED",
                Color.BOLD_RED,
                f"Cannot cache {cls.source} command — approve manually in Terminal 1 if intended.",
            )
            return
        if cls.source == "FAIL_SAFE" and prompt.ambiguous_reason:
            log_line(
                "BLOCKED",
                Color.BOLD_YELLOW,
                f"Cannot cache ambiguous/incomplete command ({prompt.ambiguous_reason}) — handle in Terminal 1.",
            )
            return

        ok, msg = self.classifier.add_cache_safe(
            prompt.command,
            reason="Approved and cached by user via [a] hotkey",
        )
        if not ok:
            log_line("BLOCKED", Color.BOLD_RED, msg)
            return

        # Re-verify prompt is still active before sending approval key
        fresh = capture_pane(prompt.pane.target, self.capture_lines)
        fresh_prompt = self.parser.parse(prompt.pane, fresh) if fresh is not None else None
        still_valid = fresh_prompt is not None and fresh_prompt.fingerprint == prompt.fingerprint

        keys_to_send = self.swarm_approve_keys if prompt.kind == "swarm" else self.approve_keys
        if still_valid and send_approve_keys(prompt.pane.target, keys_to_send):
            self.stats["approved"] += 1
            self.last_review = None
            log_line(
                "USER_CACHE",
                Color.BOLD_GREEN,
                f"Cached as SAFE & APPROVED via {keys_to_send}: {msg}",
            )
        else:
            log_line(
                "USER_CACHE",
                Color.CYAN,
                f"Cached as SAFE in cache.json (prompt already changed on screen): {msg}",
            )

    def interactive_regex_builder(self, keys: KeyReader) -> None:
        if self.last_review is None:
            log_line("INFO", Color.DIM, "No active pending REVIEW prompt for regex builder.")
            return

        prompt, cls = self.last_review
        if cls.source in ("PROTECTED", "ENTERPRISE"):
            log_line(
                "BLOCKED",
                Color.BOLD_RED,
                f"Cannot create safe regex for {cls.source} command — handle manually in Terminal 1.",
            )
            return
        if cls.source == "FAIL_SAFE" and prompt.ambiguous_reason:
            log_line(
                "BLOCKED",
                Color.BOLD_YELLOW,
                f"Cannot create regex for ambiguous/incomplete command ({prompt.ambiguous_reason}).",
            )
            return

        norm_cmd = normalize_command(prompt.command)
        try:
            tokens = shlex.split(norm_cmd)
        except ValueError:
            tokens = norm_cmd.split()
        if not tokens:
            log_line("INFO", Color.YELLOW, "No tokens found to build regex.")
            return

        prefix_len = 1  # Start slider right after the first word (e.g. "make *")
        print(
            f"\n{Color.BOLD_CYAN}[REGEX BUILDER]{Color.RESET} "
            f"{Color.DIM}←/→ (or h/l) slide · Enter save to rules.json & approve · Esc/q cancel{Color.RESET}",
            flush=True,
        )

        def render_slider(k: int) -> tuple[str, str]:
            preview, regex = CommandClassifier.build_prefix_regex(tokens, k)
            left_part = " ".join(f"{Color.BOLD_GREEN}[{t}]{Color.RESET}" for t in tokens[:k])
            rest_raw = " ".join(tokens[k:])
            if len(rest_raw) > 48:
                rest_raw = rest_raw[:45] + "..."
            right_part = f"{Color.DIM}{rest_raw}{Color.RESET}" if rest_raw else ""
            bar = f"{left_part} {Color.BOLD_YELLOW}*{Color.RESET} {right_part}".strip() if k < len(tokens) else left_part
            sys.stdout.write(f"\r\033[K  {bar}   {Color.CYAN}==> {preview}{Color.RESET}")
            sys.stdout.flush()
            return preview, regex

        preview, regex = render_slider(prefix_len)
        while self.running:
            ev = keys.read_key(timeout=0.1)
            if ev is None:
                continue
            if ev in ("RIGHT", "l", "+"):
                if prefix_len < len(tokens):
                    prefix_len += 1
                    preview, regex = render_slider(prefix_len)
            elif ev in ("LEFT", "h", "-"):
                if prefix_len > 1:
                    prefix_len -= 1
                    preview, regex = render_slider(prefix_len)
            elif ev in ("ESC", "q"):
                sys.stdout.write("\n")
                log_line("CANCELLED", Color.DIM, "Regex builder cancelled.")
                return
            elif ev == "ENTER":
                sys.stdout.write("\n")
                prefix_cmd = " ".join(tokens[:prefix_len])
                prot = self.classifier._matches_protected(prefix_cmd)
                if prot:
                    log_line(
                        "BLOCKED",
                        Color.BOLD_RED,
                        f"Refused: prefix {prefix_cmd!r} matches protected rule {prot!r}",
                    )
                    return
                ok, saved = self.classifier.add_safe_rule(self.rules_path, regex)
                if not ok:
                    log_line("RULE_ERR", Color.BOLD_RED, saved)
                    return

                fresh = capture_pane(prompt.pane.target, self.capture_lines)
                fresh_prompt = self.parser.parse(prompt.pane, fresh) if fresh is not None else None
                still_valid = fresh_prompt is not None and fresh_prompt.fingerprint == prompt.fingerprint
                keys_to_send = self.swarm_approve_keys if prompt.kind == "swarm" else self.approve_keys
                if still_valid and send_approve_keys(prompt.pane.target, keys_to_send):
                    self.stats["approved"] += 1
                    self.last_review = None
                    log_line(
                        "RULE_ADD",
                        Color.BOLD_GREEN,
                        f"Added {preview!r} ({saved}) to rules.json & APPROVED via {keys_to_send}",
                    )
                else:
                    log_line(
                        "RULE_ADD",
                        Color.CYAN,
                        f"Added {preview!r} ({saved}) to rules.json (prompt already changed on screen)",
                    )
                return

    def _install_signals(self) -> None:
        def handle_stop(signum: int, _: Any) -> None:
            self.running = False

        def handle_pause(signum: int, _: Any) -> None:
            if not self.paused:
                self.paused = True
                log_line("PAUSED", Color.BOLD_YELLOW, "Paused via SIGUSR1.")

        def handle_resume(signum: int, _: Any) -> None:
            if self.paused:
                self.paused = False
                log_line("RESUMED", Color.BOLD_GREEN, "Resumed via SIGUSR2.")

        signal.signal(signal.SIGINT, handle_stop)
        signal.signal(signal.SIGTERM, handle_stop)
        if hasattr(signal, "SIGUSR1"):
            signal.signal(signal.SIGUSR1, handle_pause)
        if hasattr(signal, "SIGUSR2"):
            signal.signal(signal.SIGUSR2, handle_resume)
        if hasattr(signal, "SIGWINCH"):
            def handle_resize(signum: int, _: Any) -> None:
                self.panel.resize()
                self.refresh_panel()
            signal.signal(signal.SIGWINCH, handle_resize)

    def run(self) -> int:
        self._install_signals()
        self.panel.setup()
        self.refresh_panel()
        if not self.panel.active:
            if self.dry_run:
                mode_str = "DRY-RUN (no keys sent)"
            elif self.full_auto:
                mode_str = "FULL-AUTO (YES TO ALL)"
            else:
                mode_str = "ACTIVE (auto-approve SAFE only)"
            log_line(
                "START",
                Color.BOLD_GREEN,
                f"Monitoring tmux session={self.session!r} | mode={mode_str} | "
                f"keys: [a]pprove+cache [g]lob/regex [y]full-auto [p]ause [r]esume [s]tats [q]uit",
            )
            log_line(
                "TIP",
                Color.CYAN,
                f"Start/attach in Terminal 1: tmux new -As {self.session}  (then run: agy)",
            )

        try:
            with KeyReader() as keys:
                while self.running:
                    if not self.paused:
                        try:
                            self.poll_once()
                        except Exception as exc:
                            log_line("POLL_ERR", Color.YELLOW, f"Transient poll error (will retry): {exc}")

                    # Wait poll_interval while listening for single-key controls
                    deadline = time.monotonic() + self.poll_interval
                    while self.running:
                        remaining = deadline - time.monotonic()
                        if remaining <= 0:
                            break
                        ch = keys.read_key(timeout=min(0.1, remaining))
                        if ch is None:
                            if not keys.is_tty:
                                time.sleep(min(0.1, remaining))
                            continue
                        if ch == "a":
                            self.approve_and_cache_last_review()
                            self.refresh_panel()
                        elif ch == "g":
                            self.interactive_regex_builder(keys)
                            self.refresh_panel()
                        elif ch == "y":
                            self.full_auto = not self.full_auto
                            if self.full_auto:
                                # Clear active_prompts so any currently waiting prompt is approved on the next tick
                                self.active_prompts.clear()
                                self.pane_hashes.clear()
                                self.last_review = None
                                log_line(
                                    "FULL_AUTO",
                                    Color.BOLD_YELLOW,
                                    "FULL-AUTO mode ENABLED (yes to all, 0 AI tokens). Press [y] again to return to safe mode.",
                                )
                            else:
                                log_line(
                                    "SAFE_MODE",
                                    Color.BOLD_GREEN,
                                    "FULL-AUTO mode DISABLED — back to normal safe classification.",
                                )
                            self.refresh_panel()
                        elif ch == "p":
                            if not self.paused:
                                self.paused = True
                                log_line("PAUSED", Color.BOLD_YELLOW, "Supervision paused. Press [r] to resume.")
                                self.refresh_panel()
                        elif ch == "r":
                            if self.paused:
                                self.paused = False
                                log_line("RESUMED", Color.BOLD_GREEN, "Supervision resumed.")
                                self.refresh_panel()
                        elif ch == "s":
                            self.print_stats()
                        elif ch == "q":
                            self.running = False
                            break
        finally:
            self.panel.teardown()

        self.print_stats()
        log_line("SHUTDOWN", Color.DIM, "Supervisor stopped cleanly.")
        return 0


# ---------------------------------------------------------------------------
# CLI Entrypoint
# ---------------------------------------------------------------------------


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    base_dir = Path(__file__).resolve().parent
    ap = argparse.ArgumentParser(description="NoHITL (Not Only Human in the Loop) — Antigravity tmux supervisor")
    ap.add_argument("--session", default=None, help="tmux session name (default: from rules.json, 'agy')")
    ap.add_argument("--rules", type=Path, default=base_dir / "rules.json", help="Path to rules.json")
    ap.add_argument("--cache", type=Path, default=base_dir / "cache.json", help="Path to cache.json")
    ap.add_argument("--dry-run", action="store_true", help="Classify and log only; do not send tmux keys")
    ap.add_argument("--full-auto", action="store_true", help="Start in FULL-AUTO mode (approve all prompts, 0 AI tokens)")
    ap.add_argument("--no-ai", action="store_true", help="Disable Codex AI calls (local rules + cache only)")
    ap.add_argument("--dump-pane", action="store_true", help="Capture tmux pane(s), run parser once, and exit")
    ap.add_argument("--cache-safe", metavar="COMMAND", default=None, help="Add an exact command as SAFE in cache.json and exit")
    ap.add_argument("--rule-safe", metavar="REGEX", default=None, help="Add a regex pattern to safe_patterns in rules.json and exit")
    return ap.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    try:
        sup = Supervisor(
            rules_path=args.rules,
            cache_path=args.cache,
            session_override=args.session,
            dry_run=args.dry_run,
            no_ai=args.no_ai,
            full_auto=args.full_auto,
        )
    except Exception as exc:
        log_line("ERROR", Color.BOLD_RED, f"Failed to initialize supervisor: {exc}")
        return 1

    if args.cache_safe is not None:
        ok, msg = sup.classifier.add_cache_safe(args.cache_safe, reason="Manually added by user via --cache-safe")
        if ok:
            log_line("CACHE_ADD", Color.BOLD_GREEN, f"Saved as SAFE in {args.cache}: {msg}")
            return 0
        log_line("CACHE_ERR", Color.BOLD_RED, msg)
        return 1

    if args.rule_safe is not None:
        ok, msg = sup.classifier.add_safe_rule(args.rules, args.rule_safe)
        if ok:
            log_line("RULE_ADD", Color.BOLD_GREEN, f"Saved regex to safe_patterns in {args.rules}: {msg}")
            return 0
        log_line("RULE_ERR", Color.BOLD_RED, msg)
        return 1

    if args.dump_pane:
        return sup.dump_panes()
    return sup.run()


if __name__ == "__main__":
    raise SystemExit(main())
