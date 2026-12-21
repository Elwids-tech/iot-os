#!/usr/bin/env python3
"""Stage an unpacked release on the application host (docs/ops/pilot.md#deploying-a-release).

Run from the staged source of the release being shipped, inside its release directory,
after the archives were checked and unpacked to `staged/`. It:

1. copies the private manifests and the environment to `before-<time>/`,
2. imports the images into the host's registry (`import_release_images.py`),
3. copies the manifests that import wrote into the release directory,
4. adds `checks.json` from the release that is running now, which holds the settings
   only this deployment has (add a table or column by hand when the release needs one),
5. for a Go release, stages the PHP twin of the same commit in the sibling directory
   without the `-go` suffix: the way back (docs/ops/release.md, "The build of the API").

    python3 staged/tooling/release/pilot/stage_release.py --release-dir . [--private /srv/elwids/private]
"""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time

# What `ship.py` also copies aside before it changes anything.
PRIVATE_FILES = ("application.env", "current-release.json", "previous-release.json", "release.json", "release-origin.json", "tooling-provenance.json")


def way_back(manifest: dict) -> dict:
    """The same release on the PHP build of the API: no `api_build`, no Go image."""
    twin = json.loads(json.dumps(manifest))
    twin.pop("api_build", None)
    twin.get("images", {}).pop("API_GO_IMAGE", None)
    return twin


def previous_checks(releases: Path, running_commit: str) -> Path | None:
    """The `checks.json` of the release folder for the commit running now, Go folder first."""
    short = running_commit[:7]
    for name in (f"{short}-go", short):
        candidate = releases / name / "checks.json"
        if candidate.is_file():
            return candidate
    return None


def twin_directory(release_dir: Path) -> Path | None:
    return release_dir.with_name(release_dir.name[:-3]) if release_dir.name.endswith("-go") else None


def private_json(path: Path, value: dict) -> None:
    path.write_text(json.dumps(value, indent=2) + "\n")
    path.chmod(0o600)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--release-dir", default=".", type=Path)
    parser.add_argument("--private", default="/srv/elwids/private", type=Path)
    args = parser.parse_args(argv)
    release = args.release_dir.resolve()
    private = args.private

    aside = release / time.strftime("before-%Y%m%dT%H%M%SZ", time.gmtime())
    aside.mkdir(mode=0o700)
    for name in PRIVATE_FILES:
        if (private / name).is_file():
            shutil.copy2(private / name, aside / name)

    importer = Path(__file__).resolve().parent / "import_release_images.py"
    with (release / "import.log").open("w") as log:
        imported = subprocess.run([sys.executable, str(importer), "--artifact-dir", str(release)], stdout=log, stderr=subprocess.STDOUT)
    if imported.returncode != 0:
        print(f"Image import failed; see {release / 'import.log'}", file=sys.stderr)
        return 1
    print((release / "import.log").read_text().strip().splitlines()[-1])

    for name in ("release.json", "release-origin.json"):
        shutil.copy2(private / name, release / name)
        (release / name).chmod(0o600)
    manifest = json.loads((release / "release.json").read_text())

    running = json.loads((private / "current-release.json").read_text())["commit"]
    checks = previous_checks(private / "releases", running)
    if checks and not (release / "checks.json").exists():
        shutil.copy2(checks, release / "checks.json")
        (release / "checks.json").chmod(0o600)
        print(f"checks.json from {checks.parent.name}: add the tables and columns this release needs before shipping")
    else:
        print("no checks.json found for the running release" if not checks else "checks.json already staged")

    twin = twin_directory(release) if manifest.get("api_build") == "go" else None
    if twin:
        twin.mkdir(mode=0o700, exist_ok=True)
        for item in release.glob("iot-os-source-*"):
            shutil.copy2(item, twin / item.name)
        if (release / "checks.json").exists():
            shutil.copy2(release / "checks.json", twin / "checks.json")
        for name in ("release.json", "release-origin.json"):
            private_json(twin / name, way_back(json.loads((release / name).read_text())))
        print(f"PHP way back staged in {twin.name}: {sorted(way_back(manifest)['images'])}")

    print(f"commit {manifest['commit'][:12]} api_build={manifest.get('api_build', 'php')} staged in {release.name}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
