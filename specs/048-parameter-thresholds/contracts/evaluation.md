# How a threshold is judged

The one evaluator, used live and by the preview. Its cases become shared fixtures in
`contracts/thresholds/v1`.

## Which readings count

Only `good`, not historical, and newer than the last one used for that row (FR-024). A
reading is **current** until the device's offline-after time has passed since it was
observed (15 minutes where the runtime has none).

## Level of a reading

- **Numbers.** Two conditions, `above` and `below`, each a warning and a critical boundary
  taken from the ranges on that side of normal. Above, a reading is at a level when it is at
  or over the boundary. Below, when it is under it. A range with alerting off raises nothing;
  if only critical alerts, warning has no boundary; if only warning alerts, a reading in the
  critical range is at warning.
- **Past the margin.** Above: under the boundary minus the margin. Below: at or over the
  boundary plus the margin. Between the two it is neither, and both timers stop.
- **Values.** The level configured for the value, none if it does not alert.

## Timers

For each level `k`: `up[k]` runs while readings are at `k` or worse; `down[k]` while they are
past clearing `k`. A reading that breaks the condition resets its timer. A gap longer than
the current window moves the start forward by the excess, so time without a current reading
is not counted, and nothing completes while the latest reading is not current.

## Transitions, with alert level `A` and hold `H`

- The highest `k > A` with `up[k]` held `H`: `A = k`; `raised` if it was 0, else `worsened`.
- Else the lowest `k <= A` with `down[k]` held `H`: `A = k - 1`; `cleared` if 0, else
  `eased`.
- Timers are checked on each reading and on a tick that runs only when the reader has no
  backlog.

## A new document

Timers of a changed parameter restart from the time it applies. An open alert is judged on
the latest current reading: if its condition no longer exists, or that reading is at no level
under the new ranges, it is `ended` with `thresholds_changed`; a lower level eases it at once.
With no current reading it stays.

## Counters

Use is the increase between stored observations in the period, with the reset and rollover
rule of `CounterIncrease`. A level is reached when use is at or over its amount; there is no
hold or margin. At the period's end an open alert is `ended` with `period_ended`, and use
starts from zero. A limit saved part way counts from the period's start. Gaps make use a
floor, never complete.

## Cases the fixtures hold

Warning to critical to warning to normal (SC-002: one alert, four transitions); straight to
critical; hovering on a boundary with and without a margin; below and above on one reading;
a gap inside a hold; historical and out of order readings; a definition changed under an open
alert; a reset inside a counter period; a late reading in an open period; 23 and 25 hour
days; a month without the anchor day.
