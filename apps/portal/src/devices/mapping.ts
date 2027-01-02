import {
  ApiError,
  type DeviceDefinition,
  type DeviceDraft,
  type DeviceMapping,
  type DeviceProfileParameter,
  type IngressConversion,
  type SparkplugMetric,
} from "@iot-os/api-client"

type Parameter = Pick<
  DeviceProfileParameter,
  "uuid" | "key" | "label" | "data_type" | "ingress_conversion"
> & { accepts_command?: boolean }

const integers = ["Int8", "Int16", "Int32", "Int64", "UInt8", "UInt16", "UInt32", "UInt64"]
const strings = ["String", "Text", "UUID"]
// Mirrors DeviceConfigurationService::compile, which rejects any other pairing.
const accepted: Record<DeviceProfileParameter["data_type"], string[]> = {
  boolean: ["Boolean"],
  integer: integers,
  number: ["Float", "Double", ...integers],
  enum: strings,
  string: strings,
  timestamp: ["DateTime"],
  bytes: ["Bytes"],
}

/** Whether a Sparkplug datatype can feed the parameter; a conversion lets floats feed integers. */
export function metricFits(
  parameter: Parameter,
  datatype: string,
  converted = Boolean(parameter.ingress_conversion),
) {
  return (
    accepted[parameter.data_type].includes(datatype) ||
    (converted && parameter.data_type === "integer" && ["Float", "Double"].includes(datatype))
  )
}

const normalize = (value: string) => value.toLowerCase().replace(/[\s._-]/g, "")

/**
 * Metrics whose name matches a parameter's label or key and whose type fits it. A parameter
 * the profile marks as commandable also gets its command sent to that metric, as Sparkplug
 * devices take a command on the metric they report.
 */
export function autoMatches(
  parameters: Parameter[],
  metrics: SparkplugMetric[],
): DeviceMapping[] {
  return parameters.flatMap((p) => {
    const metric = metrics.find(
      (m) =>
        (normalize(m.name) === normalize(p.label) || normalize(m.name) === normalize(p.key)) &&
        metricFits(p, m.datatype),
    )
    return metric
      ? [{ parameter_uuid: p.uuid, metric: metric.name, command_metric: p.accepts_command ? metric.name : null }]
      : []
  })
}

/**
 * What keeps a source from being onboarded with a profile as it is: every reported parameter
 * needs a birth metric named like its key or label, with a type that fits. Bulk onboarding
 * checks the same on the server (MappingSuggestions::forSource), which also reads the
 * profile's bindings and so may match a metric this cannot.
 */
export function sourceProblems(
  parameters: (Parameter & Pick<DeviceProfileParameter, "reports_state" | "kind">)[],
  metrics: SparkplugMetric[],
): string[] {
  return parameters
    .filter((p) => p.reports_state && p.kind !== "derived")
    .flatMap((p) => {
      const metric =
        metrics.find((m) => normalize(m.name) === normalize(p.key)) ??
        metrics.find((m) => normalize(m.name) === normalize(p.label))
      if (!metric) return [`missing metric ${p.key}`]
      return metricFits(p, metric.datatype) ? [] : [`datatype ${metric.datatype} for ${p.data_type} parameter ${p.key}`]
    })
}

/** "from °F × 0.5556 − 17.78", the short form for a row; the full equation is in the fields. */
export function conversionShort(conversion: IngressConversion | null | undefined) {
  if (!conversion) return null
  const short = (value: number) => String(Number(value.toPrecision(4)))
  const { source_unit, multiplier, offset } = conversion
  return [
    source_unit && `from ${source_unit}`,
    multiplier !== 1 && `× ${short(multiplier)}`,
    offset !== 0 && `${offset < 0 ? "−" : "+"} ${short(Math.abs(offset))}`,
  ]
    .filter(Boolean)
    .join(" ")
}

export type DraftProblems = {
  /** Messages by parameter UUID and the control they belong to. */
  rows: Record<string, Partial<Record<"metric" | "command" | "conversion", string>>>
  general: string[]
}

/**
 * Splits a 422 from saving or checking a draft into messages per mapping row and the rest. The
 * API keys mapping errors by position (`mappings.2.command_metric`) or, for parameters with no
 * mapping, by parameter UUID (`mappings.<uuid>`).
 */
export function draftProblems(reason: unknown, mappings: DeviceMapping[]): DraftProblems | null {
  if (!(reason instanceof ApiError) || reason.status !== 422) return null
  const payload = reason.payload as { message?: string; errors?: Record<string, string[]> } | null
  const problems: DraftProblems = { rows: {}, general: [] }
  for (const [key, messages] of Object.entries(payload?.errors ?? {})) {
    const match = /^mappings\.([^.]+)(?:\.(.+))?$/.exec(key)
    const uuid = match && (/^\d+$/.test(match[1]) ? mappings[Number(match[1])]?.parameter_uuid : match[1])
    if (!match || !uuid) {
      problems.general.push(...messages)
      continue
    }
    const field = match[2]?.startsWith("command")
      ? "command"
      : match[2] && /conversion/.test(match[2])
        ? "conversion"
        : "metric"
    const row = (problems.rows[uuid] ??= {})
    row[field] = [row[field], ...messages].filter(Boolean).join(" ")
  }
  if (!problems.general.length && !Object.keys(problems.rows).length)
    problems.general.push(payload?.message ?? "The configuration has problems.")
  return problems
}

/** Whether the draft says the same as a compiled configuration, so applying it changes nothing. */
export function sameConfiguration(draft: DeviceDraft, definition: DeviceDefinition | undefined) {
  if (!definition) return false
  const rows = (mappings: DeviceMapping[]) =>
    JSON.stringify(
      mappings
        .map((m) => {
          const mode = m.conversion_mode ?? "profile"
          const c = mode === "custom" ? m.ingress_conversion : null
          return [
            m.parameter_uuid,
            m.metric,
            m.command_metric ?? null,
            mode,
            c ? [c.source_unit, c.multiplier, c.offset] : null,
          ]
        })
        .sort((a, b) => String(a[0]).localeCompare(String(b[0]))),
    )
  return (
    draft.artifact_uuid === definition.profile_artifact_uuid &&
    draft.candidate_uuid === definition.source.candidate_uuid &&
    draft.birth_revision === definition.birth_revision &&
    rows(draft.mappings) === rows(definition.mappings)
  )
}

/**
 * Where a reading's row stands: something keeps it from working, this device sets it in its own
 * way, it matched by name, or this source has never sent it and it may stay unconnected.
 */
export type MappingGroup = "attention" | "own" | "matched" | "absent"

export function mappingGroup({
  parameter,
  mapping,
  match,
  metrics,
  required,
  problem = false,
}: {
  parameter: Parameter
  mapping: DeviceMapping | undefined
  match: DeviceMapping | undefined
  /** What the source sends; undefined while it is not known. */
  metrics: SparkplugMetric[] | undefined
  required: boolean
  problem?: boolean
}): MappingGroup {
  if (problem) return "attention"
  if (!mapping) return required ? "attention" : "absent"
  if (metrics && !metrics.some((m) => m.name === mapping.metric)) return "attention"
  const mode = mapping.conversion_mode ?? "profile"
  // An adapter's decoder converts units itself and turns the conversion off for every reading,
  // so "none" is this device's own choice only where the profile has one to turn off.
  const ownConversion = mode === "custom" || (mode === "none" && Boolean(parameter.ingress_conversion))
  const ownCommand = Boolean(mapping.command_metric) && mapping.command_metric !== mapping.metric
  return match?.metric !== mapping.metric || ownConversion || ownCommand ? "own" : "matched"
}

/** The conversion a mapping applies, wherever it is set. */
export function activeConversion(parameter: Parameter | undefined, mapping: DeviceMapping): IngressConversion | null {
  const mode = mapping.conversion_mode ?? "profile"
  if (mode === "none") return null
  return (mode === "custom" ? mapping.ingress_conversion : parameter?.ingress_conversion) ?? null
}

type Configured = Pick<DeviceDraft, "artifact_uuid" | "candidate_uuid" | "birth_revision" | "mappings"> & {
  profile: { uuid: string; name: string; revision: number }
  parameters: Parameter[]
}

/** A stored configuration in the draft's terms, to compare the two. */
export const configured = (definition: DeviceDefinition, profile: Pick<Configured, "profile" | "parameters">): Configured => ({
  artifact_uuid: definition.profile_artifact_uuid,
  candidate_uuid: definition.source.candidate_uuid,
  birth_revision: definition.birth_revision,
  mappings: definition.mappings,
  ...profile,
})

/** What differs between two configurations, a sentence for each thing a person would call a change. */
export function configurationChanges(before: Configured, after: Configured): string[] {
  const changes: string[] = []
  if (before.profile.uuid !== after.profile.uuid)
    changes.push(`Profile ${after.profile.name}, revision ${after.profile.revision}, instead of ${before.profile.name}`)
  else if (before.artifact_uuid !== after.artifact_uuid)
    changes.push(`Profile revision ${after.profile.revision} instead of ${before.profile.revision}`)
  if (before.candidate_uuid !== after.candidate_uuid) changes.push("Another source")
  else if (before.birth_revision !== after.birth_revision)
    changes.push(`The source's metrics as in its announced revision ${after.birth_revision}`)

  const parameterOf = (side: Configured, uuid: string) => side.parameters.find((p) => p.uuid === uuid)
  const name = (uuid: string) => (parameterOf(after, uuid) ?? parameterOf(before, uuid))?.label ?? uuid
  const was = new Map(before.mappings.map((m) => [m.parameter_uuid, m]))
  const is = new Map(after.mappings.map((m) => [m.parameter_uuid, m]))
  const list = (uuids: string[]) => uuids.map(name).join(", ")
  const added = [...is.keys()].filter((uuid) => !was.has(uuid))
  const removed = [...was.keys()].filter((uuid) => !is.has(uuid))
  if (added.length) changes.push(`Connected: ${list(added)}`)
  if (removed.length) changes.push(`No longer connected: ${list(removed)}`)
  for (const [uuid, now] of is) {
    const then = was.get(uuid)
    if (!then) continue
    if (then.metric !== now.metric) changes.push(`${name(uuid)}: comes from ${now.metric} instead of ${then.metric}`)
    const conversion = activeConversion(parameterOf(after, uuid), now)
    if (conversionShort(activeConversion(parameterOf(before, uuid), then)) !== conversionShort(conversion))
      changes.push(conversion ? `${name(uuid)}: converted ${conversionShort(conversion)}` : `${name(uuid)}: saved as sent`)
    // A target that follows the reading's own metric is not a change of its own.
    const follows = (m: DeviceMapping) => (m.command_metric === m.metric ? "same" : (m.command_metric ?? null))
    if (follows(then) !== follows(now))
      changes.push(
        `${name(uuid)}: ${!now.command_metric ? "commands off" : follows(now) === "same" ? "commands allowed" : `commands go to ${now.command_metric}`}`,
      )
  }
  return changes
}
