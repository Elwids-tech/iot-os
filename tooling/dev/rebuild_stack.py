#!/usr/bin/env python3
"""Rebuild services of the running local stack from this checkout, in one safe command.

    python3 tooling/dev/rebuild_stack.py portal admin      # build, recreate, check
    python3 tooling/dev/rebuild_stack.py --plan api        # say what it would do

`api` stands for every service that runs the API's image. The command:

- takes the stack's lock, so two sessions never rebuild at once (stack_lock.py);
- starts the services with the overlays and env files the stack runs with, read from its
  containers, and the compose files of this checkout;
- stops when a service's settings would change, naming them: a setting that was only in
  somebody's shell is otherwise lost. Put such settings in `.local/stack.env` of the main
  checkout (never committed), which is read after the other env files;
- stops when the running build holds work this checkout does not have, uncommitted work
  included: it keeps a snapshot of every checkout it builds and compares contents, so a
  merged branch and a checkout that joins several branches pass. It also stops when the
  database has run a migration this checkout does not know;
- runs pending migrations with an API rebuild;
- keeps the images it replaces as `<image>:previous` and prints the way back;
- waits until the new containers run, and writes down what they were built from in
  `.local/stack-builds.jsonl` of the main checkout.

It never stops, removes or resets anything else.
"""
from __future__ import annotations

import argparse
from contextlib import nullcontext
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
from stack_lock import Held, Lock, main_checkout  # noqa: E402

PROJECT = "iot-os-dev"
LABEL = "com.docker.compose."
MIGRATIONS = "apps/api-go/database/platform"
MIGRATION = re.compile(r"^\d{4}_\d\d_\d\d_\d{6}_\w+$")
# Images a service starts containers from without being a service that stays up.
ALSO_BUILD = {"adapter-manager": ["adapter-runtime-image"]}
# No image is built from these, so a difference in them is no lost work.
NOT_BUILT = re.compile(r"^(docs/|specs/|plan/|tooling/|\.agents/|\.claude/|\.github/|\.specify/|[^/]+\.md$)")
LOCK_FILES = {"pnpm-lock.yaml", "package-lock.json", "go.sum", "go.work.sum"}
LOW_DISK = 8 * 10**9
READY_LIMIT = 150


class Stop(Exception):
    """Something the person has to decide or fix. Nothing was changed."""


def run(argv: list[str], cwd: Path | None = None, check: bool = True, env: dict[str, str] | None = None) -> str:
    done = subprocess.run(argv, capture_output=True, text=True, cwd=cwd, env=env)
    if check and done.returncode != 0:
        raise Stop(f"{' '.join(argv[:3])} failed ({done.returncode}): {(done.stderr or done.stdout).strip()[-600:]}")
    return done.stdout


def containers(project: str) -> dict[str, dict]:
    """The project's long-running containers by service, as `docker inspect` gives them."""
    ids = run(["docker", "ps", "-q", "--filter", f"label={LABEL}project={project}"]).split()
    found = json.loads(run(["docker", "inspect", *ids])) if ids else []
    return {item["Config"]["Labels"][LABEL + "service"]: item for item in found}


def stack_files(reference: dict, tree: Path, root: Path) -> tuple[list[Path], list[Path]]:
    """The compose files of this checkout and the env files the running container names."""
    labels = reference["Config"]["Labels"]
    compose = [tree / "deploy" / "compose" / Path(name).name for name in labels[LABEL + "project.config_files"].split(",")]
    env = [Path(name) for name in labels.get(LABEL + "project.environment_file", "").split(",") if name]
    own = root / ".local" / "stack.env"
    if own.is_file() and own not in env:
        env.append(own)
    missing = [str(path) for path in compose + env if not path.is_file()]
    if missing:
        raise Stop("the running stack was started with files that are not here: " + ", ".join(missing))
    return compose, env


def expand(asked: list[str], config: dict) -> list[str]:
    """`api` becomes every service that stays up on the API's image."""
    services = config["services"]
    unknown = [name for name in asked if name not in services]
    if unknown:
        raise Stop(f"no such service: {', '.join(unknown)}. There are: {', '.join(sorted(services))}")
    image = services.get("api", {}).get("image")
    wanted: list[str] = []
    for name in asked:
        same = [name]
        if image and services[name].get("image") == image:
            same += [other for other, service in services.items() if service.get("image") == image and service.get("restart") not in (None, "no")]
        wanted = list(dict.fromkeys(wanted + same))
    for name in wanted:
        if "build" not in services[name]:
            raise Stop(f"{name} is not built from this repository")
        if services[name].get("restart") in (None, "no"):
            raise Stop(f"{name} runs once and is not rebuilt by itself")
    return wanted


def image_of(name: str, config: dict, project: str) -> str:
    return config["services"][name].get("image") or f"{project}-{name}"


def builds(wanted: list[str], config: dict, project: str) -> list[str]:
    """One service per image to build: the workers share the API's."""
    chosen: dict[str, str] = {}
    for name in wanted + [extra for name in wanted for extra in ALSO_BUILD.get(name, []) if extra in config["services"]]:
        chosen.setdefault(image_of(name, config, project), name)
    return list(chosen.values())


def changed_settings(container: dict, image_env: list[str], service: dict) -> list[str]:
    """Names, never values, of the environment settings a recreated container would differ in."""
    def pairs(lines: list[str]) -> dict[str, str]:
        return dict(line.split("=", 1) for line in lines if "=" in line)

    now, built_in = pairs(container["Config"]["Env"] or []), pairs(image_env)
    new = {key: "" if value is None else str(value) for key, value in (service.get("environment") or {}).items()}
    changed = {key for key, value in new.items() if now.get(key) != value}
    return sorted(changed | {key for key, value in now.items() if key not in new and built_in.get(key) != value})


def unknown_migrations(applied: list[str], known: list[str]) -> list[str]:
    """Migrations the database has run and this checkout does not have. Older ones than the
    checkout's first are inside its baseline; one that was given a later number before it
    merged is known by the rest of its name."""
    known = [name for name in known if MIGRATION.match(name)]
    titles = {name[18:] for name in known}
    return sorted(name for name in applied if known and name >= min(known) and name not in known and name[18:] not in titles)


def pending_migrations(applied: list[str], known: list[str]) -> list[str]:
    return sorted(name for name in known if MIGRATION.match(name) and name not in applied)


def snapshot(tree: Path) -> str:
    """A commit of what the checkout holds now, uncommitted and new files included, without
    touching its branch, index or files."""
    if not run(["git", "status", "--porcelain"], cwd=tree).strip():
        return run(["git", "rev-parse", "HEAD"], cwd=tree).strip()
    with tempfile.TemporaryDirectory() as folder:
        index = Path(folder) / "index"
        shutil.copyfile(run(["git", "rev-parse", "--path-format=absolute", "--git-path", "index"], cwd=tree).strip(), index)
        who = {f"GIT_{role}_{key}": value for role in ("AUTHOR", "COMMITTER") for key, value in (("NAME", "rebuild_stack"), ("EMAIL", "rebuild-stack@example.com"))}
        env = {**os.environ, **who, "GIT_INDEX_FILE": str(index)}
        run(["git", "add", "-A"], cwd=tree, env=env)
        files = run(["git", "write-tree"], cwd=tree, env=env).strip()
        return run(["git", "commit-tree", files, "-p", "HEAD", "-m", "What the local stack was built from"], cwd=tree, env=env).strip()


def missing_work(tree: Path, now: str, built: str) -> list[str] | None:
    """Files in which the commit `built` holds work that `now` does not, or None when `built`
    is not in this repository. Merging it has to change nothing: that also holds after a
    squash merge, which leaves the commits themselves out of main, and for a checkout that
    joins several branches. Files no image is built from do not count, nor does a conflict in
    a lock file: every later update makes one, and the packages are named beside it."""
    if subprocess.run(["git", "cat-file", "-e", f"{built}^{{commit}}"], cwd=tree, capture_output=True).returncode != 0:
        return None
    merged = subprocess.run(["git", "merge-tree", "--write-tree", "--no-messages", "--name-only", now, built], cwd=tree, capture_output=True, text=True)
    if merged.returncode not in (0, 1):  # 1 is a conflict: the tree then has its markers
        return None
    result, *conflicts = merged.stdout.splitlines()
    regenerated = {name for name in conflicts if Path(name).name in LOCK_FILES}
    changed = run(["git", "diff", "--name-only", "--no-renames", now, result], cwd=tree).splitlines()
    return [name for name in changed if not NOT_BUILT.match(name) and name not in regenerated]


def lost_work(last: dict | None, tree: str, missing) -> str | None:
    """Why building from `tree` would take something out of the running service, or None.
    `missing` is missing_work for a commit."""
    if last is None or last.get("tree") == tree:
        return None
    what = f"{last.get('branch') or 'a tree'} at {last['commit'][:8]} ({last['time']})"
    if last.get("uncommitted"):
        what += f" with {last['uncommitted']}"
    files = missing(last.get("snapshot") or last["commit"])
    if files is None:
        return f"runs {what}, which this repository does not have"
    reasons = []
    if files:
        reasons.append("Not in this checkout: " + ", ".join(files[:5]) + (f" and {len(files) - 5} more files" if len(files) > 5 else ""))
    if last.get("uncommitted") and not last.get("snapshot"):
        reasons.append("No snapshot of it was kept to compare with")
    return f"runs {what}. {'. '.join(reasons)}" if reasons else None


def read_builds(log: Path) -> dict[str, dict]:
    """The last build of every service."""
    last: dict[str, dict] = {}
    if log.is_file():
        for line in log.read_text(encoding="utf-8").splitlines():
            if line.strip():
                record = json.loads(line)
                last.update({service: record for service in record["services"]})
    return last


class Rebuild:
    def __init__(self, tree: Path, root: Path, project: str, asked: list[str], note: str = ""):
        self.tree, self.root, self.project, self.note = tree, root, project, note
        self.log = root / ".local" / "stack-builds.jsonl"
        self.running = containers(project)
        if not self.running:
            raise Stop(f"the stack {project} is not running. Start it with ./taskw devices:up")
        reference = next((self.running[name] for name in [*asked, "api"] if name in self.running), None) or next(iter(self.running.values()))
        compose, env = stack_files(reference, tree, root)
        self.compose = ["docker", "compose", "-p", project]
        for path in env:
            self.compose += ["--env-file", str(path)]
        for path in compose:
            self.compose += ["-f", str(path)]
        self.config = json.loads(run([*self.compose, "config", "--format", "json"], cwd=tree))
        self.services = expand(asked, self.config)
        self.build = builds(self.services, self.config, project)
        self.commit = run(["git", "rev-parse", "HEAD"], cwd=tree).strip()
        self.branch = run(["git", "branch", "--show-current"], cwd=tree).strip()
        self.dirty = len(run(["git", "status", "--porcelain"], cwd=tree).splitlines())
        self.snapshot = snapshot(tree)
        self.pending: list[str] = []

    # --- what could go wrong ------------------------------------------------

    def settings(self) -> list[str]:
        found = []
        for name in self.services:
            container = self.running.get(name)
            if container is None:
                continue
            now = container["Config"]["Labels"][LABEL + "config-hash"]
            new = run([*self.compose, "config", "--hash", name], cwd=self.tree).split()[-1]
            if now != new:
                image = json.loads(run(["docker", "image", "inspect", container["Image"]], check=False) or "[]")
                names = changed_settings(container, (image[0]["Config"].get("Env") or []) if image else [], self.config["services"][name])
                found.append(f"{name}: {', '.join(names) or 'something other than its environment (ports, volumes, command...)'}")
        return found

    def losses(self) -> list[str]:
        last = read_builds(self.log)
        reasons: dict[str, list[str]] = {}
        for name in self.services:
            reason = lost_work(last.get(name), str(self.tree), lambda built: missing_work(self.tree, self.snapshot, built))
            if reason:
                reasons.setdefault(reason, []).append(name)
        return [f"{', '.join(names)} {reason}" for reason, names in reasons.items()]

    def migrations(self) -> list[str]:
        """Fills `pending` and returns the applied ones this checkout does not know."""
        if "api" not in self.services or "timescaledb" not in self.running:
            return []
        known = [path.stem for path in (self.tree / MIGRATIONS).glob("*.sql")]
        sql = "select migration from public.migrations"
        applied = run(["docker", "exec", self.running["timescaledb"]["Id"], "sh", "-c", f'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "{sql}"']).split()
        self.pending = pending_migrations(applied, known)
        return unknown_migrations(applied, known)

    # --- the work -----------------------------------------------------------

    def stream(self, *arguments: str) -> None:
        if subprocess.run([*self.compose, *arguments], cwd=self.tree).returncode != 0:
            raise Stop(f"docker compose {arguments[0]} failed; the output above says why")

    def keep_previous(self) -> list[str]:
        """Tag the images about to be replaced. Rebuilding the same checkout again keeps the
        tag: the way back is to what ran before this work, not to its last attempt."""
        last, kept = read_builds(self.log), []
        for name in self.build:
            container = self.running.get(name)
            if container is None:
                continue
            image = image_of(name, self.config, self.project)
            tag = f"{image.rsplit(':', 1)[0] if ':' in image.rsplit('/', 1)[-1] else image}:previous"
            if last.get(name, {}).get("tree") != str(self.tree) or not run(["docker", "image", "ls", "-q", tag]).strip():
                run(["docker", "tag", container["Image"], tag])
            kept.append(f"docker tag {tag} {image}")
        return kept

    def record(self) -> None:
        record = {
            "time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "services": self.services,
            "commit": self.commit,
            "branch": self.branch,
            "tree": str(self.tree),
            "snapshot": self.snapshot,
            "uncommitted": (self.note or f"uncommitted files: {self.dirty}") if self.dirty or self.note else "",
        }
        with open(self.log, "a", encoding="utf-8") as log:
            log.write(json.dumps(record) + "\n")
        # A ref per service keeps the snapshot from git's garbage collection. Never pushed.
        for name in self.services:
            run(["git", "update-ref", f"refs/stack-builds/{name}", self.snapshot], cwd=self.tree)

    def wait_ready(self) -> list[str]:
        """Wait for the recreated containers and return those that are not well."""
        start, bad = time.monotonic(), self.services
        while time.monotonic() - start < READY_LIMIT:
            now, bad = containers(self.project), []
            for name in self.services:
                state = now.get(name, {}).get("State", {})
                health = (state.get("Health") or {}).get("Status", "healthy")
                if state.get("Status") != "running" or health != "healthy" or now[name]["RestartCount"]:
                    bad.append(f"{name} ({state.get('Status', 'not there')}, {health})")
            if not bad and time.monotonic() - start > 8:
                return []
            time.sleep(2)
        return bad

    def go(self) -> int:
        self.stream("build", *self.build)
        back = self.keep_previous()
        # Written first: if the next step stops half way, some containers are already new.
        self.record()
        # In one command, so that the API waits for the migration (docs/dev/local-setup.md).
        once = [name for name in ("api-migrate", "api-role") if name in self.config["services"]] if self.pending else []
        self.stream("up", "-d", "--no-deps", "--no-build", *once, *self.services)
        bad = self.wait_ready()
        again = f"{' '.join(self.compose)} up -d --no-deps --no-build {' '.join(self.services)}"
        if back:
            print("\nThe way back" + (" (the migrations stay)" if self.pending else "") + f":\n  {' && '.join(back)}\n  {again}")
        if bad:
            print(f"\nNot well after {READY_LIMIT} s: {', '.join(bad)}", file=sys.stderr)
            return 1
        print(f"\nRunning: {', '.join(self.services)}, built from {self.branch or 'a detached commit'} at {self.commit[:8]}" + (f" with uncommitted files: {self.dirty}" if self.dirty else ""))
        print("Now check the change in the running application.")
        return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("services", nargs="+", help="services to rebuild; `api` stands for everything on the API's image")
    parser.add_argument("--plan", action="store_true", help="say what would happen and stop")
    parser.add_argument("--accept-settings", action="store_true", help="go on although settings of a service would change")
    parser.add_argument("--replace-build", action="store_true", help="go on although the running build holds work this checkout does not")
    parser.add_argument("--note", default="", help="what the uncommitted work is, for the next session")
    parser.add_argument("--project", default=PROJECT, help=argparse.SUPPRESS)
    options = parser.parse_args(argv)

    # Keep this command's lines in order with those of docker compose when written to a file.
    sys.stdout.reconfigure(line_buffering=True)
    tree = Path(run(["git", "rev-parse", "--show-toplevel"]).strip())
    root = main_checkout(tree)
    assert root is not None
    lock = nullcontext() if options.plan else Lock(root, options.services, tree, os.environ.get("CLAUDE_CODE_SESSION_ID", ""))
    with lock:
        # Everything below is read under the lock, so it is still true when it is used.
        rebuild = Rebuild(tree, root, options.project, options.services, options.note)
        unknown, settings, losses = rebuild.migrations(), rebuild.settings(), rebuild.losses()
        free = shutil.disk_usage(root).free
        print(f"Build:    {', '.join(rebuild.build)} from {rebuild.branch or 'a detached commit'} at {rebuild.commit[:8]} (uncommitted files: {rebuild.dirty})")
        print(f"Recreate: {', '.join(rebuild.services)}")
        if rebuild.pending:
            print(f"Migrate:  {', '.join(rebuild.pending)}")
        print(f"Disk:     {free / 10**9:.0f} GB free")
        problems = []
        if unknown:
            problems.append("The database has run migrations this checkout does not have; merge main first:\n    " + "\n    ".join(unknown))
        if settings and not options.accept_settings:
            problems.append("Settings would change (put the running values in .local/stack.env, or pass --accept-settings):\n    " + "\n    ".join(settings))
        if losses and not options.replace_build:
            problems.append("Work would leave the running stack (build a tree that has both, or pass --replace-build):\n    " + "\n    ".join(losses))
        if free < LOW_DISK:
            problems.append(f"Less than {LOW_DISK // 10**9} GB free: a full disk has crashed the shared database before.")
        for problem in problems:
            print(f"\n- {problem}", file=sys.stderr)
        if problems:
            return 1
        return 0 if options.plan else rebuild.go()


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Held as held:
        print(f"The stack is being rebuilt by {held}. Do something else and try again.", file=sys.stderr)
        sys.exit(75)
    except Stop as stop:
        print(stop, file=sys.stderr)
        sys.exit(1)
