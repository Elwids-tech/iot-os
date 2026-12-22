#!/usr/bin/env python3
"""Which CI jobs a pull request's changes can affect.

CI ran every suite on every pull request, about 20 minutes even for a change to one
corner of the repository. This reads the changed paths and says, per area, whether its
jobs must run. A skipped job passes its required check.

It errs towards running: a path that matches no rule below runs everything, and so
does a change to the shared contracts, the root toolchain files or ci.yml itself. A
release (workflow_call) and anything that is not a pull request run everything.

A push to main runs everything but the PHP suite, which is skipped when nothing it
checks has changed since the last commit where it passed on main
(tooling/ci/last_pass.py finds that commit, --since-api-passed gives the paths changed
since). Comparing with that commit, not with the push before, means a red or cancelled
suite is run again by the next push, whatever that push changes; so
tooling/release/ci_reuse.py counts the skip as passed. Without --since-api-passed the
suite runs.

    git diff --name-only HEAD^1 HEAD | python3 tooling/ci/changed_areas.py --event "$EVENT" --ref "$REF" [--since-api-passed FILE] [--output "$GITHUB_OUTPUT"]
"""
from __future__ import annotations

import argparse
import re
import sys

AREAS = ("api", "runtime", "web", "docs", "adapters", "sdk", "starters", "simulators")

# Changes to these can affect any job: run them all.
EVERYTHING = re.compile(
    r"^("
    r"contracts/(?!openapi/|agents/)"
    r"|\.github/workflows/ci\.yml$"
    r"|\.github/actions/"
    r"|tooling/ci/"
    r"|package\.json$|pnpm-lock\.yaml$|pnpm-workspace\.yaml$|\.npmrc$|\.nvmrc$"
    r"|go\.work(\.sum)?$"
    r"|tooling/versions\.env$"
    r")"
)

# path prefix (regex) -> areas it affects. Every rule that matches applies.
RULES: list[tuple[re.Pattern[str], tuple[str, ...]]] = [
    # The public API and agent tool contracts: the PHP suite checks them, the docs
    # publish them and the integration SDK's tests read them. The runtime skips them.
    (re.compile(r"^contracts/(openapi|agents)/"), ("api", "web", "docs")),
    # The PHP suite reads firmware headers and starter targets, and the runtime's schema.
    (re.compile(r"^apps/api/"), ("api", "starters")),
    (re.compile(r"^apps/api/resources/help/"), ("docs",)),
    (re.compile(r"^firmware/(sdk|starters)/"), ("api",)),
    (re.compile(r"^firmware/"), ("starters",)),
    (re.compile(r"^firmware/sdk/"), ("sdk",)),
    (re.compile(r"^services/runtime/internal/storage/schema\.sql$"), ("api",)),
    (re.compile(r"^services/runtime/"), ("runtime",)),
    (re.compile(r"^services/adapters/"), ("adapters",)),
    (re.compile(r"^apps/(portal|admin|atlas)/"), ("web",)),
    # The docs site builds with the design system and documents the integration SDK.
    (re.compile(r"^packages/"), ("web", "docs")),
    (re.compile(r"^apps/docs/"), ("docs",)),
    # The adapters' OPC UA tests and the docs run the simulators.
    (re.compile(r"^tooling/simulators/"), ("simulators", "adapters", "docs")),
    (re.compile(r"^tooling/firmware/"), ("starters",)),
]

# Paths no job above reads. The Tooling job runs on every pull request anyway (links,
# release and contract tooling), and the Go build of the API, the NXP firmware and the
# other workflows have filters of their own.
NEUTRAL = re.compile(
    r"^("
    r"docs/|specs/|plan/|\.specify/|\.agents/|\.claude/"
    r"|apps/api-go/|tooling/api-go/|tooling/api-conformance|deploy/|tooling/"
    r"|apps/storybook/|Taskfile\.yml$|taskw$"
    r"|\.github/"
    r"|[^/]+\.md$"
    r")"
)


def by_paths(paths: list[str]) -> dict[str, bool]:
    """For each area, whether these changed paths can affect its jobs."""
    run = {area: False for area in AREAS}
    for path in paths:
        if EVERYTHING.match(path):
            return {area: True for area in AREAS}
        matched = False
        for pattern, areas in RULES:
            if pattern.match(path):
                matched = True
                for area in areas:
                    run[area] = True
        if not matched and not NEUTRAL.match(path):
            return {area: True for area in AREAS}
    return run


def decide(paths: list[str], event: str, ref: str = "", since_api_passed: list[str] | None = None) -> dict[str, bool]:
    """For each area, whether its jobs run.

    `since_api_passed` is the paths changed since the PHP suite last passed on main,
    or None when that commit is not known.
    """
    everything = {area: True for area in AREAS}
    paths = _clean(paths)
    if not paths:
        return everything
    if event == "push" and ref == "refs/heads/main":
        if since_api_passed is None:
            return everything
        return {**everything, "api": by_paths(_clean(since_api_passed))["api"]}
    if event != "pull_request":
        return everything
    return by_paths(paths)


def _clean(paths: list[str]) -> list[str]:
    return [path for path in (line.strip() for line in paths) if path]


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--event", required=True, help="github.event_name")
    parser.add_argument("--ref", default="", help="github.ref")
    parser.add_argument("--since-api-passed", help="file of the paths changed since the PHP suite last passed on main")
    parser.add_argument("--output", help="append <area>=true|false lines to this file (GITHUB_OUTPUT)")
    arguments = parser.parse_args(argv)
    since_api_passed = None
    if arguments.since_api_passed:
        with open(arguments.since_api_passed, encoding="utf-8") as since:
            since_api_passed = since.read().splitlines()
    result = decide(sys.stdin.read().splitlines(), arguments.event, arguments.ref, since_api_passed)
    lines = [f"{area}={'true' if result[area] else 'false'}" for area in AREAS]
    print("\n".join(lines))
    if arguments.output:
        with open(arguments.output, "a", encoding="utf-8") as output:
            output.write("\n".join(lines) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
