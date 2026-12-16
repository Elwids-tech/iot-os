#!/usr/bin/env python3
"""Which build of the API a release runs, and the refusal to assemble a Go one early.

A release runs the PHP API until the owner decides the switch (spec 041, FR-006,
FR-026). Its manifest (`release.json`) names the build in `api_build`; a manifest
without it is a PHP release, so every release made before this field existed stays
what it was. A Go release carries one more image, `API_GO_IMAGE`, for the API,
workers, scheduler and adapter worker. The PHP image stays in it only as the one-shot
`migrate` tool: the PHP migrations own the schema until the switch decides otherwise
(FR-002, FR-014, FR-028).

Nothing assembles or deploys a Go release while
specs/041-laravel-go-api/switch-record.md is missing or incomplete. Complete means
(data-model.md, "Switch record"):

- one `## ` section for each condition of FR-025, by the headings in CONDITIONS, each
  with an `Evidence:` line holding a link and a `Met:` line holding a date
  (YYYY-MM-DD);
- a `## Decision` section with `Decision: switch to the Go build`, `Decided by:` a
  name, `Date:` a date no earlier than any condition's, and `ADR:` a link to an ADR
  in docs/adr whose status is Accepted (FR-026);
- no placeholder anywhere: TODO, TBD, FIXME, XXX, YYYY, `<...>`, `...`, `…` or an
  unticked `- [ ]`.

One exception, for the soak itself (ADR-059): a `## Trial` section the owner approved lets
a Go release be assembled until its `Until:` date, once every other condition is met. Only
a deployment that says `API_GO_TRIAL=true` in its environment file takes such a release.

    api_build.py check   --api-build go                 refuse unless a Go release may be assembled
    api_build.py manifest --api-build php --images DIR --commit SHA --output release.json
"""
import argparse
from datetime import date
import json
import os
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[2]
SWITCH_RECORD = ROOT / "specs/041-laravel-go-api/switch-record.md"
BUILDS = ("php", "go")
GO_IMAGE = "API_GO_IMAGE"
# The images every release has (manage.py IMAGES) and the adapter pair the workflow builds.
APPLICATION_IMAGES = ("API_IMAGE", "API_WEB_IMAGE", "PORTAL_IMAGE", "ADMIN_IMAGE", "RUNTIME_IMAGE", "SIMULATOR_IMAGE")
ADAPTER_IMAGES = ("ADAPTER_MANAGER_IMAGE", "ADAPTER_RUNTIME_IMAGE")

# FR-025, one section each.
CONDITIONS = (
    "Every operation correct",
    "Verification scripts and end-to-end suites on a Go build",
    "Cross-organization leak test",
    "Rehearsal of the switch and the way back",
    "Seven-day soak",
)
SOAK = "Seven-day soak"
TRIAL = "Trial"
TRIALLED = "run the Go build for the seven-day soak"
DECISION = "Decision"
DECIDED = "switch to the Go build"
PLACEHOLDER = re.compile(r"\b(TODO|TBD|FIXME|XXX|YYYY)\b|<[^>\n]*>|\.\.\.|…|^\s*[-*] \[ \]", re.IGNORECASE | re.MULTILINE)
LINK = re.compile(r"\[[^\]]+\]\(([^)\s]+)\)|https://\S+")
DATE = re.compile(r"\d{4}-\d{2}-\d{2}")


def build_of(manifest):
    """The build a parsed release.json runs: `php` when it names none."""
    build = manifest.get("api_build", "php")
    if build not in BUILDS:
        raise ValueError("release.json api_build must be php or go")
    return build


def expected_images(build):
    """The image keys a release of this build carries, without the optional adapter pair."""
    return set(APPLICATION_IMAGES) | ({GO_IMAGE} if build == "go" else set())


def sections(text):
    """`## ` headings to the lines under them."""
    result, current = {}, None
    for line in text.splitlines():
        if line.startswith("## "):
            current = line[3:].strip()
            result[current] = []
        elif current is not None:
            result[current].append(line)
    return result


def field(lines, name):
    """The value of the first `Name:` line, or ''."""
    for line in lines:
        match = re.match(r"\s*(?:[-*]\s+)?\**" + re.escape(name) + r":\**\s*(.*)", line)
        if match:
            return match.group(1).strip()
    return ""


def parse_date(value):
    if not DATE.fullmatch(value):
        return None
    try:
        return date.fromisoformat(value)
    except ValueError:
        return None


def adr_status(path):
    for line in path.read_text().splitlines():
        match = re.match(r"\**Status:?\**:?\s*(.*)", line)
        if match:
            return match.group(1).strip()
    return ""


def condition_problems(text, conditions):
    """Placeholders and unmet conditions in a record, and the dates the conditions were met."""
    problems = []
    for match in PLACEHOLDER.finditer(text):
        line = text.count("\n", 0, match.start()) + 1
        problems.append(f"line {line} holds a placeholder: {match.group(0).strip()}")
    found = sections(text)
    met = []
    for heading in conditions:
        if heading not in found:
            problems.append(f"no section '## {heading}'")
            continue
        lines = found[heading]
        if not LINK.search(field(lines, "Evidence")):
            problems.append(f"'{heading}' has no Evidence: line with a link")
        when = parse_date(field(lines, "Met"))
        if when is None:
            problems.append(f"'{heading}' has no Met: date (YYYY-MM-DD)")
        else:
            met.append(when)
    return problems, met


def trial_problems(path=SWITCH_RECORD, today=None):
    """What keeps the soak's trial (ADR-059) from being allowed; empty when it is.

    `today` also refuses a trial that is over. Deploying passes none: a release assembled
    in time can still be deployed again or restored from a checkpoint.
    """
    path = Path(path)
    if not path.is_file():
        return [f"{path.name} does not exist"]
    text = path.read_text()
    problems, met = condition_problems(text, [heading for heading in CONDITIONS if heading != SOAK])
    lines = sections(text).get(TRIAL)
    if lines is None:
        return [*problems, f"no section '## {TRIAL}': the owner approved no trial"]
    if field(lines, "Trial").rstrip(".").lower() != TRIALLED.lower():
        problems.append(f"the trial does not read 'Trial: {TRIALLED}'")
    if not field(lines, "Approved by"):
        problems.append("the trial names no one under 'Approved by:'")
    approved, until = parse_date(field(lines, "Date")), parse_date(field(lines, "Until"))
    if approved is None or until is None or until <= approved:
        problems.append("the trial needs a Date: and a later Until: (YYYY-MM-DD)")
    else:
        if met and approved < max(met):
            problems.append("the trial was approved before a condition was met")
        if today is not None and today > until:
            problems.append(f"the trial ended on {until}")
    return problems


def switch_record_problems(path=SWITCH_RECORD):
    """What keeps the switch record from being complete; empty when it is."""
    path = Path(path)
    if not path.is_file():
        return [f"{path.name} does not exist: the switch has not been decided (spec 041, T089, FR-026)"]
    text = path.read_text()
    problems, met = condition_problems(text, CONDITIONS)
    found = sections(text)
    if DECISION not in found:
        problems.append(f"no section '## {DECISION}': the owner's decision is not recorded")
        return problems
    lines = found[DECISION]
    if field(lines, "Decision").rstrip(".").lower() != DECIDED.lower():
        problems.append(f"the decision does not read 'Decision: {DECIDED}'")
    if not field(lines, "Decided by"):
        problems.append("the decision names no one under 'Decided by:'")
    decided = parse_date(field(lines, "Date"))
    if decided is None:
        problems.append("the decision has no Date: (YYYY-MM-DD)")
    elif met and decided < max(met):
        problems.append("the decision is dated before a condition was met")
    link = LINK.search(field(lines, "ADR"))
    target = link.group(1) if link and link.group(1) else None
    if not target:
        problems.append("the decision links no ADR under 'ADR:'")
    else:
        adr = (path.parent / target.split("#")[0]).resolve()
        if adr.parent.name != "adr" or not re.match(r"ADR-\d+", adr.name):
            problems.append("the ADR link must point at an ADR in docs/adr")
        elif not adr.is_file():
            problems.append(f"the ADR {adr.name} is not in this tree")
        elif not adr_status(adr).lower().startswith("accepted"):
            problems.append(f"{adr.name} is not Accepted (FR-026)")
    return problems


def refuse_incomplete_switch(build, path=SWITCH_RECORD, trial=False, today=None):
    """Raise unless a release of this build may be assembled or deployed (FR-006).

    `trial` accepts the soak's trial (ADR-059) where the switch is not decided yet.
    """
    if build not in BUILDS:
        raise ValueError("The API build must be php or go")
    if build == "php":
        return
    problems = switch_record_problems(path)
    if not problems:
        return
    if trial:
        refused = trial_problems(path, today)
        if not refused:
            return
        problems += [f"trial: {problem}" for problem in refused]
    raise ValueError("Refusing a Go release: the switch record is incomplete (spec 041, FR-006, FR-025, FR-026):\n  - " + "\n  - ".join(problems))


def manifest(build, images_dir, commit, path=SWITCH_RECORD):
    """release.json text from the image digests the workflow recorded, one image.json each."""
    refuse_incomplete_switch(build, path, trial=True, today=date.today())
    images = {}
    for image in Path(images_dir).glob("*/image.json"):
        images.update(json.loads(image.read_text()))
    wanted = expected_images(build) | set(ADAPTER_IMAGES)
    if set(images) != wanted:
        missing, extra = sorted(wanted - set(images)), sorted(set(images) - wanted)
        raise ValueError(f"A {build} release needs exactly {len(wanted)} images; missing {missing or 'none'}, unexpected {extra or 'none'}")
    # A PHP manifest is written exactly as it was before Go builds existed.
    content = {"format": 1, "commit": commit, "images": images}
    if build == "go":
        content["api_build"] = "go"
    return json.dumps(content, indent=2)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=["check", "manifest"])
    parser.add_argument("--api-build", required=True, choices=BUILDS)
    parser.add_argument("--images")
    parser.add_argument("--commit", default=os.environ.get("GITHUB_SHA", ""))
    parser.add_argument("--output", default="release.json")
    args = parser.parse_args(argv)
    if args.command == "check":
        refuse_incomplete_switch(args.api_build, trial=True, today=date.today())
        print(f"A {args.api_build} release may be assembled.")
        return
    if not args.images or not re.fullmatch(r"[0-9a-f]{40}", args.commit):
        raise ValueError("manifest needs --images and the full --commit the images were built from")
    Path(args.output).write_text(manifest(args.api_build, args.images, args.commit))


if __name__ == "__main__":
    try:
        main()
    except ValueError as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
