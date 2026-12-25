import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { DashboardSource, DashboardWidget, DeviceDetail } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ColorPicker } from "@iot-os/ui/components/color-picker"
import { FormSection } from "@iot-os/ui/components/form-fields"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { LEVEL_COLORS, bandColor, sourceKey } from "../dashboards/model"
import { followable, followedSource, rangeColor, useEffectiveThresholds } from "../dashboards/thresholds"
import { deviceProfile, profilePath, useDeviceOrganization } from "../devices/shared"
import { LEVEL_PRESETS } from "./ThresholdList"
import { summaryOf } from "./model"

/**
 * The panel editor's thresholds: follow the reading's, adding only the colours
 * this panel draws differently, or keep display-only ranges of its own (`own`).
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
  const applies = source
    ? rows.find((row) => row.device_uuid === source.device_uuid)?.thresholds.find((t) => t.parameter_uuid === source.parameter_uuid)
    : undefined
  const offered = followable(type, applies)
  if (!source || (!offered && !source.follow_thresholds)) return own(false)

  const following = source.follow_thresholds === true
  const profile = device ? deviceProfile(device) : null
  const edit = canManage && profile && (
    <Button asChild size="sm" variant="outline">
      <Link to={`${profilePath(org, profile.uuid)}/thresholds`} target="_blank" rel="noreferrer">
        Edit thresholds (new tab)
      </Link>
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
            The reading’s thresholds are: {applies && summaryOf(applies.definition, applies.unit)}. Colours set here are for this panel
            only and never alert.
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
      </div>
    </FormSection>
  )
}
