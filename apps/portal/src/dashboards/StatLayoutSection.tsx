import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import type { DashboardWidget } from "@iot-os/api-client"
import { Checkbox } from "@iot-os/ui/components/checkbox"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { FormSection } from "@iot-os/ui/components/form-fields"
import { Input } from "@iot-os/ui/components/input"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { Switch } from "@iot-os/ui/components/switch"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { PANEL_LABELS } from "./model"
import { PRESET_KEYS, PRESETS, type Preset } from "./presets"
import { sayOfRow, statRows, withLayout } from "./statRows"
import { presetPanel } from "./suggest"

const HELP = {
  cells: "Readings share the panel as equal tiles.",
  rows: "Readings that belong together stand in one row. Start new rows under Data.",
}

/** How a Stat panel lays its readings out: tiles, rows, or a card made for one kind of device. */
export function StatLayoutSection({
  org,
  widget,
  onChange,
}: {
  org: string
  widget: DashboardWidget
  onChange: (update: (current: DashboardWidget) => DashboardWidget) => void
}) {
  const { config } = widget
  const value = config.preset ?? config.layout ?? "cells"
  const preset = config.preset && PRESETS[config.preset]
  const cache = useQueryClient()
  const [error, setError] = useState<unknown>(null)
  const [search, setSearch] = useState("")
  const [page, setPage] = useState(1)
  const devices = useQuery({
    queryKey: ["dashboard-devices", org, search, page],
    queryFn: () => api.devices(org, { search, page }),
    staleTime: 10000,
    enabled: Boolean(preset),
  })
  const shown = config.sources[0]
  /** The card of this device, with the readings its profile marks. */
  async function choose(uuid: string, card: Preset) {
    setError(null)
    try {
      const device = await cache.fetchQuery({ queryKey: ["dashboard-device", org, uuid], queryFn: () => api.device(org, uuid), staleTime: 30000 })
      onChange((current) => {
        const next = presetPanel(card, device, current.config.sources)
        // A title the person wrote stays; one that named the last device follows the new one.
        const named = [PANEL_LABELS.status, ...PRESET_KEYS.map((one) => PRESETS[one].name), current.config.sources[0]?.device_name].includes(current.title)
        const { compare_limit } = current.config
        return {
          ...current,
          title: named ? next.title : current.title,
          description: current.description || next.description,
          config: { ...next.config, ...(compare_limit === undefined ? {} : { compare_limit }) },
        }
      })
    } catch (reason) {
      setError(reason)
    }
  }
  const comparison = preset?.comparison
  // The limit as typed: "0" and "0." come before "0.5", and off is the switch's word, not a typed 0.
  const [typed, setTyped] = useState("")
  const typedLimit = Number(typed) || NaN
  const limit = config.compare_limit ?? comparison?.limit ?? 0
  const setLimit = (next: number) =>
    onChange((current) => {
      // The usual limit is the absent key.
      const { compare_limit: _was, ...rest } = current.config
      return { ...current, config: next === comparison?.limit ? rest : { ...rest, compare_limit: next } }
    })
  return (
    <FormSection level={2} title="Layout">
      <FieldGroup>
        <Field>
          <SegmentedControl
            aria-label="Layout"
            aria-describedby="stat-layout-help"
            className="w-full"
            value={value}
            onValueChange={(next) => {
              if (!next || next === value) return
              const card = PRESET_KEYS.find((one) => one === next)
              if (!card) onChange((current) => ({ ...current, config: withLayout(current.config, next as "cells" | "rows") }))
              else if (shown) void choose(shown.device_uuid, card)
              else onChange((current) => ({ ...current, config: { sources: [], preset: card } }))
            }}
          >
            <SegmentedControlItem value="cells" className="min-w-0 flex-auto px-1.5">Tiles</SegmentedControlItem>
            <SegmentedControlItem value="rows" className="min-w-0 flex-auto px-1.5">Rows</SegmentedControlItem>
            {PRESET_KEYS.map((one) => (
              <SegmentedControlItem key={one} value={one} className="min-w-0 flex-auto px-1.5">{PRESETS[one].name}</SegmentedControlItem>
            ))}
          </SegmentedControl>
          <FieldDescription id="stat-layout-help">{preset ? preset.description : HELP[value as keyof typeof HELP]}</FieldDescription>
        </Field>
        {config.layout === "rows" &&
          statRows(config).map((row, index) => (
            <Field key={index} orientation="horizontal">
              <Input
                aria-label={`Name of row ${index + 1}`}
                placeholder={`Row ${index + 1}, no name`}
                maxLength={60}
                value={row.label ?? ""}
                onChange={(event) => {
                  const label = event.target.value
                  onChange((current) => ({ ...current, config: sayOfRow(current.config, index, { label }) }))
                }}
              />
              <Checkbox
                id={`row-bar-${index}`}
                checked={row.bar === true}
                onCheckedChange={(on) => onChange((current) => ({ ...current, config: sayOfRow(current.config, index, { bar: on === true }) }))}
              />
              <FieldLabel htmlFor={`row-bar-${index}`} className="shrink-0">
                Bars<span className="sr-only"> in row {index + 1}</span>
              </FieldLabel>
            </Field>
          ))}
        {config.layout === "rows" && config.sources.length > 0 && (
          <FieldDescription>Bars compare the readings of a row that have the same unit.</FieldDescription>
        )}
        {config.preset && preset && (
          <>
            <SearchableSelect
              label={preset.device}
              value={shown?.device_uuid ?? ""}
              selectedLabel={shown?.device_name}
              onChange={(uuid) => void choose(uuid, config.preset!)}
              search={search}
              onSearchChange={(next) => {
                setSearch(next)
                setPage(1)
              }}
              options={(devices.data?.data ?? []).map((device) => ({ value: device.uuid, label: device.name }))}
              loading={devices.isFetching}
              page={page}
              hasNextPage={page < (devices.data?.meta.last_page ?? 1)}
              onPageChange={setPage}
              help={preset.deviceHelp}
            />
            {comparison && <Field>
              <Field orientation="horizontal">
                <Switch
                  id="compare-on"
                  aria-describedby="compare-on-help"
                  checked={limit !== 0}
                  onCheckedChange={(on) => setLimit(on ? comparison.limit : 0)}
                />
                <FieldLabel htmlFor="compare-on">{comparison.setting}</FieldLabel>
              </Field>
              <FieldDescription id="compare-on-help">
                {comparison.settingHelp}
              </FieldDescription>
            </Field>}
            {comparison && limit !== 0 && (
              <Field>
                <FieldLabel htmlFor="compare-limit">From (% off the average)</FieldLabel>
                <Input
                  id="compare-limit"
                  type="number"
                  min={0}
                  max={100}
                  step="any"
                  value={Object.is(typedLimit, limit) ? typed : Number.isFinite(limit) ? limit : ""}
                  onChange={(event) => {
                    setTyped(event.target.value)
                    setLimit(Number(event.target.value) || NaN)
                  }}
                />
                <FieldDescription>It is said once it has lasted {comparison.after} minutes.</FieldDescription>
              </Field>
            )}
          </>
        )}
        <RequestError error={error ?? devices.error} />
      </FieldGroup>
    </FormSection>
  )
}
