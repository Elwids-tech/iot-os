"""The lock on the shared local stack: one session rebuilds containers at a time.

Every worktree and session on a machine shares one Compose project. Two `up`s within a
minute once wedged Docker and lost every volume. The lock is a directory, because `mkdir`
either makes it or fails: `.local/stack-rebuild.lock` in the main checkout, with a file
`owner` of `key: value` lines saying who holds it.
"""
from __future__ import annotations

import os
from pathlib import Path
import shutil
import subprocess
import time
import uuid

NAME = "stack-rebuild.lock"


class Held(Exception):
    """Somebody else holds the lock."""


def main_checkout(directory: str | Path) -> Path | None:
    """The main checkout `directory` belongs to, also when it is inside a worktree."""
    done = subprocess.run(
        ["git", "-C", str(directory), "rev-parse", "--path-format=absolute", "--git-common-dir"],
        capture_output=True,
        text=True,
    )
    return Path(done.stdout.strip()).parent if done.returncode == 0 else None


def read_owner(lock: Path) -> dict[str, str] | None:
    """Who holds the lock, or None when nobody does. A lock without readable lines is held
    by somebody unknown: `{}`."""
    if not lock.is_dir():
        return None
    try:
        text = (lock / "owner").read_text(encoding="utf-8")
    except OSError:
        return {}
    owner = {}
    for line in text.splitlines():
        key, separator, value = line.partition(":")
        if separator:
            owner[key.strip().lower()] = value.strip()
    return owner


def alive(pid: str | None) -> bool:
    """Whether the process still runs. Unknown counts as running: a lock is only taken
    over when its holder is surely gone."""
    if not pid or not pid.isdigit() or int(pid) <= 0:
        return True
    try:
        os.kill(int(pid), 0)
    except ProcessLookupError:
        return False
    except OSError:
        return True
    return True


def describe(owner: dict[str, str]) -> str:
    if not owner:
        return "somebody who left no readable owner file"
    return ", ".join(f"{key} {value}" for key, value in owner.items() if key != "token")


class Lock:
    def __init__(self, root: Path, services: list[str], tree: Path, session: str):
        self.path = root / ".local" / NAME
        self.token = uuid.uuid4().hex
        self.lines = {
            "session": session or "a terminal",
            "pid": str(os.getpid()),
            "time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "services": " ".join(services),
            "tree": str(tree),
            "token": self.token,
        }

    def __enter__(self) -> "Lock":
        self.path.parent.mkdir(exist_ok=True)
        try:
            self.path.mkdir()
        except FileExistsError:
            owner = read_owner(self.path)
            if owner is None or alive(owner.get("pid")):
                raise Held(describe(owner or {})) from None
            # Its process is gone. Renaming is atomic, so of two sessions that both see
            # this only one gets past it.
            stale = self.path.with_name(f"{NAME}.stale-{self.token}")
            try:
                self.path.rename(stale)
                self.path.mkdir()
            except OSError:
                raise Held("another session that took it just now") from None
            shutil.rmtree(stale, ignore_errors=True)
        (self.path / "owner").write_text("".join(f"{key}: {value}\n" for key, value in self.lines.items()), encoding="utf-8")
        return self

    def __exit__(self, *_: object) -> None:
        owner = read_owner(self.path)
        if owner and owner.get("token") == self.token:
            shutil.rmtree(self.path, ignore_errors=True)
