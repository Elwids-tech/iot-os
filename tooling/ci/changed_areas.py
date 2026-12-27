#!/usr/bin/env python3
"""Which CI jobs a pull request's changes can affect.

CI ran every suite on every pull request, about 20 minutes even for a change to one
corner of the repository. This reads the changed paths and says, per area, whether its
jobs must run. A skipped job passes its required check.

It errs towards running: a path that matches no rule below runs everything, and so
does a change to the shared contracts, the root toolchain files or ci.yml itself. A
release (workflow_call) and anything that is not a pull request run everything.

A push to main runs everything but the simulator tests, a step of the Tooling job, which
are skipped when nothing they check has changed since the last commit where they passed on
main (tooling/ci/last_pass.py finds that commit, --since-simulators-passed gives the paths
changed since). Comparing with that commit, not with the push before, means red or
cancelled tests are run again by the next push, whatever that push changes; so
tooling/release/ci_reuse.py counts the skip as passed. Without the option they run.

    git diff --name-only HEAD^1 HEAD | python3 tooling/ci/changed_areas.py --event "$EVENT" --ref "$REF" [--since-simulators-passed FILE] [--output "$GITHUB_OUTPUT"]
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
    # The public API and agent tool contracts: the API answers by them, the docs publish
    # them and the integration SDK's tests read them. The runtime skips them.
    (re.compile(r"^contracts/(openapi|agents)/"), ("api", "web", "docs")),
    (re.compile(r"^(apps/api-go/|tooling/(api-go/|api-conformance|contracts/check-openapi)|deploy/docker/api/|\.github/workflows/api-go\.yml$)"), ("api",)),
    # The API builds the firmware starters, with its own PHP-shaped JSON (support/php).
    (re.compile(r"^apps/api-go/(domain/firmware|support/php|commands/firmware)"), ("starters",)),
    # The portal's guide check, unit tests and end-to-end specs read the help guides.
    (re.compile(r"^apps/api-go/resources/help/"), ("docs", "web")),
    # The API's tests read firmware headers and starter targets, and the runtime's schema;
    # they run the release's role script and compare the portal build's manifest with theirs.
    (re.compile(r"^firmware/(sdk|starters)/"), ("api",)),
    (re.compile(r"^(deploy/release/api-go-role\.sql|apps/portal/vite\.config\.ts)$"), ("api",)),
    # No starter uses the Waveshare board's own project.
    (re.compile(r"^firmware/(?!waveshare-audio/)"), ("starters",)),
    (re.compile(r"^firmware/sdk/"), ("sdk",)),
    (re.compile(r"^services/runtime/internal/storage/schema\.sql$"), ("api",)),
    (re.compile(r"^services/runtime/"), ("runtime",)),
    # The runtime job also runs the broker's acceptance test (verify_mosquitto.py).
    (re.compile(r"^(deploy/release/mosquitto\.conf$|deploy/docker/runtime/|tooling/release/verify_mosquitto\.py$)"), ("runtime",)),
    (re.compile(r"^services/adapters/"), ("adapters",)),
    (re.compile(r"^apps/(portal|admin|atlas|storybook)/"), ("web",)),
    # The docs site builds with the design system and documents the integration SDK.
    (re.compile(r"^packages/"), ("web", "docs")),
    (re.compile(r"^apps/docs/"), ("docs",)),
    # The adapters' OPC UA tests and the docs run the simulators.
    (re.compile(r"^tooling/simulators/"), ("simulators", "adapters", "docs")),
    (re.compile(r"^tooling/firmware/"), ("starters",)),
]

# Paths no job above reads. The Tooling job runs on every pull request anyway (links,
# release and contract tooling), and the NXP and Waveshare firmware and the other workflows
# have filters of their own.
NEUTRAL = re.compile(
    r"^("
    r"docs/|specs/|plan/|\.specify/|\.agents/|\.claude/"
    r"|deploy/|tooling/"
    r"|firmware/waveshare-audio/"
    r"|Taskfile\.yml$|taskw$"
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


def decide(
    paths: list[str],
    event: str,
    ref: str = "",
    since_simulators_passed: list[str] | None = None,
) -> dict[str, bool]:
    """For each area, whether its jobs run.

    `since_simulators_passed` is the paths changed since the simulator tests last passed on
    main, or None when that commit is not known.
    """
    everything = {area: True for area in AREAS}
    paths = _clean(paths)
    if not paths:
        return everything
    if event == "push" and ref == "refs/heads/main":
        run = dict(everything)
        if since_simulators_passed is not None:
            run["simulators"] = by_paths(_clean(since_simulators_passed))["simulators"]
        return run
    if event != "pull_request":
        return everything
    return by_paths(paths)


def _clean(paths: list[str]) -> list[str]:
    return [path for path in (line.strip() for line in paths) if path]


def _lines(path: str | None) -> list[str] | None:
    if not path:
        return None
    with open(path, encoding="utf-8") as since:
        return since.read().splitlines()


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--event", required=True, help="github.event_name")
    parser.add_argument("--ref", default="", help="github.ref")
    parser.add_argument("--since-simulators-passed", help="file of the paths changed since the simulator tests last passed on main")
    parser.add_argument("--output", help="append <area>=true|false lines to this file (GITHUB_OUTPUT)")
    arguments = parser.parse_args(argv)
    result = decide(
        sys.stdin.read().splitlines(),
        arguments.event,
        arguments.ref,
        _lines(arguments.since_simulators_passed),
    )
    lines = [f"{area}={'true' if result[area] else 'false'}" for area in AREAS]
    print("\n".join(lines))
    if arguments.output:
        with open(arguments.output, "a", encoding="utf-8") as output:
            output.write("\n".join(lines) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
