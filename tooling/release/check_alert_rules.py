#!/usr/bin/env python3
"""Check the alert rules with the Prometheus version that a release runs, in Docker.

The local rules, and the rules a release renders from them and its own
(tooling/release/monitoring.py): each file is valid and passes its unit tests.
"""
from pathlib import Path
import subprocess
import tempfile

import yaml

from monitoring import render

ROOT = Path(__file__).resolve().parents[2]


def private_write(path, text, mode):
    path.write_text(text)
    path.chmod(mode)


def main():
    image = yaml.safe_load((ROOT/'deploy/release/compose.yml').read_text())['services']['prometheus']['image']
    with tempfile.TemporaryDirectory() as directory:
        rendered = Path(directory)
        # promtool runs as an unprivileged user.
        rendered.chmod(0o755)
        # As in the expected alerts of alerts.test.yml.
        render(ROOT, rendered, 'staging', 'example.com', private_write)

        def promtool(*args):
            subprocess.run(['docker', 'run', '--rm', '--network', 'none',
                            '-v', f'{ROOT}/deploy/monitoring/local:/local:ro',
                            '-v', f'{ROOT}/deploy/release/monitoring:/release:ro',
                            '-v', f'{rendered}/alerts.yml:/etc/prometheus/alerts.yml:ro',
                            '--entrypoint', 'promtool', image, *args], check=True)

        promtool('check', 'rules', '--lint-fatal', '/local/alerts.yml', '/etc/prometheus/alerts.yml')
        promtool('test', 'rules', '/local/alerts.test.yml', '/release/alerts.test.yml')


if __name__ == '__main__':
    main()
