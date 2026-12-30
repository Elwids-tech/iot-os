# Hierarchy

The organization's places as one tree: sites, areas, lines, buildings, floors, feeders,
zones or any other type the organization defines. Devices and single parameters are
placed in it, dashboards, filters and integration applications follow its branches, and
it keeps the history of where everything was. Decided in
[ADR-054](../adr/ADR-054-organization-hierarchy.md); built by
[spec 009](../../specs/009-entity-hierarchy/spec.md).

Code: API [`domain/entities`](../../apps/api-go/domain/entities); portal
[`src/hierarchy`](../../apps/portal/src/hierarchy). In-product help:
[`resources/help/hierarchy.md`](../../apps/api-go/resources/help/hierarchy.md).

## Types, rules and presets

Every entity has a type. A type names which types may be its parent (or that it sits at
the top level), which types may be its members in a group, whether devices can be placed
at it, and an optional naming template for path names. The reserved **Site** type is
top-level, holds a time zone, address and coordinates, and is what the sites API and
older readers see ([below](#sites)). **Presets** (manufacturing, buildings, power distribution)
add a standard set of types in one step and merge with types already there;
applying one twice changes nothing. Types are managed under **Devices → Hierarchy →
Types** and need `EntityType.manage`; a type in use cannot be deleted.

Rules apply when something changes, never retroactively: an entity that a later rule
change leaves outside the rules keeps working and is flagged (`outside_rules`).

## The tree

Each entity has a name, a **path name** (letters and digits, unique among its siblings
ignoring case, suggested from the name) and a **path**: the path names from the top
joined by `/`, for example `RiversidePlant/Packaging/Line1`. Paths are stored and
rewritten for the whole branch when an entity is renamed or moved. Entities nest up to
12 levels (`entities.max_depth`).

- **Browse and search.** The Hierarchy page shows one level at a time, 100 children a
  page, with search by name, path name or path (25 a page). An entity's page has
  **Points**, **Devices**, **Dashboards**, **History** and **Details** (attributes, time
  zone, location, group memberships).
- **Icons and colors.** An entity can have an icon and a color (`#rrggbb`), chosen in its
  form or with **Edit, icon and color…** in the tree. The icon is stored by name, out of
  the list in [`icons.go`](../../apps/api-go/domain/entities/icons.go), which
  [`icons.tsx`](../../apps/portal/src/hierarchy/icons.tsx) draws and groups: add an icon to
  both. An entity without one shows the icon of its type, or a pin.
- **Move.** A branch moves under another parent, or to the top level. The move dialog
  first shows its impact (`GET entities/{entity}/move-impact?parent=`): entities and
  devices in the branch, devices that get another site or time zone, and the integration
  applications that gain or lose devices.
- **Archive and restore.** An entity with no active children and nothing placed at it
  can be archived; it leaves the tree, frees its path name and keeps its history. Restore
  puts it back under its parent, with a new path name if the old one was taken. Only an
  entity that never held anything can be deleted.
- **Time zones.** A device's reporting time zone is the nearest time zone at or above
  where it is placed, else the organization's, else UTC. Daily, monthly and shift
  totals use it.

Access: viewing needs `Entity.view`, changes need `Entity.manage`. The hierarchy is not
an access boundary: whoever can see devices sees all of them.

## Placements and points

A device is placed at one entity at a time (`PUT devices/{device}/placement`, or the
place picker on the device form). Its **anchor** is where it is placed now, or where it
was last placed once archived; every reader that filters by branch uses the anchor.

A device's parameters appear at its place as **points**, each under a leaf name (the
parameter key unless renamed for that placement), so a point's path is its entity's path
plus the leaf name. A single parameter can be placed somewhere else on its own
(**Place this parameter** on the Data tab, `PUT devices/{device}/parameters/{parameter}/placement`),
for example one channel of a multi-channel meter at a feeder. Names at one entity are
unique ignoring case: a child's path name keeps its name, and among points the first
there keeps it while a later one (from a profile upgrade) is reported as a clash. A
point whose parameter the device's current profile no longer has is reported as
`not_in_configuration`. Points are computed on read; profile upgrades need nothing from
the hierarchy.

### Placing many devices

Up to 500 devices are placed, moved or taken out together, all or none
(`POST device-placements`; a null `entity_uuid` takes them out). The portal first asks
`POST device-placements/review` what would change: how many are new here, move from
another place or are already here, and which cannot be placed, such as archived ones,
which it leaves out. Where two devices would bring a point of the same name to one
place, the later one's points get its device's name in front (`PumpA.flow`) instead of
the whole change being refused.

- **Devices list:** select devices, then **Place in the hierarchy…** (**Move in the
  hierarchy…** when all have a place) or **Take out of the hierarchy…**. The Place filter has **Not placed**.
- **An entity's Devices tab:** **Add devices** lists those not placed yet, those at
  another place (of a chosen branch) or all; devices already there can be moved on or
  taken out together. The tree's row menu opens the same dialog.
- The Hierarchy page says how many devices are not placed yet.

## Dashboards on a place

An entity shows up to 20 dashboards on its **Dashboards** tab, one at a time, and one
dashboard can be on many entities (table `entity_dashboards`, code
[`places.go`](../../apps/api-go/domain/dashboards/places.go)). They are attached on that
tab, or under **Places in the hierarchy** in the dashboard's "…" menu. Attaching needs
`Entity.manage` and gives nobody access: each person sees only the dashboards they can
open. Archived dashboards are left out until they are restored. The dashboard is shown as
saved; it is not filtered to the entity's devices.

## Figures by place

The assistant and a person's own AI app can ask what each place used or how it did, with
`list_places` and `group_figures` ([how it is calculated](devices.md#figures-for-groups)).
There is no page for it in the portal.

- A place means its coverage: everything in it and below it, and the branches of its members.
- A reading with a place of its own counts there, and not where its device is.
- The present place decides for the whole period. A device that came during it is named with
  where it was before.

## Groups and coverage

An entity can be a member of a group: another entity whose type lists the member's type
(a feeder in a maintenance zone, a line in a cost centre). An entity is a member of at
most one group of each type. An entity's **coverage** is its branch plus the branches
of its members; the device list, alerts and dashboards filter by a place's coverage.

## History

Every change is kept: entity changes (created, moved, renamed, retyped, archived,
restored), device placements, parameter placements and memberships, each with who and
when.

- An entity's **History** tab lists all of them, newest first
  (`GET entities/{entity}/history`).
- **What was here** lists the devices and points in an entity's branch at a past time,
  using the tree as it was then (`GET entities/{entity}/branch-at?time=`). Times are
  stored to the second, so a change counts from its own second.
- **History** beside a device's place lists where the device and its separately placed
  parameters have been (`GET devices/{device}/place-history`).

Placements carried over from sites have no start time: they count as open at any
earlier time and are listed last, as "before history was kept".

## Sites

Sites are the top-level entities of the Site type, with the same UUIDs as before the
hierarchy. Everything that read sites still does, through a compatibility view: the
sites API (deprecated), a device's `site` (the nearest Site entity at or above its
anchor), the `site_uuid` filters, moves between organizations and agent tools. Old
`/sites` links in the portal redirect to the Hierarchy page. Deleting a site is refused
while entities sit under it; otherwise its devices are unplaced and the site is
archived.

## Integration applications

An integration application's grant can be a scope of up to 50 entities of any type. It
covers every device anchored in their branches, resolved again on every request, so a
device placed there later is covered and one moved out leaves the next read; archiving
a scoped entity removes it from every scope. With `entities:read`, the integration API
lists the hierarchy the application may see and the device read carries the device's
place and points with their paths. See [grants by place](integrations.md#grants-by-place).

## API

The portal API is under `/api/v1/organizations/{organization}` and described in the
[OpenAPI contract](../../contracts/openapi/openapi.json):

| Paths | Purpose |
| --- | --- |
| `entity-types`, `entity-presets` | Types, rules and presets |
| `entities`, `entities/search`, `entities/{entity}` | The tree, search, one entity; create, change, move, archive, restore |
| `devices/{device}/placement`, `devices/{device}/placements` | Place, unplace, placement history |
| `device-placements/review`, `device-placements` | Review, then place, move or take out up to 500 devices |
| `devices/{device}/parameters/{parameter}/placement` | Place one parameter |
| `entities/{entity}/dashboards`, `dashboards/{dashboard}/entities` | Dashboards on an entity, and the entities showing one |
| `entities/{entity}/devices`, `entities/{entity}/points` | What is placed at an entity or in its branch |
| `entities/{entity}/memberships` | Groups |
| `entities/{entity}/history`, `entities/{entity}/branch-at`, `devices/{device}/place-history` | History |
