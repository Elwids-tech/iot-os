import base64
import contextlib
from datetime import datetime, timezone
import fcntl
import importlib.util
import io
import json
import os
from pathlib import Path
import runpy
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import traceback
import unittest
from unittest.mock import MagicMock, patch
from types import SimpleNamespace

import yaml

spec = importlib.util.spec_from_file_location("release", Path(__file__).with_name("manage.py"))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)
spec = importlib.util.spec_from_file_location("ship", Path(__file__).with_name("ship.py"))
ship = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ship)


class ReleaseTests(unittest.TestCase):
    def test_adapter_manager_and_worker_are_private_opt_in_services(self):
        overlay = yaml.safe_load((release.RELEASE/'compose.adapters.yml').read_text())['services']
        self.assertNotIn('ports', overlay['adapter-manager'])
        self.assertEqual(['private'], overlay['adapter-manager']['networks'])
        self.assertNotIn('/var/run/docker.sock:/var/run/docker.sock', overlay['adapter-worker'].get('volumes', []))
        self.assertIn('/var/run/docker.sock:/var/run/docker.sock', overlay['adapter-manager']['volumes'])
        self.assertEqual('database', overlay['api']['environment']['IOT_ADAPTER_QUEUE_CONNECTION'])
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            self.assertFalse(deployment.adapters_enabled)
            self.assertEqual([], deployment.adapter_containers())
            deployment.env['IOT_ADAPTERS_ENABLED'] = 'true'
            with patch.object(release,'run',return_value=SimpleNamespace(stdout=b'')) as run:
                deployment.compose('config','--quiet')
            self.assertIn(release.RELEASE/'compose.adapters.yml', run.call_args.args[0])
            self.assertIn('webhook-receiver', run.call_args.kwargs['env']['EXPECTED_SERVICES'].split(','))

    def test_the_platforms_networks_reach_what_checks_opcua_ranges(self):
        overlay = yaml.safe_load((release.RELEASE/'compose.adapters.yml').read_text())['services']
        for service in ('api', 'assistant-worker', 'adapter-worker'):
            self.assertEqual(overlay[service]['environment']['IOT_ADAPTER_PLATFORM_RANGES'], '${IOT_ADAPTER_PLATFORM_RANGES:-}', service)

    def test_every_adapter_overlay_service_is_started_and_expected(self):
        overlay = yaml.safe_load((release.RELEASE/'compose.adapters.yml').read_text())['services']
        # Services with their own image are new containers; the rest only add settings to release services.
        self.assertEqual(sorted(name for name, service in overlay.items() if 'image' in service), sorted(release.ADAPTER_SERVICES))
        receiver = overlay['webhook-receiver']
        self.assertNotIn('ports', receiver)
        self.assertTrue(receiver['read_only'])
        self.assertNotIn('/var/run/docker.sock:/var/run/docker.sock', receiver['volumes'])

    def test_services_reach_the_api_through_its_web_server(self):
        # `api-web` (nginx) logs, limits and proxies every request; nothing goes round it.
        for name in ('compose.yml', 'compose.adapters.yml'):
            for service, settings in yaml.safe_load((release.RELEASE/name).read_text())['services'].items():
                environment = settings.get('environment')
                for key, value in (environment.items() if isinstance(environment, dict) else ()):
                    if isinstance(value, str) and value.startswith('http://api'):
                        self.assertTrue(value.startswith('http://api-web/'), f'{name} {service} {key}: {value}')

    def test_adapter_worker_trusts_the_broker_like_the_api(self):
        # The deploy job sends the broker CA to tenant runtimes; a missing file sends null.
        api = yaml.safe_load((release.RELEASE/'compose.yml').read_text())['services']['api']['environment']
        worker = yaml.safe_load((release.RELEASE/'compose.adapters.yml').read_text())['services']['adapter-worker']
        self.assertEqual(api['DEVICE_MQTT_CA_FILE'], worker['environment']['DEVICE_MQTT_CA_FILE'])
        self.assertFalse(any('mqtt-certs' in volume for volume in worker.get('volumes', [])))

    def test_every_api_worker_shares_the_api_cache_store(self):
        # The API answers what its workers keep in the cache (an activation batch's
        # progress, queue:restart, locks). The default store is the process's own memory, so a
        # worker without CACHE_STORE kept them where the API never reads (pilot, 12-18).
        def services(*names):
            merged = {}
            for name in names:
                for service, settings in yaml.safe_load((release.RELEASE/name).read_text())['services'].items():
                    merged.setdefault(service, {}).update({key: value for key, value in settings.items() if key != 'environment'})
                    merged[service].setdefault('environment', {}).update(settings.get('environment') or {})
            return merged

        merged = services('compose.yml', 'compose.adapters.yml')
        store = merged['api']['environment'].get('CACHE_STORE')
        self.assertEqual('database', store)
        workers = [name for name, service in merged.items() if service.get('image') == merged['api'].get('image')]
        self.assertIn('adapter-worker', workers)
        for name in workers:
            self.assertEqual(store, merged[name]['environment'].get('CACHE_STORE'), name)

    def test_mosquitto_is_the_broker_and_admin_has_no_public_port(self):
        services = yaml.safe_load((release.RELEASE/'compose.yml').read_text())['services']
        self.assertNotIn('emqx', services)
        self.assertNotIn('ports', services['broker-admin'])
        self.assertEqual(services['mqtt']['ports'], ['8883:8883'])
        self.assertFalse((release.RELEASE/'compose.mosquitto.yml').exists())
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.render()
            prometheus = yaml.safe_load((deployment.config/'prometheus.yml').read_text())
            probe = next(job for job in prometheus['scrape_configs'] if job['job_name'] == 'health')
            self.assertIn('http://broker-admin:8082/health/ready', probe['static_configs'][0]['targets'])
            self.assertIn('sync_interval: always', (deployment.config/'nats.conf').read_text())

    def test_mosquitto_backup_quiesces_adapter_and_broker(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.config.mkdir()
            with patch.object(deployment,'restic'), patch.object(deployment,'running',return_value=['mqtt','broker-admin','api']), patch.object(deployment,'compose') as compose, patch.object(deployment,'database_command',side_effect=RuntimeError('dump failed')), patch.object(release.time,'sleep'):
                with self.assertRaises(RuntimeError): deployment.backup('backup')
            self.assertEqual(compose.call_args_list[0].args, ('stop','caddy','simulator','gps-simulator','mqtt','broker-admin'))
            self.assertEqual(compose.call_args_list[-2].args, ('up','-d','--no-recreate','--wait','mqtt'))
            self.assertEqual(compose.call_args_list[-1].args, ('start','broker-admin','api'))

    def test_external_database_rejects_public_loopback_and_hostname_targets(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            for host in ('8.8.8.8', '127.0.0.1', '169.254.169.254', 'database.example.com', '', '::1'):
                deployment.env['DATABASE_HOST'] = host
                with self.subTest(host=host), self.assertRaises(ValueError):
                    deployment.validate_database_host()
            deployment.env['DATABASE_HOST'] = '10.78.0.2'
            deployment.validate_database_host()

    def test_external_database_uses_tunnel_and_disposable_client(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['DATABASE_HOST'] = '10.78.0.2'
            with patch.object(release, 'run', return_value=SimpleNamespace(stdout='[{"dev":"wg-elwids"}]')), patch.object(deployment, 'compose') as compose:
                deployment.database_ready()
                self.assertEqual(compose.call_args.args[:5], ('run', '--rm', '--no-deps', '-T', 'db-client'))
            with patch.object(release, 'run', return_value=SimpleNamespace(stdout='[{"dev":"eth0"}]')), patch.object(deployment, 'compose') as compose:
                with self.assertRaisesRegex(ValueError, 'WireGuard'):
                    deployment.database_ready()
                compose.assert_not_called()

    def test_external_restore_never_contacts_live_database(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['DATABASE_HOST'] = '10.78.0.2'
            with patch.object(deployment, 'compose') as compose, patch.object(deployment, 'restic') as restic:
                with self.assertRaisesRegex(ValueError, 'Remote database restore is disabled'):
                    deployment.restore('backup.env', 'latest', Path(temp)/'restore')
                compose.assert_not_called()
                restic.assert_not_called()

    def test_external_database_host_is_monitored_over_its_private_address(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['DATABASE_HOST'] = '10.78.0.2'
            deployment.render()
            prometheus = yaml.safe_load((deployment.config/'prometheus.yml').read_text())
            host = next(job for job in prometheus['scrape_configs'] if job['job_name'] == 'host')
            self.assertIn({'targets': ['10.78.0.2:9100'], 'labels': {'role': 'database'}}, host['static_configs'])

    def deployment(self, root):
        root = Path(root)
        values = release.read_env(release.RELEASE/'environment.example')
        values.update({key: 'a'*64 for key in release.SECRET_KEYS})
        values.update(DEVICE_BROKER_ADMIN_TOKEN='b'*64, MOSQUITTO_ADMIN_PASSWORD='c'*64, PASSKEYS_USER_HANDLE_SECRET=release.passkeys_secret())
        values.update(STATE_DIR=str(root/'state'), CONFIG_DIR=str(root/'private'), DOMAIN='staging.example.test', ACME_EMAIL='operator@example.test', MAIL_FROM_ADDRESS='app@example.test', MAIL_USERNAME='application', MAIL_PASSWORD='application-password', ALERT_EMAIL='operator@example.test')
        path = root/'environment'
        release.private_write(path, ''.join(k+'='+v+'\n' for k,v in values.items()))
        return release.Deployment(path, None)

    def test_domain_rename_keeps_previous_hostnames_working(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.render()
            self.assertEqual('', (deployment.config/'legacy.Caddyfile').read_text())
            self.assertEqual('', (deployment.config/'legacy-acme.Caddyfile').read_text())
            deployment.env.update(DOMAIN='example.test', LEGACY_DOMAIN='staging.example.test')
            deployment.render()
            redirects = (deployment.config/'legacy.Caddyfile').read_text()
            for host in ('app', 'admin', 'api', 'ops'):
                self.assertIn(f'{host}.staging.example.test {{\n    redir https://{host}.example.test{{uri}} 308', redirects)
            self.assertIn('http://mqtt.staging.example.test {', (deployment.config/'legacy-acme.Caddyfile').read_text())
            with patch.object(release, 'run') as run, patch.object(deployment, 'running', return_value=['caddy']):
                deployment.certificates(dry_run=True)
            args = run.call_args.args[0]
            self.assertEqual(['mqtt.example.test', 'mqtt.staging.example.test'], [args[i+1] for i, arg in enumerate(args) if arg == '-d'])
            self.assertIn('--expand', args)
            self.assertEqual('mqtt.example.test', args[args.index('--cert-name')+1])
            for invalid in ('example.test', 'not a domain'):
                deployment.env['LEGACY_DOMAIN'] = invalid
                with self.assertRaisesRegex(ValueError, 'LEGACY_DOMAIN'):
                    deployment.validate()
            caddy = yaml.safe_load((release.RELEASE/'compose.yml').read_text())['services']['caddy']['volumes']
            self.assertIn('${CONFIG_DIR:?}/legacy.Caddyfile:/etc/caddy/legacy.Caddyfile:ro', caddy)

    def test_portal_addresses_are_rendered_only_when_switched_on(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.render()
            self.assertEqual('', (deployment.config/'addresses.Caddyfile').read_text())
            self.assertEqual('', (deployment.config/'addresses-global.Caddyfile').read_text())
            deployment.env.update(PORTAL_ADDRESSES='on', PORTAL_ADDRESSES_TOKEN='ab'*32)
            deployment.render()
            site = (deployment.config/'addresses.Caddyfile').read_text()
            self.assertTrue(site.startswith('https:// {\n    tls {\n        on_demand\n    }'))
            self.assertIn('respond @internal 404', site)
            self.assertIn('reverse_proxy portal:80', site)
            ask = (deployment.config/'addresses-global.Caddyfile').read_text()
            self.assertIn('on_demand_tls {\n        ask http://api-web:80/api/internal/portal-addresses/ask?token={$PORTAL_ADDRESSES_TOKEN}', ask)
            # The token is read from Caddy's environment, never written to the config.
            self.assertNotIn('ab'*32, site + ask)
            for token in ('', 'short', 'zz'*32):
                deployment.env['PORTAL_ADDRESSES_TOKEN'] = token
                with self.assertRaisesRegex(ValueError, 'PORTAL_ADDRESSES_TOKEN'):
                    deployment.validate()
            deployment.env.update(PORTAL_ADDRESSES='yes', PORTAL_ADDRESSES_TOKEN='ab'*32)
            with self.assertRaisesRegex(ValueError, 'PORTAL_ADDRESSES must be on or off'):
                deployment.validate()
            compose = yaml.safe_load((release.RELEASE/'compose.yml').read_text())
            caddy = compose['services']['caddy']
            self.assertIn('${CONFIG_DIR:?}/addresses.Caddyfile:/etc/caddy/addresses.Caddyfile:ro', caddy['volumes'])
            self.assertIn('${CONFIG_DIR:?}/addresses-global.Caddyfile:/etc/caddy/addresses-global.Caddyfile:ro', caddy['volumes'])
            self.assertEqual('${PORTAL_ADDRESSES_TOKEN:-}', caddy['environment']['PORTAL_ADDRESSES_TOKEN'])
            self.assertEqual('api-web:80', compose['services']['portal']['environment']['API_UPSTREAM'])
            main = (release.RELEASE/'Caddyfile').read_text()
            self.assertIn('    import /etc/caddy/addresses-global.Caddyfile\n}', main)
            self.assertIn('\nimport /etc/caddy/addresses.Caddyfile\n', main)

    def test_portal_address_smoke_checks_an_unclaimed_name_from_inside(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env.update(PORTAL_ADDRESSES='on', PORTAL_ADDRESSES_TOKEN='ab'*32)
            answers = {'caddy': '  HTTP/1.1 404 Not Found\n', 'portal': 'window.__IOT_CONFIG__ = {"address":{"state":"not_in_use"}};\n', 'api': ''}
            answers['me'] = '  HTTP/1.1 421 Misdirected Request\n'
            def compose(*args, **kwargs):
                return subprocess.CompletedProcess(args, 0, stdout=answers['me' if '/api/v1/me' in str(args[-1]) else args[2]])
            with patch.object(deployment, 'compose', side_effect=compose) as called:
                deployment.smoke_portal_addresses()
                self.assertIn('domain=unclaimed-smoke-check.' + deployment.env['DOMAIN'], called.call_args_list[0].args[-1])
                self.assertNotIn('ab'*32, ' '.join(map(str, called.call_args_list[0].args)))
                self.assertIn('Host: unclaimed-smoke-check.' + deployment.env['DOMAIN'], called.call_args_list[1].args)
                # The API is asked as the page of an unclaimed name asks it, and a build that
                # does not serve portal addresses fails the check.
                self.assertIn('Origin: https://unclaimed-smoke-check.' + deployment.env['DOMAIN'], called.call_args_list[2].args[-1])
                answers['me'] = '  HTTP/1.1 501 Not Implemented\n'
                with self.assertRaisesRegex(RuntimeError, 'did not answer the page of an unclaimed name with 421'):
                    deployment.smoke_portal_addresses()
                answers['me'] = '  HTTP/1.1 421 Misdirected Request\n'
                answers['caddy'] = '  HTTP/1.1 200 OK\n'
                with self.assertRaisesRegex(RuntimeError, 'certificate question'):
                    deployment.smoke_portal_addresses()
                answers.update(caddy='  HTTP/1.1 404 Not Found\n', portal='window.__IOT_CONFIG__ = {};\n')
                with self.assertRaisesRegex(RuntimeError, 'as its own host'):
                    deployment.smoke_portal_addresses()

    def test_portal_address_smoke_checks_a_claimed_name_when_one_serves(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env.update(PORTAL_ADDRESSES='on', PORTAL_ADDRESSES_TOKEN='ab'*32)
            claimed = 'acme.' + deployment.env['DOMAIN']
            served = {'host': claimed, 'certificate_read': True, 'certificate_expires_at': '2999-01-01T00:00:00+00:00'}
            state = {'asked': '  HTTP/1.1 200 OK\n', 'config': 'window.__IOT_CONFIG__ = {"address":{"kind":"name","host":"' + claimed + '","state":"active"},"brand":null};\n'}
            def compose(*args, **kwargs):
                text = ' '.join(map(str, args))
                if args[2] == 'api':
                    return subprocess.CompletedProcess(args, 0, stdout=json.dumps(served) + '\n')
                if '/api/v1/me' in text:
                    return subprocess.CompletedProcess(args, 0, stdout='  HTTP/1.1 421 Misdirected Request\n')
                if 'unclaimed-smoke-check' in text:
                    return subprocess.CompletedProcess(args, 0, stdout='  HTTP/1.1 404 Not Found\n' if args[2] == 'caddy' else '{"address":{"state":"not_in_use"}}')
                return subprocess.CompletedProcess(args, 0, stdout=state['asked'] if args[2] == 'caddy' else state['config'])
            with patch.object(deployment, 'compose', side_effect=compose) as called:
                deployment.smoke_portal_addresses()
                self.assertIn('Host: ' + claimed, called.call_args_list[-1].args)
                served['certificate_expires_at'] = None
                with self.assertRaisesRegex(RuntimeError, 'served no certificate'):
                    deployment.smoke_portal_addresses()
                served['certificate_expires_at'] = '2020-01-01T00:00:00+00:00'
                with self.assertRaisesRegex(RuntimeError, 'has expired'):
                    deployment.smoke_portal_addresses()
                # A deployment with no proxy to ask checks the rest.
                served.update(certificate_read=False, certificate_expires_at=None)
                deployment.smoke_portal_addresses()
                state['asked'] = '  HTTP/1.1 404 Not Found\n'
                with self.assertRaisesRegex(RuntimeError, 'did not answer 200'):
                    deployment.smoke_portal_addresses()
                state.update(asked='  HTTP/1.1 200 OK\n', config='window.__IOT_CONFIG__ = {"address":{"state":"not_in_use"}};\n')
                with self.assertRaisesRegex(RuntimeError, 'did not start as the claimed name'):
                    deployment.smoke_portal_addresses()
                served['host'] = 'bad host;rm'
                with self.assertRaisesRegex(RuntimeError, 'invalid host'):
                    deployment.smoke_portal_addresses()

    def test_webhook_receiver_host_is_rendered_only_with_adapters(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.render()
            self.assertEqual('', (deployment.config/'webhooks.Caddyfile').read_text())
            deployment.env.update(IOT_WEBHOOK_PUBLIC_URL='https://hooks.staging.example.test', IOT_ADAPTERS_ENABLED='true')
            deployment.render()
            hooks = (deployment.config/'webhooks.Caddyfile').read_text()
            self.assertIn('hooks.staging.example.test {', hooks)
            self.assertIn('@ingest path /w/*', hooks)
            self.assertIn('reverse_proxy webhook-receiver:8095', hooks)
            deployment.env['IOT_WEBHOOK_PUBLIC_URL'] = 'http://hooks.staging.example.test'
            with self.assertRaisesRegex(ValueError, 'IOT_WEBHOOK_PUBLIC_URL'):
                deployment.render()

    def test_stream_budget_requires_headroom(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            self.assertEqual(deployment.nats_capacity(), 24<<30)
            deployment.env['IOT_NATS_STORE_MAX_BYTES'] = str(20<<30)
            with self.assertRaisesRegex(ValueError, '10%'):
                deployment.nats_capacity()
            deployment.env['IOT_NATS_STORE_MAX_BYTES'] = '-1'
            with self.assertRaisesRegex(ValueError, 'between'):
                deployment.nats_capacity()

    def test_release_monitoring_uses_staging_routes_and_separate_smtp(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env.update(ALERT_SMTP_USERNAME='alert-key', ALERT_SMTP_PASSWORD='alert-password')
            deployment.render()
            alert = yaml.safe_load((deployment.config/'alertmanager.yml').read_text())
            self.assertEqual(alert['global']['smtp_auth_username'], 'alert-key')
            self.assertEqual(alert['global']['smtp_auth_password'], 'alert-password')
            self.assertTrue(alert['global']['smtp_require_tls'])
            self.assertEqual(alert['route']['routes'][0]['repeat_interval'], '30m')
            rules = yaml.safe_load((deployment.config/'alerts.yml').read_text())
            names = {r['alert'] for g in rules['groups'] for r in g['rules']}
            actual = next(r['expr'] for g in rules['groups'] for r in g['rules'] if r['alert'] == 'TelemetryStalled')
            expected = yaml.safe_load((release.RELEASE/'monitoring/alerts.yml').read_text())
            expression = next(r['expr'] for g in expected['groups'] for r in g['rules'] if r['alert'] == 'TelemetryStalled')
            self.assertEqual(actual, expression)
            self.assertIn('iot_simulator_expected_devices > 0', actual)
            self.assertTrue({'BackupOverdue', 'StreamCapacityLow', 'MessagesDeadLettered', 'WorkerStalled', 'RestoreDrillOverdue'} <= names)
            self.assertNotIn('localhost', (deployment.config/'alerts.yml').read_text())
            self.assertNotIn('environment="local"', (deployment.config/'loki-rules/fake/errors.yml').read_text())
            dashboard = json.loads((deployment.config/'dashboards/platform.json').read_text())
            self.assertEqual(dashboard['uid'], 'iot-platform')
            self.assertNotIn('Mailpit', json.dumps(dashboard))
            self.assertEqual((deployment.config/'dashboards').stat().st_mode & 0o777, 0o755)
            deployment.env.update(ALERT_SMTP_USERNAME='', ALERT_SMTP_PASSWORD='', ALERT_FROM_ADDRESS='')
            deployment.render()
            alert = yaml.safe_load((deployment.config/'alertmanager.yml').read_text())
            self.assertEqual(alert['global']['smtp_auth_username'], 'application')
            self.assertEqual(alert['global']['smtp_from'], 'app@example.test')

    def test_webroot_dry_run_cleans_bootstrap_and_never_restarts_broker(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            with patch.object(deployment, 'running', return_value=[]), patch.object(deployment, 'compose', return_value=SimpleNamespace(stdout='a'*64)) as compose, patch.object(release, 'run') as run:
                deployment.certificates(dry_run=True)
            args = run.call_args_list[0].args[0]
            self.assertIn('--webroot', args)
            self.assertIn('--dry-run', args)
            self.assertNotIn('--dns-cloudflare', args)
            self.assertEqual(run.call_args_list[-1].args[0], ['docker', 'stop', 'a'*64])
            self.assertEqual(compose.call_count, 1)
            self.assertFalse((deployment.state/'mqtt-certs').exists())

    def test_webroot_failure_always_cleans_temporary_server(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            with patch.object(deployment, 'running', return_value=[]), patch.object(deployment, 'compose', return_value=SimpleNamespace(stdout='b'*64)), patch.object(release, 'run', side_effect=[RuntimeError('issuance failed'), None]) as run:
                with self.assertRaisesRegex(RuntimeError, 'issuance failed'):
                    deployment.certificates()
            self.assertEqual(run.call_args_list[-1].args[0], ['docker', 'stop', 'b'*64])

    @contextlib.contextmanager
    def renewing(self, temp):
        """A host whose Certbot has a certificate, and a broker (`broker['started']`, None
        while it is down) that `docker compose restart` starts again unless broker['fails']."""
        deployment = self.deployment(temp)
        live = Path(temp)/'live/mqtt.staging.example.test'
        live.mkdir(parents=True)
        for name in ('fullchain.pem', 'privkey.pem'):
            (live/name).write_text('first '+name)
        broker = {'started': None, 'fails': False, 'restarts': 0}
        def compose(*args, **kwargs):
            if args[0] == 'ps':
                return SimpleNamespace(stdout='0123456789ab\n')
            self.assertEqual(args, ('restart', 'mqtt'))
            if broker['fails']:
                raise RuntimeError('docker failed (exit 1)')
            broker.update(started=time.time(), restarts=broker['restarts']+1)
        def run(args, **kwargs):
            if args[:2] == ['docker', 'inspect']:
                started = datetime.fromtimestamp(broker['started'], timezone.utc)
                return SimpleNamespace(stdout=started.strftime('%Y-%m-%dT%H:%M:%S.%f')+'789Z\n')
        def path(value):
            return Path(temp)/'live' if str(value) == '/etc/letsencrypt/live' else Path(value)
        with patch.object(deployment, 'running', side_effect=lambda: ['caddy', *(['mqtt'] if broker['started'] else [])]), patch.object(deployment, 'compose', side_effect=compose), patch.object(release, 'run', side_effect=run), patch.object(release, 'Path', side_effect=path), patch.object(release.os, 'chown'):
            # A first installation has no broker yet; it reads the files when it starts.
            deployment.certificates()
            self.assertEqual('first privkey.pem', (deployment.state/'mqtt-certs/privkey.pem').read_text())
            for name in ('fullchain.pem', 'privkey.pem'):
                os.utime(deployment.state/'mqtt-certs'/name, (time.time()-120, time.time()-120))
            broker['started'] = time.time()-60
            yield deployment, live, broker

    def test_a_renewed_certificate_restarts_the_broker_until_it_has_been_restarted(self):
        with tempfile.TemporaryDirectory() as temp, self.renewing(temp) as (deployment, live, broker):
            self.assertEqual(0o640, (deployment.state/'mqtt-certs/privkey.pem').stat().st_mode & 0o777)
            deployment.certificates()
            self.assertEqual(0, broker['restarts'])
            for name in ('fullchain.pem', 'privkey.pem'):
                (live/name).write_text('renewed '+name)
            broker['fails'] = True
            for _ in range(2):
                with self.assertRaisesRegex(RuntimeError, 'docker failed'):
                    deployment.certificates()
            broker['fails'] = False
            deployment.certificates()
            self.assertEqual(1, broker['restarts'])
            deployment.certificates()
            self.assertEqual(1, broker['restarts'])

    def test_a_renewal_that_was_interrupted_is_finished_by_the_next(self):
        with tempfile.TemporaryDirectory() as temp, self.renewing(temp) as (deployment, live, broker):
            for name in ('fullchain.pem', 'privkey.pem'):
                (live/name).write_text('renewed '+name)
            # Stopped once both files were in place, before the restart.
            with patch.object(deployment, 'running', side_effect=[['caddy', 'mqtt'], SystemExit('Stopped')]):
                with self.assertRaises(SystemExit):
                    deployment.certificates()
            self.assertEqual('renewed privkey.pem', (deployment.state/'mqtt-certs/privkey.pem').read_text())
            # A nightly backup may start the broker before the next run, which then has nothing to do.
            before = broker['started']
            broker['started'] = time.time()
            deployment.certificates()
            self.assertEqual(0, broker['restarts'])
            broker['started'] = before
            deployment.certificates()
            self.assertEqual(1, broker['restarts'])

    def test_the_image_registry_script_restarts_docker_until_docker_knows_the_registry(self):
        script = Path(__file__).parent/'pilot/prepare_image_registry.py'
        with tempfile.TemporaryDirectory() as temp:
            (Path(temp)/'etc/docker').mkdir(parents=True)
            (Path(temp)/'etc/hosts').write_text('')
            docker = {'known': '', 'fails': True, 'restarts': 0}
            def run(args, **kwargs):
                if args[:2] == ['docker', 'info']:
                    return SimpleNamespace(returncode=0, stdout=docker['known'])
                if args == ['systemctl', 'restart', 'docker']:
                    if docker['fails']:
                        raise subprocess.CalledProcessError(1, args)
                    docker.update(known='{"elwids-registry.local":{"Secure":false}}', restarts=docker['restarts']+1)
                return SimpleNamespace(returncode=0)
            def prepare():
                with patch('pathlib.Path', side_effect=lambda value: Path(temp+value)), patch.object(subprocess, 'run', side_effect=run), contextlib.redirect_stdout(io.StringIO()):
                    runpy.run_path(str(script))
            for _ in range(2):
                with self.assertRaises(subprocess.CalledProcessError):
                    prepare()
            docker['fails'] = False
            prepare()
            prepare()
            self.assertEqual(1, docker['restarts'])
            self.assertEqual({'insecure-registries': ['elwids-registry.local']}, json.loads((Path(temp)/'etc/docker/daemon.json').read_text()))

    def test_monitoring_failure_withholds_external_heartbeat(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['MONITORING_HEARTBEAT_URL'] = 'https://heartbeat.example.test/private'
            with patch.object(deployment, 'compose', side_effect=RuntimeError('unhealthy')), patch.object(deployment, 'ping_heartbeat') as ping:
                with self.assertRaises(RuntimeError): deployment.monitoring_heartbeat()
                ping.assert_not_called()

    def test_a_host_without_an_outside_monitor_has_no_failing_heartbeat_timer(self):
        # The timer is on from the first installation, and the setting is empty until then.
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['MONITORING_HEARTBEAT_URL'] = ''
            with patch.object(deployment, 'compose') as compose, patch.object(release.urllib.request, 'urlopen') as urlopen, patch('sys.stderr', new_callable=io.StringIO) as said:
                deployment.monitoring_heartbeat()
            compose.assert_not_called()
            urlopen.assert_not_called()
            self.assertIn('MONITORING_HEARTBEAT_URL is not set', said.getvalue())

    def test_automation_worker_is_stopped_and_resumed_during_backup(self):
        compose = yaml.safe_load((release.RELEASE/'compose.yml').read_text())
        worker = compose['services']['automation-worker']
        self.assertEqual(worker['environment']['IOT_WORKER_NAME'], 'automation')
        self.assertIn('automation-worker', release.WRITERS)
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root/'private').mkdir()
            path = root/'env'
            release.private_write(path, f'STATE_DIR={temp}/state\nCONFIG_DIR={temp}/private\n')
            deployment = release.Deployment(path, None)
            calls = []
            def fail_dump(*args, **kwargs):
                calls.append(args)
                if args[0] == 'exec':
                    raise RuntimeError('dump failed')
            with patch.object(deployment, 'restic'), patch.object(deployment, 'running', return_value=['api', 'automation-worker', 'nats']), patch.object(deployment, 'compose', side_effect=fail_dump), patch.object(release.time, 'sleep'):
                with self.assertRaisesRegex(RuntimeError, 'dump failed'):
                    deployment.backup('private-env')
            self.assertTrue(any(call[0] == 'stop' and 'automation-worker' in call for call in calls))
            writers_stop = next(i for i, call in enumerate(calls) if call[0] == 'stop' and 'automation-worker' in call)
            self.assertLess(writers_stop, calls.index(('stop', 'nats')))
            self.assertEqual(calls[-2], ('up', '-d', '--no-recreate', '--wait', 'nats'))
            self.assertEqual(calls[-1], ('start', 'api', 'automation-worker'))

    def test_environment_is_literal_not_shell_code(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            path.write_text('KEY=$(touch /tmp/do-not-create)\nQUOTED="with spaces"\n')
            self.assertEqual(release.read_env(path), {"KEY": "$(touch /tmp/do-not-create)", "QUOTED": "with spaces"})

    def test_private_write_permissions_and_replacement(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"secret"
            release.private_write(path, "first")
            release.private_write(path, "second")
            self.assertEqual(path.read_text(), "second")
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)

    def test_runtime_starts_after_the_control_plane(self):
        services = yaml.safe_load((release.RELEASE/"compose.yml").read_text())["services"]
        self.assertTrue(services["runtime"]["environment"]["DEVICE_CONTROL_URL"].startswith("http://api-web/"))
        self.assertEqual(services["runtime"]["depends_on"], {"api-web": {"condition": "service_started"}})

    def test_connection_kits_ship_the_cas_the_runtime_trusts(self):
        services = yaml.safe_load((release.RELEASE/"compose.yml").read_text())["services"]
        trusted = services["runtime"]["environment"]["DEVICE_MQTT_CA_FILE"]
        for name in ("api", "default-worker"):
            self.assertEqual(services[name]["environment"]["DEVICE_MQTT_CA_FILE"], trusted)

    def test_release_exposes_only_ingress_and_mqtt(self):
        compose = yaml.safe_load((release.RELEASE/"compose.yml").read_text())
        public = {key: value["ports"] for key, value in compose["services"].items() if value.get("ports")}
        self.assertEqual(public, {"caddy": ["80:80", "443:443"], "mqtt": ["8883:8883"]})
        self.assertNotIn("build", compose["services"]["api"])
        self.assertEqual(compose["services"]["api"]["environment"]["APP_DEBUG"], "false")
        self.assertEqual(compose["services"]["migrate"]["restart"], "no")
        self.assertEqual(compose["services"]["simulator"]["profiles"], ["demo"])

    def test_the_installed_source_is_readable_by_the_containers_that_mount_it(self):
        # Grafana (uid 472) reads its provisioning directory from the installed source.
        # Unpacked under ship's umask 077, every directory was 0700 and Grafana could not.
        mounts = set()
        for name in ("compose.yml", "compose.adapters.yml", "compose.database.yml", "compose.external-db.yml"):
            for service in yaml.safe_load((release.RELEASE/name).read_text())["services"].values():
                for volume in service.get("volumes", []):
                    source = volume.split(":")[0] if isinstance(volume, str) else volume.get("source", "")
                    if source.startswith("."):
                        mounts.add((release.RELEASE/source).resolve().relative_to(release.ROOT))
        self.assertIn(Path("deploy/monitoring/local/grafana/provisioning"), mounts)
        with tempfile.TemporaryDirectory() as temp:
            archive, installed = Path(temp)/"source.tar.gz", Path(temp)/"source"
            subprocess.run(["git", "archive", "--format=tar.gz", "-o", archive, "HEAD"], cwd=release.ROOT, check=True)
            installed.mkdir(mode=0o700)
            umask = os.umask(0o077)
            try:
                ship.unpack(archive, installed)
            finally:
                os.umask(umask)
            for mount in mounts:
                self.assertTrue((installed/mount).exists(), f"{mount} is mounted but not in the source")
            for path in [installed, *installed.rglob("*")]:
                expected = {"0o755"} if path.is_dir() else {"0o644", "0o755"}
                self.assertIn(oct(path.stat().st_mode & 0o777), expected, path.relative_to(installed))

    def test_restore_refuses_nonempty_state_before_touching_docker(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            state = root/"state"
            state.mkdir()
            (state/"valuable").write_text("preserve")
            env = root/"env"
            env.write_text(f"STATE_DIR={state}\nCONFIG_DIR={root}/private\n")
            deployment = release.Deployment(env, None)
            with patch.object(deployment, "compose") as compose:
                with self.assertRaisesRegex(ValueError, "empty"):
                    deployment.restore(None, "snapshot", root/"restored")
                compose.assert_not_called()

    def test_restore_accepts_the_host_the_playbook_prepares_and_no_used_one(self):
        # deploy/ansible/host.yml mounts a new filesystem for the logs in the state directory.
        playbook = yaml.safe_load((release.ROOT/'deploy/ansible/host.yml').read_text())[0]['tasks']
        self.assertIn('/srv/iot/state/loki', [task.get('ansible.builtin.file', {}).get('path') for task in playbook])
        for logs, others, accepted in (([], [], True), (['lost+found'], [], True), (['lost+found', 'chunks'], [], False), (['lost+found'], ['postgres'], False)):
            with self.subTest(logs=logs, others=others), tempfile.TemporaryDirectory() as temp:
                deployment = self.deployment(temp)
                for name in ('loki', *('loki/'+name for name in logs), *others):
                    (deployment.state/name).mkdir(parents=True)
                with patch.object(deployment, 'restic', side_effect=RuntimeError('reached the backup')):
                    with self.assertRaisesRegex(*((RuntimeError, 'reached the backup') if accepted else (ValueError, 'empty'))):
                        deployment.restore(None, 'snapshot', Path(temp)/'restored')

    def test_passport_keys_are_added_once_and_survive_quoting(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            release.private_write(path, "DOMAIN=example.com\n")
            self.assertTrue(release.add_passport_keys(path))
            first = release.read_env(path)
            self.assertTrue(first["PASSPORT_PRIVATE_KEY"].startswith("-----BEGIN PRIVATE KEY-----\n"))
            self.assertTrue(first["PASSPORT_PUBLIC_KEY"].startswith("-----BEGIN PUBLIC KEY-----\n"))
            self.assertEqual(first["DOMAIN"], "example.com")
            self.assertFalse(release.add_passport_keys(path))
            self.assertEqual(release.read_env(path), first)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)

    def test_docker_run_environment_passes_multi_line_values_exactly(self):
        key = "-----BEGIN PRIVATE KEY-----\nMIIE\n-----END PRIVATE KEY-----\n"
        arguments, environment = release.docker_run_environment({"PASSPORT_PRIVATE_KEY": key, "DB_HOST": "db"})
        self.assertEqual(["-e", "PASSPORT_PRIVATE_KEY", "-e", "DB_HOST"], arguments)
        self.assertEqual(key, environment["PASSPORT_PRIVATE_KEY"])
        self.assertEqual("db", environment["DB_HOST"])
        self.assertIn("PATH", environment)

    def test_a_lone_passport_key_is_never_regenerated(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            release.private_write(path, 'PASSPORT_PUBLIC_KEY="kept"\n')
            with self.assertRaisesRegex(ValueError, "Only one Passport key"):
                release.add_passport_keys(path)

    def test_push_keys_are_a_base64url_p256_pair(self):
        keys = release.webpush_keys("ops@example.com")
        self.assertRegex(keys["WEBPUSH_VAPID_PUBLIC_KEY"], r"^[A-Za-z0-9_-]{87}$")
        self.assertRegex(keys["WEBPUSH_VAPID_PRIVATE_KEY"], r"^[A-Za-z0-9_-]{43}$")
        # The public half is an uncompressed point: 0x04 then 64 bytes.
        public = base64.urlsafe_b64decode(keys["WEBPUSH_VAPID_PUBLIC_KEY"] + "=")
        self.assertEqual((65, 4), (len(public), public[0]))
        self.assertEqual("mailto:ops@example.com", keys["WEBPUSH_VAPID_SUBJECT"])
        self.assertEqual("", release.webpush_keys()["WEBPUSH_VAPID_SUBJECT"])
        self.assertNotEqual(keys["WEBPUSH_VAPID_PRIVATE_KEY"], release.webpush_keys()["WEBPUSH_VAPID_PRIVATE_KEY"])

    def test_push_keys_are_added_once_and_never_replaced(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            # environment.example leaves the keys empty; the command fills those lines.
            release.private_write(path, 'DOMAIN=example.com\nACME_EMAIL=ops@example.com\nWEBPUSH_VAPID_PUBLIC_KEY=\nWEBPUSH_VAPID_PRIVATE_KEY=\nWEBPUSH_VAPID_SUBJECT=\n')
            self.assertTrue(release.add_webpush_keys(path))
            first = release.read_env(path)
            self.assertRegex(first["WEBPUSH_VAPID_PUBLIC_KEY"], r"^[A-Za-z0-9_-]{87}$")
            self.assertEqual("mailto:ops@example.com", first["WEBPUSH_VAPID_SUBJECT"])
            self.assertEqual("example.com", first["DOMAIN"])
            self.assertEqual(1, path.read_text().count("WEBPUSH_VAPID_PUBLIC_KEY="))
            self.assertFalse(release.add_webpush_keys(path))
            self.assertEqual(release.read_env(path), first)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)

    def test_push_keys_keep_a_subject_the_operator_set(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            release.private_write(path, 'ACME_EMAIL=ops@example.com\nWEBPUSH_VAPID_SUBJECT="mailto:alerts@example.com"\n')
            self.assertTrue(release.add_webpush_keys(path))
            self.assertEqual("mailto:alerts@example.com", release.read_env(path)["WEBPUSH_VAPID_SUBJECT"])

    def test_an_empty_push_subject_names_the_acme_contact_at_deploy(self):
        with tempfile.TemporaryDirectory() as temp:
            # `init` writes an empty subject; the operator fills ACME_EMAIL afterwards.
            self.assertEqual('mailto:operator@example.test', self.deployment(temp).env['WEBPUSH_VAPID_SUBJECT'])
            path = Path(temp)/'environment'
            path.write_text(path.read_text()+'WEBPUSH_VAPID_SUBJECT="mailto:alerts@example.test"\n')
            self.assertEqual('mailto:alerts@example.test', release.Deployment(path, None).env['WEBPUSH_VAPID_SUBJECT'])

    def test_a_lone_push_key_is_never_regenerated(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            release.private_write(path, 'WEBPUSH_VAPID_PUBLIC_KEY="kept"\n')
            with self.assertRaisesRegex(ValueError, "Only one push key"):
                release.add_webpush_keys(path)

    def test_push_keys_are_both_or_neither(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['APP_KEY'] = 'base64:'+'a'*44
            # Without keys push is only off: validation goes on to the missing manifest.
            with self.assertRaisesRegex(ValueError, 'release manifest'):
                deployment.validate()
            keys = release.webpush_keys()
            deployment.env['WEBPUSH_VAPID_PUBLIC_KEY'] = keys['WEBPUSH_VAPID_PUBLIC_KEY']
            with self.assertRaisesRegex(ValueError, 'Only one push key'):
                deployment.validate()
            deployment.env['WEBPUSH_VAPID_PRIVATE_KEY'] = 'not-a-key'
            with self.assertRaisesRegex(ValueError, 'base64url P-256 pair'):
                deployment.validate()
            deployment.env.update(keys)
            with self.assertRaisesRegex(ValueError, 'release manifest'):
                deployment.validate()

    def test_what_a_failed_command_said_is_kept_privately_and_never_printed(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            secret = 'f'*64
            def migrate(_deployment, _args):
                release.run(['sh', '-c', 'echo "applying 7"; echo "ERROR: password \'$1\' is refused" >&2; exit 3', 'sh', secret], stdout=subprocess.DEVNULL)
            with patch.object(release, 'operate', side_effect=migrate), patch.object(release.sys, 'argv', ['manage.py', 'deploy', '--env', str(deployment.env_path)]):
                with self.assertRaises(RuntimeError) as raised:
                    release.main()
            kept = deployment.config/'failed-deploy.log'
            self.assertIn(str(kept), str(raised.exception))
            self.assertIn('sh failed (exit 3)', str(raised.exception))
            self.assertNotIn(secret, ''.join(traceback.format_exception(raised.exception)))
            self.assertEqual(kept.stat().st_mode & 0o777, 0o600)
            self.assertIn("applying 7", kept.read_text())
            self.assertIn("password '"+secret+"' is refused", kept.read_text())

    def test_every_failure_of_a_backup_is_kept(self):
        with tempfile.TemporaryDirectory() as temp:
            with self.assertRaisesRegex(RuntimeError, r'sh failed \(exit 2\); .*failed-backup.log'):
                with release.keeping_output(Path(temp), 'backup'):
                    try:
                        release.run(['sh', '-c', 'echo the dump has no space left >&2; exit 1'])
                    finally:
                        release.run(['sh', '-c', 'echo NATS is not healthy >&2; exit 2'])
            kept = (Path(temp)/'failed-backup.log').read_text()
            self.assertLess(kept.index('the dump has no space left'), kept.index('NATS is not healthy'))

    def test_a_failure_that_cannot_be_kept_is_still_the_one_reported(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(release, 'private_write', side_effect=OSError('No space left on device')):
            with self.assertRaisesRegex(RuntimeError, r'^sh failed \(exit 1\)$'):
                with release.keeping_output(Path(temp), 'backup'):
                    release.run(['sh', '-c', 'exit 1'])

    def test_passkeys_secret_is_64_random_bytes(self):
        secret = release.passkeys_secret()
        self.assertRegex(secret, r"^[A-Za-z0-9+/]{86}==$")
        self.assertEqual(64, len(base64.b64decode(secret)))
        self.assertNotEqual(secret, release.passkeys_secret())

    def test_passkeys_secret_is_added_once_and_never_replaced(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/'environment'
            release.private_write(path, 'DOMAIN=example.com\nPASSKEYS_USER_HANDLE_SECRET=\n')
            self.assertTrue(release.add_passkeys_secret(path))
            first = release.read_env(path)['PASSKEYS_USER_HANDLE_SECRET']
            self.assertRegex(first, r"^[A-Za-z0-9+/]{86}==$")
            self.assertEqual(1, path.read_text().count('PASSKEYS_USER_HANDLE_SECRET='))
            self.assertFalse(release.add_passkeys_secret(path))
            self.assertEqual(first, release.read_env(path)['PASSKEYS_USER_HANDLE_SECRET'])
            self.assertEqual('0o600', oct(path.stat().st_mode & 0o777))

    def test_validation_needs_a_generated_passkeys_secret(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['APP_KEY'] = 'base64:'+'a'*44
            with self.assertRaisesRegex(ValueError, 'release manifest'):
                deployment.validate()
            for value in ('', 'short', 'a'*88):
                deployment.env['PASSKEYS_USER_HANDLE_SECRET'] = value
                with self.assertRaisesRegex(ValueError, 'manage.py passkeys-secret'):
                    deployment.validate()

    def test_the_first_deploy_with_passkeys_generates_the_secret_and_later_ones_keep_it(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            path = deployment.env_path
            path.write_text(''.join(line+'\n' for line in path.read_text().splitlines() if not line.startswith('PASSKEYS_USER_HANDLE_SECRET=')))
            deployment = release.Deployment(path, None)
            with patch.object(deployment, 'validate', side_effect=ValueError('stop')):
                with self.assertRaisesRegex(ValueError, 'stop'):
                    deployment.deploy(None)
            secret = release.read_env(path)['PASSKEYS_USER_HANDLE_SECRET']
            self.assertEqual(secret, deployment.env['PASSKEYS_USER_HANDLE_SECRET'])
            again = release.Deployment(path, None)
            with patch.object(again, 'validate', side_effect=ValueError('stop')):
                with self.assertRaisesRegex(ValueError, 'stop'):
                    again.deploy(None)
            self.assertEqual(secret, release.read_env(path)['PASSKEYS_USER_HANDLE_SECRET'])

    def test_a_deploy_generates_missing_signing_keys_and_later_ones_keep_them(self):
        def deploy(path):
            deployment = release.Deployment(path, None)
            with patch.object(deployment, 'validate', side_effect=ValueError('stop')):
                with self.assertRaisesRegex(ValueError, 'stop'):
                    deployment.deploy(None)
            return {key: deployment.env.get(key) for key in release.PASSPORT_KEYS}
        with tempfile.TemporaryDirectory() as temp:
            path = self.deployment(temp).env_path
            before = release.read_env(path)
            self.assertFalse(any(before.get(key) for key in release.PASSPORT_KEYS))
            first = deploy(path)
            self.assertTrue(first['PASSPORT_PRIVATE_KEY'].startswith('-----BEGIN PRIVATE KEY-----'))
            # The rest of the file is as it was, and a second deploy keeps the pair.
            self.assertEqual({**before, **first}, release.read_env(path))
            self.assertEqual(first, deploy(path))
            self.assertEqual({**before, **first}, release.read_env(path))
        # Half a pair is a mistake to repair, never a reason for a new one.
        with tempfile.TemporaryDirectory() as temp:
            path = self.deployment(temp).env_path
            with path.open('a') as file: file.write('PASSPORT_PUBLIC_KEY="kept"\n')
            before = path.read_text()
            with self.assertRaisesRegex(ValueError, 'Only one Passport key'):
                release.Deployment(path, None).deploy(None)
            self.assertEqual(before, path.read_text())

    def test_restore_refuses_a_different_passkeys_secret(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.images = {'images': {}}
            original = release.read_env(deployment.env_path)
            original['PASSKEYS_USER_HANDLE_SECRET'] = release.passkeys_secret()

            def restic(_backup_env, *args, **_kwargs):
                checkpoint = Path(args[args.index('--target')+1])/'checkpoint'
                checkpoint.mkdir()
                (checkpoint/'checkpoint.json').write_text('{"quiesced": true}')
                (checkpoint/'release.json').write_text('{"images": {}}')
                (checkpoint/'environment').write_text(''.join(k+'='+json.dumps(v)+'\n' for k, v in original.items()))

            with patch.object(deployment, 'restic', side_effect=restic), patch.object(deployment, 'compose') as compose:
                with self.assertRaisesRegex(ValueError, 'backed-up passkeys secret'):
                    deployment.restore(None, 'snapshot', Path(temp)/'restored')
                compose.assert_not_called()

    def test_passkeys_are_bound_to_the_parent_domain(self):
        environment = yaml.safe_load((release.RELEASE/'compose.yml').read_text())['x-api-env']
        self.assertEqual('${DOMAIN}', environment['PASSKEYS_RP_ID'])
        self.assertEqual('${PASSKEYS_USER_HANDLE_SECRET:?}', environment['PASSKEYS_USER_HANDLE_SECRET'])
        self.assertIn('PASSKEYS_USER_HANDLE_SECRET', release.read_env(release.RELEASE/'environment.example'))

    def test_agent_access_needs_passport_keys(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['APP_KEY'] = 'base64:'+'a'*44
            # Validation stops at the missing release manifest once every earlier check passes.
            with self.assertRaisesRegex(ValueError, 'release manifest'):
                deployment.validate()
            for switch in ('IOT_AGENTS_ENABLED', 'IOT_SIGN_IN_APPLICATIONS_ENABLED'):
                deployment.env[switch] = 'true'
                with self.assertRaisesRegex(ValueError, 'without Passport keys'):
                    deployment.validate()
                deployment.env[switch] = 'false'
            deployment.env.update(IOT_AGENTS_ENABLED='true', IOT_SIGN_IN_APPLICATIONS_ENABLED='true')
            deployment.env.update(release.passport_keys())
            with self.assertRaisesRegex(ValueError, 'release manifest'):
                deployment.validate()

    def test_api_web_serves_agent_discovery_but_still_hides_dotfiles(self):
        config = (release.ROOT/'deploy/docker/api/nginx.release.conf').read_text()
        self.assertIn('location ~ /\\.(?!well-known/) { deny all; }', config)

    def test_smoke_checks_agent_discovery_only_when_agents_are_on(self):
        class Ok:
            status = 200
            def __enter__(self): return self
            def __exit__(self, *args): return False
            def read(self): return b'{"name": "IoT OS"}'
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            discovery = 'https://api.staging.example.test/.well-known/oauth-protected-resource/mcp'
            # The API says whether they are on: the environment file has only the starting value.
            deployment.env['IOT_AGENTS_ENABLED'] = 'true'
            says = lambda line: MagicMock(stdout='starting\n'+line+'\n')
            with patch.object(release.urllib.request, 'urlopen', return_value=Ok()) as opened, patch.object(deployment, 'api_command', return_value=says('IOT-RELEASE-PROBE {"config": [false]}')) as asked:
                deployment.smoke()
                command, request = asked.call_args.args
                self.assertEqual('deployment:probe', command)
                self.assertEqual({'config': [['agents.enabled', True]]}, json.loads(base64.b64decode(request.removeprefix('--request='))))
                self.assertNotIn(discovery, [call.args[0] for call in opened.call_args_list])
                # The installed app's manifest (spec 033) is always checked.
                self.assertIn('https://app.staging.example.test/manifest.webmanifest', [call.args[0] for call in opened.call_args_list])
                deployment.env['IOT_AGENTS_ENABLED'] = 'false'
                asked.return_value = says('IOT-RELEASE-PROBE {"config": [true]}')
                deployment.smoke()
                self.assertIn(discovery, [call.args[0] for call in opened.call_args_list])
                asked.return_value = says('nothing')
                with self.assertRaisesRegex(RuntimeError, 'did not say whether agents.enabled'):
                    deployment.smoke()

    def smoke(self, answers):
        """Runs the smoke check on a clock of its own; `answers` says what each request meets:
        an error to raise, or a page's status and body. The last one repeats."""
        now = [0.0]
        def urlopen(url, timeout):
            now[0] += 1
            answer = answers.pop(0) if len(answers) > 1 else answers[0]
            if isinstance(answer, Exception):
                raise answer
            response = MagicMock(status=answer[0])
            response.__enter__.return_value = response
            response.read.return_value = answer[1]
            return response
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            with patch.object(deployment, 'setting_is', return_value=False), patch.object(release.urllib.request, 'urlopen', side_effect=urlopen), patch.object(release.time, 'monotonic', side_effect=lambda: now[0]), patch.object(release.time, 'sleep', side_effect=lambda seconds: now.__setitem__(0, now[0]+seconds)):
                deployment.smoke()

    def test_smoke_waits_for_a_proxy_that_is_still_starting(self):
        # The deploy has just recreated it, and a first one has yet to get its certificates.
        manifest = (200, b'{"name": "IoT OS"}')
        for early in (release.urllib.error.URLError(ConnectionRefusedError(111, 'Connection refused')), release.urllib.error.HTTPError('https://app.staging.example.test/', 502, 'Bad Gateway', {}, None), TimeoutError('timed out')):
            with self.subTest(type(early).__name__):
                self.smoke([early, early, manifest])

    def test_smoke_says_what_is_broken_when_it_stays_broken(self):
        for answer, said in ((release.urllib.error.URLError(ConnectionRefusedError(111, 'Connection refused')), 'Connection refused'), (release.urllib.error.HTTPError('https://app.staging.example.test/', 502, 'Bad Gateway', {}, None), '502')):
            with self.subTest(said):
                with self.assertRaisesRegex(RuntimeError, 'https://app.staging.example.test/: .*'+said):
                    self.smoke([answer])
        # The portal answering its page for the manifest.
        with self.assertRaisesRegex(RuntimeError, 'the portal manifest'):
            self.smoke([(200, b'<!doctype html>')])

    def test_a_deployment_the_public_cannot_reach_stays_incomplete(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.release_text = '{}'
            (deployment.state/'mqtt-certs').mkdir(parents=True)
            (deployment.state/'mqtt-certs/fullchain.pem').write_text('certificate')
            deployment.config.mkdir()
            with contextlib.ExitStack() as patches:
                for name in ('validate', 'render', 'layout', 'restic', 'compose', 'broker_init', 'database_ready', 'database_command', 'claim', 'wait'):
                    patches.enter_context(patch.object(deployment, name))
                patches.enter_context(patch.object(deployment, 'smoke', side_effect=RuntimeError('Public HTTPS smoke check failed')))
                with self.assertRaisesRegex(RuntimeError, 'smoke check failed'):
                    deployment.deploy('backup-env')
            self.assertTrue((deployment.config/'DEPLOYMENT_INCOMPLETE').exists())
            self.assertFalse((deployment.config/'current-release.json').exists())

    def test_production_refuses_demo_configuration(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"env"
            release.private_write(path, f"STATE_DIR={temp}/state\nCONFIG_DIR={temp}/private\nDEVICE_BROKER_ADMIN_TOKEN={'b'*64}\nMOSQUITTO_ADMIN_PASSWORD={'c'*64}\nDEPLOY_ENVIRONMENT=production\nIOT_STAGING_DEMO_ENABLED=true\n")
            with self.assertRaisesRegex(ValueError, "disable demo"):
                release.Deployment(path, None).validate()

    def test_failed_remote_preflight_does_not_stop_services(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/'env'
            release.private_write(path, f'STATE_DIR={temp}/state\nCONFIG_DIR={temp}/private\n')
            deployment = release.Deployment(path, None)
            with patch.object(deployment, 'restic', side_effect=RuntimeError('offline')), patch.object(deployment, 'compose') as compose:
                with self.assertRaisesRegex(RuntimeError, 'offline'):
                    deployment.backup('private-env')
                compose.assert_not_called()

    def test_backup_failure_resumes_only_previously_running_services(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root/'private').mkdir()
            path = root/'env'
            release.private_write(path, f'STATE_DIR={temp}/state\nCONFIG_DIR={temp}/private\n')
            deployment = release.Deployment(path, None)
            calls = []
            def compose(*args, **kwargs):
                calls.append(args)
                if args[0] == 'exec':
                    raise RuntimeError('dump failed')
            with patch.object(deployment, 'restic'), patch.object(deployment, 'running', return_value=['api','runtime','nats']), patch.object(deployment, 'compose', side_effect=compose), patch.object(release.time, 'sleep'):
                with self.assertRaisesRegex(RuntimeError, 'dump failed'):
                    deployment.backup('private-env')
            self.assertEqual(calls[-2], ('up','-d','--no-recreate','--wait','nats'))
            self.assertEqual(calls[-1], ('start','api','runtime'))
            self.assertEqual(list((root/'private').glob('checkpoint-*')), [])

    def backup_events(self, temp, fail=(), terminate=(), by=signal.SIGTERM, **backup):
        """Runs a backup with every outside call recorded in order; `fail` names the steps
        that raise, `terminate` those during which the process is sent `by`."""
        deployment = self.deployment(temp)
        deployment.config.mkdir()
        (deployment.state/'metrics').mkdir(parents=True)
        deployment.env['IOT_ADAPTERS_ENABLED'] = 'true'
        events = []
        def step(name):
            events.append(name)
            if name in terminate:
                signal.pthread_kill(threading.main_thread().ident, by)
            if name in fail:
                raise RuntimeError(name+' failed')
        def compose(*args, **kwargs):
            step(' '.join(args) if kwargs.get('start_new_session') and args[0] == 'stop' else ' '.join(args[:2]))
        def restic(_backup_env, command, *args, **kwargs):
            if command not in ('unlock', 'snapshots'):
                step('restic '+command)
        def run(args, **kwargs):
            if args[0] == 'docker':
                step('docker '+args[1])
        with patch.object(deployment, 'compose', side_effect=compose), patch.object(deployment, 'restic', side_effect=restic), patch.object(release, 'run', side_effect=run), patch.object(deployment, 'database_command', side_effect=lambda *args, **kwargs: step('dump')), patch.object(deployment, 'running', return_value=['nats', 'api']), patch.object(deployment, 'adapter_containers', return_value=['tenant-runtime']), patch.object(deployment, 'ping_heartbeat') as ping, patch.object(release.shutil, 'copy2'), patch.object(release.time, 'sleep'):
            # Stands in for the default, which would end the test run.
            ignore = lambda *_: None
            previous = signal.signal(by, ignore)
            try:
                deployment.release_text = '{}'
                deployment.backup('private-env', **backup)
                error = None
            except (RuntimeError, SystemExit) as raised:
                error = str(raised)
            finally:
                self.assertIs(signal.signal(by, previous), ignore)
        self.assertEqual(list(deployment.config.glob('checkpoint-*')), [])
        return events, error, ping.called, (deployment.state/'metrics/backup.prom').exists()

    def test_backup_resumes_the_platform_before_the_upload_and_prune(self):
        with tempfile.TemporaryDirectory() as temp:
            events, error, pinged, measured = self.backup_events(temp)
        self.assertEqual((error, pinged, measured), (None, True, True))
        self.assertEqual(events[-5:], ['up -d', 'start api', 'docker start', 'restic backup', 'restic forget'])

    def test_a_deploy_checkpoint_is_uploaded_before_anything_writes_again(self):
        with tempfile.TemporaryDirectory() as temp:
            events, error, _, _ = self.backup_events(temp, resume_first=False)
        self.assertIsNone(error)
        self.assertEqual(events[-5:], ['restic backup', 'restic forget', 'up -d', 'start api', 'docker start'])

    def test_a_failed_restart_still_resumes_tenants_uploads_and_removes_the_checkpoint(self):
        for failing in ('up -d', 'start api', 'docker start'):
            with self.subTest(failing), tempfile.TemporaryDirectory() as temp:
                events, error, pinged, measured = self.backup_events(temp, fail=(failing,))
                self.assertEqual((error, pinged, measured), (failing+' failed', False, True))
                self.assertIn('docker start', events)
                self.assertEqual(events[-2:], ['restic backup', 'restic forget'])

    def test_a_failed_restart_is_reported_when_the_upload_fails_too(self):
        with tempfile.TemporaryDirectory() as temp, contextlib.redirect_stderr(io.StringIO()) as printed:
            _, error, _, _ = self.backup_events(temp, fail=('start api', 'restic backup'))
        self.assertEqual(error, 'restic backup failed')
        self.assertIn('Services did not restart: start api failed', printed.getvalue())

    def test_a_terminated_backup_restarts_the_platform_and_removes_the_checkpoint(self):
        restarted = ['up -d', 'start api', 'docker start']
        for during, backup in (('dump', {}), ('up -d', {}), ('restic backup', {}), ('restic backup', {'resume_first': False})):
            with self.subTest(during=during, **backup), tempfile.TemporaryDirectory() as temp:
                events, error, pinged, _ = self.backup_events(temp, terminate=(during,), **backup)
                self.assertEqual((error, pinged), ('Stopped by SIGTERM', False))
                self.assertEqual([event for event in events if event in restarted], restarted)
                # Nothing new is started once the process is asked to stop.
                self.assertNotIn('restic forget', events)
                self.assertEqual('restic backup' in events, during == 'restic backup')

    def test_ctrl_c_and_a_closed_terminal_end_a_backup_the_same_way(self):
        for by in (signal.SIGINT, signal.SIGHUP):
            for during in ('stop api', 'up -d'):
                with self.subTest(by=by.name, during=during), tempfile.TemporaryDirectory() as temp:
                    events, error, _, _ = self.backup_events(temp, terminate=(during,), by=by)
                    self.assertEqual(error, 'Stopped by '+by.name)
                    self.assertEqual(events[-3:], ['up -d', 'start api', 'docker start'])

    def test_a_stop_cut_short_is_waited_for_before_the_restart(self):
        with tempfile.TemporaryDirectory() as temp:
            events, _, _, _ = self.backup_events(temp, terminate=('stop nats',))
        self.assertEqual(events[events.index('stop nats')+1:], ['stop nats api', 'docker stop', 'up -d', 'start api', 'docker start'])

    def test_a_backup_stopped_early_leaves_what_it_had_not_stopped_alone(self):
        with tempfile.TemporaryDirectory() as temp:
            events, _, _, _ = self.backup_events(temp, terminate=('stop caddy',))
        # Neither the API nor NATS had been asked to stop, so neither is.
        self.assertEqual(events[events.index('stop caddy')+1:], ['docker stop', 'up -d', 'start api', 'docker start'])

    def test_a_failed_upload_leaves_the_platform_running_and_no_checkpoint(self):
        with tempfile.TemporaryDirectory() as temp:
            events, error, pinged, measured = self.backup_events(temp, fail=('restic backup',))
        self.assertEqual((error, pinged, measured), ('restic backup failed', False, False))
        self.assertLess(events.index('docker start'), events.index('restic backup'))

    def hold_operation_lock(self, deployment, seconds):
        deployment.config.mkdir(parents=True, exist_ok=True)
        holder = (deployment.config/'operation.lock').open('w')
        fcntl.flock(holder, fcntl.LOCK_EX)
        threading.Timer(seconds, holder.close).start()

    def test_operation_lock_fails_without_a_wait_and_waits_when_asked(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            self.hold_operation_lock(deployment, 0.5)
            with self.assertRaisesRegex(BlockingIOError, 'Another release operation holds the lock'):
                with deployment.lock():
                    pass
            with deployment.lock(5):
                pass

    def test_scheduled_commands_wait_for_a_timer_that_holds_the_lock(self):
        # The pilot's backup and metrics timers lost this race to the notification
        # reconciler whenever systemd started them in the same second.
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            for command in ('metrics', 'backup'):
                self.hold_operation_lock(deployment, 0.5)
                argv = ['manage.py', command, '--env', str(deployment.env_path), '--backup-env', 'private-env']
                with patch.object(release.sys, 'argv', argv), patch.object(release.os, 'umask'), patch.object(release.Deployment, 'backup') as backup:
                    release.main()
                if command == 'backup':
                    backup.assert_called_once_with('private-env')
            self.assertTrue((deployment.state/'metrics/containers.prom').is_file())

    def test_new_environments_get_generated_mosquitto_secrets(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/'environment'
            with patch.object(release.sys, 'argv', ['manage.py', 'init', '--env', str(path)]), patch.object(release.os, 'umask'):
                release.main()
            values = release.read_env(path)
            for key in release.BROKER_KEYS:
                self.assertRegex(values[key], r'^[a-f0-9]{64}$')
            self.assertFalse(any('EMQX' in key or key == 'DEVICE_BROKER_PROVIDER' for key in values))
            # Push alerts (spec 033) are on from the first deploy.
            self.assertRegex(values['WEBPUSH_VAPID_PUBLIC_KEY'], r'^[A-Za-z0-9_-]{87}$')
            self.assertRegex(values['WEBPUSH_VAPID_PRIVATE_KEY'], r'^[A-Za-z0-9_-]{43}$')

    def test_an_environment_still_on_emqx_is_refused(self):
        # ADR-019: deploying over EMQX would start an empty Mosquitto and drop every device.
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env['DEVICE_BROKER_PROVIDER'] = 'emqx'
            with self.assertRaisesRegex(ValueError, 'still runs EMQX'):
                deployment.validate()
            del deployment.env['DEVICE_BROKER_PROVIDER']
            (deployment.state/'emqx').mkdir(parents=True)
            with self.assertRaisesRegex(ValueError, 'still runs EMQX'):
                deployment.validate()
            # A migrated environment keeps its old EMQX directory next to Mosquitto's state.
            (deployment.state/'mosquitto').mkdir()
            (deployment.state/'mosquitto/dynamic-security.json').write_text('{}')
            deployment.refuse_emqx()


class RestoreDrillTests(unittest.TestCase):
    """pilot/verify_checkpoint_restore.py, with the host's private directory moved to a temporary one."""

    def drill(self, private, failing=None, terminated=None):
        """Runs a drill and returns the directories and Docker commands it left behind.
        `failing` names the step that fails, `terminated` the one during which it is told to stop."""
        script = Path(__file__).with_name('pilot')/'verify_checkpoint_restore.py'
        docker = self.docker = []
        def step(name):
            if name == terminated:
                signal.raise_signal(signal.SIGTERM)
            if name == failing:
                raise RuntimeError(name+' failed')
        def restic(_backup_env, command, *args, stdout=None, **kwargs):
            if command == 'snapshots':
                return SimpleNamespace(stdout=json.dumps([{'id': 'newest', 'time': '2026-01-01', 'paths': ['/checkpoint']}]))
            name = args[-1].rsplit('/', 1)[1]
            stdout.write(b'{"images": {"API_IMAGE": "api"}}' if name == 'release.json' else b'APP_KEY=secret')
            step(name)
        def run(args, **kwargs):
            docker.append(' '.join(args[1:3]))
            step(docker[-1])
            return SimpleNamespace(returncode=0)
        def check_output(args, **kwargs):
            return '30' if 'psql' in args else '[{"RepoDigests": ["timescaledb@sha256:0"]}]'
        manage = SimpleNamespace(Deployment=lambda *_: SimpleNamespace(restic=restic, state=private), docker_run_environment=release.docker_run_environment, read_env=release.read_env,
                                 private_write=release.private_write, restore_roles_sql=release.restore_roles_sql, stops_cleanly=release.stops_cleanly, STOP_SIGNALS=release.STOP_SIGNALS)
        rmtree = shutil.rmtree
        def remove(path):
            (path/'environment').unlink(missing_ok=True)
            step('cleanup')
            rmtree(path)
        source = script.read_text().replace('/srv/elwids/private', str(private))
        with patch.dict(sys.modules, manage=manage), patch.object(sys, 'path', list(sys.path)), patch.object(subprocess, 'run', side_effect=run), patch.object(subprocess, 'check_output', side_effect=check_output), patch.object(shutil, 'rmtree', side_effect=remove), contextlib.redirect_stdout(io.StringIO()):
            exec(compile(source, str(script), 'exec'), {'__name__': '__main__', '__file__': str(script)})
        return docker

    def test_a_drill_that_fails_leaves_no_secrets_and_does_not_block_the_next(self):
        for failing in ('database.dump', 'environment', 'release.json', 'network create', 'run -d'):
            with self.subTest(failing), tempfile.TemporaryDirectory() as temp:
                private = Path(temp)
                with self.assertRaisesRegex(RuntimeError, failing+' failed'):
                    self.drill(private, failing=failing)
                self.assertFalse((private/'restore-test').exists())
                self.assertFalse((private/'metrics/restore.prom').exists())
                self.assertEqual(self.drill(private)[-2:], ['rm -f', 'network rm'])
                self.assertFalse((private/'restore-test').exists())
                self.assertTrue((private/'metrics/restore.prom').exists())

    def test_a_drill_told_to_stop_leaves_no_secrets(self):
        # Without the drill's own handling SIGTERM would end the test run.
        previous = signal.signal(signal.SIGTERM, lambda *_: None)
        try:
            for terminated in ('environment', 'exec elwids-restore-database', 'cleanup', 'rm -f'):
                with self.subTest(terminated), tempfile.TemporaryDirectory() as temp:
                    with self.assertRaisesRegex(SystemExit, 'Stopped by SIGTERM'):
                        self.drill(Path(temp), terminated=terminated)
                    self.assertFalse((Path(temp)/'restore-test').exists())
                    self.assertEqual(self.docker[-2:], ['rm -f', 'network rm'])
        finally:
            signal.signal(signal.SIGTERM, previous)


if __name__ == "__main__":
    unittest.main()
