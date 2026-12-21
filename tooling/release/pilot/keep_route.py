#!/usr/bin/env python3
"""Keep a hand-added Caddy route alive while a ship runs.

`manage.py` renders `webhooks.Caddyfile` again on every deploy, which drops a route the
deployment added by hand (for example a public path for a demo simulator). A source
that polls that path then gets a 404, and a 404 stops its polling until a signed-in
person resumes it. This watches the file during the ship and puts the backup back as
soon as the marker text is missing, then reloads Caddy.

    python3 keep_route.py --file webhooks.Caddyfile --backup webhooks.Caddyfile.before-ship-<time> \\
        --marker <text in the route> --until ship.log

It runs until `--until` holds a line `EXIT=<code>` (what the ship wrote), reloads once
more, and exits.
"""
from __future__ import annotations

import argparse
from pathlib import Path
import subprocess
import sys
import time


def restore_if_missing(file: Path, backup: Path, marker: str) -> bool:
    """Put the backup back when the file lost the marker; True when it did."""
    if file.exists() and marker in file.read_text():
        return False
    file.write_text(backup.read_text())
    return True


def finished(until: Path) -> bool:
    return until.exists() and any(line.startswith("EXIT=") for line in until.read_text().splitlines())


def reload_caddy() -> bool:
    """Reload the running Caddy from its own configuration; False when it is not running."""
    names = subprocess.run(["docker", "ps", "--format", "{{.Names}}"], capture_output=True, text=True).stdout.split()
    caddy = next((name for name in names if "caddy" in name), None)
    if not caddy:
        return False
    done = subprocess.run(["docker", "exec", caddy, "caddy", "reload", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], capture_output=True)
    return done.returncode == 0


def watch(file: Path, backup: Path, marker: str, until: Path, reload=reload_caddy, sleep=time.sleep, limit: float = 3600) -> list[str]:
    """Restore the route until the ship is over; the lines it printed."""
    out: list[str] = []
    stamp = lambda: time.strftime("%T", time.gmtime())
    deadline = time.monotonic() + limit
    while not finished(until) and time.monotonic() < deadline:
        if restore_if_missing(file, backup, marker):
            out.append(f"{stamp()} route put back (reload={'ok' if reload() else 'failed'})")
        sleep(1)
    sleep(5)
    if restore_if_missing(file, backup, marker):
        out.append(f"{stamp()} route put back at the end")
    out.append(f"{stamp()} final reload={'ok' if reload() else 'failed'}")
    return out


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--file", required=True, type=Path)
    parser.add_argument("--backup", required=True, type=Path)
    parser.add_argument("--marker", required=True)
    parser.add_argument("--until", required=True, type=Path)
    args = parser.parse_args(argv)
    if args.marker not in args.backup.read_text():
        print(f"{args.backup} does not contain {args.marker!r}; nothing to keep", file=sys.stderr)
        return 2
    for line in watch(args.file, args.backup, args.marker, args.until):
        print(line, flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
