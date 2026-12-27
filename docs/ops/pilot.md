# Pilot environment

The pilot ("Elwids") is the [release profile](release.md) on two Hetzner servers. It
holds real customer data: it is recoverable but **not highly available**, and it is
not disposable.

Host addresses, SSH key names, credentials and acceptance evidence are kept in the
private operations inventory and on the hosts under `/srv/elwids/private`, never in
this repository. Commands below use `<app-host>` and `<db-host>` placeholders.

## Layout

| Role | Runs |
| --- | --- |
| Application host | Caddy, API, admin, portal, workers, runtime, NATS, MQTT broker, monitoring |
| Database host | PostgreSQL 17 / TimescaleDB 2.29, database metrics, the independent watchdog |

Both are Hetzner CX33 (4 vCPU, 8 GB RAM, 80 GB) on Ubuntu with Docker. They talk
over WireGuard (`wg-elwids`, /32 peer addresses); Docker depends on
`wg-quick@wg-elwids.service` so private binding survives reboots. The external
database overlay is selected because `DATABASE_HOST` is a private address.

Firewalling uses UFW plus the `ELWIDS-INGRESS` Docker forwarding chain
([`tooling/release/pilot/install_docker_firewall.py`](../../tooling/release/pilot/install_docker_firewall.py)).
The application host accepts public 80, 443 and 8883 (plus the adapter broker port
range); the database host accepts no public Docker ingress. WireGuard UDP is limited
to the peer.

SSH is not VPN-only, but UFW on both hosts accepts it only from the operators' IPv4
addresses, and not at all over IPv6. sshd allows key-only `root` login and nothing
else (`/etc/ssh/sshd_config.d/00-elwids-key-only.conf`: no passwords, no X11
forwarding, three attempts); TCP forwarding stays on for the Grafana tunnel below.
When an operator's address changes, sign in through the Hetzner Console and run
`ufw allow from <operator-ip> to any port 22 proto tcp` before deleting the old rule.
Change sshd with a second session open and a timed revert
(`systemd-run --on-active=10min`), and cancel the revert only after a fresh login works.

Paths on the application host: source `/srv/elwids/source` (earlier ones in
`/srv/elwids/source-before-*`), state `/srv/elwids/state`, private configuration
`/srv/elwids/private` (`application.env`, `backup.env`, `current-release.json`,
`release-origin.json`, `previous-release.json`, `tooling-provenance.json`,
`restore-test-result.json`, staged releases in `releases/`). The database host keeps
its own Compose and env files and `watchdog.json`. Never regenerate `APP_KEY` or
service secrets, commit these files, or print expanded Compose configuration.

## Domains

`elwids.xyz` is dedicated to this environment. DNS is at GoDaddy with IPv4 A
records only.

- `https://app.elwids.xyz`, `https://admin.elwids.xyz`, `https://api.elwids.xyz`
- MQTT over TLS: `mqtt.elwids.xyz:8883`
- Vendor adapter brokers: `mqtt.elwids.xyz`, one TLS port per organization
- `ops.elwids.xyz` returns 403 outside the VPN

The earlier `*.staging.elwids.xyz` names remain as `LEGACY_DOMAIN`: app, admin, api
and ops redirect (308) to the new hosts, and the broker certificate covers both
`mqtt.elwids.xyz` and `mqtt.staging.elwids.xyz`, so devices configured with the old
name still connect. To retire it: move those devices to `mqtt.elwids.xyz`, remove
`LEGACY_DOMAIN`, redeploy, rerun `manage.py certificates` and delete the `*.staging`
DNS records. Note that the Waveshare USB bridge's `--allow-staging` option only
accepts the legacy hostname ([hardware](../hardware/waveshare-audio-board.md#pilot-broker)).

## API

The pilot already runs the API of `apps/api-go`: it took over the database on
2026-12-16. A release without the PHP application
([ADR-065](../adr/ADR-065-php-retired.md)) therefore changes no application there and
signs nobody out.

## Broker

The pilot runs Mosquitto 2.0.22 with Dynamic Security and `broker-admin`
([broker](broker.md)). The previous EMQX environment, images and durable broker
files are retained, but only a release before ADR-019 can run EMQX again.

## Monitoring and watchdog

Prometheus evaluates service, resource, worker and container rules; Loki evaluates
error-log and missing-canary rules; Alertmanager sends email through Brevo; Grafana
displays results. Critical incidents repeat every 30 minutes, warnings every four
hours, both with recovery mail ([monitoring](monitoring.md)).

Brevo has the domain authenticated with `alerts@elwids.xyz` and
`no-reply@elwids.xyz` verified, and SMTP source-IP authorization for exactly the two
servers.

The **database-host watchdog**
([`tooling/release/pilot/watchdog.py`](../../tooling/release/pilot/watchdog.py))
checks application HTTPS, API and database readiness and MQTT TLS every minute,
independently of the application host. Three consecutive failures send mail,
continued outages repeat hourly, and a healthy sample sends recovery. It reads the
operator's email preferences from the API every minute, caches them (no email when
there is no cache), persists events locally and replays them to the API after
recovery. `WATCHDOG_PRIVATE_IP` and `notifications_private_host` route those calls
over WireGuard; TLS still verifies the API hostname.
`reconcile_notifications.py` runs every minute on the application host to close
service events orphaned by a monitoring restart. It runs `/app/api
notifications:reconcile` in a one-off container of the release's `migrate` service.

Grafana is reached through an SSH tunnel to container addresses, which change after
redeploys and reboots:

```sh
ssh <app-host> 'docker inspect elwids-pilot-grafana-1 elwids-pilot-container-metrics-1 --format "{{.Name}} {{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}"'
ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
  -L 127.0.0.1:3300:<grafana-ip>:3000 -L 127.0.0.1:9901:<collector-ip>:9101 <app-host>
```

Then open `http://localhost:3300/d/iot-platform/platform-operations` and
`http://localhost:9901/runbook`. Anonymous Grafana access is disabled. Links that use
the `ops` hostname need VPN routing.

Timers ([`install_operation_timers.py`](../../tooling/release/pilot/install_operation_timers.py),
[`install_watchdog_timer.py`](../../tooling/release/pilot/install_watchdog_timer.py)):

| Timer | Schedule |
| --- | --- |
| `elwids-metrics.timer` | Every minute |
| `elwids-monitoring-heartbeat.timer` | Every minute, at 30 seconds: pings `MONITORING_HEARTBEAT_URL` only while monitoring is healthy |
| `elwids-backup.timer` | 08:00 UTC plus up to five minutes jitter |
| `elwids-certificates.timer` | 09:00 and 21:00 UTC plus jitter |
| `elwids-watchdog.timer` (database host) | Every minute; pings `heartbeat_url` from `watchdog.json` after every run |
| `elwids-firewall.service` | Reapplies Docker ingress rules when Docker starts |

Planned deploys and backups can fire alerts; use short, explicit silences rather
than disabling rules.

## Deploying a release

Deployment uses only repository-scoped credentials; no personal GitHub token is
installed on either server.

1. Run the release workflow on the reviewed revision; all checks must pass.
2. Dispatch it again with `export_existing_run` set to that run and download
   `single-node-image-transfer` before it expires (three days).
3. Verify the archive's SHA-256 locally and on the host, using a new private
   directory, then import it with
   [`import_release_images.py`](../../tooling/release/pilot/import_release_images.py)
   into the local registry `elwids-registry.local` (isolated network, no published
   ports). It writes `release.json` and `release-origin.json` to
   `/srv/elwids/private`. Keep the archives of the last three releases as independent
   backups. For older releases, delete the image files (`release-images.tar.gz` and
   the image folders unpacked from it, about 0.7 GB each) but keep the small files:
   manifests, logs and environment backups. Every archive kept until 12-05 had
   filled the disk to 81%.
4. Stage the release in a new `/srv/elwids/private/releases/<short>` (the first seven
   characters of the commit): copy `release.json` and `release-origin.json` there,
   and export the source from any clone, so a dirty checkout can never ship:

   ```sh
   git archive --format=tar.gz -o iot-os-source-<short>.tar.gz <commit>
   shasum -a 256 iot-os-source-<short>.tar.gz > iot-os-source-<short>.tar.gz.sha256
   scp iot-os-source-<short>.tar.gz iot-os-source-<short>.tar.gz.sha256 \
     <app-host>:/srv/elwids/private/releases/<short>/
   ```

   Settings only the pilot has, such as agent access being on, go in a `checks.json`
   there ([format](release.md#release-checks)), for example
   `{"format": 1, "config": {"agents.enabled": true}}`.
5. On the application host, unpack the staged tooling, run the
   [restore drill](#backups-and-recovery), then ship with
   [`ship.py`](release.md#shipping-an-upgrade), first as a preflight that changes
   nothing. `<running commit>` is `commit` in
   `/srv/elwids/private/current-release.json`:

   ```sh
   cd /srv/elwids/private/releases/<short>
   sha256sum -c iot-os-source-<short>.tar.gz.sha256
   mkdir staged && tar -xzf iot-os-source-<short>.tar.gz -C staged
   python3 staged/tooling/release/pilot/verify_checkpoint_restore.py
   python3 staged/tooling/release/ship.py --env /srv/elwids/private/application.env \
     --backup-env /srv/elwids/private/backup.env --source /srv/elwids/source \
     --release-dir . --expect-current <running commit> --preflight
   ```

   Then run the same `ship.py` command without `--preflight`. It waits for the
   minute timers to release the operation lock, refuses to run while the demo
   simulators are on, and keeps the previous source in a new
   `/srv/elwids/source-before-<time>-<commit>`.

### One command

[`tooling/release/pilot_ship.py`](../../tooling/release/pilot_ship.py) runs steps 1 to 5
from the operator's machine, then pulls the adapter runtime image, reads the
containers and alerts, and moves `DOCS_HOSTED_REF`. A ship by hand took about 55
minutes, mostly waiting between commands; the script takes about 35 (12-22). Run right
after a merge, the release waits for `main`'s CI on the commit (about 20 minutes) and
then builds in about 5.

```sh
python3 tooling/release/pilot_ship.py                    # asks before it ships
python3 tooling/release/pilot_ship.py --preflight-only   # stops before anything changes
```

Where the pilot is stays out of the repository: put `PILOT_APP_HOST` (the ssh
destination), `PILOT_SSH_KEY` and, for a hand-added webhook route, `PILOT_KEEP_ROUTE`
in `.local/pilot-ship.env` (never committed; [the file's keys](../../tooling/release/pilot_ship.py)).
It:

- stops at the first failed step, and the same command carries on after the last step
  that passed (state in `.local/pilot-ship/`); `--restart` forgets it;
- dispatches a release or export job again when GitHub leaves it queued for three
  minutes (one export sat 14 minutes with a green status page);
- stages the release
  ([`stage_release.py`](../../tooling/release/pilot/stage_release.py)) with the
  `checks.json` of the running release, and lists the migrations it ships, so add
  their tables and columns before shipping. The way back is the running release, whose
  folder and source stay on the host
  ([going back](release.md#going-back-to-the-release-before));
- keeps a hand-added route in `webhooks.Caddyfile` alive through the ship
  ([`keep_route.py`](../../tooling/release/pilot/keep_route.py)): `manage.py` renders
  that file again on every deploy and drops the route, and a source polling it stops
  on the first 404 until a signed-in person resumes it;
- runs the restore drill unless told `--skip-drill` (say why in the ship notes).
- after a ship finished by hand (its `ship.log` in the release folder ends `EXIT=0`),
  the same command skips to the steps after the ship instead of stopping at "the pilot
  already runs".

Keep the running application manifest and the tooling commit separate:
documentation or tooling commits do not change running image digests. Ship one with
the running `release.json` and `--source-commit <commit>`.

### Tenant adapter runtimes

A release does not update tenant adapter runtimes. `ship.py` and `manage.py` pull
Compose service images only, and `ADAPTER_RUNTIME_IMAGE` is not one of them. It is the
image `adapter-manager` starts each tenant's runtime from. The deploy stops the tenant
containers and starts the same containers again, so each tenant keeps its old runtime
until its adapter is next deployed. That deploy fails until the new image is on the
host ([gotchas](../dev/gotchas.md#device-adapters)). When `adapter-runtime` changed in
a release:

1. On the application host, `docker pull` the `ADAPTER_RUNTIME_IMAGE` from the
   release's `release.json`.
2. Open, save, review and deploy each OPC UA data source with state commands when it was
   last saved before the release that numbers states as the server does: a review passed
   before still counts, and its controls may be labelled with another state's name. A server that allows one session can answer
   that it is busy until its runtime is deployed; deploy the tested revision first then.
3. Redeploy each other running adapter: **Deploy → Deploy tested revision** on its
   page in the portal. The first deploy after an image change can time out while the
   old webhook source stops; deploying again succeeds.
4. Check that the adapter's activated devices come back online. The publisher
   announces every source in `births-<adapter>.json` when it reconnects.

Proposed follow-up: `manage.py deploy` pulls `ADAPTER_RUNTIME_IMAGE` with the other
images, then asks `adapter-manager` to redeploy every running adapter once the API is
healthy. It would deploy one tenant at a time and retry once, and a tenant that still
fails would be reported without failing the release. Until then, the steps above are
manual.

## Backups and recovery

Checkpoints go to a Hetzner Storage Box over SFTP (port 23, alias `elwids-backup`,
dedicated key, pinned host key; public access, SMB and WebDAV off), encrypted with
Restic. The Restic password and operator access must stay independent of both
servers.

```sh
ssh <app-host> 'cd /srv/elwids/source && python3 tooling/release/manage.py backup \
  --env /srv/elwids/private/application.env \
  --manifest /srv/elwids/private/current-release.json \
  --backup-env /srv/elwids/private/backup.env'
ssh <app-host> 'python3 /srv/elwids/source/tooling/release/pilot/verify_checkpoint_restore.py'
```

Before installing a release, run the drill from the staged source instead
(`releases/<short>/staged/tooling/release/pilot/verify_checkpoint_restore.py`); it
uses the release tooling next to it.

The restore drill restores the latest checkpoint into a disposable internal
TimescaleDB network (no ports, no outbound network), with the database roles a
checkpoint can name created first. It runs
`/app/api deployment:quarantine-restore`, verifies tables and migrations, and updates
`iot_restore_verified_timestamp_seconds` only on success. However the drill ends, it removes
its copy of the database and the secrets, `/srv/elwids/private/restore-test`; after a
SIGKILL or power loss, delete that directory by hand, or the next drill refuses to start.
Disaster recovery follows
[release](release.md#backups-and-restore); `manage.py` refuses to restore against a
live external database, so restore with `DATABASE_HOST=timescaledb` first, then
migrate to a new private database and cut over once. Moving the pilot to production
must preserve tenant, device and event identifiers and requires a fenced cutover;
copying the database while the old runtime still commands devices is unsafe.

## Open gaps

- Monitoring outside Hetzner (both hosts share a provider): the heartbeat URLs are in
  the environment, but nothing pinged `MONITORING_HEARTBEAT_URL` until the
  monitoring-heartbeat timer, and the watchdog has no `heartbeat_url` yet. Rerun
  `install_operation_timers.py` after the next ship and confirm each provider check.
- No agreed recovery point objective; daily checkpoints can lose about 24 hours.
- Real client hardware: enrollment, telemetry, command acknowledgement and
  invitations under client roles.
- A measured replacement-host cutover and a 48-hour soak on this environment.
- Full public IPv6 verification.

OAuth/SSO, replication and Kubernetes are not implemented.
