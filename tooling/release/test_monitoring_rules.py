"""Every alert has what it needs to reach someone, and reads metrics that something exports.

An alert on a metric nobody exports never fires and never says so. Whether the expressions
are valid is Prometheus's to say: check_alert_rules.py.
"""
import importlib.util
import json
import os
from pathlib import Path
import re
import tempfile
import unittest
from unittest.mock import patch

import yaml

from monitoring import render

ROOT = Path(__file__).resolve().parents[2]
# What the monitoring services themselves export, by the job that scrapes them.
SCRAPED = {'host': 'node_', 'alertmanager': 'alertmanager_', 'prometheus': 'prometheus_', 'loki': 'loki_', 'alloy': 'loki_write_', 'health': 'probe_'}
OURS = re.compile(r'\biot_[a-z0-9_]+')


def exported():
    """The platform's own metrics, from the code that writes them."""
    api = (ROOT/'apps/api-go/support/operations/metrics.go').read_text()
    names = {'iot_'+name for name in re.findall(r'\bg\.add\("([a-z0-9_]+)"', api)}
    # Files the node exporter reads on the host: `iot_<name> <value>`.
    for path in ('tooling/release/manage.py', 'tooling/release/pilot/verify_checkpoint_restore.py'):
        names |= set(re.findall(r'"(iot_[a-z0-9_]+_seconds) ', (ROOT/path).read_text()))
    spec = importlib.util.spec_from_file_location('collector', ROOT/'deploy/monitoring/local/collector.py')
    collector = importlib.util.module_from_spec(spec)
    with patch.dict(os.environ, {'COMPOSE_PROJECT': 'test', 'EXPECTED_SERVICES': 'api'}):
        spec.loader.exec_module(collector)
    with patch.object(collector, 'read', side_effect=[[{'Id': 'a', 'Labels': {'com.docker.compose.service': 'api'}}], {'State': {'Running': True}}]):
        return names | set(OURS.findall(collector.metrics()))


class MonitoringRulesTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        directory = tempfile.TemporaryDirectory()
        cls.addClassCleanup(directory.cleanup)
        cls.output = Path(directory.name)
        render(ROOT, cls.output, 'staging', 'example.com', lambda path, text, mode: path.write_text(text))

    def rules(self, path):
        return [rule for group in yaml.safe_load(path.read_text())['groups'] for rule in group['rules']]

    def every_rule(self):
        for path in (ROOT/'deploy/monitoring/local/alerts.yml', ROOT/'deploy/monitoring/local/rules/fake/errors.yml', self.output/'alerts.yml', self.output/'loki-rules/fake/errors.yml'):
            for rule in self.rules(path):
                yield path, rule

    def test_every_alert_says_how_bad_it_is_and_where_to_look(self):
        for path, rule in self.every_rule():
            with self.subTest(rules=str(path), alert=rule['alert']):
                self.assertIn(rule['labels']['severity'], ('warning', 'critical'))
                self.assertEqual('local' if ROOT in path.parents else 'staging', rule['labels']['environment'])
                self.assertRegex(rule['for'], r'^\d+[smh]$')
                for annotation in ('summary', 'dashboard_url', 'runbook_url'):
                    self.assertTrue(rule['annotations'][annotation])

    def test_every_metric_of_an_alert_or_a_dashboard_is_exported(self):
        jobs = {job['job_name'] for job in yaml.safe_load((ROOT/'deploy/monitoring/local/prometheus.yml').read_text())['scrape_configs']}
        self.assertLessEqual(set(SCRAPED), jobs)
        names = exported()
        # The three places are read at all.
        self.assertLessEqual({'iot_failed_jobs', 'iot_backup_success_timestamp_seconds', 'iot_restore_verified_timestamp_seconds', 'iot_container_running'}, names)
        dashboard = json.loads((self.output/'dashboards/platform.json').read_text())
        expressions = [(rule['alert'], rule['expr']) for path, rule in self.every_rule() if path.name == 'alerts.yml']
        expressions += [(panel['title'], target['expr']) for panel in dashboard['panels'] for target in panel.get('targets', [])]
        self.assertGreater(len(expressions), 60)
        for title, expression in expressions:
            with self.subTest(title=title):
                self.assertEqual(set(), set(OURS.findall(expression)) - names)
                # Names with an underscore that are not ours, a label's or a function's.
                others = re.findall(r'\b([a-z]+_[a-z0-9_]+)\b(?!\s*(?:\(|=|!))', re.sub(r'"[^"]*"|\b(?:by|on|without)\s*\([^)]*\)', '', expression))
                self.assertEqual([], [name for name in others if not name.startswith(('iot_', *SCRAPED.values()))])

    def test_a_rule_in_both_files_stops_the_rendering(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for name in ('deploy/monitoring/local/alerts.yml', 'deploy/release/monitoring/alerts.yml'):
                (root/name).parent.mkdir(parents=True)
                (root/name).write_text((ROOT/name).read_text())
            with (root/'deploy/release/monitoring/alerts.yml').open('a') as stream:
                stream.write('      - alert: DiskSpaceLow\n        expr: vector(1)\n')
            with self.assertRaisesRegex(ValueError, 'both the local and the release file: DiskSpaceLow'):
                render(root, root, 'staging', 'example.com', lambda *_: None)


if __name__ == '__main__':
    unittest.main()
