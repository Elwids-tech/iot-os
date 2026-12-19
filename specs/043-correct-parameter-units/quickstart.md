# Quickstart: Checking Profile Migration and Unit Correction

Run against the dev stack on the Go build of the API
([local setup](../../docs/dev/local-setup.md#choose-a-build-of-the-api)), with the
device simulators up (`./taskw devices:up`). Each pull request rebuilds the containers
it changes and runs its scenarios here; `tooling/verify-profile-migration.mjs` (added in
PR 3, extended by later PRs) drives them through the API and prints each check.

## Setup

1. A profile **Freezer probe** with a published numeric parameter **Temperature**
   (°C) and a counter **Energy** (kWh).
2. Three simulated devices activated on revision 1, reporting about 20 for Temperature;
   readings older than two days in history (so compressed chunks are covered).
3. A dashboard with a time-series panel (amber limit 25) and a gauge (range 0 to 40)
   on Temperature, and a consumption panel on Energy.
4. Two running automations: one compares Temperature > 30; one converts Temperature
   from C to F and compares > 86. A geofence on a GPS simulator device (for the
   location check).

## Scenario 1: move devices to a new version (spec 042)

1. Add a display range to Temperature and publish revision 2.
2. The profile page says 3 devices are on older versions; the preview lists 3 ready,
   0 skipped, 2 automations that continue.
3. Confirm. Expect: each device applies revision 2; the run ends `succeeded` with 3
   moved; both automations are running on the new configurations without anyone
   opening them; the dashboard still shows all three devices; readings never stopped.
4. Stop one simulator, publish revision 3, move again. Expect: 2 moved, 1 failed
   (offline) with its automations untouched; restart it and **Retry failed**: 3 moved.

## Scenario 2: correct a unit (spec 043)

1. On Temperature, choose °F and **Correct the label**. The preview shows "21.5 °C"
   becoming "21.5 °F", 3 devices, 1 dashboard with 2 panels, 2 automations (one to
   review: it converts this parameter), and no blockers.
2. Confirm. Expect:
   - a new revision whose only change is the unit; the devices move to it;
   - history for the last week is one series in °F, including compressed chunks, with
     the same numbers as before; latest values and records say °F;
   - the consumption panel on Energy is unaffected; a correction of Energy from kWh to
     Wh gives one counter range across the correction, not an error;
   - the dashboard has a new revision (origin `correction`), panels say °F, the limit is
     still 25 and the gauge still 0 to 40;
   - the first automation runs with binding °F and still compares > 30; the second's
     conversion is from F and it is listed for review;
   - an integration event `parameter.unit_corrected.v1` is in the feed;
   - another organization's history of a parameter with the same key is unchanged.
3. With one device offline during the correction: its readings read as °F before it
   moves; it moves on retry.
4. Try to correct the GPS device's latitude: refused, naming the geofence.

## Scenario 3: display units (spec 043)

1. Set the gauge's display unit to °F. Expect −20 °C shown as −4 °F, the range shown as
   32 °F to 104 °F, and the stored range still 0 to 40.
2. Edit the amber limit to 80 °F in the display unit; the stored limit is 26.67 (°C).
3. Set the organization's preferred temperature unit to °F; a new panel starts in °F;
   the existing panels are unchanged.

## Checks to run in each PR

- `cd apps/api-go && GOWORK=off go test -count=1 ./...` and
  `node ../../tooling/api-conformance.mjs --report`
- `cd services/runtime && GOWORK=off go test ./...` (storage integration tests need the
  throwaway TimescaleDB)
- `pnpm --filter @iot-os/portal lint`, `pnpm --filter @iot-os/portal test`, the
  mocked Playwright specs for profiles, devices and dashboards
- `python3 tooling/verify-devices-contracts.py`
- `node tooling/verify-profile-migration.mjs` against the stack
