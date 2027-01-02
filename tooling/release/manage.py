#!/usr/bin/env python3
"""Single-node operations. Secrets are read from private files, never logged.

All commands use argument arrays (no shell sourcing/eval). Backup, deployment,
certificate reload and bootstrap share one host lock. Restore remains quarantined.
"""
import argparse
import base64
import contextlib
from datetime import datetime, timezone
import fcntl
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request
import urllib.parse

import yaml


ROOT = Path(__file__).resolve().parents[2]
RELEASE = ROOT / "deploy/release"
# What release.json calls itself since the PHP application was removed (ADR-065). Format 1
# releases ran PHP, or Go beside a PHP `migrate` image; this file cannot deploy them.
MANIFEST_FORMAT = 2
IMAGES = ("API_IMAGE", "API_WEB_IMAGE", "PORTAL_IMAGE", "ADMIN_IMAGE", "RUNTIME_IMAGE", "SIMULATOR_IMAGE")
ADAPTER_IMAGES = ("ADAPTER_MANAGER_IMAGE", "ADAPTER_RUNTIME_IMAGE")
WRITERS = ("api", "default-worker", "alerts-worker", "assistant-worker", "reports-worker", "webhooks-worker", "automation-worker", "scheduler", "runtime")
SECRET_KEYS = ("API_DB_PASSWORD", "RUNTIME_DB_PASSWORD", "POSTGRES_PASSWORD", "DEVICE_RUNTIME_TOKEN", "NATS_PASSWORD", "GRAFANA_PASSWORD", "IOT_METRICS_TOKEN")
# How a person or systemd asks a command to stop: a closed terminal, Ctrl-C, `systemctl stop`.
STOP_SIGNALS = (signal.SIGHUP, signal.SIGINT, signal.SIGTERM)
# The device broker: Mosquitto with Dynamic Security, changed only through broker-admin (ADR-019).
BROKER = "mqtt"
# Services compose.adapters.yml adds; the receiver idles until IOT_WEBHOOK_PUBLIC_URL routes traffic to it.
ADAPTER_SERVICES = ("adapter-manager", "adapter-worker", "webhook-receiver")
BROKER_UID = 1883
BROKER_KEYS = ("DEVICE_BROKER_ADMIN_TOKEN", "MOSQUITTO_ADMIN_PASSWORD")
# The password of the API's own database role (api-go-role.sql).
API_GO_DB_PASSWORD = "API_GO_DB_PASSWORD"
# Every role a checkpoint's database dump can name as an owner or in a grant. pg_restore
# stops at the first one its target lacks.
DATABASE_ROLES = ("iot_api", "iot_runtime", "iot_api_go")


def read_env(path):
    values = {}
    for line in Path(path).read_text().splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        key, sep, value = line.partition("=")
        if not sep or not re.fullmatch(r"[A-Z][A-Z0-9_]*", key):
            raise ValueError("Invalid environment file entry")
        # Values are literal; quote with JSON syntax when whitespace is needed.
        values[key] = json.loads(value) if value.startswith('"') else value
    return values


PASSPORT_KEYS = ("PASSPORT_PRIVATE_KEY", "PASSPORT_PUBLIC_KEY")
# The VAPID pair that signs every push (spec 033). Both or neither: push is off without them.
WEBPUSH_KEYS = ("WEBPUSH_VAPID_PUBLIC_KEY", "WEBPUSH_VAPID_PRIVATE_KEY")
# Derives each person's WebAuthn user handle (spec 034). Generated once and kept, so
# rotating APP_KEY leaves passkeys alone.
PASSKEYS_SECRET = "PASSKEYS_USER_HANDLE_SECRET"
# `deployment:probe` marks its answer with this.
PROBE_PREFIX = "IOT-RELEASE-PROBE "


def passport_keys():
    """A signing key pair for AI agent tokens (spec 004). Rotating it disconnects every agent."""
    private = subprocess.run(["openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:4096"],
                             check=True, capture_output=True, text=True).stdout
    public = subprocess.run(["openssl", "pkey", "-pubout"], input=private, check=True, capture_output=True, text=True).stdout
    return {"PASSPORT_PRIVATE_KEY": private, "PASSPORT_PUBLIC_KEY": public}


def add_passport_keys(path):
    """Add agent signing keys to an existing private environment; never replace them."""
    path = Path(path)
    if all(read_env(path).get(key) for key in PASSPORT_KEYS):
        return False
    if any(read_env(path).get(key) for key in PASSPORT_KEYS):
        raise ValueError("Only one Passport key is present; restore the pair from backup instead of generating a new one")
    text = path.read_text()
    private_write(path, text + ("" if text.endswith("\n") else "\n") + "".join(k+"="+json.dumps(v)+"\n" for k, v in passport_keys().items()))
    return True


def webpush_keys(contact=""):
    """A VAPID key pair for push alerts (spec 033): P-256, both halves base64url without
    padding, as browsers and the push library expect. Replacing it makes every browser
    register again the next time its person opens the portal."""
    pem = subprocess.run(["openssl", "ecparam", "-name", "prime256v1", "-genkey", "-noout"],
                         check=True, capture_output=True, text=True).stdout
    text = subprocess.run(["openssl", "ec", "-text", "-noout"], input=pem, check=True, capture_output=True, text=True).stdout
    sections, current = {}, None
    for line in text.splitlines():
        if line.rstrip().endswith(":") and not line.startswith(" "):
            current = line.strip().rstrip(":")
            sections[current] = ""
        elif current in ("priv", "pub") and line.startswith(" "):
            sections[current] += line.strip().replace(":", "")
    private = bytes.fromhex(sections["priv"]).rjust(32, b"\0")[-32:]
    public = bytes.fromhex(sections["pub"])
    if len(public) != 65 or public[0] != 4:
        raise ValueError("openssl returned an unexpected public key")
    encode = lambda raw: base64.urlsafe_b64encode(raw).rstrip(b"=").decode()
    return {"WEBPUSH_VAPID_PUBLIC_KEY": encode(public), "WEBPUSH_VAPID_PRIVATE_KEY": encode(private),
            "WEBPUSH_VAPID_SUBJECT": "mailto:"+contact if contact else ""}


def add_webpush_keys(path):
    """Add a push key pair to an existing private environment; never replace one."""
    path = Path(path)
    env = read_env(path)
    if all(env.get(key) for key in WEBPUSH_KEYS):
        return False
    if any(env.get(key) for key in WEBPUSH_KEYS):
        raise ValueError("Only one push key is present; restore the pair from backup instead of generating a new one")
    keys = webpush_keys(env.get("ACME_EMAIL", ""))
    if env.get("WEBPUSH_VAPID_SUBJECT"):
        del keys["WEBPUSH_VAPID_SUBJECT"]
    lines = [line for line in path.read_text().splitlines() if line.split("=", 1)[0] not in keys]
    private_write(path, "".join(line+"\n" for line in lines) + "".join(k+"="+json.dumps(v)+"\n" for k, v in keys.items()))
    return True


def passkeys_secret():
    """64 random bytes, base64: the passkeys user-handle secret (spec 034)."""
    return base64.b64encode(secrets.token_bytes(64)).decode()


def add_passkeys_secret(path):
    """Add the passkeys secret to an existing private environment once; never replace it."""
    path = Path(path)
    if read_env(path).get(PASSKEYS_SECRET):
        return False
    lines = [line for line in path.read_text().splitlines() if line.split("=", 1)[0] != PASSKEYS_SECRET]
    private_write(path, "".join(line+"\n" for line in lines) + PASSKEYS_SECRET+"="+json.dumps(passkeys_secret())+"\n")
    return True


def restore_roles_sql():
    """Create whichever of DATABASE_ROLES a restore target lacks, before pg_restore.

    A role made here cannot sign in: it only lets the dump's owners and grants apply.
    A deploy gives iot_api_go its password at its claim (api-go-role.sql).
    """
    return "".join(f"DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '{role}') THEN CREATE ROLE {role}; END IF; END $$;\n" for role in DATABASE_ROLES)


def docker_run_environment(values):
    """`docker run` arguments and a client environment that pass values exactly.

    `--env-file` takes each line literally, so it cannot carry a multi-line value such as
    a Passport key; `-e NAME` makes docker read the value from its own environment.
    """
    return [part for key in values for part in ("-e", key)], {**os.environ, **values}


def private_write(path, value, mode=0o600):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(dir=path.parent)
    try:
        os.fchmod(fd, mode)
        with os.fdopen(fd, "w") as stream:
            stream.write(value)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


class CommandFailed(RuntimeError):
    """`output` is what the command said. It can hold a credential: a statement with a
    password, a line of the environment file. keeping_output() files it; never print it."""

    def __init__(self, message, output):
        super().__init__(message)
        self.output = output


def run(args, **kwargs):
    # Never echo commands: some tool errors can include credentials.
    if kwargs.pop("capture_output", False) or kwargs.get("stdout") == subprocess.DEVNULL:
        # The runtime's migration, for one, says why it failed on standard output.
        kwargs["stdout"] = subprocess.PIPE
    result = subprocess.run([str(x) for x in args], stderr=subprocess.PIPE, **kwargs)
    if result.returncode:
        said = [part if isinstance(part, str) else part.decode(errors="replace") for part in (result.stdout, result.stderr) if part]
        raise CommandFailed(f"{Path(str(args[0])).name} failed (exit {result.returncode})", "\n".join(said))
    return result


@contextlib.contextmanager
def keeping_output(directory, operation):
    """Leave what a failed command said in a private file of `directory`, CONFIG_DIR, which
    holds the same credentials already, and name the file in the error. One file for each
    operation: a timer that fails every minute must not replace what a deploy left."""
    try:
        yield
    except RuntimeError as error:
        said, cause = [], error
        while cause is not None:
            # By name: ship.py loads the manage.py of more than one release.
            if getattr(cause, "output", None):
                said.insert(0, f"{cause}\n{cause.output[-100_000:]}")
            cause = cause.__context__
        if said:
            path = Path(directory) / f"failed-{operation}.log"
            # A full disk is a likely cause, and must not hide the failure itself.
            with contextlib.suppress(OSError):
                private_write(path, "\n".join(said))
                error.args = (f"{error}; what it said is in {path}, which can hold credentials",)
        raise


@contextlib.contextmanager
def stops_cleanly():
    """SIGTERM and SIGHUP end Python without running `finally`, and a second Ctrl-C ends
    the `finally` itself. Raise once and ignore the rest, so that what has to be put back
    and removed is. One already ignored, as under nohup, stays ignored."""
    previous = {number: signal.getsignal(number) for number in STOP_SIGNALS if signal.getsignal(number) is not signal.SIG_IGN}
    def stop(number, _):
        for each in previous:
            signal.signal(each, signal.SIG_IGN)
        raise SystemExit("Stopped by "+signal.Signals(number).name)
    for number in previous:
        signal.signal(number, stop)
    try:
        yield
    finally:
        for number, handler in previous.items():
            signal.signal(number, handler)


class Deployment:
    def __init__(self, env_path, manifest):
        self.env_path = Path(env_path).resolve()
        self.env = read_env(self.env_path)
        # Push services want a contact (plan: Release tooling). `init` runs before
        # ACME_EMAIL is filled in, so an empty subject takes it at deploy time.
        if not self.env.get("WEBPUSH_VAPID_SUBJECT") and self.env.get("ACME_EMAIL"):
            self.env["WEBPUSH_VAPID_SUBJECT"] = "mailto:"+self.env["ACME_EMAIL"]
        self.manifest = Path(manifest).resolve() if manifest else None
        if self.manifest:
            self.release_text = self.manifest.read_text()
            self.images = json.loads(self.release_text)
            self.env.update(self.images["images"])
        self.state = Path(self.env["STATE_DIR"])
        self.config = Path(self.env["CONFIG_DIR"])

    def compose(self, *args, **kwargs):
        # Clear accidental shell overrides; compose interpolation uses the exact private configuration.
        env = {**os.environ, **self.env}
        profiles = ["--profile", "demo", "--profile", "tools"] if args and args[0] in ("stop", "start", "restart", "ps", "down") else []
        overlays = ["-f", RELEASE / "compose.external-db.yml"] if self.external_database else []
        inventory = yaml.safe_load((RELEASE / "compose.yml").read_text())["services"]
        names = [name for name, service in inventory.items() if not service.get("profiles") and (not self.external_database or name != "timescaledb")]
        if self.env.get("IOT_ADAPTERS_ENABLED", "false").lower() == "true":
            overlays += ["-f", RELEASE / "compose.adapters.yml"]
            names += ADAPTER_SERVICES
        env["EXPECTED_SERVICES"] = ",".join(names)
        return run(["docker", "compose", "--project-directory", RELEASE, "--env-file", self.env_path,
                    "-f", RELEASE / "compose.yml", *overlays, *profiles, *args], env=env, **kwargs)

    def api_command(self, command, *args, **kwargs):
        """Run one of the API's console commands in the running API container."""
        return self.compose("exec", "-T", "api", "/app/api", command, *args, **kwargs)

    def one_off(self, command, *args, **kwargs):
        """Run one of the API's console commands in a container of its own, as the role that owns the database."""
        return self.compose("run", "--rm", "--no-deps", "-T", "migrate", "/app/api", command, *args, **kwargs)

    @property
    def api_private(self):
        """The API container's path of STATE_DIR/app/app/private, where commands write private files."""
        return "/app/storage/app/private/"

    @property
    def adapters_enabled(self):
        return self.env.get("IOT_ADAPTERS_ENABLED", "false").lower() == "true"

    def adapter_containers(self):
        if not self.adapters_enabled:
            return []
        result = run(["docker", "ps", "--filter", "label=iot.adapter.managed=true", "--filter", "label=iot.adapter.project="+self.env["COMPOSE_PROJECT_NAME"], "--format", "{{.Names}}"], capture_output=True)
        return result.stdout.decode().splitlines()

    def refuse_emqx(self):
        # ADR-019 removed EMQX. Deploying over an EMQX environment would start an empty
        # Mosquitto and devices would lose their credentials, so it must be migrated first.
        provider = self.env.get("DEVICE_BROKER_PROVIDER", "mosquitto")
        if provider != "mosquitto" or ((self.state / "emqx").is_dir() and not (self.state / "mosquitto/dynamic-security.json").exists()):
            raise ValueError("This environment still runs EMQX; migrate it with migrate_mosquitto.py from a release before ADR-019, then deploy this one")

    @property
    def external_database(self):
        return self.env.get("DATABASE_HOST", "timescaledb") != "timescaledb"

    def validate_database_host(self):
        if self.external_database:
            try:
                address = ipaddress.IPv4Address(self.env["DATABASE_HOST"])
            except ipaddress.AddressValueError:
                raise ValueError("DATABASE_HOST must be timescaledb or a private WireGuard IPv4 address") from None
            if not any(address in ipaddress.ip_network(cidr) for cidr in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")):
                raise ValueError("External database must use a private WireGuard IPv4 address")

    def database_command(self, *args, **kwargs):
        self.validate_database_host()
        if self.external_database:
            route = run(["ip", "-j", "route", "get", self.env["DATABASE_HOST"]], stdout=subprocess.PIPE, text=True)
            if not any(item.get("dev") == "wg-elwids" for item in json.loads(route.stdout)):
                raise ValueError("External database traffic must use the wg-elwids WireGuard interface")
            return self.compose("run", "--rm", "--no-deps", "-T", "db-client", *args, **kwargs)
        return self.compose("exec", "-T", "timescaledb", *args, **kwargs)

    def database_ready(self):
        if self.external_database:
            self.database_command("psql", "-v", "ON_ERROR_STOP=1", "-c", "SELECT 1", stdout=subprocess.DEVNULL)
        else:
            self.compose("up", "-d", "--wait", "timescaledb", stdout=subprocess.DEVNULL)

    @contextlib.contextmanager
    def lock(self, wait=0):
        self.config.mkdir(parents=True, exist_ok=True, mode=0o700)
        with (self.config / "operation.lock").open("w") as stream:
            # systemd starts timers that fall in the same minute together, so they
            # race for this lock; the losers wait for it instead of failing.
            started = time.monotonic()
            announced = False
            while True:
                try:
                    fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    waited = time.monotonic() - started
                    if waited >= wait:
                        raise BlockingIOError("Another release operation holds the lock") from None
                    if waited >= 10 and not announced:
                        print("Waiting for another release operation to finish.", file=sys.stderr)
                        announced = True
                    time.sleep(min(1, wait - waited))
            yield

    def validate(self):
        self.validate_database_host()
        self.refuse_emqx()
        for key in BROKER_KEYS:
            if not re.fullmatch(r"[a-f0-9]{64}", self.env.get(key, "")):
                raise ValueError(key+" must be a generated 256-bit secret")
        if self.env_path.stat().st_mode & 0o077:
            raise ValueError("Environment file must have mode 0600")
        if self.env.get("DEPLOY_ENVIRONMENT") not in ("staging", "production"):
            raise ValueError("Environment must be staging or production")
        if self.env["DEPLOY_ENVIRONMENT"] == "production" and self.env.get("IOT_STAGING_DEMO_ENABLED") != "false":
            raise ValueError("Production must disable demo data")
        if not re.fullmatch(r"[a-z0-9]+(?:[.-][a-z0-9]+)+", self.env["DOMAIN"]):
            raise ValueError("Invalid domain")
        legacy = self.env.get("LEGACY_DOMAIN", "")
        if legacy and (legacy == self.env["DOMAIN"] or not re.fullmatch(r"[a-z0-9]+(?:[.-][a-z0-9]+)+", legacy)):
            raise ValueError("LEGACY_DOMAIN must be a different valid domain")
        if self.env.get("PORTAL_ADDRESSES", "off") not in ("on", "off"):
            raise ValueError("PORTAL_ADDRESSES must be on or off")
        if self.portal_addresses and not re.fullmatch(r"[0-9a-f]{64}", self.env.get("PORTAL_ADDRESSES_TOKEN", "")):
            raise ValueError("PORTAL_ADDRESSES=on needs PORTAL_ADDRESSES_TOKEN: 64 hex characters (openssl rand -hex 32)")
        if not re.fullmatch(r"[a-z][a-z0-9-]+", self.env["COMPOSE_PROJECT_NAME"]):
            raise ValueError("Invalid Compose project name")
        for path in (self.state, self.config):
            if not path.is_absolute() or str(path) in ("/", "/srv", "/var", "/home"):
                raise ValueError("State/config must be dedicated absolute directories")
        for key in (*SECRET_KEYS, "APP_KEY", "MAIL_USERNAME", "MAIL_PASSWORD", "MAIL_FROM_ADDRESS", "ACME_EMAIL", "ALERT_EMAIL"):
            if not self.env.get(key):
                raise ValueError(f"Missing private input: {key}")
        for key in SECRET_KEYS:
            if not re.fullmatch(r"[a-f0-9]{64}", self.env[key]):
                raise ValueError(f"{key} must be generated, URL-safe 256-bit secret")
        # Super administrators can save provider keys in admin (spec 010), so an enabled
        # assistant needs no key here; it stays unavailable until one exists.
        if self.env.get("IOT_ASSISTANT_PROVIDER", "openai") not in ("openai", "anthropic"):
            raise ValueError("IOT_ASSISTANT_PROVIDER must be openai or anthropic")
        if self.env.get("IOT_AGENTS_ENABLED") == "true" and not all(self.env.get(key) for key in PASSPORT_KEYS):
            raise ValueError("Agent access enabled without Passport keys; run manage.py passport-keys")
        if self.env.get("IOT_SIGN_IN_APPLICATIONS_ENABLED") == "true" and not all(self.env.get(key) for key in PASSPORT_KEYS):
            raise ValueError("Sign-in apps enabled without Passport keys; run manage.py passport-keys")
        push = [bool(self.env.get(key)) for key in WEBPUSH_KEYS]
        if any(push) and not all(push):
            raise ValueError("Only one push key is set; restore the pair from backup")
        if not any(push):
            print("Push alerts are off: no push keys. Run manage.py webpush-keys to turn them on.", file=sys.stderr)
        elif not re.fullmatch(r"[A-Za-z0-9_-]{87}", self.env["WEBPUSH_VAPID_PUBLIC_KEY"]) or not re.fullmatch(r"[A-Za-z0-9_-]{43}", self.env["WEBPUSH_VAPID_PRIVATE_KEY"]):
            raise ValueError("Push keys must be a base64url P-256 pair (manage.py webpush-keys)")
        if not re.fullmatch(r"[A-Za-z0-9+/]{86}==", self.env.get(PASSKEYS_SECRET, "")):
            raise ValueError("PASSKEYS_USER_HANDLE_SECRET must be generated: run manage.py passkeys-secret once and back up the environment file")
        self.nats_capacity()
        if bool(self.env.get("ALERT_SMTP_USERNAME")) != bool(self.env.get("ALERT_SMTP_PASSWORD")):
            raise ValueError("Separate alert SMTP username and password must both be set")
        if not self.manifest:
            raise ValueError("A release manifest is required")
        if self.images.get("format") != MANIFEST_FORMAT:
            raise ValueError("This manifest is from a release that still had the PHP application (ADR-065); deploy it with that release's own source")
        if not re.fullmatch(r"[a-f0-9]{64}", self.env.get(API_GO_DB_PASSWORD, "")):
            raise ValueError("Missing API_GO_DB_PASSWORD: 64 hex characters (openssl rand -hex 32); keep it in the environment file")
        expected = set(IMAGES)
        actual = set(self.images["images"])
        if actual not in (expected, expected | set(ADAPTER_IMAGES)):
            raise ValueError("Release manifest must contain six application images and optionally both adapter images")
        if self.adapters_enabled:
            if not set(ADAPTER_IMAGES) <= actual:
                raise ValueError("Enabled adapters require both immutable adapter images")
            if not re.fullmatch(r"[a-f0-9]{64}", self.env.get("IOT_ADAPTER_MANAGER_TOKEN", "")):
                raise ValueError("Adapters require a generated private manager token")
            if self.webhook_host() and not re.fullmatch(r"[a-f0-9]{64}", self.env.get("IOT_WEBHOOK_RECEIVER_TOKEN", "")):
                raise ValueError("Webhook sources require a generated private IOT_WEBHOOK_RECEIVER_TOKEN")
        for key in actual:
            if not re.fullmatch(r"[a-z0-9./_-]+@sha256:[a-f0-9]{64}", self.env[key]):
                raise ValueError(f"{key} is not an immutable image digest")
        self.compose("config", "--quiet", stdout=subprocess.DEVNULL)

    def webhook_host(self):
        url = self.env.get("IOT_WEBHOOK_PUBLIC_URL", "")
        if not url:
            return ""
        match = re.fullmatch(r"https://([a-z0-9-]+(?:\.[a-z0-9-]+)+)/?", url)
        if not match:
            raise ValueError("IOT_WEBHOOK_PUBLIC_URL must be an https:// host name, for example https://hooks.example.com")
        return match.group(1)

    @property
    def portal_addresses(self):
        return self.env.get("PORTAL_ADDRESSES", "off") == "on"

    def render(self):
        from monitoring import render as render_monitoring
        self.config.mkdir(parents=True, exist_ok=True, mode=0o700)
        render_monitoring(ROOT, self.config, self.env['DEPLOY_ENVIRONMENT'], self.env['DOMAIN'], private_write)
        # After a domain change the previous hostnames keep working: web hosts redirect
        # (308 keeps API methods) and the MQTT name still answers ACME challenges so its
        # certificate stays valid for devices configured with the old broker address.
        legacy, domain = self.env.get("LEGACY_DOMAIN", ""), self.env["DOMAIN"]
        redirects = "".join(f"{host}.{legacy} {{\n    redir https://{host}.{domain}{{uri}} 308\n}}\n" for host in ("app", "admin", "api", "ops")) if legacy else ""
        challenge = f"http://mqtt.{legacy} {{\n    handle /.well-known/acme-challenge/* {{\n        root * /var/www/acme\n        file_server\n    }}\n    handle {{\n        respond 404\n    }}\n}}\n" if legacy else ""
        private_write(self.config / "legacy.Caddyfile", redirects, 0o644)
        private_write(self.config / "legacy-acme.Caddyfile", challenge, 0o644)
        # Webhook adapter sources (ADR-022): only /w/* reaches the receiver.
        host = self.webhook_host() if self.adapters_enabled else ""
        hooks = f"{host} {{\n    @ingest path /w/*\n    handle @ingest {{\n        reverse_proxy webhook-receiver:8095\n    }}\n    respond 404\n}}\n" if host else ""
        private_write(self.config / "webhooks.Caddyfile", hooks, 0o644)
        # Portal addresses (spec 036, ADR-050): one catch-all site that gets a certificate
        # for a host only after the API says it is an address that serves. The named sites
        # are more specific and still win. The token stays in Caddy's environment.
        ask = "    on_demand_tls {\n        ask http://api-web:80/api/internal/portal-addresses/ask?token={$PORTAL_ADDRESSES_TOKEN}\n    }\n" if self.portal_addresses else ""
        site = "https:// {\n    tls {\n        on_demand\n    }\n    encode gzip\n    @internal path /internal/* /api/internal/*\n    respond @internal 404\n    reverse_proxy portal:80\n}\n" if self.portal_addresses else ""
        private_write(self.config / "addresses-global.Caddyfile", ask, 0o644)
        private_write(self.config / "addresses.Caddyfile", site, 0o644)
        capacity = self.nats_capacity()
        # Sync every JetStream write: the default 2-minute interval lets a host crash drop
        # acknowledged telemetry and break the workflow checkpoint's continuity.
        private_write(self.config / "nats.conf", 'jetstream { store_dir: "/data", max_file_store: '+str(capacity)+', max_memory_store: 64MB, sync_interval: always }\nhttp_port: 8222\nauthorization { users: [{user: "runtime", password: "'+self.env['NATS_PASSWORD']+'"}] }\n', 0o644)
        sql = (RELEASE / "init-db.sql").read_text()
        for key in ("API_DB_PASSWORD", "RUNTIME_DB_PASSWORD"):
            if not re.fullmatch(r"[a-f0-9]{64}", self.env[key]): raise ValueError("Unsafe generated database credential")
            sql = sql.replace("__"+key+"__", self.env[key])
        private_write(self.config / "init-db.sql", sql, 0o644)
        domain = self.env["DOMAIN"]
        scrape = [
            {"job_name": "api", "metrics_path": "/internal/ops/metrics", "authorization": {"credentials": self.env["IOT_METRICS_TOKEN"]}, "static_configs": [{"targets": ["api-web:80"]}]},
            {"job_name": "host", "static_configs": [{"targets": ["node-exporter:9100"]}]},
            {"job_name": "prometheus", "static_configs": [{"targets": ["localhost:9090"]}]},
        ]
        if self.external_database:
            self.validate_database_host()
            scrape[1]['static_configs'].append({'targets': [self.env['DATABASE_HOST']+':9100'], 'labels': {'role': 'database'}})
        for job, target in [('containers', 'container-metrics:9101'), ('alertmanager', 'alertmanager:9093'), ('loki', 'loki:3100'), ('alloy', 'alloy:12345'), ('blackbox', 'blackbox:9115')]:
            scrape.append({'job_name': job, 'static_configs': [{'targets': [target]}]})
        for name, module, targets in [("health", "http_ok", ["http://api-web/health/ready", "http://runtime:8081/health/ready", "http://broker-admin:8082/health/ready", "https://app."+domain, "https://api."+domain+"/up"]), ("mqtt", "mqtt_tls", ["mqtt."+domain+":8883"])]:
            scrape.append({"job_name": name, "metrics_path": "/probe", "params": {"module": [module]}, "static_configs": [{"targets": targets}], "relabel_configs": [{"source_labels": ["__address__"], "target_label": "__param_target"}, {"source_labels": ["__param_target"], "target_label": "instance"}, {"target_label": "__address__", "replacement": "blackbox:9115"}]})
        private_write(self.config / "prometheus.yml", yaml.safe_dump({"global": {"scrape_interval": "30s", "evaluation_interval": "30s"}, "rule_files": ["/etc/prometheus/alerts.yml"], "alerting": {"alertmanagers": [{"static_configs": [{"targets": ["alertmanager:9093"]}]}]}, "scrape_configs": scrape}), 0o644)
        from notification_monitoring import alertmanager_config
        private_write(self.config / "alertmanager.yml", yaml.safe_dump(alertmanager_config(self.env)), 0o644)

    def nats_capacity(self):
        defaults = {"STORE": 24<<30, "CONTROL": 64<<20, "EVENTS": 4<<30, "TELEMETRY": 12<<30, "COMMITTED": 4<<30, "DEAD_LETTER": 256<<20}
        limits = {}
        for name, default in defaults.items():
            key = "IOT_NATS_"+name+"_MAX_BYTES"
            raw = str(self.env.get(key) or default)
            if not raw.isdecimal() or not 1<<20 <= int(raw) <= 1<<40:
                raise ValueError(key+" must be bytes between 1 MiB and 1 TiB")
            limits[name] = int(raw)
        if sum(v for k, v in limits.items() if k != "STORE") > limits["STORE"] * 0.9:
            raise ValueError("JetStream store requires at least 10% capacity outside configured streams")
        return limits["STORE"]

    def layout(self):
        if self.adapters_enabled:
            directory = self.state / "device-adapters"
            directory.mkdir(parents=True, exist_ok=True)
            directory.chmod(0o700)
        owners = {"app": (33, 33), "mosquitto": (BROKER_UID, BROKER_UID), "prometheus": (65534, 65534), "alertmanager": (65534, 65534), "grafana": (472, 0), "loki": (10001, 10001)}
        for name in ("postgres", "app", "nats", "mosquitto", "mqtt-certs", "caddy", "prometheus", "alertmanager", "grafana", "loki", "alloy", "metrics", "simulators", "simulator-config"):
            path = self.state / name
            path.mkdir(parents=True, exist_ok=True)
            path.chmod(0o755)
            if name in owners:
                os.chown(path, *owners[name])
        for path in (self.state / "mqtt-certs").glob("*.pem"):
            os.chown(path, BROKER_UID, BROKER_UID)
        for name in ("app", "app/private", "app/public", "logs"):
            path = self.state / "app" / name
            path.mkdir(parents=True, exist_ok=True)
            os.chown(path, 33, 33)
            path.chmod(0o755)

    def running(self):
        return self.compose("ps", "--services", "--status", "running", stdout=subprocess.PIPE, text=True).stdout.split()

    def broker_init(self):
        target = self.state / "mosquitto/dynamic-security.json"
        if target.exists():
            return # Never reset existing credentials/ACLs.
        run(["docker", "run", "--rm", "--user", "0", "-v", str(target.parent)+":/data", "eclipse-mosquitto:2.0.22@sha256:199ea8ef2e35ec2b1b37e59cfd1dbae538ed4dfa4a2251a121a52215a6248a21", "mosquitto_ctrl", "dynsec", "init", "/data/dynamic-security.json", "elwids-admin", self.env["MOSQUITTO_ADMIN_PASSWORD"]], stdout=subprocess.DEVNULL)
        config = json.loads(target.read_text())
        config["defaultACLAccess"] = {"publishClientSend": False, "publishClientReceive": False, "subscribe": False, "unsubscribe": True}
        private_write(target, json.dumps(config), 0o600)
        os.chown(target, 1883, 1883)

    def wait(self, url, timeout=120):
        deadline = time.monotonic()+timeout
        while time.monotonic() < deadline:
            try:
                # In-container requests work before public DNS/certificates are ready.
                self.compose("exec", "-T", "api", "curl", "--fail", "--silent", "--max-time", "5", url, stdout=subprocess.DEVNULL)
                return
            except RuntimeError:
                time.sleep(2)
        raise RuntimeError("Service readiness timed out")

    def deploy(self, backup_env, checkpoint_current=True):
        # The first release with passkeys (spec 034) generates their secret; later ones keep it.
        if add_passkeys_secret(self.env_path):
            self.env[PASSKEYS_SECRET] = read_env(self.env_path)[PASSKEYS_SECRET]
            print("Generated PASSKEYS_USER_HANDLE_SECRET. Back up the environment file.", file=sys.stderr)
        # AI agents, partner connections and sign-in apps are turned on in the admin app, which
        # needs these keys to be there already (spec 049).
        if add_passport_keys(self.env_path):
            self.env.update({key: read_env(self.env_path)[key] for key in PASSPORT_KEYS})
            print("Generated the Passport key pair. Back up the environment file.", file=sys.stderr)
        self.validate()
        if (self.config / "DEPLOYMENT_INCOMPLETE").exists():
            raise ValueError("Previous deployment did not complete; follow the recovery runbook before retrying")
        self.render()
        self.layout()
        if not (self.state / "mqtt-certs/fullchain.pem").is_file():
            raise ValueError("Issue MQTT certificates before deployment")
        if backup_env:
            self.restic(backup_env, "snapshots", "--json", stdout=subprocess.DEVNULL)
        else:
            raise ValueError("Configure off-host backup access before deployment")
        self.require_database_access()
        self.compose("pull", stdout=subprocess.DEVNULL)
        self.broker_init()
        old_manifest = self.config / "current-release.json"
        if old_manifest.exists():
            # Back up with the currently running release, not new images.
            current = Deployment(self.env_path, old_manifest)
            if checkpoint_current:
                current.backup(backup_env, resume_first=False)
            shutil.copy2(old_manifest, self.config / "previous-release.json")
        private_write(self.config / "DEPLOYMENT_INCOMPLETE", self.release_text)
        # Quiesce before migrations and guarantee one runtime across release changes.
        if self.adapters_enabled:
            self.compose("stop", "adapter-manager", "adapter-worker", stdout=subprocess.DEVNULL)
            tenants = self.adapter_containers()
            if tenants: run(["docker", "stop", "--time", "20", *tenants], stdout=subprocess.DEVNULL)
        self.compose("stop", "caddy", "simulator", "gps-simulator", *WRITERS, stdout=subprocess.DEVNULL)
        self.database_ready()
        # Extensions the migrations use need the superuser: the application role may not create
        # them (spec 009's pg_trgm stopped the first deploy of its release on the pilot).
        self.database_command("psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-c", "CREATE EXTENSION IF NOT EXISTS pg_trgm", stdout=subprocess.DEVNULL)
        # So do schemas: the migrations leave `api_go` alone when it exists, and iot_api may
        # not create it.
        self.database_command("psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-c", "CREATE SCHEMA IF NOT EXISTS api_go AUTHORIZATION iot_api", stdout=subprocess.DEVNULL)
        # Generated files are atomically replaced. Recreate their bind mounts so
        # Docker cannot retain the previous config inode after a release.
        self.compose("up", "-d", "--force-recreate", "--wait", "nats", BROKER, stdout=subprocess.DEVNULL)
        self.compose("up", "-d", "--force-recreate", "broker-admin", stdout=subprocess.DEVNULL)
        self.compose("run", "--rm", "--no-deps", "migrate", "curl", "--fail", "--silent", "--retry", "20", "--retry-connrefused", "--retry-delay", "1", "--max-time", "3", "http://broker-admin:8082/health/ready", stdout=subprocess.DEVNULL)
        self.compose("run", "--rm", "migrate", stdout=subprocess.DEVNULL)
        self.compose("run", "--rm", "runtime-migrate", stdout=subprocess.DEVNULL)
        # The API's role, whose rights cover the tables just made, and the database's owner.
        self.claim()
        self.compose("run", "--rm", "--no-deps", "-T", "api", "/app/api", "devices:reprovision-broker", stdout=subprocess.DEVNULL)
        services = yaml.safe_load((RELEASE / "compose.yml").read_text())["services"]
        # The broker and broker-admin are already up; recreating them would drop every device again.
        applications = [name for name, service in services.items() if not service.get("profiles") and name not in ("timescaledb", "nats", BROKER, "broker-admin")]
        if self.adapters_enabled: applications += ADAPTER_SERVICES
        self.compose("up", "-d", "--force-recreate", "--no-deps", *applications, stdout=subprocess.DEVNULL)
        if self.adapters_enabled and tenants: run(["docker", "start", *tenants], stdout=subprocess.DEVNULL)
        self.wait("http://api-web/health/ready")
        if self.env.get("DEPLOY_ENVIRONMENT") == "staging" and self.env.get("IOT_STAGING_DEMO_ENABLED") == "true" and all((self.state / "simulator-config" / (name+".json")).is_file() for name in ("meter", "gps")):
            self.compose("--profile", "demo", "up", "-d", "simulator", "gps-simulator", stdout=subprocess.DEVNULL)
        self.smoke()
        private_write(old_manifest, self.release_text)
        (self.config / "DEPLOYMENT_INCOMPLETE").unlink()

    def require_database_access(self):
        """An external database admits only the roles its pg_hba.conf names (pg_hba.pilot.conf).

        Without a rule for iot_api_go a deploy would stop at its claim, with the platform
        already down, so refuse before anything stops.
        """
        if not self.external_database:
            return
        rule = "SELECT count(*) FROM pg_hba_file_rules WHERE error IS NULL AND auth_method <> 'reject' AND type LIKE 'host%' AND user_name && ARRAY['iot_api_go', 'all']"
        found = self.database_command("psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-At", "-c", rule, stdout=subprocess.PIPE, text=True).stdout.strip()
        if found == "0":
            raise ValueError("The external database's pg_hba.conf admits no iot_api_go: add its line from deploy/release/pg_hba.pilot.conf on the database host and reload PostgreSQL")

    def claim(self):
        """Give the API its database role, and take a database the PHP application still owns.

        The API family is stopped by now. On a database this application already owns
        `api:claim` changes nothing. On one PHP owns it waits up to a minute for its
        heartbeats to go stale, refuses while PHP has queued work (docs/ops/release.md) and
        signs everyone out. A refusal leaves DEPLOYMENT_INCOMPLETE for review.
        """
        password = self.env[API_GO_DB_PASSWORD]
        if not re.fullmatch(r"[a-f0-9]{64}", password):
            raise ValueError("Unsafe generated database credential")
        # On standard input, so the password is never on a command line.
        sql = (RELEASE / "api-go-role.sql").read_text().replace("__"+API_GO_DB_PASSWORD+"__", password)
        self.database_command("psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-q", input=sql.encode(), stdout=subprocess.DEVNULL)
        self.compose("run", "--rm", "--no-deps", "-T", "api", "/app/api", "api:claim", "--by=release", "--wait=60", stdout=subprocess.DEVNULL)
        # Its own tables in `api_go` (sessions, queue, cache locks) before anything starts:
        # the workers and scheduler come up with the API, not after its start-up migrate, and
        # would fail their first loop or skip a scheduled minute without them. A failure stops
        # the deploy here. The API image still migrates on start, which then finds nothing to do.
        self.compose("run", "--rm", "--no-deps", "-T", "api", "/app/api", "migrate", "--force", stdout=subprocess.DEVNULL)

    def restic(self, backup_env, *args, **kwargs):
        if not backup_env:
            raise ValueError("--backup-env is required")
        path = Path(backup_env)
        if path.stat().st_mode & 0o077:
            raise ValueError("Backup environment must have mode 0600")
        env = read_env(path)
        repository = env.get("RESTIC_REPOSITORY", "")
        if not repository.startswith(("s3:https://", "sftp:")):
            raise ValueError("Use an off-host encrypted S3 or SFTP repository")
        return run(["restic", *args], env={**os.environ, **env}, **kwargs)

    def backup(self, backup_env, resume_first=True):
        """Take a recovery checkpoint with every writer stopped, then send it off the host.

        The platform resumes before the upload and prune: the checkpoint is a complete
        local copy by then. A deploy passes resume_first=False, which keeps the time
        between its checkpoint and the migrations short. Writers still run for a moment
        in between, and what they write then is not in the checkpoint.
        """
        if (self.config / "DEPLOYMENT_INCOMPLETE").exists():
            raise ValueError("An incomplete deployment must be reconciled before creating a recovery checkpoint")
        # Preflight remote access before any downtime; do not initialize repositories implicitly.
        # A backup stopped during its upload leaves its lock, which refuses the next prune:
        # this removes only those whose process is gone.
        self.restic(backup_env, "unlock", stdout=subprocess.DEVNULL)
        self.restic(backup_env, "snapshots", "--json", stdout=subprocess.DEVNULL)
        running = self.running()
        tenants = self.adapter_containers()
        with stops_cleanly():
            checkpoint = Path(tempfile.mkdtemp(prefix="checkpoint-", dir=self.config))
            try:
                captured = False
                stopping = []
                def stop(*names):
                    stopping.extend(names)
                    self.compose("stop", *names, stdout=subprocess.DEVNULL)
                try:
                    if self.adapters_enabled:
                        stop("adapter-manager", "adapter-worker")
                        if tenants:
                            stopping.extend(tenants)
                            run(["docker", "stop", "--time", "20", *tenants], stdout=subprocess.DEVNULL)
                    stop("caddy", "simulator", "gps-simulator", BROKER, "broker-admin")
                    # Expire command deadlines while the runtime can still reconcile outcomes.
                    time.sleep(45)
                    stop(*WRITERS)
                    stop("nats")
                    with (checkpoint / "database.dump").open("wb") as stream:
                        self.database_command("pg_dump", "-U", "postgres", "-d", "iot", "-Fc", stdout=stream)
                    # Broker and JetStream files are copied only while their owners are stopped.
                    run(["tar", "-C", self.state, "-czf", checkpoint / "state.tar.gz", "app", "nats", "mosquitto", "simulators", "simulator-config", "mqtt-certs", "caddy", *(["device-adapters"] if self.adapters_enabled else [])], stdout=subprocess.DEVNULL)
                    shutil.copy2(self.env_path, checkpoint / "environment")
                    private_write(checkpoint / "release.json", self.release_text)
                    private_write(checkpoint / "checkpoint.json", json.dumps({"format": 1, "created_at": time.time(), "project": self.env["COMPOSE_PROJECT_NAME"], "quiesced": True}))
                    captured = True
                    if not resume_first:
                        self.upload_checkpoint(backup_env, checkpoint)
                except SystemExit:
                    self.finish_stopping([name for name in running if name in stopping], [name for name in tenants if name in stopping])
                    raise
                finally:
                    # A request to stop that arrives now waits until the services are back.
                    signal.pthread_sigmask(signal.SIG_BLOCK, STOP_SIGNALS)
                    try:
                        self.resume(running, tenants)
                    except Exception as error:
                        # Said now: an upload that fails too would be the only error shown.
                        print("Services did not restart: "+str(error), file=sys.stderr)
                        raise
                    finally:
                        signal.pthread_sigmask(signal.SIG_UNBLOCK, STOP_SIGNALS)
                        # A complete checkpoint is sent even when a service did not come back.
                        if captured and resume_first:
                            self.upload_checkpoint(backup_env, checkpoint)
            finally:
                # It holds the database and every secret, so it is removed however the
                # backup ends, short of SIGKILL or power loss. A folder one of those leaves
                # is the operator's to remove: it may be what they restore from.
                shutil.rmtree(checkpoint)
        self.ping_heartbeat("BACKUP_HEARTBEAT_URL")

    def finish_stopping(self, services, tenants):
        """Wait out a stop that was cut short. Docker carries it on by itself, and starting a
        container that is still stopping does nothing: it would exit and stay down."""
        # A session of its own: Ctrl-C reaches every process of the terminal's.
        quiet = {"stdout": subprocess.DEVNULL, "start_new_session": True}
        if services:
            self.compose("stop", *services, **quiet)
        if tenants:
            run(["docker", "stop", "--time", "20", *tenants], **quiet)

    def resume(self, running, tenants):
        """Restart only what was running before the maintenance window."""
        quiet = {"stdout": subprocess.DEVNULL, "start_new_session": True}
        try:
            dependencies = [name for name in ("nats", BROKER) if name in running]
            if dependencies:
                self.compose("up", "-d", "--no-recreate", "--wait", *dependencies, **quiet)
            remaining = [name for name in running if name not in dependencies]
            if remaining:
                self.compose("start", *remaining, **quiet)
        finally:
            if tenants: run(["docker", "start", *tenants], **quiet)

    def upload_checkpoint(self, backup_env, checkpoint):
        self.restic(backup_env, "backup", checkpoint, "--tag", self.env["COMPOSE_PROJECT_NAME"], "--tag", "iot-checkpoint-v1", stdout=subprocess.DEVNULL)
        self.restic(backup_env, "forget", "--tag", self.env["COMPOSE_PROJECT_NAME"], "--group-by", "tags", "--keep-daily", "7", "--keep-weekly", "4", "--prune", stdout=subprocess.DEVNULL)
        private_write(self.state / "metrics/backup.prom", f"iot_backup_success_timestamp_seconds {int(time.time())}\n", 0o644)

    def restore(self, backup_env, snapshot, destination):
        if self.external_database:
            raise ValueError("Remote database restore is disabled: restore the checkpoint on an isolated single-node recovery host, verify quarantine, then migrate to a new database host")
        # deploy/ansible/host.yml mounts a new filesystem for the logs at STATE_DIR/loki.
        # Logs in it mean that this host has run a deployment.
        if self.state.exists() and any(path.name != "loki" or any(entry.name != "lost+found" for entry in path.iterdir()) for path in self.state.iterdir()):
            raise ValueError("Restore requires an empty dedicated state directory on an isolated host")
        if not destination or Path(destination).exists():
            raise ValueError("--restore-dir must be a new private absolute directory")
        target = Path(destination)
        if not target.is_absolute():
            raise ValueError("Restore directory must be absolute")
        target.mkdir(mode=0o700, parents=True)
        self.restic(backup_env, "restore", snapshot, "--target", target, stdout=subprocess.DEVNULL)
        checkpoints = list(target.rglob("checkpoint.json"))
        if len(checkpoints) != 1 or not json.loads(checkpoints[0].read_text()).get("quiesced"):
            raise ValueError("Expected exactly one quiesced recovery checkpoint")
        source = checkpoints[0].parent
        backup_images = json.loads((source / "release.json").read_text())["images"]
        if backup_images != self.images["images"]:
            raise ValueError("Restore must use the exact backed-up release manifest")
        original = read_env(source / "environment")
        # An EMQX environment never had a Mosquitto admin password (ADR-019).
        if original.get("DEVICE_BROKER_PROVIDER", "mosquitto") != "mosquitto" or not original.get("MOSQUITTO_ADMIN_PASSWORD"):
            raise ValueError("The backup is from an EMQX environment; restore it with the release that took it")
        if any(original.get(k) != self.env.get(k) for k in BROKER_KEYS):
            raise ValueError("Restore requires backed-up Mosquitto credentials")
        if any(original.get(k) != self.env.get(k) for k in (*SECRET_KEYS, "APP_KEY")):
            raise ValueError("Restore requires the backed-up encryption and service credentials")
        if any(original.get(k) and original.get(k) != self.env.get(k) for k in PASSPORT_KEYS):
            raise ValueError("Restore requires the backed-up Passport keys")
        if any(original.get(k) and original.get(k) != self.env.get(k) for k in WEBPUSH_KEYS):
            raise ValueError("Restore requires the backed-up push keys")
        if original.get(PASSKEYS_SECRET) and original.get(PASSKEYS_SECRET) != self.env.get(PASSKEYS_SECRET):
            raise ValueError("Restore requires the backed-up passkeys secret")
        if original.get("IOT_ADAPTERS_ENABLED", "false") != self.env.get("IOT_ADAPTERS_ENABLED", "false"):
            raise ValueError("Restore requires the backed-up adapter feature configuration")
        if self.adapters_enabled and original.get("IOT_ADAPTER_MANAGER_TOKEN") != self.env.get("IOT_ADAPTER_MANAGER_TOKEN"):
            raise ValueError("Restore requires the backed-up adapter manager credential")
        self.validate()
        self.layout()
        self.render()
        # Prevent archive path traversal; archives come from our backup writer.
        import tarfile
        with tarfile.open(source / "state.tar.gz") as archive:
            archive.extractall(self.state, filter="data")
        self.layout()
        self.compose("up", "-d", "--wait", "timescaledb", stdout=subprocess.DEVNULL)
        # A new host's database has only init-db.sql's roles; the dump may also name the API's.
        self.compose("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", restore_roles_sql(), stdout=subprocess.DEVNULL)
        for sql in ["DROP DATABASE iot WITH (FORCE)", "CREATE DATABASE iot"]:
            self.compose("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", sql, stdout=subprocess.DEVNULL)
        self.compose("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-c", "CREATE EXTENSION IF NOT EXISTS timescaledb; SELECT timescaledb_pre_restore();", stdout=subprocess.DEVNULL)
        with (source / "database.dump").open("rb") as stream:
            self.compose("exec", "-T", "timescaledb", "pg_restore", "--exit-on-error", "-U", "postgres", "-d", "iot", stdin=stream, stdout=subprocess.DEVNULL)
        self.compose("exec", "-T", "timescaledb", "psql", "-U", "postgres", "-d", "iot", "-v", "ON_ERROR_STOP=1", "-c", "SELECT timescaledb_post_restore();", stdout=subprocess.DEVNULL)
        self.compose("run", "--rm", "-e", "IOT_RECOVERY_MODE=true", "-e", "DATABASE_URL=postgres://postgres:"+self.env["POSTGRES_PASSWORD"]+"@timescaledb:5432/iot?sslmode=disable", "migrate", "/app/api", "deployment:quarantine-restore", stdout=subprocess.DEVNULL)
        # Restore archive extraction deliberately discards ownership; restore container UIDs.
        for name, owner in (("app", (33, 33)), ("mosquitto", (BROKER_UID, BROKER_UID)), ("mqtt-certs", (BROKER_UID, BROKER_UID))):
            for path in [self.state/name, *(self.state/name).rglob("*")]:
                if not path.is_symlink(): os.chown(path, *owner)
        if self.adapters_enabled:
            for tenant in (self.state / "device-adapters").iterdir():
                if not tenant.is_dir(): continue
                for name, owner in (("runtime", (1000,1000)), ("broker", (1883,1883)), ("tls", (1883,1883))):
                    directory=tenant/name
                    if directory.exists():
                        for entry in [directory, *directory.rglob("*")]:
                            if not entry.is_symlink(): os.chown(entry,*owner)
        # No runtime, broker, workers, scheduler or public ingress starts after restore.
        private_write(self.config / "RESTORE_QUARANTINE", "Review pending commands, queues and webhook deliveries before resuming.\n")
        print("Database and durable state restored in quarantine. No commands or notifications can execute. Follow the restore runbook.")

    def certificates(self, cloudflare_file=None, dry_run=False):
        mode = "cloudflare" if cloudflare_file else self.env.get("MQTT_ACME_CHALLENGE", "webroot")
        if mode not in ("cloudflare", "webroot"):
            raise ValueError("MQTT_ACME_CHALLENGE must be webroot or cloudflare")
        domain = "mqtt."+self.env["DOMAIN"]
        # --cert-name pins the lineage directory read below, even when the name set changes.
        args = ["certbot", "certonly", "--non-interactive", "--agree-tos", "--email", self.env["ACME_EMAIL"], "--cert-name", domain, "-d", domain, "--keep-until-expiring", "--expand"]
        if self.env.get("LEGACY_DOMAIN"):
            # Devices configured with the previous broker hostname keep verifying TLS.
            args[args.index("--keep-until-expiring"):args.index("--keep-until-expiring")] = ["-d", "mqtt."+self.env["LEGACY_DOMAIN"]]
        bootstrap = None
        if mode == "cloudflare":
            cloudflare_file = cloudflare_file or self.env.get("CLOUDFLARE_CREDENTIALS_FILE")
            if not cloudflare_file or not Path(cloudflare_file).is_file():
                raise ValueError("Provide a private Certbot Cloudflare credential file")
            if Path(cloudflare_file).stat().st_mode & 0o077:
                raise ValueError("Cloudflare credentials must have mode 0600")
            args += ["--dns-cloudflare", "--dns-cloudflare-credentials", cloudflare_file, "--dns-cloudflare-propagation-seconds", "60"]
        else:
            webroot = self.state / "acme-webroot"
            webroot.mkdir(parents=True, exist_ok=True, mode=0o755)
            webroot.chmod(0o755)
            args += ["--webroot", "--webroot-path", str(webroot)]
        if dry_run:
            args += ["--dry-run"]
        try:
            if mode == "webroot" and "caddy" not in self.running():
                # Initial issuance must work before the broker has certificates.
                bootstrap = self.compose("run", "--rm", "-d", "--no-deps", "--service-ports", "caddy", "caddy", "run", "--config", "/etc/caddy/Acme.Caddyfile", "--adapter", "caddyfile", stdout=subprocess.PIPE, text=True).stdout.strip()
                if not re.fullmatch(r"[a-f0-9]{12,64}", bootstrap):
                    raise RuntimeError("Could not identify temporary ACME container")
            run(args, stdout=subprocess.DEVNULL)
        finally:
            if bootstrap and re.fullmatch(r"[a-f0-9]{12,64}", bootstrap):
                run(["docker", "stop", bootstrap], stdout=subprocess.DEVNULL)
        if dry_run:
            return # Never deploy a staging-CA certificate or restart the broker.
        target = self.state / "mqtt-certs"
        target.mkdir(parents=True, exist_ok=True)
        written = 0
        for filename in ("fullchain.pem", "privkey.pem"):
            content = (Path("/etc/letsencrypt/live") / domain / filename).read_text()
            # Written only when it changed: its time says below whether the broker has read it.
            if not (target / filename).exists() or (target / filename).read_text() != content:
                private_write(target / filename, content, 0o640)
            os.chown(target / filename, BROKER_UID, BROKER_UID)
            written = max(written, (target / filename).stat().st_mtime)
        # Restart reopens certificates even if their path did not change. A broker that has
        # run since before they were written still needs one, also when it was an earlier run
        # that wrote them and then failed or was stopped.
        if BROKER in self.running() and self.started_at(BROKER) < written:
            self.compose("restart", BROKER, stdout=subprocess.DEVNULL)

    def started_at(self, service):
        """When a running service's container last started, as a Unix time."""
        container = self.compose("ps", "--quiet", service, stdout=subprocess.PIPE, text=True).stdout.strip()
        started = run(["docker", "inspect", "--format", "{{.State.StartedAt}}", container], stdout=subprocess.PIPE, text=True).stdout.strip()
        return datetime.fromisoformat(started).timestamp()

    def staging(self):
        if self.env.get("DEPLOY_ENVIRONMENT") != "staging" or self.env.get("IOT_STAGING_DEMO_ENABLED") != "true":
            raise ValueError("Demo bootstrap is staging-only")
        private = self.state / "app/app/private"
        filename = "staging-accounts-"+str(int(time.time()))+".json"
        self.api_command("deployment:staging", "--output="+self.api_private+filename, stdout=subprocess.DEVNULL)
        for name, flag in (("meter", []), ("gps", ["--gps"])):
            self.api_command("devices:prepare-simulator", *flag, "--broker=ssl://mqtt."+self.env["DOMAIN"]+":8883", "--ca=/etc/ssl/certs/ca-certificates.crt", "--output="+self.api_private+name+".json", stdout=subprocess.DEVNULL)
            shutil.copy2(private / (name+".json"), self.state / "simulator-config" / (name+".json"))
        self.compose("--profile", "demo", "up", "-d", "simulator", "gps-simulator", stdout=subprocess.DEVNULL)
        time.sleep(10)
        self.api_command("deployment:activate-staging", stdout=subprocess.DEVNULL)
        print("Staging fixtures prepared; new account credentials: "+str(private / filename))

    def metrics(self):
        lines = [f"iot_collector_timestamp_seconds {int(time.time())}"]
        # Container inventory comes from the continuously scraped collector,
        # including absent expected containers; avoid duplicate host series.
        private_write(self.state / "metrics/containers.prom", "\n".join(lines)+"\n", 0o644)

    def ping_heartbeat(self, key):
        url = self.env.get(key)
        if not url:
            return False
        parts = urllib.parse.urlsplit(url)
        if parts.scheme != "https" or not parts.hostname or parts.username or parts.password or parts.fragment:
            raise ValueError(key+" must be an HTTPS heartbeat URL")
        try:
            with urllib.request.urlopen(url, timeout=10) as response:
                if response.status != 200:
                    raise RuntimeError("Heartbeat delivery failed")
        except Exception:
            raise RuntimeError(key+" delivery failed; inspect provider status") from None
        return True

    def monitoring_heartbeat(self):
        if not self.env.get("MONITORING_HEARTBEAT_URL"):
            # Its timer runs from the first installation: not a failure to repeat every minute.
            print("MONITORING_HEARTBEAT_URL is not set: nothing outside this host notices when it is down.", file=sys.stderr)
            return
        # Probe from the private network. Do not leak the provider URL into Docker
        # commands, logs or metrics; send only after every health check succeeds.
        script = (ROOT/'tooling/release/monitoring_health.py').read_text()
        self.compose("exec", "-T", "container-metrics", "python", "-", input=script, text=True, stdout=subprocess.DEVNULL)
        self.ping_heartbeat("MONITORING_HEARTBEAT_URL")

    def smoke(self):
        checks = [("app", "/"), ("admin", "/"), ("api", "/up"), ("api", "/health/ready")]
        # Switched in the admin app as well as here (spec 049), so the API is asked.
        if self.setting_is("agents.enabled", True):
            # Agents discover sign-in here; a dotfile rule in front of the API once hid it.
            checks.append(("api", "/.well-known/oauth-protected-resource/mcp"))
        # A deploy has just recreated the proxy, and a first one has yet to get its
        # certificates, so a refusal is final only after a minute.
        deadline = time.monotonic()+60
        for host, path in checks:
            self.public_page("https://"+host+"."+self.env["DOMAIN"]+path, deadline)
        # The installed app's manifest (spec 033): the SPA fallback would answer HTML.
        manifest = self.public_page("https://app."+self.env["DOMAIN"]+"/manifest.webmanifest", deadline)
        try:
            named = "name" in json.loads(manifest)
        except ValueError:
            named = False
        if not named:
            raise RuntimeError("Public HTTPS smoke check failed: the portal manifest")
        if self.portal_addresses:
            self.smoke_portal_addresses()
        print("Public HTTPS and dependency readiness checks passed.")

    def setting_is(self, name, value):
        """Whether a setting of the running API has this value, wherever it was set."""
        request = base64.b64encode(json.dumps({"config": [[name, value]]}).encode()).decode()
        output = self.api_command("deployment:probe", "--request="+request, text=True, stdout=subprocess.PIPE).stdout
        for line in reversed(output.splitlines()):
            if line.startswith(PROBE_PREFIX):
                return json.loads(line[len(PROBE_PREFIX):])["config"] == [True]
        raise RuntimeError("The API did not say whether "+name+" is set")

    def public_page(self, url, deadline):
        """The body of a page that answers 200, asked for until `deadline`."""
        while True:
            try:
                with urllib.request.urlopen(url, timeout=15) as response:
                    if response.status == 200:
                        return response.read()
                    problem = "HTTP "+str(response.status)
            except (OSError, http.client.HTTPException) as error:
                problem = str(error) or type(error).__name__
            if time.monotonic() >= deadline:
                raise RuntimeError("Public HTTPS smoke check failed: "+url+": "+problem)
            time.sleep(2)

    def smoke_portal_addresses(self):
        """A name nobody claimed gets no certificate and no brand (spec 036, FR-014), and a
        claimed one gets both, checked from inside: the proxy's own question to the API,
        the certificate the proxy serves, the host the portal's nginx passes on reaching
        the API, and the API answering a request by the address it came from."""
        unclaimed = "unclaimed-smoke-check." + self.env["DOMAIN"]
        asked = self.compose("exec", "-T", "caddy", "sh", "-c", 'wget -q -S -O /dev/null "http://api-web:80/api/internal/portal-addresses/ask?token=$PORTAL_ADDRESSES_TOKEN&domain=' + unclaimed + '" 2>&1 | head -n 1', stdout=subprocess.PIPE, text=True).stdout
        if " 404 " not in asked:
            raise RuntimeError("Portal address smoke check failed: the certificate question for an unclaimed name did not answer 404")
        config = self.compose("exec", "-T", "portal", "wget", "-q", "-O", "-", "--header", "Host: " + unclaimed, "http://127.0.0.1/runtime-config.js", stdout=subprocess.PIPE, text=True).stdout
        if '"not_in_use"' not in config:
            raise RuntimeError("Portal address smoke check failed: an unclaimed name did not reach the API as its own host")
        # The API itself tells one address from another: the page of
        # an unclaimed name is told the address is not in use. A build that does not serve
        # portal addresses answers something else, and every address would be down.
        answered = self.compose("exec", "-T", "caddy", "sh", "-c", 'wget -q -S -O /dev/null --header "Origin: https://' + unclaimed + '" http://api-web:80/api/v1/me 2>&1 || true', stdout=subprocess.PIPE, text=True).stdout
        if " 421 " not in answered:
            raise RuntimeError("Portal address smoke check failed: the API did not answer the page of an unclaimed name with 421")
        # A claimed name, when there is one: the proxy may get its certificate, serves one
        # that has not expired, and the portal starts there as that address.
        line = self.api_command("branding:serving-name", stdout=subprocess.PIPE, text=True).stdout.strip()
        if not line:
            print("No claimed name serves yet: its certificate and start-up were not checked.", file=sys.stderr)
            return
        claimed = json.loads(line.splitlines()[-1])
        host = claimed["host"]
        if not re.fullmatch(r"[a-z0-9-]+(?:\.[a-z0-9-]+)+", host):
            raise RuntimeError("Portal address smoke check failed: the API named an invalid host")
        asked = self.compose("exec", "-T", "caddy", "sh", "-c", 'wget -q -S -O /dev/null "http://api-web:80/api/internal/portal-addresses/ask?token=$PORTAL_ADDRESSES_TOKEN&domain=' + host + '" 2>&1 || true', stdout=subprocess.PIPE, text=True).stdout
        if " 200 " not in asked:
            raise RuntimeError("Portal address smoke check failed: the certificate question for the claimed name " + host + " did not answer 200")
        if claimed.get("certificate_read"):
            expires = claimed.get("certificate_expires_at")
            if not expires:
                raise RuntimeError("Portal address smoke check failed: the proxy served no certificate for the claimed name " + host)
            if datetime.fromisoformat(expires) <= datetime.now(timezone.utc):
                raise RuntimeError("Portal address smoke check failed: the certificate of the claimed name " + host + " has expired")
        config = self.compose("exec", "-T", "portal", "wget", "-q", "-O", "-", "--header", "Host: " + host, "http://127.0.0.1/runtime-config.js", stdout=subprocess.PIPE, text=True).stdout
        if '"host":"' + host + '"' not in config or '"not_in_use"' in config:
            raise RuntimeError("Portal address smoke check failed: the portal did not start as the claimed name " + host)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["init", "passport-keys", "webpush-keys", "passkeys-secret", "validate", "render", "deploy", "backup", "restore", "certificates", "staging", "metrics", "monitoring_heartbeat", "smoke"])
    parser.add_argument("--env", required=True)
    parser.add_argument("--manifest")
    parser.add_argument("--backup-env")
    parser.add_argument("--cloudflare-file")
    parser.add_argument("--dry-run", action="store_true", help="Test MQTT ACME renewal without deploying a certificate")
    parser.add_argument("--snapshot")
    parser.add_argument("--restore-dir")
    args = parser.parse_args()
    os.umask(0o077)
    if args.command == "init":
        path = Path(args.env)
        if path.exists():
            raise ValueError("Environment already exists; refusing to replace keys")
        import base64
        values = read_env(RELEASE / "environment.example")
        values.update({key: secrets.token_hex(32) for key in SECRET_KEYS})
        values["APP_KEY"] = "base64:"+base64.b64encode(secrets.token_bytes(32)).decode()
        values.update(DEVICE_BROKER_ADMIN_TOKEN=secrets.token_hex(32), MOSQUITTO_ADMIN_PASSWORD=secrets.token_hex(32))
        values[API_GO_DB_PASSWORD] = secrets.token_hex(32)
        values.update(passport_keys())
        values.update(webpush_keys())
        values[PASSKEYS_SECRET] = passkeys_secret()
        values["PORTAL_ADDRESSES_TOKEN"] = secrets.token_hex(32)
        private_write(path, "".join(k+"="+json.dumps(v)+"\n" for k, v in values.items()))
        print("Private environment created. Fill provider inputs without changing generated keys.")
        return
    if args.command == "passport-keys":
        added = add_passport_keys(args.env)
        print("Passport keys added. Back up the environment file." if added else "Passport keys already present; nothing changed.")
        return
    if args.command == "webpush-keys":
        added = add_webpush_keys(args.env)
        print("Push keys added; deploy to turn push on, and back up the environment file." if added else "Push keys already present; nothing changed.")
        return
    if args.command == "passkeys-secret":
        added = add_passkeys_secret(args.env)
        print("Passkeys secret added. Back up the environment file." if added else "Passkeys secret already present; nothing changed.")
        return
    deployment = Deployment(args.env, args.manifest)
    with keeping_output(deployment.config, args.command):
        operate(deployment, args)


def operate(deployment, args):
    if args.command == "validate":
        deployment.validate()
        print("Release configuration validated.")
        return
    # Metrics runs every minute and must finish before its next run; the rest can
    # wait out a backup or a deploy.
    with deployment.lock(45 if args.command == "metrics" else 1800):
        if args.command in ("deploy", "staging") and (deployment.config / "RESTORE_QUARANTINE").exists():
            raise ValueError("Restored state is quarantined; follow recovery review before activation")
        if args.command == "deploy": deployment.deploy(args.backup_env)
        elif args.command == "backup": deployment.backup(args.backup_env)
        elif args.command == "restore":
            if not args.snapshot: raise ValueError("An explicit snapshot ID is required")
            deployment.restore(args.backup_env, args.snapshot, args.restore_dir)
        elif args.command == "certificates": deployment.certificates(args.cloudflare_file, args.dry_run)
        else: getattr(deployment, args.command)()


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError, BlockingIOError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
