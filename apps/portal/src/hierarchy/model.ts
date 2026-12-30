import type { DevicePlacementChange, EntityMoveImpact, EntitySummary, EntityType } from "@iot-os/api-client"

/** Types an entity may have under `parent` (top-level types when null). */
export function allowedTypes(types: EntityType[], parent: { type: { key: string } } | null) {
  return types.filter((type) => (parent ? type.parent_type_keys.includes(parent.type.key) : type.top_level))
}

/** "Line 2 · Plant/Packaging" for a picker: the name, then where it sits. */
export function entityLabel(entity: Pick<EntitySummary, "name" | "path">) {
  const parent = entity.path.split("/").slice(0, -1).join("/")
  return parent ? `${entity.name} · ${parent}` : entity.name
}

/** "Names follow Feeder<number>, e.g. Feeder12: Feeder and its number." */
export function namingHint(type: Pick<EntityType, "naming"> | undefined) {
  if (!type?.naming) return undefined
  const { template, example, description } = type.naming
  return `Names follow ${template}${example ? `, e.g. ${example}` : ""}${description ? `: ${description}` : ""}.`
}

const count = (n: number, one: string, many: string) => `${n.toLocaleString()} ${n === 1 ? one : many}`

/** What a move changes, in the words the move dialog shows before anything moves. */
export function impactLines(impact: EntityMoveImpact, name: string): string[] {
  const lines = [
    impact.entities > 1
      ? `${name} and ${count(impact.entities - 1, "entity", "entities")} below it get new paths.`
      : `${name} gets a new path.`,
    impact.devices ? `${count(impact.devices, "device moves", "devices move")} with it.` : "No devices are placed in it.",
  ]
  if (impact.devices_changing_site)
    lines.push(`${count(impact.devices_changing_site, "device changes", "devices change")} site.`)
  if (impact.devices_changing_timezone)
    lines.push(
      `${count(impact.devices_changing_timezone, "device changes", "devices change")} time zone: days and shifts start at a different hour from now on.`,
    )
  for (const application of impact.applications) {
    if (application.gains) lines.push(`${application.name} gains ${count(application.gains, "device", "devices")}.`)
    if (application.loses) lines.push(`${application.name} loses ${count(application.loses, "device", "devices")}.`)
  }
  return lines
}

/** Where the devices are now, most first: "3 at Plant/Line1", "2 not placed". */
export function placesNow(devices: { entity?: { path: string } | null }[]): { place: string | null; devices: number }[] {
  const counts = new Map<string | null, number>()
  for (const device of devices) {
    const place = device.entity?.path ?? null
    counts.set(place, (counts.get(place) ?? 0) + 1)
  }
  return [...counts].map(([place, devices]) => ({ place, devices })).sort((a, b) => b.devices - a.devices)
}

/** What placing devices, or taking them out, changes, in the words shown before anything happens. */
export function placementLines(change: DevicePlacementChange): string[] {
  const lines: string[] = []
  const add = (n: number, one: string, many: string) => n && lines.push(`${count(n, one, many)}.`)
  const there = change.entity?.path
  add(change.placed, `device goes to ${there}`, `devices go to ${there}`)
  add(change.moved, `device moves to ${there} from where it is now`, `devices move to ${there} from where they are now`)
  add(change.removed, "device leaves the hierarchy and keeps its data and history", "devices leave the hierarchy and keep their data and history")
  add(
    change.unchanged,
    change.entity ? "device is already there" : "device is not in the hierarchy",
    change.entity ? "devices are already there" : "devices are not in the hierarchy",
  )
  add(change.devices_changing_site, "device changes site", "devices change site")
  if (change.devices_changing_timezone)
    lines.push(
      `${count(change.devices_changing_timezone, "device changes", "devices change")} time zone to ${change.timezone.replaceAll("_", " ")}: days and shifts start at a different hour from now on.`,
    )
  if (change.renamed.length)
    lines.push(
      `Readings of ${count(change.renamed.length, "device", "devices")} share a name with others there, so they get the device's name first, such as ${change.renamed[0]!.example}.`,
    )
  for (const application of change.applications) {
    if (application.gains) lines.push(`${application.name} gains ${count(application.gains, "device", "devices")}.`)
    if (application.loses) lines.push(`${application.name} loses ${count(application.loses, "device", "devices")}.`)
  }
  for (const device of change.refused) lines.push(`${device.name} stays as it is. ${device.reason}`)
  return lines
}

const endReasons: Record<string, string> = {
  moved: "moved elsewhere",
  unplaced: "taken out of the hierarchy",
  device_archived: "the device was archived",
  moved_out: "moved to another organization",
  entity_archived: "the place was archived",
  replaced: "joined another group of that type",
  left: "left",
  archived: "archived",
}

/** Why a placement or membership ended, as a clause: "moved elsewhere". */
export function endReasonText(reason: string | null | undefined) {
  return reason ? (endReasons[reason] ?? reason.replaceAll("_", " ")) : undefined
}

