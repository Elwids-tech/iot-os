#!/usr/bin/env python3
"""Ship a branch of this repository to the pilot, from the operator's machine, in one command.

It runs the steps of docs/ops/pilot.md#deploying-a-release in order and stops at the
first one that fails; run it again and it carries on after the last step that passed:

1. release    dispatch the release workflow for the branch and wait for it
2. export     dispatch the image export for that run and wait for it
3. download   download the image archive, check it, `git archive` the source
4. upload     copy the archives to a new directory on the application host
5. stage      check them there, unpack, import the images, stage `checks.json` and,
              for a Go release, the PHP way back (`pilot/stage_release.py`)
6. drill      the restore drill from the staged tooling
7. preflight  `ship.py --preflight` for each staged manifest; changes nothing
8. ship       back up the webhook routes, start the route keeper, run `ship.py`
9. after      pull the adapter runtime image, read the containers and alerts, move
              `DOCS_HOSTED_REF`

A job GitHub leaves queued for three minutes is dispatched again: a stuck export once
cost 14 minutes while its status page was green.

Where the pilot is stays out of the repository (it is public). Put it in
`.local/pilot-ship.env`, or in the environment, as `KEY=VALUE` lines:

    PILOT_APP_HOST        ssh destination of the application host (user@host)   required
    PILOT_SSH_KEY         private key file for it
    PILOT_REPO            owner/name on GitHub (default: from the origin remote)
    PILOT_API_BUILD       php or go (default php)
    PILOT_KEEP_ROUTE      text in a hand-added webhooks.Caddyfile route to keep through the ship
    PILOT_PRIVATE_DIR     default /srv/elwids/private
    PILOT_SOURCE_DIR      default /srv/elwids/source

    python3 tooling/release/pilot_ship.py [--ref main] [--api-build go] [--preflight-only] [--yes]
"""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
CONFIG_FILE = ROOT / ".local" / "pilot-ship.env"
STATE_DIR = ROOT / ".local" / "pilot-ship"
STEPS = ("release", "export", "download", "upload", "stage", "drill", "preflight", "ship", "after")
QUEUED_LIMIT = 180
RUN_LIMIT = 5400
POLL = 10
IMAGES = "release-images.tar.gz"


class Failure(Exception):
    pass


def read_config(file: Path, environment: dict[str, str]) -> dict[str, str]:
    """`KEY=VALUE` lines of the file, then the environment on top."""
    values: dict[str, str] = {}
    if file.is_file():
        for line in file.read_text().splitlines():
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                key, _, value = line.partition("=")
                values[key.strip()] = value.strip().strip("'\"")
    values.update({key: value for key, value in environment.items() if key.startswith("PILOT_") and value})
    return values


def background(command: str, log: str) -> str:
    """`command` started on the host in its own session, with no hold on the ssh channel.

    The braces matter: in `a && b && c &` the `&` backgrounds the whole list, so a
    subshell keeps the channel's stdout open while it waits for `c`, and ssh does not
    return until `c` ends. The route keeper waits for the ship that ssh call was about
    to start, so on 2026-12-22 the ship step hung for 55 minutes. With
    `a && b && { c & }` only `c` goes to the background and ssh returns at once."""
    return f"{{ setsid nohup {command} > {log} 2>&1 < /dev/null & }}"


def run_id_of(output: str) -> int | None:
    match = re.search(r"/actions/runs/(\d+)", output)
    return int(match.group(1)) if match else None


class Shell:
    """Everything that leaves this process, so the tests can replace it."""

    def __init__(self, config: dict[str, str]):
        self.host = config["PILOT_APP_HOST"]
        self.key = config.get("PILOT_SSH_KEY")

    def _ssh_options(self) -> list[str]:
        options = ["-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "ConnectTimeout=20"]
        return options + (["-i", os.path.expanduser(self.key)] if self.key else [])

    def local(self, argv: list[str], check: bool = True, cwd: Path | None = None) -> str:
        done = subprocess.run(argv, capture_output=True, text=True, cwd=cwd)
        if check and done.returncode != 0:
            raise Failure(f"{' '.join(argv[:3])} failed ({done.returncode}): {(done.stderr or done.stdout).strip()[-400:]}")
        return done.stdout

    def ssh(self, command: str, check: bool = True, stdin: str | None = None) -> str:
        done = subprocess.run(["ssh", *self._ssh_options(), self.host, command], capture_output=True, text=True, input=stdin)
        if check and done.returncode != 0:
            raise Failure(f"on the host: {command[:120]} failed ({done.returncode}): {(done.stderr or done.stdout).strip()[-600:]}")
        return done.stdout

    def scp(self, files: list[Path], directory: str) -> None:
        done = subprocess.run(["scp", "-q", *self._ssh_options(), *map(str, files), f"{self.host}:{directory}/"], capture_output=True, text=True)
        if done.returncode != 0:
            raise Failure(f"scp failed: {done.stderr.strip()[-400:]}")


class Ship:
    def __init__(self, shell: Shell, config: dict[str, str], ref: str, api_build: str, state_dir: Path, say=print, sleep=time.sleep, clock=time.monotonic):
        self.sh, self.ref, self.api_build, self.say, self.sleep, self.clock = shell, ref, api_build, say, sleep, clock
        self.repo = config["PILOT_REPO"]
        self.private = config.get("PILOT_PRIVATE_DIR", "/srv/elwids/private")
        self.source = config.get("PILOT_SOURCE_DIR", "/srv/elwids/source")
        self.keep = config.get("PILOT_KEEP_ROUTE", "")
        self.releases = f"{self.private}/releases"
        self.state_dir = state_dir
        self.commit = ""
        self.running = ""
        self.shipped = False
        self.state: dict = {}

    # --- state -------------------------------------------------------------

    @property
    def short(self) -> str:
        return self.commit[:7]

    @property
    def directory(self) -> str:
        return f"{self.releases}/{self.short}" + ("-go" if self.api_build == "go" else "")

    @property
    def twin(self) -> str | None:
        return f"{self.releases}/{self.short}" if self.api_build == "go" else None

    def load(self) -> None:
        path = self.state_dir / f"{self.short}-{self.api_build}.json"
        self.state = json.loads(path.read_text()) if path.is_file() else {"done": []}

    def save(self) -> None:
        self.state_dir.mkdir(parents=True, exist_ok=True)
        (self.state_dir / f"{self.short}-{self.api_build}.json").write_text(json.dumps(self.state, indent=2) + "\n")

    # --- GitHub ------------------------------------------------------------

    def gh(self, *args: str, check: bool = True) -> str:
        return self.sh.local(["gh", *args], check=check)

    def dispatch(self, *inputs: str) -> int:
        out = self.gh("workflow", "run", "release.yml", "-R", self.repo, "--ref", self.ref, "-f", f"api_build={self.api_build}", *inputs)
        run = run_id_of(out)
        if run is None:
            self.sleep(10)
            latest = self.gh("run", "list", "-R", self.repo, "--workflow", "release.yml", "--limit", "1", "--json", "databaseId", "--jq", ".[0].databaseId").strip()
            run = int(latest)
        return run

    def wait(self, run: int, again=None) -> tuple[int, str]:
        """Wait for a run to finish and return it with its conclusion. A run still queued
        after QUEUED_LIMIT seconds is cancelled and `again()` dispatches a new one, twice at most."""
        queued_since, redispatched, start = None, 0, self.clock()
        while self.clock() - start < RUN_LIMIT:
            info = json.loads(self.gh("run", "view", str(run), "-R", self.repo, "--json", "status,conclusion,headSha"))
            if info["status"] == "completed":
                return run, info["conclusion"] or "unknown"
            if info["status"] == "queued":
                queued_since = self.clock() if queued_since is None else queued_since
                if again and redispatched < 2 and self.clock() - queued_since > QUEUED_LIMIT:
                    self.say(f"  run {run} has been queued for {QUEUED_LIMIT} s with no job: dispatching it again")
                    self.gh("run", "cancel", str(run), "-R", self.repo, check=False)
                    run, redispatched, queued_since = again(), redispatched + 1, None
                    continue
            else:
                queued_since = None
            self.sleep(POLL)
        raise Failure(f"run {run} did not finish in {RUN_LIMIT // 60} minutes")

    # --- the steps ---------------------------------------------------------

    def plan(self, yes: bool, interactive: bool) -> None:
        self.say(f"Fetching {self.ref} ...")
        self.commit = self.sh.local(["git", "ls-remote", "origin", f"refs/heads/{self.ref}"]).split()[0]
        current = json.loads(self.sh.ssh(f"cat {self.private}/current-release.json"))["commit"]
        self.running = current
        if current == self.commit:
            if self.ship_exit() != "EXIT=0":
                raise Failure(f"the pilot already runs {self.short}")
            # Shipped, by this script or by hand, and the steps after it are still to run.
            self.say(f"The pilot already runs {self.short} and {self.directory}/ship.log ends EXIT=0: carrying on after the ship")
            self.shipped = True
            self.load()
            return
        self.sh.local(["git", "fetch", "-q", "origin", self.ref], check=False)
        migrations = self.sh.local(["git", "diff", "--name-only", current, self.commit, "--", "apps/api/database/migrations"], check=False).split()
        self.say(f"Pilot runs {current[:7]}; shipping {self.ref} at {self.short} ({self.api_build} build) to {self.directory}")
        if migrations:
            self.say("  migrations in this release, so check that checks.json lists their tables or columns:")
            for name in migrations:
                self.say(f"    {Path(name).name}")
        if not yes:
            if not interactive:
                raise Failure("not a terminal: pass --yes to ship")
            if input("Ship it? [y/N] ").strip().lower() != "y":
                raise Failure("not confirmed")
        self.load()

    def step_release(self, run: int | None) -> None:
        run = run or self.state.get("release_run") or self.dispatch()
        self.state["release_run"] = run
        self.save()
        run, outcome = self.wait(run, self.dispatch)
        self.state["release_run"] = run
        self.save()
        if outcome != "success":
            raise Failure(f"release run {run} ended {outcome}")
        head = json.loads(self.gh("run", "view", str(run), "-R", self.repo, "--json", "headSha"))["headSha"]
        if head != self.commit:
            raise Failure(f"release run {run} built {head[:7]}, not {self.short}: {self.ref} moved, start again")
        self.say(f"  release run {run} passed")

    def step_export(self) -> None:
        source = self.state["release_run"]
        again = lambda: self.dispatch("-f", f"export_existing_run={source}")
        run, outcome = self.wait(self.state.get("export_run") or again(), again)
        self.state["export_run"] = run
        self.save()
        if outcome != "success":
            raise Failure(f"export run {run} ended {outcome}")
        self.say(f"  export run {run} passed")

    @property
    def download(self) -> Path:
        return ROOT / ".local" / f"release-{self.short}"

    def step_download(self) -> None:
        folder = self.download
        folder.mkdir(parents=True, exist_ok=True)
        self.gh("run", "download", str(self.state["export_run"]), "-R", self.repo, "-n", "single-node-image-transfer", "-D", str(folder))
        self.sh.local(["shasum", "-a", "256", "-c", f"{IMAGES}.sha256"], cwd=folder)
        archive = f"iot-os-source-{self.short}.tar.gz"
        self.sh.local(["git", "archive", "--format=tar.gz", "-o", str(folder / archive), self.commit], cwd=ROOT)
        checksum = self.sh.local(["shasum", "-a", "256", archive], cwd=folder)
        (folder / f"{archive}.sha256").write_text(checksum)
        self.say(f"  downloaded and checked in {folder}")

    def files(self) -> list[Path]:
        archive = f"iot-os-source-{self.short}.tar.gz"
        return [self.download / name for name in (IMAGES, f"{IMAGES}.sha256", archive, f"{archive}.sha256")]

    def step_upload(self) -> None:
        directories = " ".join(shlex.quote(item) for item in (self.directory, self.twin) if item)
        self.sh.ssh(f"mkdir -p {directories} && chmod 700 {directories}")
        self.sh.scp(self.files(), self.directory)

    def step_stage(self) -> None:
        archive = f"iot-os-source-{self.short}.tar.gz"
        out = self.sh.ssh(
            f"cd {shlex.quote(self.directory)} && sha256sum -c {IMAGES}.sha256 {archive}.sha256 && mkdir -p staged "
            f"&& tar -xzf {archive} -C staged && python3 staged/tooling/release/pilot/stage_release.py --release-dir . --private {shlex.quote(self.private)}"
        )
        for line in out.strip().splitlines()[-6:]:
            self.say(f"  {line}")

    def detached(self, log: str, command: str, what: str) -> int:
        """Run `command` on the host with its output in `log` and wait for the `EXIT=` line it appends."""
        d = shlex.quote(self.directory)
        self.sh.ssh(f"cd {d} && : > {log} && " + background(f"sh -c {shlex.quote(command + f'; echo EXIT=$? >> {log}')}", log))
        return self.await_exit(log, what)

    def await_exit(self, log: str, what: str, limit: int = 2400) -> int:
        start = self.clock()
        while self.clock() - start < limit:
            self.sleep(POLL)
            tail = self.sh.ssh(f"grep '^EXIT=' {shlex.quote(self.directory)}/{log} | tail -1", check=False).strip()
            if tail:
                return int(tail.split("=")[1])
        raise Failure(f"{what} did not finish in {limit // 60} minutes; see {self.directory}/{log}")

    def tail(self, log: str) -> str:
        return self.sh.ssh(f"tail -4 {shlex.quote(self.directory)}/{log} | cut -c1-300", check=False).strip()

    def step_drill(self) -> None:
        code = self.detached("drill.log", "python3 staged/tooling/release/pilot/verify_checkpoint_restore.py", "the restore drill")
        if code != 0:
            raise Failure(f"the restore drill failed:\n{self.tail('drill.log')}")
        shown = [line for line in self.tail("drill.log").splitlines() if not line.startswith("EXIT=")]
        self.say(f"  {shown[-1] if shown else 'passed'}")

    def ship_command(self, directory: str, preflight: bool) -> str:
        tool = f"{self.directory}/staged/tooling/release/ship.py"
        return (
            f"cd {shlex.quote(directory)} && python3 {shlex.quote(tool)} --env {self.private}/application.env --backup-env {self.private}/backup.env "
            f"--source {self.source} --release-dir . --expect-current {self.running[:12]}" + (" --preflight" if preflight else "")
        )

    def step_preflight(self) -> None:
        for directory in [self.directory, *([self.twin] if self.twin else [])]:
            out = self.sh.ssh(self.ship_command(directory, True) + " 2>&1 | tail -2")
            if "Preflight passed" not in out:
                raise Failure(f"preflight of {directory} did not pass:\n{out}")
            self.say(f"  {Path(directory).name}: {out.strip().splitlines()[-1][:120]}")

    def ship_exit(self) -> str:
        """The `EXIT=` line ship.log ends with in this release's folder, or ''."""
        return self.sh.ssh(f"grep '^EXIT=' {shlex.quote(self.directory)}/ship.log 2>/dev/null | tail -1", check=False).strip()

    def step_ship(self) -> None:
        d = shlex.quote(self.directory)
        done = self.ship_exit()
        if done == "EXIT=0":
            self.say("  already shipped")
            return
        if done:
            raise Failure(f"an earlier ship ended {done}; read {self.directory}/ship.log before trying again")
        if self.keep:
            webhooks = f"{self.private}/webhooks.Caddyfile"
            stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
            backup = f"{webhooks}.before-ship-{stamp}"
            if self.sh.ssh(f"grep -c {shlex.quote(self.keep)} {webhooks}", check=False).strip() not in ("", "0"):
                keeper = f"{self.directory}/staged/tooling/release/pilot/keep_route.py"
                self.sh.ssh(
                    f"cp -p {webhooks} {backup} && cd {d} && : > ship.log && "
                    + background(f"python3 {shlex.quote(keeper)} --file {webhooks} --backup {backup} --marker {shlex.quote(self.keep)} --until ship.log", "watch.log")
                )
                self.say("  route keeper started")
            else:
                self.say(f"  {self.keep!r} is not in {webhooks}: no route to keep")
        code = self.detached("ship.log", self.ship_command(self.directory, False), "the ship")
        if code != 0:
            raise Failure(f"ship.py ended {code}:\n{self.tail('ship.log')}\nThe previous release's way back is in the PHP twin directory; read docs/ops/release.md before retrying.")
        shown = [line for line in self.tail("ship.log").splitlines() if not line.startswith("EXIT=")]
        self.say(f"  {shown[-1][:200] if shown else 'shipped'}")

    AFTER = """
import json, subprocess
def sh(c): return subprocess.run(c, shell=True, capture_output=True, text=True).stdout.strip()
p = %(private)r
print("running", json.load(open(p + "/current-release.json"))["commit"][:7])
image = json.load(open(p + "/release.json"))["images"].get("ADAPTER_RUNTIME_IMAGE")
if image: print("adapter runtime", sh("docker pull -q " + image + " | tail -1")[:80])
names = sh("docker ps --format '{{.Names}} {{.Status}}'").splitlines()
print("containers up", sum(" Up" in n for n in names))
print("restarting or unhealthy", [n for n in names if "estarting" in n or "unhealthy" in n])
if %(keep)r: print("route kept", sh("grep -c " + %(keep)r + " " + p + "/webhooks.Caddyfile"), sh("cat " + %(directory)r + "/watch.log"))
rules = sh("docker exec $(docker ps -qf name=prometheus) wget -qO- 'http://localhost:9090/api/v1/rules?type=alert'")
try: print("alerts not inactive", [(r["name"], r["state"]) for g in json.loads(rules)["data"]["groups"] for r in g["rules"] if r["state"] != "inactive"])
except ValueError: print("alerts: Prometheus did not answer")
print(sh("df -h / | tail -1"))
"""

    def step_after(self, docs_ref: bool) -> None:
        for line in self.sh.ssh("python3 -", stdin=self.AFTER % {"private": self.private, "keep": self.keep, "directory": self.directory}).strip().splitlines():
            self.say(f"  {line}")
        if docs_ref:
            self.gh("secret", "set", "DOCS_HOSTED_REF", "-R", self.repo, "--body", self.commit)
            self.say("  DOCS_HOSTED_REF moved; docs/ops/docs-site.md lists where else the hosted commit is recorded")

    # --- the run -----------------------------------------------------------

    def run(self, args) -> None:
        self.plan(args.yes, sys.stdin.isatty())
        if args.restart:
            self.state = {"done": []}
        done = self.state["done"]
        if self.shipped:
            done[:] = [name for name in STEPS if name != "after"]
        sequence = [
            ("release", lambda: self.step_release(args.release_run)),
            ("export", self.step_export),
            ("download", self.step_download),
            ("upload", self.step_upload),
            ("stage", self.step_stage),
            ("drill", (lambda: self.say("  skipped (--skip-drill)")) if args.skip_drill else self.step_drill),
            ("preflight", self.step_preflight),
            ("ship", self.step_ship),
            ("after", lambda: self.step_after(not args.no_docs_ref)),
        ]
        assert tuple(name for name, _ in sequence) == STEPS
        if args.preflight_only:
            sequence = sequence[: STEPS.index("ship")]
        started = self.clock()
        for name, step in sequence:
            if name in done:
                self.say(f"[{name}] done earlier")
                continue
            self.say(f"[{name}]")
            began = self.clock()
            step()
            if name != "after":
                done.append(name)
            self.save()
            self.say(f"  {int(self.clock() - began)} s")
        if args.preflight_only:
            self.say("Preflight passed on the staged release. Nothing on the pilot changed; run again without --preflight-only to ship.")
        else:
            self.say(f"Done in {int((self.clock() - started) // 60)} min. Open portals show \"A new version is available\": Reload.")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--ref", default="main", help="branch to ship (default main)")
    parser.add_argument("--api-build", choices=("php", "go"), help="build of the API (default PILOT_API_BUILD, else php)")
    parser.add_argument("--release-run", type=int, help="reuse this successful release run instead of dispatching one")
    parser.add_argument("--preflight-only", action="store_true", help="stop before anything on the pilot changes")
    parser.add_argument("--skip-drill", action="store_true", help="skip the restore drill (say why in the ship notes)")
    parser.add_argument("--no-docs-ref", action="store_true", help="leave DOCS_HOSTED_REF alone")
    parser.add_argument("--restart", action="store_true", help="forget what an earlier run of this commit finished")
    parser.add_argument("--yes", action="store_true", help="do not ask before shipping")
    args = parser.parse_args(argv)

    config = read_config(CONFIG_FILE, dict(os.environ))
    if "PILOT_APP_HOST" not in config:
        print(f"Set PILOT_APP_HOST (ssh destination of the application host) in {CONFIG_FILE} or the environment.", file=sys.stderr)
        return 2
    if "PILOT_REPO" not in config:
        remote = subprocess.run(["git", "remote", "get-url", "origin"], capture_output=True, text=True, cwd=ROOT).stdout.strip()
        match = re.search(r"github\.com[:/]([^/]+/[^/.]+?)(?:\.git)?$", remote)
        if not match:
            print("Set PILOT_REPO (owner/name) in the environment or the config file.", file=sys.stderr)
            return 2
        config["PILOT_REPO"] = match.group(1)
    build = args.api_build or config.get("PILOT_API_BUILD", "php")
    ship = Ship(Shell(config), config, args.ref, build, STATE_DIR)
    try:
        ship.run(args)
    except Failure as failure:
        print(f"\nStopped: {failure}\nRun the same command again to carry on after the last step that passed.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
