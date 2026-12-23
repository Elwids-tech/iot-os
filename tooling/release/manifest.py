#!/usr/bin/env python3
"""Write a release's manifest, release.json, from the image digests the workflow recorded.

    manifest.py --images DIR --commit SHA --output release.json

DIR holds one `image.json` for each image built. A manifest is refused unless it has
exactly the images a release carries (manage.py: IMAGES, ADAPTER_IMAGES).
"""
import argparse
import json
import os
from pathlib import Path
import re
import sys

from manage import ADAPTER_IMAGES, IMAGES, MANIFEST_FORMAT


def manifest(images_dir, commit):
    images = {}
    for image in Path(images_dir).glob("*/image.json"):
        images.update(json.loads(image.read_text()))
    wanted = set(IMAGES) | set(ADAPTER_IMAGES)
    if set(images) != wanted:
        missing, extra = sorted(wanted - set(images)), sorted(set(images) - wanted)
        raise ValueError(f"A release needs exactly {len(wanted)} images; missing {missing or 'none'}, unexpected {extra or 'none'}")
    return json.dumps({"format": MANIFEST_FORMAT, "commit": commit, "images": images}, indent=2)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--images", required=True)
    parser.add_argument("--commit", default=os.environ.get("GITHUB_SHA", ""))
    parser.add_argument("--output", default="release.json")
    args = parser.parse_args(argv)
    if not re.fullmatch(r"[0-9a-f]{40}", args.commit):
        raise ValueError("The manifest needs the full commit its images were built from")
    Path(args.output).write_text(manifest(args.images, args.commit))


if __name__ == "__main__":
    try:
        main()
    except ValueError as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
