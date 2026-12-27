import contextlib
import signal
import sys
import json
import subprocess
import time
import shutil
from pathlib import Path

# The release tooling next to this script, so a staged release can check the checkpoint before it is installed.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from manage import STOP_SIGNALS, Deployment, docker_run_environment, read_env, private_write, restore_roles_sql, stops_cleanly

d = Deployment(
    "/srv/elwids/private/application.env", "/srv/elwids/private/current-release.json"
)
be = "/srv/elwids/private/backup.env"
snaps = json.loads(
    d.restic(
        be, "snapshots", "--tag", "iot-checkpoint-v1", "--json", capture_output=True
    ).stdout
)
assert snaps
snapshot = max(snaps, key=lambda s: s["time"])
root = Path("/srv/elwids/private/restore-test")
network = "elwids-restore-test"
container = "elwids-restore-database"


@contextlib.contextmanager
def disposable():
    """The drill's directory, container and network. The directory holds the database and
    every secret, so it goes first, however the drill ends, short of SIGKILL or power loss."""
    assert not root.exists()
    with stops_cleanly():
        root.mkdir(mode=0o700)
        try:
            yield
        finally:
            # A request to stop that arrives now waits until all of it is gone.
            signal.pthread_sigmask(signal.SIG_BLOCK, STOP_SIGNALS)
            # A session of their own: Ctrl-C reaches every process of the terminal's.
            quiet = {
                "stdout": subprocess.DEVNULL,
                "stderr": subprocess.DEVNULL,
                "start_new_session": True,
            }
            try:
                shutil.rmtree(root)
                # -v also removes the restored database's anonymous volume (2-3 GB per drill).
                subprocess.run(["docker", "rm", "-f", "-v", container], **quiet)
                subprocess.run(["docker", "network", "rm", network], **quiet)
            finally:
                signal.pthread_sigmask(signal.SIG_UNBLOCK, STOP_SIGNALS)


with disposable():
    base = snapshot["paths"][0]
    for name in ["database.dump", "environment", "release.json"]:
        with (root / name).open("wb") as f:
            d.restic(be, "dump", snapshot["id"], base + "/" + name, stdout=f)
    images = json.loads((root / "release.json").read_text())["images"]
    image = json.loads(
        subprocess.check_output(
            ["docker", "image", "inspect", "timescale/timescaledb:2.29.2-pg17"]
        )
    )[0]["RepoDigests"][0]
    subprocess.run(
        ["docker", "network", "create", "--internal", network],
        check=True,
        stdout=subprocess.DEVNULL,
    )
    subprocess.run(
        [
            "docker",
            "run",
            "-d",
            "--name",
            container,
            "--network",
            network,
            "--memory",
            "1g",
            "-e",
            "POSTGRES_HOST_AUTH_METHOD=trust",
            image,
        ],
        check=True,
        stdout=subprocess.DEVNULL,
    )
    for attempt in range(60):
        r = subprocess.run(
            ["docker", "exec", container, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        if r.returncode == 0:
            break
        time.sleep(1)
    else:
        raise RuntimeError("Restore test database did not become ready")

    def sql(q):
        return subprocess.check_output(
            [
                "docker",
                "exec",
                container,
                "psql",
                "-U",
                "postgres",
                "-d",
                "iot",
                "-v",
                "ON_ERROR_STOP=1",
                "-Atc",
                q,
            ],
            text=True,
        )

    # Every role the dump can name, the Go build's included, or pg_restore stops at its grants.
    subprocess.run(
        [
            "docker",
            "exec",
            container,
            "psql",
            "-U",
            "postgres",
            "-v",
            "ON_ERROR_STOP=1",
            "-c",
            restore_roles_sql(),
        ],
        check=True,
        stdout=subprocess.DEVNULL,
    )
    subprocess.run(
        ["docker", "exec", container, "createdb", "-U", "postgres", "iot"], check=True
    )
    sql("CREATE EXTENSION IF NOT EXISTS timescaledb; SELECT timescaledb_pre_restore();")
    with (root / "database.dump").open("rb") as stream:
        subprocess.run(
            [
                "docker",
                "exec",
                "-i",
                container,
                "pg_restore",
                "--exit-on-error",
                "--no-owner",
                "-U",
                "postgres",
                "-d",
                "iot",
            ],
            stdin=stream,
            check=True,
            stdout=subprocess.DEVNULL,
        )
    sql("SELECT timescaledb_post_restore();")
    env = read_env(root / "environment")
    env.update(
        APP_ENV="staging",
        DATABASE_URL=f"postgres://postgres@{container}:5432/iot?sslmode=disable",
        DATABASE_HOST="timescaledb",
        IOT_RECOVERY_MODE="true",
        LOG_CHANNEL="stderr",
    )
    arguments, environment = docker_run_environment(env)
    subprocess.run(
        [
            "docker",
            "run",
            "--rm",
            "--network",
            network,
            "--memory",
            "384m",
            *arguments,
            # A checkpoint of a release before ADR-065 has this application beside PHP's.
            images.get("API_GO_IMAGE") or images["API_IMAGE"],
            "/app/api",
            "deployment:quarantine-restore",
        ],
        check=True,
        env=environment,
        stdout=subprocess.DEVNULL,
    )
    tables = int(
        sql(
            "SELECT count(*) FROM information_schema.tables WHERE table_schema='public'"
        )
    )
    migrations = int(sql("SELECT count(*) FROM migrations"))
    assert tables > 20 and migrations > 0
    report = {
        "snapshot": snapshot["id"],
        "restored_public_tables": tables,
        "migrations": migrations,
        "side_effects_quarantined": True,
        "external_network_access": False,
        "verified_at": int(time.time()),
    }
    private_write(
        Path("/srv/elwids/private/restore-test-result.json"),
        json.dumps(report, indent=2) + "\n",
    )
    private_write(
        d.state / "metrics/restore.prom",
        "iot_restore_verified_timestamp_seconds " + str(int(time.time())) + "\n",
        0o644,
    )
    print(
        "Off-site PostgreSQL checkpoint restored and quarantined;",
        tables,
        "public tables verified.",
    )
