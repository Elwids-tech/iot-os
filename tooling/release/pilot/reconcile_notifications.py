"""Close orphaned service incidents after Alertmanager restarts.

An unavailable or invalid monitoring response never clears event history.
"""

import hashlib
import json
from pathlib import Path
import subprocess
import sys
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


def active_keys(deployment):
    result = deployment.compose('ps', '-q', 'alertmanager', stdout=subprocess.PIPE, text=True)
    container = result.stdout.strip()
    if not container:
        raise RuntimeError('Alertmanager is unavailable')
    result = subprocess.run(['docker', 'inspect', container, '--format', '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}'], check=True, capture_output=True, text=True)
    with urllib.request.urlopen('http://' + result.stdout.strip() + ':9093/api/v2/alerts', timeout=10) as response:
        rows = json.load(response)
    if not isinstance(rows, list):
        raise RuntimeError('Invalid monitoring response')
    # Include active, silenced and inhibited alerts. Silencing is not recovery.
    keys = []
    for row in rows:
        if not row.get('fingerprint') or not row.get('startsAt'):
            raise RuntimeError('Incomplete monitoring response')
        keys.append(hashlib.sha256(('service:' + row['fingerprint'] + ':' + row['startsAt']).encode()).hexdigest())
    return keys


def reconcile(deployment):
    keys = active_keys(deployment)  # Fail closed before touching the database.
    # Its last line is {"reconciled": n}.
    print(deployment.one_off('notifications:reconcile', '--reported=' + ','.join(keys), text=True, stdout=subprocess.PIPE).stdout)


def main():
    from manage import Deployment
    try:
        deployment = Deployment('/srv/elwids/private/application.env', '/srv/elwids/private/current-release.json')
        # Wait out the metrics timer, but not a backup or a deploy: the unit times
        # out after 60 seconds and the next run is a minute away.
        with deployment.lock(20):
            if (deployment.config / 'DEPLOYMENT_INCOMPLETE').exists():
                return 0
            reconcile(deployment)
        return 0
    except Exception:
        print('Notification reconciliation unavailable; retained incident state.')
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
