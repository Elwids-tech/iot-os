---
name: ship-pilot
description: Ship a release to the pilot with tooling/release/pilot_ship.py, with the checks before and after it. Started only by the user typing it.
argument-hint: "[branch, default main]"
disable-model-invocation: true
---

# Ship to the pilot

The pilot holds real customer data. The runbook is
[docs/ops/pilot.md](../../../docs/ops/pilot.md#deploying-a-release); this is the order to
work in. Typing this skill asks for the preparation. Shipping itself needs the user's yes
to the summary in step 3.

Ship `$ARGUMENTS`, or `main` when that is empty.

## 1. See what it would bring

1. The settings are in `.local/pilot-ship.env` of the main checkout. A worktree needs its
   own copy (mode 0600). Never print its values or put them in a file that is committed.
2. Read the running commit from the host (`commit` in `current-release.json`), never from
   notes: another session may have shipped since.
3. List the pull requests and migrations between that commit and the branch. Name any that
   changes the runtime's schema, adapters or settings, and any setting the host lacks.
4. Check that CI passed on the exact commit. Waiting for it beside the release makes the
   ship about 15 minutes longer.
5. Read the host's free disk. The restore drill restores the whole database and needs
   about 14 GB, more as the data grows, and a ship leaves about 2 GB behind. When it is
   short, list the image archives of old releases with their sizes, keep the newest three,
   and ask before deleting any.

## 2. Prepare, changing nothing that runs

```bash
python3 tooling/release/pilot_ship.py --ref main --preflight-only --yes
```

Run it in the background; it takes 20 to 45 minutes. It carries on after the last finished
step when run again. Read its own exit code: a pipe into `tail` hides a failure.

With migrations or new routes in the release, add their tables, columns and routes to the
`checks.json` staged in the release's folder on the host
([format](../../../docs/ops/release.md#release-checks)), then run the command again.

## 3. Ask

Tell the user the commit, what people will notice, the migrations, and the way back. Going
back is easy only without a migration; with one it means restoring the checkpoint. Then
ask for the yes, and wait for it.

## 4. Ship

The same command without `--preflight-only`. It backs up the webhook routes and keeps the
hand-added one. If it stops, read the log it names before trying again.

## 5. Look afterwards

1. At once: the running commit, every container up, none restarting, devices online as
   before, the hand-added webhook route still there.
2. After five minutes, the alerts again. `MonitoringNotificationsFailed`, `ProbeFailed` and
   restart alerts come from the ship itself and clear by then. One that stays is real.
3. Sign in and use what the release brought.
4. When `adapter-runtime` changed, running adapters keep the old one until each is
   deployed again
   ([tenant adapter runtimes](../../../docs/ops/pilot.md#tenant-adapter-runtimes)).

Report the old and new commit, how long it took, the checks, free disk, the way back, and
what was not looked at. Open portals show "A new version is available" until reloaded.
