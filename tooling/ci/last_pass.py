#!/usr/bin/env python3
"""The last commit on main where one CI job passed.

A push to main ran the PHP suite, about 17 minutes, whatever the push changed. The
`changes` job of ci.yml asks this for the last commit where the suite passed on main,
and tooling/ci/changed_areas.py then skips the suite when nothing it checks has changed
since that commit.

It reads the finished CI runs of pushes to main, newest first, and prints the commit of
the first one whose job passed. A run that was cancelled, or whose job failed or was
skipped, is passed over, so a red or unfinished suite is never taken as the base. It
prints nothing when it finds no such run in the last 30 or cannot read them: any doubt
runs the suite.

    python3 tooling/ci/last_pass.py --repository owner/name --job "API (PostgreSQL)"

The simulator tests are one step of the Tooling job, which passes when it skips them:
`--step` asks for the last commit where that step ran and passed.

    python3 tooling/ci/last_pass.py --repository owner/name --job "Tooling (Python)" --step "Simulator tests"

It needs ``GH_TOKEN`` or ``GITHUB_TOKEN`` with ``actions: read``.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.parse
import urllib.request
from typing import Callable

CI_WORKFLOW = "ci.yml"
RUNS = 30


def last_pass(runs: list[dict], jobs_of: Callable[[int], list[dict]], job: str, step: str | None = None) -> str | None:
    """The commit of the newest finished push to main whose `job` passed, if any.

    With `step`, that step of the job must have run and passed too: a job passes with a
    step it skipped.
    """
    for run in sorted(runs, key=lambda candidate: candidate["id"], reverse=True):
        if run.get("event") != "push" or run.get("head_branch") != "main" or run.get("status") != "completed":
            continue
        if any(entry.get("name") == job and entry.get("conclusion") == "success" and _step_passed(entry, step) for entry in jobs_of(run["id"])):
            return run["head_sha"]
    return None


def _step_passed(job: dict, step: str | None) -> bool:
    if step is None:
        return True
    return any(entry.get("name") == step and entry.get("conclusion") == "success" for entry in job.get("steps") or [])


def _get(path: str, token: str) -> dict:
    request = urllib.request.Request(
        "https://api.github.com/" + path,
        headers={"Accept": "application/vnd.github+json", "Authorization": f"Bearer {token}", "X-GitHub-Api-Version": "2022-11-28"},
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--repository", required=True)
    parser.add_argument("--job", required=True, help="the job's name as its runs show it")
    parser.add_argument("--step", help="a step of the job that must have passed too, by its name")
    arguments = parser.parse_args(argv)
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not token:
        print("Set GH_TOKEN or GITHUB_TOKEN.", file=sys.stderr)
        return 2
    base = f"repos/{arguments.repository}/actions"
    query = urllib.parse.urlencode({"branch": "main", "event": "push", "status": "completed", "per_page": RUNS})
    try:
        runs = _get(f"{base}/workflows/{CI_WORKFLOW}/runs?{query}", token)["workflow_runs"]
        commit = last_pass(runs, lambda run: _get(f"{base}/runs/{run}/jobs?per_page=100", token)["jobs"], arguments.job, arguments.step)
    except Exception as error:  # Any doubt runs the suite.
        print(f"could not read the CI runs ({type(error).__name__})", file=sys.stderr)
        return 0
    if commit:
        print(commit)
    else:
        print(f"no push to main in the last {RUNS} finished runs passed {arguments.step or arguments.job}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
