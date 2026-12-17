"""A release runs one build of the API, and no Go release before the switch (spec 041, T084)."""
import importlib.util
from datetime import date
import json
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import api_build  # noqa: E402

spec = importlib.util.spec_from_file_location("release_for_api_build", HERE / "manage.py")
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)
spec = importlib.util.spec_from_file_location("ship_for_api_build", HERE / "ship.py")
ship = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ship)

COMMIT = "0123456789abcdef0123456789abcdef01234567"
DIGEST = "@sha256:" + "f" * 64

COMPLETE = """# Switch record: the Go build of the API

## Every operation correct
Evidence: [conformance report](https://example.test/report)
Met: 2027-01-10

## Verification scripts and end-to-end suites on a Go build
Evidence: [CI run](https://example.test/run/1)
Met: 2027-01-11

## Cross-organization leak test
Evidence: [leak test](https://example.test/run/2)
Met: 2027-01-11

## Rehearsal of the switch and the way back
Evidence: [rehearsal summary](#rehearsal)
Met: 2027-01-12

## Seven-day soak
Evidence: [soak comparison](https://example.test/soak)
Met: 2027-01-20

## Decision
Decision: switch to the Go build
Decided by: The owner
Date: 2027-01-21
ADR: [ADR-099](../../docs/adr/ADR-099-switch.md)
"""


class SwitchRecordTests(unittest.TestCase):
    def tree(self, root, record=COMPLETE, status="Accepted"):
        root = Path(root)
        path = root / "specs/041-laravel-go-api/switch-record.md"
        path.parent.mkdir(parents=True)
        (root / "docs/adr").mkdir(parents=True)
        (root / "docs/adr/ADR-099-switch.md").write_text(f"# ADR-099: Switch\n\n**Status:** {status}\n")
        if record is not None:
            path.write_text(record)
        return path

    def test_a_complete_record_has_no_problems(self):
        with tempfile.TemporaryDirectory() as temp:
            path = self.tree(temp)
            self.assertEqual([], api_build.switch_record_problems(path))
            api_build.refuse_incomplete_switch("go", path)

    def test_the_repository_has_no_complete_record_yet(self):
        # The switch has not been decided: the real tree must refuse a Go release.
        self.assertTrue(api_build.switch_record_problems())
        with self.assertRaisesRegex(ValueError, "Refusing a Go release"):
            api_build.refuse_incomplete_switch("go")

    def test_a_missing_record_refuses(self):
        with tempfile.TemporaryDirectory() as temp:
            path = self.tree(temp, record=None)
            with self.assertRaisesRegex(ValueError, "does not exist"):
                api_build.refuse_incomplete_switch("go", path)

    def test_php_never_needs_the_record(self):
        with tempfile.TemporaryDirectory() as temp:
            api_build.refuse_incomplete_switch("php", self.tree(temp, record=None))
        with self.assertRaisesRegex(ValueError, "php or go"):
            api_build.refuse_incomplete_switch("rust")

    def assertRefused(self, record, message, status="Accepted"):
        with tempfile.TemporaryDirectory() as temp:
            problems = api_build.switch_record_problems(self.tree(temp, record, status))
            self.assertTrue(any(message in problem for problem in problems), problems)

    def test_each_condition_needs_its_section(self):
        for heading in api_build.CONDITIONS:
            start = COMPLETE.index("## " + heading)
            end = COMPLETE.index("## ", start + 3)
            self.assertRefused(COMPLETE[:start] + COMPLETE[end:], f"no section '## {heading}'")

    def test_each_condition_needs_evidence_and_a_date(self):
        self.assertRefused(COMPLETE.replace("Evidence: [leak test](https://example.test/run/2)", "Evidence: ran it"), "'Cross-organization leak test' has no Evidence")
        self.assertRefused(COMPLETE.replace("Met: 2027-01-20", "Met: soon"), "'Seven-day soak' has no Met")
        self.assertRefused(COMPLETE.replace("Met: 2027-01-20", "Met: 2027-02-30"), "'Seven-day soak' has no Met")

    def test_placeholders_refuse(self):
        for placeholder in ("TODO", "TBD", "<link>", "YYYY-MM-DD", "...", "…", "- [ ] signed"):
            self.assertRefused(COMPLETE + "\n" + placeholder + "\n", "placeholder")

    def test_the_owners_decision_is_required(self):
        self.assertRefused(COMPLETE[:COMPLETE.index("## Decision")], "decision is not recorded")
        self.assertRefused(COMPLETE.replace("Decision: switch to the Go build", "Decision: stay on PHP"), "does not read")
        self.assertRefused(COMPLETE.replace("Decided by: The owner", "Decided by:"), "names no one")
        self.assertRefused(COMPLETE.replace("Date: 2027-01-21", "Date: 2027-01-19"), "dated before")
        self.assertRefused(COMPLETE.replace("ADR: [ADR-099](../../docs/adr/ADR-099-switch.md)", "ADR: none"), "links no ADR")
        self.assertRefused(COMPLETE.replace("ADR-099-switch.md", "ADR-098-other.md"), "not in this tree")
        self.assertRefused(COMPLETE.replace("../../docs/adr/ADR-099-switch.md", "../../README.md"), "docs/adr")

    def test_the_adr_must_be_accepted(self):
        self.assertRefused(COMPLETE, "is not Accepted", status="Proposed")


TRIAL = COMPLETE[:COMPLETE.index("## Seven-day soak")] + """## Trial
Trial: run the Go build for the seven-day soak
Approved by: The owner
Date: 2027-01-13
Until: 2027-01-27
"""


class TrialTests(unittest.TestCase):
    """The soak needs a Go release before the switch is decided (ADR-059)."""

    tree = SwitchRecordTests.tree

    def refused(self, record, message, today=date(2027, 1, 14)):
        with tempfile.TemporaryDirectory() as temp:
            path = self.tree(temp, record)
            with self.assertRaisesRegex(ValueError, message):
                api_build.refuse_incomplete_switch("go", path, trial=True, today=today)

    def test_an_approved_trial_allows_a_go_release_only_where_it_is_asked_for(self):
        with tempfile.TemporaryDirectory() as temp:
            path = self.tree(temp, TRIAL)
            api_build.refuse_incomplete_switch("go", path, trial=True, today=date(2027, 1, 27))
            with self.assertRaisesRegex(ValueError, "Refusing a Go release"):
                api_build.refuse_incomplete_switch("go", path)

    def test_a_trial_ends_for_new_releases_but_not_for_one_already_made(self):
        self.refused(TRIAL, "ended on 2027-01-27", today=date(2027, 1, 28))
        with tempfile.TemporaryDirectory() as temp:
            api_build.refuse_incomplete_switch("go", self.tree(temp, TRIAL), trial=True)

    def test_a_trial_needs_every_other_condition_and_the_owners_approval(self):
        self.refused(TRIAL[:TRIAL.index("## Trial")], "approved no trial")
        self.refused(TRIAL.replace("Met: 2027-01-12", "Met: soon"), "trial: 'Rehearsal of the switch and the way back' has no Met")
        self.refused(TRIAL.replace("Approved by: The owner", "Approved by:"), "names no one")
        self.refused(TRIAL.replace("Date: 2027-01-13", "Date: 2027-01-11"), "before a condition was met")
        self.refused(TRIAL.replace("Until: 2027-01-27", "Until: later"), "later Until")
        self.refused(TRIAL.replace("Trial: run", "Trial: maybe run"), "does not read")
        self.refused(TRIAL + "\nTODO\n", "placeholder")


class ManifestTests(unittest.TestCase):
    def images(self, root, build, drop=(), extra=()):
        keys = (set(api_build.expected_images(build)) | set(api_build.ADAPTER_IMAGES) | set(extra)) - set(drop)
        for key in sorted(keys):
            folder = Path(root) / ("image-" + key.lower())
            folder.mkdir()
            (folder / "image.json").write_text(json.dumps({key: "ghcr.io/example/" + key.lower() + DIGEST}))
        return root

    def test_a_php_manifest_is_written_as_before(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = self.images(temp, "php")
            # The workflow's former inline step, byte for byte.
            images = {}
            for path in Path(directory).glob("*/image.json"):
                images.update(json.loads(path.read_text()))
            before = json.dumps({"format": 1, "commit": COMMIT, "images": images}, indent=2)
            self.assertEqual(before, api_build.manifest("php", directory, COMMIT, Path(temp) / "absent.md"))
            self.assertEqual("php", api_build.build_of(json.loads(before)))

    def test_a_php_manifest_refuses_the_go_image_or_a_missing_one(self):
        with tempfile.TemporaryDirectory() as temp:
            with self.assertRaisesRegex(ValueError, "unexpected \\['API_GO_IMAGE'\\]"):
                api_build.manifest("php", self.images(temp, "php", extra=["API_GO_IMAGE"]), COMMIT)
        with tempfile.TemporaryDirectory() as temp:
            with self.assertRaisesRegex(ValueError, "missing \\['RUNTIME_IMAGE'\\]"):
                api_build.manifest("php", self.images(temp, "php", drop=["RUNTIME_IMAGE"]), COMMIT)

    def test_a_go_manifest_is_refused_while_the_record_is_incomplete(self):
        with tempfile.TemporaryDirectory() as temp:
            with self.assertRaisesRegex(ValueError, "Refusing a Go release"):
                api_build.manifest("go", self.images(temp, "go"), COMMIT, Path(temp) / "absent.md")

    def test_a_go_manifest_names_its_build_and_the_go_image(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(api_build, "switch_record_problems", return_value=[]):
            content = json.loads(api_build.manifest("go", self.images(temp, "go"), COMMIT))
            self.assertEqual("go", content["api_build"])
            self.assertIn("API_GO_IMAGE", content["images"])
            self.assertEqual("go", api_build.build_of(content))
        with tempfile.TemporaryDirectory() as temp, patch.object(api_build, "switch_record_problems", return_value=[]):
            with self.assertRaisesRegex(ValueError, "missing \\['API_GO_IMAGE'\\]"):
                api_build.manifest("go", self.images(temp, "php"), COMMIT)

    def test_an_unknown_build_is_refused(self):
        with self.assertRaisesRegex(ValueError, "php or go"):
            api_build.build_of({"api_build": "both"})

    def test_the_command_line_allows_a_go_release_in_this_tree_only_while_a_trial_runs(self):
        result = subprocess.run([sys.executable, str(HERE / "api_build.py"), "check", "--api-build", "go"], capture_output=True, text=True)
        if api_build.switch_record_problems() and api_build.trial_problems(today=date.today()):
            self.assertEqual(1, result.returncode)
            self.assertIn("Refusing a Go release", result.stderr)
        else:
            self.assertEqual(0, result.returncode, result.stderr)
        result = subprocess.run([sys.executable, str(HERE / "api_build.py"), "check", "--api-build", "php"], capture_output=True, text=True)
        self.assertEqual(0, result.returncode, result.stderr)


class GoReleaseTests(unittest.TestCase):
    def deployment(self, root, build=None, adapters=False):
        root = Path(root)
        values = release.read_env(release.RELEASE / "environment.example")
        values.update({key: "a" * 64 for key in release.SECRET_KEYS})
        values.update(DEVICE_BROKER_ADMIN_TOKEN="b" * 64, MOSQUITTO_ADMIN_PASSWORD="c" * 64, PASSKEYS_USER_HANDLE_SECRET=release.passkeys_secret(), APP_KEY="base64:" + "a" * 44)
        values.update(STATE_DIR=str(root / "state"), CONFIG_DIR=str(root / "private"), DOMAIN="staging.example.test", ACME_EMAIL="operator@example.test", MAIL_FROM_ADDRESS="app@example.test", MAIL_USERNAME="application", MAIL_PASSWORD="application-password", ALERT_EMAIL="operator@example.test")
        if adapters:
            values.update(IOT_ADAPTERS_ENABLED="true", IOT_ADAPTER_MANAGER_TOKEN="d" * 64)
        path = root / "environment"
        release.private_write(path, "".join(k + "=" + v + "\n" for k, v in values.items()))
        images = {key: "ghcr.io/example/" + key.lower() + DIGEST for key in api_build.expected_images(build or "php") | (set(api_build.ADAPTER_IMAGES) if adapters else set())}
        manifest = {"format": 1, "commit": COMMIT, "images": images}
        if build:
            manifest["api_build"] = build
        (root / "release.json").write_text(json.dumps(manifest))
        return release.Deployment(path, root / "release.json")

    def files(self, run):
        args = [str(arg) for arg in run.call_args.args[0]]
        return [Path(args[i + 1]).name for i, arg in enumerate(args) if arg == "-f"]

    def test_a_manifest_without_a_build_is_php_and_composes_as_before(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, adapters=True)
            self.assertEqual("php", deployment.api_build)
            with patch.object(release, "run") as run:
                deployment.validate()
            self.assertEqual(["compose.yml", "compose.adapters.yml"], self.files(run))
            with patch.object(release, "run") as run:
                deployment.php_tool("php", "artisan", "about")
            self.assertEqual(["exec", "-T", "api", "php", "artisan", "about"], [str(arg) for arg in run.call_args.args[0][-6:]])

    def test_a_go_release_is_refused_while_the_switch_record_is_incomplete(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            with patch.object(release, "run") as run, self.assertRaisesRegex(ValueError, "Refusing a Go release"):
                deployment.validate()
            run.assert_not_called()

    def test_a_go_deploy_changes_nothing_while_the_record_is_incomplete(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            with patch.object(release, "run") as run, self.assertRaisesRegex(ValueError, "Refusing a Go release"):
                deployment.deploy("backup-env")
            run.assert_not_called()
            self.assertFalse((deployment.config / "DEPLOYMENT_INCOMPLETE").exists())

    def test_a_trial_deploys_only_where_the_environment_asks_for_it(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(api_build, "trial_problems", return_value=[]):
            deployment = self.deployment(temp, "go")
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            with patch.object(release, "run") as run, self.assertRaisesRegex(ValueError, "Refusing a Go release"):
                deployment.validate()
            run.assert_not_called()
            deployment.env["API_GO_TRIAL"] = "true"
            with patch.object(release, "run") as run:
                deployment.validate()
            run.assert_called()

    def test_a_go_release_needs_its_image_and_database_password(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(api_build, "switch_record_problems", return_value=[]):
            deployment = self.deployment(temp, "go", adapters=True)
            with patch.object(release, "run"), self.assertRaisesRegex(ValueError, "API_GO_DB_PASSWORD"):
                deployment.validate()
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            with patch.object(release, "run") as run:
                deployment.validate()
            self.assertEqual(["compose.yml", "compose.adapters.yml", "compose.api-go.yml", "compose.adapters.api-go.yml"], self.files(run))
            del deployment.images["images"]["API_GO_IMAGE"]
            with patch.object(release, "run"), self.assertRaisesRegex(ValueError, "API_GO_IMAGE"):
                deployment.validate()

    def test_a_php_release_refuses_the_go_image(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.images["images"]["API_GO_IMAGE"] = "ghcr.io/example/api-go" + DIGEST
            with patch.object(release, "run"), self.assertRaisesRegex(ValueError, "six application images"):
                deployment.validate()

    def test_php_one_shots_run_in_the_migrate_tool_of_a_go_release(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            with patch.object(release, "run") as run:
                deployment.php_tool("php", "artisan", "about")
            self.assertEqual(["run", "--rm", "--no-deps", "-T", "migrate", "php", "artisan", "about"], [str(arg) for arg in run.call_args.args[0][-8:]])
            with patch.object(deployment, "compose") as compose:
                compose.return_value.stdout = ship.PROBE_PREFIX + "{}\n"
                ship.probe(deployment, {})
            self.assertEqual(("run", "--rm", "--no-deps", "-T", "migrate", "php"), compose.call_args.args)

    def test_the_api_commands_run_on_the_build_the_release_runs(self):
        for build, prefix, private in ((None, ["php", "artisan"], "/var/www/html/storage/app/private/"), ("go", ["/app/api"], "/app/storage/app/private/")):
            with tempfile.TemporaryDirectory() as temp:
                deployment = self.deployment(temp, build)
                self.assertEqual(private, deployment.api_private)
                with patch.object(release, "run") as run:
                    deployment.api_command("deployment:activate-staging")
                tail = ["exec", "-T", "api", *prefix, "deployment:activate-staging"]
                self.assertEqual(tail, [str(arg) for arg in run.call_args.args[0][-len(tail):]])

    def test_staging_runs_the_api_commands_of_its_build(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            deployment.env.update(DEPLOY_ENVIRONMENT="staging", IOT_STAGING_DEMO_ENABLED="true")
            with patch.object(deployment, "compose") as compose, patch.object(release.shutil, "copy2"), patch.object(release.time, "sleep"):
                deployment.staging()
            commands = [call.args for call in compose.call_args_list if call.args[:3] == ("exec", "-T", "api")]
            self.assertEqual(["deployment:staging", "devices:prepare-simulator", "devices:prepare-simulator", "deployment:activate-staging"], [args[4] for args in commands])
            self.assertTrue(all(args[3] == "/app/api" for args in commands))
            self.assertTrue(commands[0][5].startswith("--output=/app/storage/app/private/staging-accounts-"))
            self.assertFalse(any(call.args[:5] == ("run", "--rm", "--no-deps", "-T", "migrate") for call in compose.call_args_list))

    def test_the_overlay_moves_the_whole_api_family_and_nothing_else(self):
        base = yaml.safe_load((release.RELEASE / "compose.yml").read_text())["services"]
        overlay = yaml.safe_load((release.RELEASE / "compose.api-go.yml").read_text())["services"]
        family = {name for name in release.WRITERS if name != "runtime"}
        go = {name for name, service in overlay.items() if service.get("image") == "${API_GO_IMAGE:?}"}
        self.assertEqual(family, go)
        self.assertEqual(family | {"api-web"}, set(overlay))
        self.assertNotIn("migrate", overlay)
        self.assertEqual("${API_IMAGE:?}", base["migrate"]["image"])
        for name in family:
            for key in ("ports", "networks", "depends_on", "healthcheck", "mem_limit"):
                self.assertNotIn(key, overlay[name], f"{name} {key}")
            self.assertEqual("33:33", overlay[name]["user"])
            self.assertTrue(overlay[name]["environment"]["DATABASE_URL"].startswith("postgres://iot_api_go:${API_GO_DB_PASSWORD:?}@"))
        self.assertEqual(["./api-web.go.conf:/etc/nginx/conf.d/default.conf:ro"], overlay["api-web"]["volumes"])
        adapters = yaml.safe_load((release.RELEASE / "compose.adapters.api-go.yml").read_text())["services"]
        self.assertEqual({"adapter-worker"}, set(adapters))
        self.assertEqual("${API_GO_IMAGE:?}", adapters["adapter-worker"]["image"])

    def test_api_web_proxies_to_the_go_server(self):
        conf = (release.RELEASE / "api-web.go.conf").read_text()
        self.assertIn("set $go_backend api:8000;", conf)
        self.assertNotIn("fastcgi", conf)
        for line in ("listen 80;", "client_max_body_size 20m;", "large_client_header_buffers 4 64k;"):
            self.assertIn(line, conf)

    def deploy_calls(self, deployment, previous=None, hook=None):
        if previous:
            deployment.config.mkdir(parents=True, exist_ok=True)
            (deployment.config / "current-release.json").write_text(json.dumps(previous))
        calls = []

        def compose(*args, **kwargs):
            calls.append(("compose",) + args)
            if hook:
                hook(*args)

        def database(*args, **kwargs):
            calls.append(("database",) + args + ((kwargs["input"].decode(),) if "input" in kwargs else ()))

        current = type("Current", (), {"backup": lambda self, env: None})
        with patch.object(deployment, "validate"), patch.object(deployment, "render"), patch.object(deployment, "layout"), \
                patch.object(deployment, "restic"), patch.object(deployment, "broker_init"), patch.object(deployment, "wait"), \
                patch.object(deployment, "smoke"), patch.object(deployment, "compose", side_effect=compose), \
                patch.object(deployment, "database_command", side_effect=database), patch.object(release, "Deployment", return_value=current()), \
                patch.object(release, "add_passkeys_secret", return_value=False):
            (deployment.state / "mqtt-certs").mkdir(parents=True, exist_ok=True)
            (deployment.state / "mqtt-certs/fullchain.pem").write_text("")
            deployment.deploy("backup-env")
        return calls

    def claims(self, calls):
        return [call for call in calls if "api:claim" in call]

    def test_php_to_php_claims_nothing_and_prepares_the_schema_as_the_superuser(self):
        # spec 041's migration may not create `api_go` as iot_api, so every build has the
        # superuser create it before the migrations; PHP to PHP still claims nothing.
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            calls = self.deploy_calls(deployment, previous={"images": {}})
            self.assertEqual([], self.claims(calls))
            superuser = ("database", "psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-c")
            self.assertEqual([superuser + ("CREATE EXTENSION IF NOT EXISTS pg_trgm",), superuser + ("CREATE SCHEMA IF NOT EXISTS api_go AUTHORIZATION iot_api",)], [call for call in calls if call[0] == "database"])
            self.assertLess(calls.index(superuser + ("CREATE SCHEMA IF NOT EXISTS api_go AUTHORIZATION iot_api",)), calls.index(("compose", "run", "--rm", "migrate")))
            self.assertFalse(any("iot_api_go" in " ".join(map(str, call)) for call in calls))
            self.assertFalse(any("/app/api" in call for call in calls))

    def test_a_new_database_gets_the_schema_with_its_roles(self):
        sql = (release.RELEASE / "init-db.sql").read_text()
        self.assertLess(sql.index("CREATE ROLE iot_api "), sql.index("CREATE SCHEMA api_go AUTHORIZATION iot_api;"))

    def test_a_go_deploy_prepares_its_role_and_claims_before_starting_the_family(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            calls = self.deploy_calls(deployment, previous={"images": {}})
            names = [" ".join(map(str, call)) for call in calls]
            schema = next(i for i, call in enumerate(names) if "CREATE SCHEMA IF NOT EXISTS api_go AUTHORIZATION iot_api" in call)
            migrate = names.index("compose run --rm migrate")
            role = next(i for i, call in enumerate(names) if "iot_api_go LOGIN PASSWORD '" + "e" * 64 + "'" in call)
            claim = next(i for i, call in enumerate(names) if "/app/api api:claim --by=release --wait=60" in call)
            go_migrate = names.index("compose run --rm --no-deps -T api /app/api migrate --force")
            start = next(i for i, call in enumerate(names) if call.startswith("compose up -d --force-recreate --no-deps"))
            self.assertLess(schema, migrate)
            self.assertLess(migrate, role)
            self.assertLess(role, claim)
            # The Go tables exist before the workers and scheduler start with the API.
            self.assertLess(claim, go_migrate)
            self.assertLess(go_migrate, start)
            # The password reaches psql on standard input, never in its arguments.
            self.assertFalse(any("e" * 64 in part for call in calls for part in call[:-1] if call[0] == "database"))

    def test_a_failed_go_migrate_stops_the_deploy_before_anything_starts(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            started = []

            def hook(*args):
                if args[-3:] == ("/app/api", "migrate", "--force"):
                    raise RuntimeError("docker failed (exit 1)")
                if args[:2] == ("up", "-d") and "--no-deps" in args:
                    started.append(args)

            with self.assertRaisesRegex(RuntimeError, "docker failed"):
                self.deploy_calls(deployment, previous={"images": {}}, hook=hook)
            self.assertEqual([], started)
            self.assertTrue((deployment.config / "DEPLOYMENT_INCOMPLETE").exists())

    def test_an_external_database_must_admit_the_go_role_before_anything_stops(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, "go")
            deployment.env[release.API_GO_DB_PASSWORD] = "e" * 64
            deployment.env["DATABASE_HOST"] = "192.0.2.10"
            for found, admitted in (("0\n", False), ("1\n", True)):
                answer = type("Answer", (), {"stdout": found})
                with patch.object(deployment, "database_command", return_value=answer):
                    if admitted:
                        deployment.require_go_database_access()
                    else:
                        with self.assertRaisesRegex(ValueError, "pg_hba.conf admits no iot_api_go"):
                            deployment.require_go_database_access()
            # A refusal stops the deploy before it pulls, stops or marks anything.
            calls = []
            with patch.object(deployment, "require_go_database_access", side_effect=ValueError("no rule")), self.assertRaises(ValueError):
                calls = self.deploy_calls(deployment, previous={"images": {}})
            self.assertEqual([], calls)
            self.assertFalse((deployment.config / "DEPLOYMENT_INCOMPLETE").exists())

    def test_the_release_rules_admit_each_role_a_release_uses(self):
        rules = (release.RELEASE / "pg_hba.pilot.conf").read_text()
        for role in ("iot_api", "iot_api_go", "iot_runtime"):
            self.assertIn(f"host iot {role} __APP_TUNNEL_ADDRESS__/32 scram-sha-256", rules)

    def restore_calls(self, deployment, temp):
        """Restore a checkpoint with Docker and Restic replaced, and return what was run."""
        calls = []

        def restic(_backup_env, *args, **_kwargs):
            checkpoint = Path(args[args.index("--target") + 1]) / "checkpoint"
            checkpoint.mkdir()
            (checkpoint / "checkpoint.json").write_text('{"quiesced": true}')
            (checkpoint / "release.json").write_text(deployment.release_text)
            (checkpoint / "environment").write_text(Path(deployment.env_path).read_text())
            (checkpoint / "database.dump").write_bytes(b"")
            with tarfile.open(checkpoint / "state.tar.gz", "w:gz") as archive:
                for name in ("app", "mosquitto", "mqtt-certs"):
                    entry = tarfile.TarInfo(name)
                    entry.type = tarfile.DIRTYPE
                    archive.addfile(entry)

        with patch.object(deployment, "validate"), patch.object(deployment, "render"), patch.object(deployment, "layout"), \
                patch.object(deployment, "restic", side_effect=restic), patch.object(release.os, "chown"), \
                patch.object(deployment, "compose", side_effect=lambda *args, **_kwargs: calls.append(args)):
            deployment.config.mkdir(parents=True, exist_ok=True)
            deployment.restore("backup-env", "snapshot", Path(temp) / "restored")
        return calls

    def test_a_restore_creates_every_role_a_dump_can_name_before_loading_it(self):
        # A checkpoint taken since a Go build claimed the database grants to iot_api_go,
        # whichever build took it; a new host's database has only init-db.sql's roles.
        for build in (None, "go"):
            with self.subTest(build=build or "php"), tempfile.TemporaryDirectory() as temp:
                deployment = self.deployment(temp, build)
                calls = self.restore_calls(deployment, temp)
                roles = calls.index(("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", release.restore_roles_sql()))
                load = next(i for i, call in enumerate(calls) if "pg_restore" in call)
                self.assertLess(roles, load)
                self.assertTrue((deployment.config / "RESTORE_QUARANTINE").exists())

    def test_the_restore_roles_are_every_role_the_release_creates(self):
        created = set()
        for name in ("init-db.sql", "api-go-role.sql"):
            created |= set(re.findall(r"CREATE ROLE (\w+)", (release.RELEASE / name).read_text()))
        self.assertEqual(created, set(release.DATABASE_ROLES))
        sql = release.restore_roles_sql()
        for role in release.DATABASE_ROLES:
            # Only when missing, and never with a way to sign in.
            self.assertIn(f"IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '{role}') THEN CREATE ROLE {role};", sql)
        self.assertNotIn("LOGIN", sql)
        self.assertNotIn("PASSWORD", sql)

    def test_the_restore_drill_and_the_rehearsal_create_the_same_roles(self):
        for name in ("pilot/verify_checkpoint_restore.py", "verify_local.py"):
            source = (Path(release.__file__).parent / name).read_text()
            self.assertIn("restore_roles_sql()", source, name)
            self.assertNotIn("CREATE ROLE", source, name)
            self.assertLess(source.index("restore_roles_sql()"), source.index('"pg_restore"' if "pilot" in name else "'pg_restore'"), name)

    def test_the_way_back_claims_for_php(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            calls = self.deploy_calls(deployment, previous={"images": {}, "api_build": "go"})
            self.assertEqual([("compose", "run", "--rm", "--no-deps", "-T", "api", "php", "artisan", "api:claim", "--by=release", "--wait=60")], self.claims(calls))


if __name__ == "__main__":
    unittest.main()
