"""A release's manifest, and how a deploy gives the API its database (ADR-065)."""
import json
from pathlib import Path
import re
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import manage as release  # noqa: E402
import manifest  # noqa: E402

COMMIT = "0123456789abcdef0123456789abcdef01234567"
DIGEST = "@sha256:" + "f" * 64


class ManifestTests(unittest.TestCase):
    def images(self, root, keys):
        for key in keys:
            directory = Path(root) / key.lower()
            directory.mkdir()
            (directory / "image.json").write_text(json.dumps({key: "ghcr.io/example/" + key.lower() + DIGEST}))

    def test_a_manifest_names_every_image_and_its_format(self):
        with tempfile.TemporaryDirectory() as temp:
            self.images(temp, release.IMAGES + release.ADAPTER_IMAGES)
            written = json.loads(manifest.manifest(temp, COMMIT))
        self.assertEqual({"format", "commit", "images"}, set(written))
        self.assertEqual((2, COMMIT), (written["format"], written["commit"]))
        self.assertEqual(set(release.IMAGES + release.ADAPTER_IMAGES), set(written["images"]))

    def test_a_missing_or_unknown_image_is_refused(self):
        for keys in (release.IMAGES, release.IMAGES + release.ADAPTER_IMAGES + ("API_GO_IMAGE",)):
            with self.subTest(keys), tempfile.TemporaryDirectory() as temp:
                self.images(temp, keys)
                with self.assertRaisesRegex(ValueError, "exactly 8 images"):
                    manifest.manifest(temp, COMMIT)

    def test_the_workflow_builds_exactly_those_images(self):
        workflow = yaml.safe_load((release.ROOT / ".github/workflows/release.yml").read_text())
        built = [image["key"] for image in workflow["jobs"]["images"]["strategy"]["matrix"]["include"]]
        self.assertEqual(sorted(release.IMAGES + release.ADAPTER_IMAGES), sorted(built))


class DeployTests(unittest.TestCase):
    def deployment(self, root, adapters=False, format=release.MANIFEST_FORMAT):
        root = Path(root)
        values = release.read_env(release.RELEASE / "environment.example")
        values.update({key: "a" * 64 for key in release.SECRET_KEYS})
        values.update(API_GO_DB_PASSWORD="e" * 64, DEVICE_BROKER_ADMIN_TOKEN="b" * 64, MOSQUITTO_ADMIN_PASSWORD="c" * 64, PASSKEYS_USER_HANDLE_SECRET=release.passkeys_secret(), APP_KEY="base64:" + "a" * 44)
        values.update(STATE_DIR=str(root / "state"), CONFIG_DIR=str(root / "private"), DOMAIN="staging.example.test", ACME_EMAIL="operator@example.test", MAIL_FROM_ADDRESS="app@example.test", MAIL_USERNAME="application", MAIL_PASSWORD="application-password", ALERT_EMAIL="operator@example.test")
        if adapters:
            values.update(IOT_ADAPTERS_ENABLED="true", IOT_ADAPTER_MANAGER_TOKEN="d" * 64)
        path = root / "environment"
        release.private_write(path, "".join(k + "=" + v + "\n" for k, v in values.items()))
        images = {key: "ghcr.io/example/" + key.lower() + DIGEST for key in release.IMAGES + (release.ADAPTER_IMAGES if adapters else ())}
        manifest = {"format": format, "commit": COMMIT, "images": images}
        (root / "release.json").write_text(json.dumps(manifest))
        return release.Deployment(path, root / "release.json")

    def files(self, run):
        args = [str(arg) for arg in run.call_args.args[0]]
        return [Path(args[i + 1]).name for i, arg in enumerate(args) if arg == "-f"]

    def test_a_release_composes_with_or_without_the_adapters(self):
        for adapters, files in ((False, ["compose.yml"]), (True, ["compose.yml", "compose.adapters.yml"])):
            with tempfile.TemporaryDirectory() as temp:
                deployment = self.deployment(temp, adapters=adapters)
                with patch.object(release, "run") as run:
                    deployment.validate()
                self.assertEqual(files, self.files(run))

    def test_a_manifest_from_before_the_removal_of_php_is_refused(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp, format=1)
            with patch.object(release, "run") as run, self.assertRaisesRegex(ValueError, "that release's own source"):
                deployment.validate()
            run.assert_not_called()

    def test_a_release_needs_the_password_of_the_apis_role(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env[release.API_GO_DB_PASSWORD] = "short"
            with patch.object(release, "run"), self.assertRaisesRegex(ValueError, "API_GO_DB_PASSWORD"):
                deployment.validate()

    def test_an_unknown_image_is_refused(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.images["images"]["API_GO_IMAGE"] = "ghcr.io/example/api-go" + DIGEST
            with patch.object(release, "run"), self.assertRaisesRegex(ValueError, "six application images"):
                deployment.validate()

    def test_commands_run_in_the_api_container_or_in_one_of_their_own(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            for command, where in ((deployment.api_command, ["exec", "-T", "api"]), (deployment.one_off, ["run", "--rm", "--no-deps", "-T", "migrate"])):
                with patch.object(release, "run") as run:
                    command("deployment:probe", "--request=x")
                tail = [*where, "/app/api", "deployment:probe", "--request=x"]
                self.assertEqual(tail, [str(arg) for arg in run.call_args.args[0][-len(tail):]])

    def test_staging_runs_the_api_commands(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env.update(DEPLOY_ENVIRONMENT="staging", IOT_STAGING_DEMO_ENABLED="true")
            with patch.object(deployment, "compose") as compose, patch.object(release.shutil, "copy2"), patch.object(release.time, "sleep"):
                deployment.staging()
            commands = [call.args for call in compose.call_args_list if call.args[:3] == ("exec", "-T", "api")]
            self.assertEqual(["deployment:staging", "devices:prepare-simulator", "devices:prepare-simulator", "deployment:activate-staging"], [args[4] for args in commands])
            self.assertTrue(all(args[3] == "/app/api" for args in commands))
            self.assertTrue(commands[0][5].startswith("--output=/app/storage/app/private/staging-accounts-"))
            self.assertFalse(any(call.args[:5] == ("run", "--rm", "--no-deps", "-T", "migrate") for call in compose.call_args_list))

    def test_the_api_family_runs_one_image_as_its_own_database_role(self):
        services = yaml.safe_load((release.RELEASE / "compose.yml").read_text())["services"]
        family = {name for name in release.WRITERS if name != "runtime"}
        self.assertEqual(family | {"migrate"}, {name for name, service in services.items() if service.get("image") == "${API_IMAGE:?}"})
        services["adapter-worker"] = yaml.safe_load((release.RELEASE / "compose.adapters.yml").read_text())["services"]["adapter-worker"]
        for name in family | {"adapter-worker"}:
            self.assertEqual("33:33", services[name]["user"], name)
            self.assertTrue(services[name]["environment"]["DATABASE_URL"].startswith("postgres://iot_api_go:${API_GO_DB_PASSWORD:?}@"), name)
        # Only the one-off service may change the platform's schema.
        self.assertTrue(services["migrate"]["environment"]["DATABASE_URL"].startswith("postgres://iot_api:${API_DB_PASSWORD:?}@"))
        self.assertEqual(["/app/api", "platform:migrate"], services["migrate"]["command"])

    def test_api_web_proxies_to_the_api(self):
        conf = (release.ROOT / "deploy/docker/api/nginx.release.conf").read_text()
        self.assertIn("set $api_backend api:8000;", conf)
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

        # The checkpoint a deploy takes keeps the platform stopped until it is off the host.
        current = type("Current", (), {"backup": lambda _, env, resume_first: self.assertFalse(resume_first)})
        with patch.object(deployment, "validate"), patch.object(deployment, "render"), patch.object(deployment, "layout"), \
                patch.object(deployment, "restic"), patch.object(deployment, "broker_init"), patch.object(deployment, "wait"), \
                patch.object(deployment, "smoke"), patch.object(deployment, "compose", side_effect=compose), \
                patch.object(deployment, "database_command", side_effect=database), patch.object(release, "Deployment", return_value=current()), \
                patch.object(release, "add_passkeys_secret", return_value=False):
            (deployment.state / "mqtt-certs").mkdir(parents=True, exist_ok=True)
            (deployment.state / "mqtt-certs/fullchain.pem").write_text("")
            deployment.deploy("backup-env")
        return calls

    def test_a_new_database_gets_the_schema_with_its_roles(self):
        sql = (release.RELEASE / "init-db.sql").read_text()
        self.assertLess(sql.index("CREATE ROLE iot_api "), sql.index("CREATE SCHEMA api_go AUTHORIZATION iot_api;"))

    def test_a_deploy_prepares_the_role_and_claims_before_starting_the_family(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            calls = self.deploy_calls(deployment, previous={"images": {}})
            names = [" ".join(map(str, call)) for call in calls]
            schema = next(i for i, call in enumerate(names) if "CREATE SCHEMA IF NOT EXISTS api_go AUTHORIZATION iot_api" in call)
            migrate = names.index("compose run --rm migrate")
            role = next(i for i, call in enumerate(names) if "iot_api_go LOGIN PASSWORD '" + "e" * 64 + "'" in call)
            claim = next(i for i, call in enumerate(names) if "/app/api api:claim --by=release --wait=60" in call)
            own_migrate = names.index("compose run --rm --no-deps -T api /app/api migrate --force")
            start = next(i for i, call in enumerate(names) if call.startswith("compose up -d --force-recreate --no-deps"))
            self.assertLess(schema, migrate)
            self.assertLess(migrate, role)
            self.assertLess(role, claim)
            # Its own tables exist before the workers and scheduler start with the API.
            self.assertLess(claim, own_migrate)
            reprovision = names.index("compose run --rm --no-deps -T api /app/api devices:reprovision-broker")
            self.assertLess(own_migrate, reprovision)
            self.assertLess(reprovision, start)
            # The password reaches psql on standard input, never in its arguments.
            self.assertFalse(any("e" * 64 in part for call in calls for part in call[:-1] if call[0] == "database"))

    def test_a_failed_migrate_stops_the_deploy_before_anything_starts(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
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

    def test_an_external_database_must_admit_the_apis_role_before_anything_stops(self):
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            deployment.env["DATABASE_HOST"] = "192.0.2.10"
            for found, admitted in (("0\n", False), ("1\n", True)):
                answer = type("Answer", (), {"stdout": found})
                with patch.object(deployment, "database_command", return_value=answer):
                    if admitted:
                        deployment.require_database_access()
                    else:
                        with self.assertRaisesRegex(ValueError, "pg_hba.conf admits no iot_api_go"):
                            deployment.require_database_access()
            # A refusal stops the deploy before it pulls, stops or marks anything.
            calls = []
            with patch.object(deployment, "require_database_access", side_effect=ValueError("no rule")), self.assertRaises(ValueError):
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
        # A new host's database has only init-db.sql's roles; a checkpoint grants to iot_api_go.
        with tempfile.TemporaryDirectory() as temp:
            deployment = self.deployment(temp)
            calls = self.restore_calls(deployment, temp)
            roles = calls.index(("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", release.restore_roles_sql()))
            load = next(i for i, call in enumerate(calls) if "pg_restore" in call)
            quarantine = next(i for i, call in enumerate(calls) if call[-3:] == ("migrate", "/app/api", "deployment:quarantine-restore"))
            self.assertLess(roles, load)
            self.assertLess(load, quarantine)
            self.assertIn("IOT_RECOVERY_MODE=true", calls[quarantine])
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


if __name__ == "__main__":
    unittest.main()
