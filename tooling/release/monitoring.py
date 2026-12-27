"""Render the locally exercised monitoring stack for a private release network."""
import json
from pathlib import Path
import yaml


def render(root, output, environment, domain, write):
    local = root / 'deploy/monitoring/local'
    release = root / 'deploy/release/monitoring'
    # These non-secret directories are bind-mounted into unprivileged services.
    for relative in ('dashboards', 'loki-rules', 'loki-rules/fake'):
        path = output/relative
        path.mkdir(parents=True, exist_ok=True, mode=0o755)
        path.chmod(0o755)
    dashboard_url = 'https://ops.'+domain+'/d/iot-platform/platform-operations'
    runbook_url = 'https://ops.'+domain+'/runbook'
    rules = yaml.safe_load((local/'alerts.yml').read_text())
    names = {r['alert'] for g in rules['groups'] for r in g['rules']}
    release_groups = yaml.safe_load((release/'alerts.yml').read_text())['groups']
    release_rules = [r for g in release_groups for r in g['rules']]
    telemetry = next(r for r in release_rules if r['alert'] == 'TelemetryStalled')
    release_rules.remove(telemetry)
    if repeated := sorted(names & {r['alert'] for r in release_rules}):
        # Only one of the two can be the release's rule, and nothing would say which.
        raise ValueError('Alert rules in both the local and the release file: '+', '.join(repeated))
    # Locally they fire within seconds, to be tried out; a release allows for a restart.
    for rule in (r for g in rules['groups'] for r in g['rules']):
        if rule.get('for') in ('15s', '30s', '1m'):
            rule['for'] = '2m'
    rules['groups'][0]['rules'] += release_rules
    for group in rules['groups']:
        group['name'] = 'platform'
        for rule in group['rules']:
            if rule['alert'] == 'TelemetryStalled':
                # A duplicate local rule must not replace the accepted release
                # expectation gate when deploy regenerates monitoring files.
                rule['expr'] = telemetry['expr']
            rule.setdefault('labels', {})['environment'] = environment
            rule.setdefault('annotations', {}).update(dashboard_url=dashboard_url, runbook_url=runbook_url)
            if rule['alert'] == 'WorkerStalled':
                rule['expr'] = rule['expr'].replace('45', '180')
    write(output/'alerts.yml', yaml.safe_dump(rules), 0o644)
    logs = yaml.safe_load((local/'rules/fake/errors.yml').read_text())
    for group in logs['groups']:
        group['name'] = 'platform-logs'
        group['interval'] = '30s'
        for rule in group['rules']:
            rule['expr'] = rule['expr'].replace('environment="local"', 'environment="'+environment+'"').replace('[2m]', '[5m]')
            rule['for'] = '1m'
            rule['labels']['environment'] = environment
            rule['annotations'].update(dashboard_url=dashboard_url, runbook_url=runbook_url)
    write(output/'loki-rules/fake/errors.yml', yaml.safe_dump(logs), 0o644)
    alloy = (local/'config.alloy').read_text().replace('replacement = "local"', 'replacement = "'+environment+'"')
    write(output/'config.alloy', alloy, 0o644)
    dashboard = json.loads((local/'grafana/dashboards/local.json').read_text().replace('environment=\\"local\\"', 'environment=\\"'+environment+'\\"'))
    dashboard.update(uid='iot-platform', title='Platform operations')
    dashboard['links'] = [{'title': 'Incident runbook', 'url': runbook_url}, {'title': 'Alertmanager', 'url': 'https://ops.'+domain+'/alertmanager/'}]
    write(output/'dashboards/platform.json', json.dumps(dashboard, indent=2)+'\n', 0o644)
