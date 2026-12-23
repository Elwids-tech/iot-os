#!/usr/bin/env python3
"""Whether a release can trust the CI that main already ran on its commit.

A release used to run all of ci.yml again, about 18 minutes, on a commit whose push to
main had just passed the same jobs. This reads those runs instead and says what is
left to check:

- ``full``: no successful CI run of a push to main for this commit (a release from
  another branch, a red or unfinished run). The release runs ci.yml as before.
- ``go``: main's CI passed, but its path filter skipped the Go build of the API (spec
  041), whose suite a schema or contract change can still break, and no nightly or
  dispatched run of api-go.yml passed on this commit. The release runs api-go.yml.
- ``none``: main's CI passed with the Go suite, or the Go suite passed on this commit
  in its own workflow. Nothing is run again.

The PHP suite's filter skips it on main only when nothing it checks has changed since
the last commit where it passed there (tooling/ci/changed_areas.py), so a skipped PHP
suite in a green run counts as passed. The simulator tests, a step of the Tooling job,
are skipped on main by the same rule.

A release dispatched right after a merge used to find main's CI for the commit still
running, call that ``full`` and run the same suites a second time beside it (26 minutes
instead of about 5). While a CI run of a push to main for the commit is unfinished, this
waits for it (up to ``--wait`` minutes, 40 by default) and decides on its result.

    python3 tooling/release/ci_reuse.py --repository owner/name --commit <sha> [--output "$GITHUB_OUTPUT"]

It needs ``GH_TOKEN`` or ``GITHUB_TOKEN`` with ``actions: read``.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import time
import urllib.parse
import urllib.request

CI_WORKFLOW = "ci.yml"
GO_WORKFLOW = "api-go.yml"
# How ci.yml names the Go suite it calls (`api-go:` uses api-go.yml, job `API (Go)`).
GO_JOB = "api-go / API (Go)"
POLL = 30
WAIT_MINUTES = 40


def unfinished(ci_runs: list[dict]) -> list[dict]:
    """CI runs of a push to main for the commit that have not finished yet."""
    return [run for run in ci_runs if run.get("status") != "completed"]


def decide(ci_runs: list[dict], ci_jobs: dict[int, list[dict]], go_runs: list[dict]) -> tuple[str, str]:
    """The check left to run, ``full``, ``go`` or ``none``, and why."""
    passed = [run for run in ci_runs if run.get("status") == "completed" and run.get("conclusion") == "success"]
    if not passed:
        return "full", "no successful CI run of a push to main for this commit"
    run = max(passed, key=lambda candidate: candidate["id"])
    jobs = ci_jobs.get(run["id"], [])
    if any(job.get("name") == GO_JOB and job.get("conclusion") == "success" for job in jobs):
        return "none", f"CI run {run['id']} passed on this commit with the Go suite"
    for go_run in go_runs:
        if go_run.get("status") == "completed" and go_run.get("conclusion") == "success":
            return "none", f"CI run {run['id']} passed on this commit and api-go.yml run {go_run['id']} passed the Go suite"
    return "go", f"CI run {run['id']} passed on this commit without the Go suite"


def _get(path: str, token: str) -> dict:
    request = urllib.request.Request(
        "https://api.github.com/" + path,
        headers={"Accept": "application/vnd.github+json", "Authorization": f"Bearer {token}", "X-GitHub-Api-Version": "2022-11-28"},
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def gather(repository: str, commit: str, token: str) -> tuple[list[dict], dict[int, list[dict]], list[dict]]:
    base = f"repos/{repository}/actions"
    query = urllib.parse.urlencode({"head_sha": commit, "branch": "main", "event": "push", "per_page": 20})
    ci_runs = [run for run in _get(f"{base}/workflows/{CI_WORKFLOW}/runs?{query}", token)["workflow_runs"] if run.get("head_sha") == commit]
    ci_jobs = {}
    for run in ci_runs:
        if run.get("conclusion") == "success":
            ci_jobs[run["id"]] = _get(f"{base}/runs/{run['id']}/jobs?per_page=100", token)["jobs"]
    query = urllib.parse.urlencode({"head_sha": commit, "per_page": 20})
    go_runs = [run for run in _get(f"{base}/workflows/{GO_WORKFLOW}/runs?{query}", token)["workflow_runs"] if run.get("head_sha") == commit]
    return ci_runs, ci_jobs, go_runs


def settle(read, wait_seconds: float, sleep=time.sleep, clock=time.monotonic, say=print):
    """What ``read()`` returns once main's CI for the commit has finished, or once
    ``wait_seconds`` have passed (then the unfinished run cannot be trusted: ``decide``
    sees no successful run and checks everything)."""
    deadline = clock() + wait_seconds
    gathered = read()
    while True:
        check, _ = decide(*gathered)
        running = unfinished(gathered[0])
        if check == "none" or not running or clock() >= deadline:
            return gathered
        say(f"CI run {running[0]['id']} on this commit is {running[0].get('status')}: waiting for it rather than running its suites again")
        sleep(POLL)
        gathered = read()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--repository", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--output", help="append run=full|go|none to this file (GITHUB_OUTPUT)")
    parser.add_argument("--wait", type=float, default=WAIT_MINUTES, help=f"minutes to wait for main's unfinished CI run on the commit (default {WAIT_MINUTES})")
    arguments = parser.parse_args(argv)
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not token:
        print("Set GH_TOKEN or GITHUB_TOKEN.", file=sys.stderr)
        return 2
    try:
        gathered = settle(lambda: gather(arguments.repository, arguments.commit, token), arguments.wait * 60)
        check, reason = decide(*gathered)
    except Exception as error:  # Any doubt runs the whole check, as before.
        check, reason = "full", f"could not read the CI runs ({type(error).__name__})"
    print(f"{check}: {reason}")
    if arguments.output:
        with open(arguments.output, "a", encoding="utf-8") as stream:
            stream.write(f"run={check}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
