# Feature Specification: Energy Meter Card

**Feature Branch**: `claude/energy-meter-card-99f9ec`

**Created**: 2026-12-25

**Status**: Built, in review. Lasting behaviour:
[dashboards](../../docs/features/dashboards.md#ready-made-cards)

**Input**: Owner request, 2026-12-25: a default card for three-phase energy meters, which
give a current and a voltage per phase and a running energy total, as a preset of the Stat
panel. The designs are approved and will be adjusted later. Addition the same day: keep it
general. Rows are the feature and work for any device; the energy meter is one preset, which
is data; profile marks are not about energy.

## Context

A Stat panel shows a meter's seven readings as seven equal tiles. The two questions people
have are not answered: how much did it use today, and is one phase different from the other
two. The running total, a number of eight digits, is the least useful of them and stands out most.

## User Scenarios & Testing

### User Story 1 - See a meter at a glance (Priority: P1)

**Independent Test**: open a dashboard with cards of meters in each state below and read what
each one says.

**Acceptance Scenarios**:

1. **Given** a meter with even currents, **When** its card is shown, **Then** it reads use
   today, current and voltage of L1, L2 and L3 with a bar under each current, "Phases are
   even, within 2%", apparent power in kVA, use this month and the meter's total.
2. **Given** a phase 22% under the average for 45 minutes, **Then** the card reads "L3
   carries 22% less than the average" and "For 45 min", and marks that phase.
3. **Given** the same for 5 minutes, or with the limit off, **Then** nothing is said of it.
4. **Given** a phase at zero while the others carry load, **Then** "L2 has no current" with
   since when.
5. **Given** three currents of zero from a meter that reports, **Then** "No load since …
   The meter is reporting."
6. **Given** an offline or stale meter, **Then** its last readings are faded with their date,
   and use today is a dash, not 0.
7. **Given** a meter that never reported, **Then** "Waiting for first data" and dashes.
8. **Given** a profile without phase marks, with a phase left out, or with two readings marked
   as the same one, **Then** the card says what to do about it.
9. **Given** a meter with one phase, **Then** it has one column and nothing is compared.
10. **Given** a meter without voltages, **Then** the voltage row and apparent power are left out.

### User Story 2 - Get the card without setting it up (Priority: P1)

1. **Given** a device whose profile marks its phases, **When** a person adds a panel for it,
   **Then** Energy meter is the first suggestion and fills itself in.
2. **Given** the same device, **When** a person asks the assistant for its meter card,
   **Then** the draft has the preset with the marked readings. Without marks the assistant
   is told that they are missing and does not guess.

### User Story 3 - Say which reading is which (Priority: P1)

1. **Given** any number, **When** its author opens Behavior, **Then** they can mark it as the
   figure of the whole device, or as one of a group they name.
2. **Given** a parameter marked as both, **When** it is saved, **Then** it is refused with the reason.

### User Story 4 - Group other readings by hand (Priority: P2)

1. **Given** a Stat panel, **When** a person chooses Rows and starts new rows, **Then** the
   readings stand in up to 8 rows of up to 8, from any devices.
2. **Given** a row, **When** they name it or turn on Bars, **Then** the name stands at its
   start and each value has a bar against the row's largest, where the units are the same.

### Edge Cases

- One phase stopped reporting: nothing is compared; the card says since when.
- Currents in mA or kA, or phases in different units: converted before they are compared.
- A meter that reports the three phases one after the other: each phase's last value holds.
- One odd reading in a long uneven time does not start the time again; a gap in the readings does.
- Small currents (under 2 A on average) are not compared: a lamp is not an imbalance.
- The viewer is in another time zone: the day is the site's, and the label says so.

## Requirements

- **FR-001**: A Stat panel MUST take `layout: "rows"`, `preset: "energy_meter"`,
  `compare_limit`, `rows` (a label and bars for each row) and a `row` per reading. A panel without them MUST look and behave as before.
- **FR-002**: The card MUST find readings only by the marks in the applied profile, never by name.
- **FR-003**: Use today and this month MUST be the counter increase in the site's time zone.
- **FR-004**: Unevenness MUST be the largest distance of a phase current from the average of
  the phases, divided by that average.
- **FR-005**: Unevenness MUST be named only from the limit, after 10 minutes, and not at very
  small currents. The limit MUST be a setting that can be off.
- **FR-006**: Apparent power MUST be labelled kVA. A reading or calculation the profile marks
  comes before the sum of volts × amps.
- **FR-007**: An unknown value MUST be a dash, never 0.
- **FR-008**: The card MUST be whole at 4 × 11 and 3 × 6 grid units and at the width of a
  phone, in light and dark.
- **FR-009**: Text sizes MUST be in one place, so that a layout for a wall screen can be added.
- **FR-010**: The rows layout, the marks and the comparison MUST NOT know of energy. Another
  preset MUST be another definition, not a change to the panel.

## Success Criteria

- **SC-001**: Every state above is held by an automated test.
- **SC-002**: Existing tests of Stat panels pass unchanged.

## Out of Scope

A table of several meters (`layout: "table"`), presets for steam, water and compressors, and
the layout for a wall screen.
