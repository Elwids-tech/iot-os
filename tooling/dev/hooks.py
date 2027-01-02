#!/usr/bin/env python3
"""The repository's Claude Code hooks, wired in .claude/settings.json.

    session-start   say when the checkout is behind main, or the stack is being rebuilt
    guard-stack     refuse a command that changes containers while another session rebuilds
    format-go       format a Go file after an edit, with the gofmt its module pins

Each reads the hook's JSON from stdin. They use its `cwd`, not CLAUDE_PROJECT_DIR, which
stays at the main checkout when a session works in a worktree. A hook that fails must not
stop the session's work, so anything unexpected ends quietly.
"""
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
from stack_lock import NAME, alive, describe, main_checkout, read_owner  # noqa: E402

# A feature branch is always a little behind; this much is worth a word.
FAR_BEHIND = 30

CHANGES_STACK = re.compile(
    r"\bdocker(?:-|\s+)compose\b[^\n;|&]*\s(?:up|down|build|start|stop|restart|rm|kill|create)\b"
    r"|\btaskw?\s+(?:devices|stack|deps):(?:up|down)\b"
    r"|\bdocker\s+(?:volume\s+(?:rm|prune)|system\s+prune)\b"
    rf"|\b(?:rm|rmdir|mv)\b[^\n;|&]*{re.escape(NAME)}"
)


def git(directory: str, *arguments: str, timeout: int = 10) -> str | None:
    try:
        done = subprocess.run(["git", "-C", directory, *arguments], capture_output=True, text=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        return None
    return done.stdout.strip() if done.returncode == 0 else None


def held_by_other(directory: str, session: str) -> str | None:
    """Who else holds the stack's lock, or None."""
    root = main_checkout(directory)
    owner = read_owner(root / ".local" / NAME) if root else None
    if owner is None or owner.get("session") == session or not alive(owner.get("pid")):
        return None
    return describe(owner)


def behind_message(branch: str, behind: int, dirty: bool) -> str | None:
    if branch == "main" and behind:
        update = "git merge --ff-only origin/main"
        return (
            f"This checkout's main is {behind} commits behind origin/main, so its code, AGENTS.md and skills are out of date. "
            f"Before other work, run `{update}`"
            + (
                ". It has uncommitted changes: git refuses if they touch the same files, and then save them on a branch first, never discard them."
                if dirty
                else " and read AGENTS.md again."
            )
        )
    if behind >= FAR_BEHIND:
        return f"Branch {branch or '(detached)'} is {behind} commits behind origin/main. Merge main into it before building on it."
    return None


def session_start(event: dict) -> dict | None:
    directory = event.get("cwd") or os.getcwd()
    git(directory, "fetch", "-q", "origin", "main", timeout=8)  # offline: compare with what is here
    count = git(directory, "rev-list", "--count", "HEAD..origin/main")
    branch = git(directory, "branch", "--show-current") or ""
    messages = []
    if count and count.isdigit():
        behind = behind_message(branch, int(count), bool(git(directory, "status", "--porcelain")))
        if behind:
            messages.append(behind)
    holder = held_by_other(directory, event.get("session_id", ""))
    if holder:
        messages.append(f"The local stack is being rebuilt by {holder}. Leave its containers alone until that is done.")
    if not messages:
        return None
    text = "\n".join(messages)
    return {"systemMessage": text, "hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": text}}


def guard_stack(event: dict) -> dict | None:
    command = event.get("tool_input", {}).get("command", "")
    if not CHANGES_STACK.search(command):
        return None
    holder = held_by_other(event.get("cwd") or os.getcwd(), event.get("session_id", ""))
    if not holder:
        return None
    reason = (
        f"The local stack is being rebuilt by {holder}. Two rebuilds at once have lost every volume before. "
        "Do other work and try again later. If that session is gone, ask the user before removing the lock."
    )
    return {"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}}


def format_go(event: dict) -> dict | None:
    path = Path(event.get("tool_input", {}).get("file_path", ""))
    if path.suffix != ".go" or not path.is_file():
        return None
    module = next((folder for folder in path.parents if (folder / "go.mod").is_file()), None)
    if module is None:
        return None
    # The gofmt on PATH can be older than the module's toolchain and format differently.
    goroot = subprocess.run(["go", "env", "GOROOT"], capture_output=True, text=True, cwd=module, env={**os.environ, "GOWORK": "off"}, timeout=20)
    gofmt = Path(goroot.stdout.strip()) / "bin" / "gofmt"
    if goroot.returncode != 0 or not gofmt.is_file():
        return None
    done = subprocess.run([str(gofmt), "-w", str(path)], capture_output=True, text=True, timeout=20)
    if done.returncode == 0:
        return None
    return {"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": f"gofmt could not format it:\n{done.stderr.strip()[:1500]}"}}


HOOKS = {"session-start": session_start, "guard-stack": guard_stack, "format-go": format_go}


def main(argv: list[str]) -> int:
    try:
        answer = HOOKS[argv[0]](json.load(sys.stdin))
    except Exception as error:  # noqa: BLE001 - see the module's text
        print(f"hook {' '.join(argv)}: {error}", file=sys.stderr)
        return 0
    if answer:
        print(json.dumps(answer))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
