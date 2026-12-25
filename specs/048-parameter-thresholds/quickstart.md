# Quickstart: check it on the rebuilt stack

Prerequisites: `./taskw devices:up`, an organization with a published profile that has a
number (°C), an on/off reading and an energy counter, and two simulated devices of it.
Rebuild as [local setup](../../docs/dev/local-setup.md#rebuild-one-service) says. Payloads
and rules: [contracts](contracts), [data model](data-model.md).

## 1. Thresholds and panels (stories 1, 6, 7)

Set warning 5 and critical 8 on the temperature from the profile page. Add a Stat and a time
series panel for both devices; both show the ranges. Give a range its own name and colour,
then recolour it on one panel. Change 5
to 6 and watch the open dashboard follow within a minute. Override one device. Open an older
dashboard: unchanged.

## 2. One alert (story 2)

Turn alerting on with a 1 minute hold and 0.5 margin. Publish 4, 6, 9, 6, 4 and wait out each
hold: one alert, warning, critical, warning, cleared, four history entries. Acknowledge at
warning and see it need acknowledging again at critical. Stop the simulator with an open
alert: it stays. Restart the runtime: unchanged.

## 3. Telling people (story 3)

Add a second member. Run the cycle: each gets raised, worsened, cleared in the bell and mail
(Mailpit), nothing on easing. Mute one device and run it again: listed, nobody told. Cross 30
devices at once: two messages each.

## 4. On/off and counters (stories 4, 5)

"Open" critical after 1 minute. A daily limit on the counter below today's use: the alert
opens within 5 minutes. Send a meter reset, then a late reading. Set an hourly limit and pass
the hour: the alert ends, no message.

## 5. Assistant and offers (stories 8, 9)

Tag one device and ask for thresholds; check the scope choice, that the 7 day preview appears
only when asked for and that nothing changes before **Save**. Turn stored readings off and ask again: it asks for values.
Onboard a device of a profile without thresholds: one offer. Dismiss it, onboard another:
none. With `IOT_ASSISTANT_ENABLED=false` the offer opens the editor.

## 6. Boundaries

A member of another organization gets 404 on every operation. Turn automations off for the
organization: thresholds still alert. An automation on the same reading still alerts and its
limit is still drawn.
