# Feature Specification: State Board and Wall

**Feature Branch**: `claude/floor-board-f513a4`

**Created**: 2026-12-25

**Status**: Built, in review. Lasting behaviour:
[dashboards](../../docs/features/dashboards.md#state-board-and-wall)

**Input**: Owner request, 2026-12-25: two new layouts for the State history panel, a board with
one compact row for each machine and a wall of large tiles for a TV. The designs are approved.
A smaller first version that can be reviewed soon is better than a complete one.

## Context

A State history panel draws each reading as its own chart, about 240 pixels high, so a panel
with nine machines shows two of them. A Stat panel shows an on/off reading as the words "true"
and "false". On a TV across the room neither can be read. The questions people have are: what
is not running, for how long, and how much of the day did each run.

## User Scenarios & Testing

### User Story 1 - See where to go first (Priority: P1)

**Independent Test**: open a board of nine readings in every state and read it from the top.

**Acceptance Scenarios**:

1. **Given** nine on/off readings of which one is silent, **When** the board is shown, **Then**
   it says "5 of 8 running" and "1 not reporting", with a row for each: name, a mark and a word
   for its state, for how long, a strip of the period, and the share of it.
2. **Given** the usual order, **Then** those not running come first, the longest at the top,
   then the running ones, then the silent ones. With the fixed order, they stand as in the panel.
3. **Given** a reading that is too old by the platform's rule, or whose device is offline,
   **Then** it says "No data" with its last time, and is neither running nor idle.
4. **Given** a period with time without data, **Then** the share is of the time with data, the
   strip is hatched there, and the panel says how the share is worked out.
5. **Given** a period that is not over, **Then** the strip is empty after now and a line marks it.
6. **Given** a phone, **Then** the strip stands under the name and nothing scrolls sideways.
7. **Given** answers that stop, **Then** the times stand still and the panel says "Not updating".

### User Story 2 - Read it across the room (Priority: P1)

**Independent Test**: open a dashboard with only a wall in the kiosk at 1920 × 1080.

**Acceptance Scenarios**:

1. **Given** nine readings, **Then** nine tiles fill the screen without scrolling, with no text
   under 36 pixels in them.
2. **Given** a state that changes, **Then** its tile stays in its place.
3. **Given** a reading that is not running, **Then** its time is larger than a running one's.
4. **Given** the Large text setting, **Then** the text is larger and still fits.

### User Story 3 - Say what running means (Priority: P1)

**Independent Test**: make a board of a door whose reading is on while it is shut.

**Acceptance Scenarios**:

1. **Given** the panel editor, **When** a person chooses "Off is running" and names the states
   Open and Shut, **Then** the board says "1 of 2 open".
2. **Given** a profile that names the states, **Then** those names stand and the panel can name
   only the others.
3. **Given** an enum whose profile calls no state good, **Then** the panel cannot be saved as a
   board until someone chooses the values that count as running.
4. **Given** several readings with the same states, **Then** one button gives them all the
   choices of the first.

### User Story 4 - Get one without knowing it exists (Priority: P2)

1. **Given** several readings that are on/off or have a good state, **When** a person adds a
   panel or asks the assistant for one, **Then** the board is offered first, and the wall too.
2. **Given** a request in words, **Then** the assistant can set the layout, order, period, text
   size, running states and names, and is refused what a person would be.

### User Story 5 - Short names (Priority: P2)

1. **Given** a reading whose label on the panel differs from the profile's, **Then** its row and
   tile have that label as their name, and the device's name is in the tooltip and read out.
2. **Given** labels nobody changed, **Then** the names are as without this story.
3. **Given** labels that would make two names alike, **Then** those readings keep their usual names.

### Edge Cases

- A state older than the platform looks back: "over 7 d".
- A device that never reported: "No data" and "never".
- A reading removed from the profile: "Not available".
- All silent: "None reporting", not "0 of 0".
- A period in the past: the states at its end, and the board says at which time.
- An existing panel without a layout looks and behaves as before.

## Requirements

- **FR-001**: State history MUST accept `layout` `board` and `wall` with 1 to 30 readings.
- **FR-002**: The server MUST calculate states, times and shares, in one request for a panel.
- **FR-003**: Unknown time and readings MUST NOT count as running or not running.
- **FR-004**: What counts as running MUST be a setting for each reading.
- **FR-005**: States MUST differ in shape as well as colour, and red MUST NOT be used.
- **FR-006**: Every text size MUST be in one file, with a Normal and a Large setting.
- **FR-007**: Nothing may depend on the name of a device or a parameter, or a kind of plant.

## Success Criteria

- **SC-001**: Nine machines fit in one panel of a laptop's screen.
- **SC-002**: A board makes one request each time it refreshes, whatever its number of readings.

## Out of Scope

- A shift schedule, targets and "idle time left". A shift would be another `period`.
- How many ran at the same time over the period.
- A default word for `true` and `false` on Stat panels without names.
