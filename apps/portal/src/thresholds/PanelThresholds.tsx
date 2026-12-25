import { useState, type ReactNode } from "react"
import type { DashboardSource, DashboardWidget, DeviceDetail } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ColorPicker } from "@iot-os/ui/components/color-picker"
import { FormSection } from "@iot-os/ui/components/form-fields"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { appliedParameters, LEVEL_COLORS, bandColor, sourceKey, thresholdError } from "../dashboards/model"
import { stateChoices } from "../dashboards/StateColorsSection"
import { followable, followedSource, rangeColor, useEffectiveThresholds } from "../dashboards/thresholds"
import { deviceProfile, useDeviceOrganization } from "../devices/shared"
import { LEVEL_PRESETS } from "./ThresholdList"
import { panelRows, sameAs, stateRows } from "./convert"
import { stateOptions, summaryOf, thresholdKind } from "./model"
import { ThresholdDialog } from "./ThresholdDialog"
import { UseForReading } from "./UseForReading"

/**
 * The panel editor's thresholds: follow the reading's, adding only the colours
 * this panel draws differently, or keep display-only ranges of its own (`own`),
 * which can become the reading's.
 */
export function PanelThresholds({
  org,
  type,
  source,
  device,
  patchSource,
  own,
}: {
  org: string
  type: DashboardWidget["type"]
  source?: DashboardSource
  device?: DeviceDetail
  patchSource: (patch: Partial<DashboardSource>) => void
  /** The editor of the panel's own ranges or state colours; embedded, it has no heading of its own. */
  own: (embedded: boolean) => ReactNode
}) {
  const rows = useEffectiveThresholds(org, source ? [source.device_uuid] : [])
  const canManage = useDeviceOrganization().query.data?.capabilities?.thresholds?.manage ?? false
  const [editing, setEditing] = useState(false)
  const applies = source
    ? rows.find((row) => row.device_uuid === source.device_uuid)?.thresholds.find((t) => t.parameter_uuid === source.parameter_uuid)
    : undefined
  const offered = followable(type, applies)
  if (!source) return own(false)

  const following = source.follow_thresholds === true
  // Looked up only where something is made of it, as before there was anything to manage.
  const profile = device && (canManage || offered || following) ? deviceProfile(device) : null
  const parameter = appliedParameters(device).find((item) => item.uuid === source.parameter_uuid)
  const manages = canManage && profile && device && parameter

  // What this panel draws of its own, where the reading could take it as its thresholds.
  const drawn = () => {
    if (!parameter || following || (source.unit ?? null) !== (parameter.unit ?? null)) return null
    const kind = thresholdKind(parameter)
    if (kind === "numeric" && type !== "state_history")
      return source.thresholds.length && !thresholdError(source) ? { kind, rows: () => panelRows(source) } : null
    if (kind !== "values" || type !== "state_history" || !source.state_colors?.length) return null
    return {
      kind,
      rows: () => {
        const colours = stateChoices(source, parameter)
        return stateRows(
          stateOptions(parameter).map((state) => {
            const choice = colours.find((item) => String(item.value) === state.value)
            return { ...state, color: choice?.color ?? choice?.profileColor ?? LEVEL_COLORS.normal }
          }),
        )
      },
    }
  }
  const usable = drawn()
  const same = Boolean(usable && applies && !applies.unit_changed && sameAs(usable.kind, usable.rows(), applies.definition))
  const use = manages && usable && !same && (
    <div className="flex flex-col items-start gap-2 rounded-box border border-dashed p-3">
      <p className="text-meta text-muted-foreground">
        {applies
          ? "These colour this panel only. Should the reading use them instead?"
          : "These colour this panel only and alert nobody. Do they describe the reading itself?"}
      </p>
      <UseForReading
        key={sourceKey(source)}
        org={org}
        profile={{ uuid: profile.uuid, name: profile.name }}
        parameter={parameter}
        device={{ uuid: device.uuid, name: device.name }}
        kind={usable.kind}
        drawn={usable.rows}
        replaces={Boolean(applies)}
        onUsed={(follows) => {
          if (follows) patchSource({ follow_thresholds: true, thresholds: [], range_colors: undefined, state_colors: undefined })
        }}
      />
    </div>
  )
  if (!offered && !following)
    return (
      <>
        {own(false)}
        {use}
      </>
    )

  const edit = manages && (
    <Button type="button" size="sm" variant="outline" onClick={() => setEditing(true)}>
      Edit thresholds
    </Button>
  )
  const definition = applies?.definition
  const unit = applies?.unit ? ` ${applies.unit}` : ""
  const ranges = [...(definition?.ranges ?? [])].sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
  const bounds = (from: number | null, next: number | null | undefined) => {
    const above = next ?? null
    if (from === null) return above === null ? "Every value" : `Below ${above}${unit}`
    return above === null ? `${from}${unit} and above` : `${from} to ${above}${unit}`
  }
  const listed = definition?.values
    ? definition.values.map((state) => ({ ...state, id: state.value, detail: undefined }))
    : // The highest first and the lowest last, as the list that sets them shows them.
      ranges.map((range, index) => ({ ...range, id: range.key ?? "", detail: bounds(range.from, ranges[index + 1]?.from) })).reverse()
  const recolour = (id: string, color: string | undefined) => {
    const others = (source.range_colors ?? []).filter((chosen) => chosen.key !== id)
    const next = color ? [...others, { key: id, color }] : others
    patchSource({ range_colors: next.length ? next : undefined })
  }

  return (
    <FormSection level={2} title={type === "state_history" ? "State colours" : "Thresholds"}>
      <div className="flex flex-col gap-3">
        <SegmentedControl
          aria-label={`Thresholds of ${source.label}`}
          value={following ? "reading" : "own"}
          onValueChange={(value) => {
            if (value === "reading") patchSource({ follow_thresholds: true, thresholds: [] })
            // Its own ranges start from what the panel was showing.
            else if (value === "own") {
              const shown = followedSource(source, applies)
              patchSource({
                follow_thresholds: undefined,
                range_colors: undefined,
                base: shown.base,
                thresholds: shown.thresholds,
                ...(type === "state_history" ? { state_colors: shown.state_colors } : {}),
              })
            }
          }}
        >
          <SegmentedControlItem value="reading">From the reading</SegmentedControlItem>
          <SegmentedControlItem value="own">Own colours only</SegmentedControlItem>
        </SegmentedControl>

        {!following ? (
          <p className="text-meta text-muted-foreground">
            {applies &&
              (same
                ? "These are the same as the reading’s thresholds. "
                : `${usable ? "These differ from the reading’s thresholds" : "The reading’s thresholds are"}: ${summaryOf(applies.definition, applies.unit)}. `)}
            Colours set here are for this panel only and never alert.
          </p>
        ) : !offered ? (
          <>
            <p className="text-meta text-muted-foreground">
              {source.label} has no thresholds to show{applies?.unit_changed ? ", since its unit changed" : " yet"}.
            </p>
            <div>{edit}</div>
          </>
        ) : (
          <>
            <p className="text-meta text-muted-foreground">
              Set on {applies!.source === "device" ? "this device" : (profile?.name ?? "its profile")} · {source.label}.
            </p>
            <ul key={sourceKey(source)} className="divide-y border-y">
              {listed.map((row) => {
                const own = row.color ?? LEVEL_COLORS[row.level]
                return (
                  <li key={row.id} className="flex min-h-12 items-center gap-3 py-1.5">
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{row.label}</span>
                      {row.detail && <span className="block truncate text-meta text-muted-foreground">{row.detail}</span>}
                    </span>
                    <ColorPicker
                      label={`Colour of ${row.label} on this panel`}
                      color={bandColor(rangeColor(source, row.id, row))}
                      value={rangeColor(source, row.id, row)}
                      presets={LEVEL_PRESETS}
                      preset={LEVEL_PRESETS.find((item) => LEVEL_COLORS[item.value] === rangeColor(source, row.id, row))?.value}
                      onPreset={(level) => {
                        const color = LEVEL_COLORS[level as keyof typeof LEVEL_COLORS]
                        recolour(row.id, color === own ? undefined : color)
                      }}
                      onColor={(color) => recolour(row.id, color === own.toLowerCase() ? undefined : color)}
                    />
                    <span className="w-16 text-meta text-muted-foreground">
                      {source.range_colors?.some((chosen) => chosen.key === row.id) ? "This panel" : "Default"}
                    </span>
                  </li>
                )
              })}
            </ul>
            <div className="flex flex-wrap gap-2">
              {edit}
              {source.range_colors && (
                <Button size="sm" variant="ghost" onClick={() => patchSource({ range_colors: undefined })}>
                  Reset colours
                </Button>
              )}
            </div>
            <p className="text-meta text-muted-foreground">
              Values and names come from the reading. A colour picked here changes this panel only.
            </p>
          </>
        )}
        {!following && own(true)}
        {use}
        {editing && manages && (
          <ThresholdDialog
            org={org}
            profile={{ uuid: profile.uuid, name: profile.name }}
            parameter={parameter}
            device={{ uuid: device.uuid, name: device.name }}
            ownValues={applies?.source === "device"}
            onClose={() => setEditing(false)}
          />
        )}
      </div>
    </FormSection>
  )
}
