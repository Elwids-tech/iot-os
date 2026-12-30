import { useState } from "react"
import type { ReportDefinition, ReportMeasure, ReportTarget } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { FormSection, SelectField, TextField } from "@iot-os/ui/components/form-fields"
import { SearchableMultiSelect } from "@iot-os/ui/components/searchable-select"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { PlusIcon, XIcon } from "lucide-react"
import { Confirm, RequestError } from "../components/forms"
import { appliedParameters } from "../dashboards/model"
import { useDevices } from "../dashboards/panelData"
import { DevicePicker } from "./DevicePicker"
import { FromAi } from "./Drafted"
import { NumberField } from "./NumberField"
import { readingOptions, readingsLike, type Facts } from "./facts"
import { COMPONENTS, LIMITS, covered, daysIn, devicesOf, figuresFor, fitted, forAnother, freshId, lengthOf, pagesLost, type Period } from "./model"

const Remove = ({ what, onClick }: { what: string; onClick: () => void }) => (
  <Button size="icon-sm" variant="ghost" aria-label={`Remove ${what}`} onClick={onClick}>
    <XIcon />
  </Button>
)
const Add = ({ children, disabled, onClick }: { children: string; disabled?: boolean; onClick: () => void }) => (
  <Button variant="outline" size="sm" disabled={disabled} onClick={onClick}>
    <PlusIcon data-icon="inline-start" />
    {children}
  </Button>
)

/**
 * What the pages are made from, in one place (FR-044 to FR-046): measures with their devices,
 * limits and prices, then groups, then targets.
 */
export function DevicesPanel({
  org,
  definition,
  facts,
  period,
  onChange,
  error,
  onClose,
}: {
  org: string
  definition: ReportDefinition
  /** The draft's, which a target for chosen dates is typed for. */
  period: Period
  facts: Facts
  onChange: (definition: ReportDefinition) => void
  error: (field: string) => string | undefined
  onClose: () => void
}) {
  const [adding, setAdding] = useState<{ measure: ReportMeasure | null } | null>(null)
  const [asking, setAsking] = useState<ReportDefinition | null>(null)
  const { measures, groups, targets } = definition
  /** Takes away what no longer has devices, and asks first when a page goes with it. */
  const change = (next: Partial<ReportDefinition>) => {
    const after = fitted({ ...definition, ...next })
    if (pagesLost(definition, after).length) setAsking(after)
    else onChange(after)
  }
  const measure = (i: number, next: Partial<ReportMeasure>) => change({ measures: measures.map((one, at) => (at === i ? { ...one, ...next } : one)) })
  const group = (i: number, next: Partial<ReportDefinition["groups"][number]>) => change({ groups: groups.map((one, at) => (at === i ? { ...one, ...next } : one)) })
  /** What a person changes or confirms is theirs. */
  const target = (i: number, next: Partial<ReportTarget>) => onChange({ ...definition, targets: targets.map((one, at) => (at === i ? { ...one, ...next, set_by: undefined } : one)) })
  const length = { for: definition.period.unit, for_days: definition.period.unit === "dates" ? daysIn(period) : undefined }
  const devices = devicesOf(definition)
  const free = devices.filter((device) => !groups.some((one) => one.device_uuids.includes(device)))
  const lost = asking ? pagesLost(definition, asking) : []

  /** One group for each place that the devices without a group stand at. */
  const byPlace = () => {
    const places = new Map<string, { name: string; devices: string[] }>()
    for (const device of free) {
      const place = facts.device(device)?.entity
      if (!place) continue
      const one = places.get(place.uuid) ?? { name: place.name, devices: [] }
      places.set(place.uuid, { ...one, devices: [...one.devices, device] })
    }
    const ids = groups.map((one) => one.id)
    const made = [...places.values()].slice(0, LIMITS.groups - groups.length).map((place) => {
      const id = freshId("g", ids)
      ids.push(id)
      return { id, name: place.name.slice(0, LIMITS.name), device_uuids: place.devices }
    })
    change({ groups: [...groups, ...made] })
  }

  return (
    <Sheet open onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="gap-0 overflow-y-auto data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
        <SheetHeader>
          <SheetTitle>Devices and targets</SheetTitle>
          <SheetDescription>
            Pages take their figures from these. {devices.length} of {LIMITS.devices} devices. A main meter and the meters behind it count twice in one measure: take one or the other.
          </SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-8 p-4">
          <FormSection
            title="Measures"
            description="One reading of one or more devices, all of one kind and unit."
            level={3}
            actions={
              <Add disabled={measures.length >= LIMITS.measures} onClick={() => setAdding({ measure: null })}>
                Add a measure
              </Add>
            }
          >
            {error("measures") && <p role="alert" className="text-body text-destructive">{error("measures")}</p>}
            {measures.map((one, i) => {
              const about = facts.of(one)
              return (
                <div key={one.id} role="group" aria-label={one.name} className="flex flex-col gap-3 rounded-box border p-3">
                  <div className="flex items-end gap-2">
                    <div className="min-w-0 flex-1">
                      <TextField label="Name" maxLength={LIMITS.name} value={one.name} error={error(`measures.${i}.name`)} onChange={(event) => onChange({ ...definition, measures: measures.map((each, at) => (at === i ? { ...each, name: event.target.value } : each)) })} />
                    </div>
                    <Remove what={one.name || "measure"} onClick={() => change({ measures: measures.filter((_, at) => at !== i) })} />
                  </div>
                  <ul aria-label={`Devices of ${one.name}`} className="flex flex-col divide-y rounded-box border">
                    {one.readings.map((reading, at) => {
                      const device = facts.device(reading.device_uuid)
                      const alike = readingsLike(device, about)
                      const name = facts.name(reading.device_uuid)
                      return (
                        <li key={reading.device_uuid} className="flex min-w-0 flex-wrap items-center gap-2 py-1 pr-1 pl-3">
                          <span className="min-w-0 flex-1 basis-40 text-body wrap-anywhere">{name}</span>
                          {alike.length > 1 ? (
                            <div className="w-48">
                              <SelectField
                                label={`Reading of ${name}`}
                                labelHidden
                                value={reading.parameter_uuid}
                                options={alike.map((parameter) => ({ value: parameter.uuid, label: parameter.label }))}
                                onChange={(parameter_uuid) => measure(i, { readings: one.readings.map((each, j) => (j === at ? { ...each, parameter_uuid } : each)) })}
                              />
                            </div>
                          ) : (
                            <span className="text-meta text-muted-foreground">{appliedParameters(device).find((parameter) => parameter.uuid === reading.parameter_uuid)?.label}</span>
                          )}
                          <Remove what={`${name} from ${one.name}`} onClick={() => measure(i, { readings: one.readings.filter((_, j) => j !== at) })} />
                          {error(`measures.${i}.readings.${at}`) && <p role="alert" className="w-full pb-1 text-body text-destructive">{error(`measures.${i}.readings.${at}`)}</p>}
                        </li>
                      )
                    })}
                  </ul>
                  <div>
                    <Add disabled={devices.length >= LIMITS.devices && devices.length === one.readings.length} onClick={() => setAdding({ measure: one })}>
                      Add devices
                    </Add>
                  </div>
                  {about.kind === "number" && (
                    <NumberField
                      label="Limit"
                      value={one.limit?.value ?? null}
                      unit={about.unit ?? undefined}
                      help={
                        one.limit && one.limit.set_by !== "person" ? (
                          <FromAi what="the limit" onConfirm={() => measure(i, { limit: { value: one.limit!.value, set_by: "person" } })}>
                            An AI set this limit.
                          </FromAi>
                        ) : (
                          "For the time above or below it, and the line in a trend."
                        )
                      }
                      error={error(`measures.${i}.limit.value`) ?? error(`measures.${i}.limit`)}
                      onChange={(value) => measure(i, { limit: value === null ? null : { value, set_by: "person" } })}
                    />
                  )}
                  {about.kind === "counter" && (
                    <div className="grid gap-3 sm:grid-cols-2">
                      <NumberField
                        label={about.unit ? `Price of one ${about.unit}` : "Price of one unit"}
                        minimum={0}
                        value={one.price?.amount ?? null}
                        help={
                          one.price?.set_by ? (
                            <FromAi what="the price" onConfirm={() => measure(i, { price: { amount: one.price!.amount, currency: one.price!.currency } })}>
                              An AI set this price.
                            </FromAi>
                          ) : (
                            "For what it cost. Both periods use it."
                          )
                        }
                        error={error(`measures.${i}.price.amount`) ?? error(`measures.${i}.price`)}
                        onChange={(amount) => measure(i, { price: amount === null ? null : { amount, currency: one.price?.currency ?? "USD" } })}
                      />
                      {one.price && (
                        <TextField
                          label="Currency"
                          maxLength={3}
                          placeholder="USD"
                          value={one.price.currency}
                          error={error(`measures.${i}.price.currency`)}
                          onChange={(event) => measure(i, { price: { amount: one.price!.amount, currency: event.target.value.toUpperCase() } })}
                        />
                      )}
                    </div>
                  )}
                </div>
              )
            })}
          </FormSection>

          <FormSection
            title="Groups"
            description="The lines or areas you compare. A device is in one group."
            level={3}
            actions={
              <>
                {free.some((device) => facts.device(device)?.entity) && groups.length < LIMITS.groups && (
                  <Button variant="outline" size="sm" onClick={byPlace}>
                    Group by place
                  </Button>
                )}
                <Add
                  disabled={groups.length >= LIMITS.groups || free.length === 0}
                  onClick={() => change({ groups: [...groups, { id: freshId("g", groups.map((one) => one.id)), name: `Group ${groups.length + 1}`, device_uuids: [free[0]] }] })}
                >
                  Add a group
                </Add>
              </>
            }
          >
            {groups.length === 0 && <p className="text-body text-muted-foreground">No groups yet. Pages can still compare the devices.</p>}
            {groups.map((one, i) => (
              <div key={one.id} role="group" aria-label={one.name} className="flex items-end gap-2">
                <div className="grid min-w-0 flex-1 gap-3 sm:grid-cols-2">
                  <TextField label="Group" maxLength={LIMITS.name} value={one.name} error={error(`groups.${i}.name`)} onChange={(event) => onChange({ ...definition, groups: groups.map((each, at) => (at === i ? { ...each, name: event.target.value } : each)) })} />
                  <SearchableMultiSelect
                    label="Devices"
                    values={one.device_uuids}
                    showNames
                    options={devices
                      .filter((device) => one.device_uuids.includes(device) || free.includes(device))
                      .map((device) => ({ value: device, label: facts.name(device) }))}
                    emptyText="Every device is in a group."
                    error={error(`groups.${i}.device_uuids`)}
                    onChange={(device_uuids) => device_uuids.length && group(i, { device_uuids })}
                  />
                </div>
                <Remove what={one.name || "group"} onClick={() => change({ groups: groups.filter((_, at) => at !== i) })} />
              </div>
            ))}
            {groups.length > 0 && free.length > 0 && (
              <p className="text-body text-muted-foreground">
                In no group: {free.map(facts.name).join(", ")}. They stand in a last row, Other devices.
              </p>
            )}
          </FormSection>

          <FormSection
            title="Targets"
            description={`What a figure should be for ${lengthOf(length.for, length.for_days)}. Pages say by how much it was met or missed.`}
            level={3}
            actions={
              <Add
                disabled={!measures.some((one) => facts.of(one).kind)}
                onClick={() => {
                  const next = measures.find((one) => facts.of(one).kind && !targets.some((each) => each.measure === one.id && each.group === null)) ?? measures.find((one) => facts.of(one).kind)!
                  const taken = targets.filter((each) => each.measure === next.id && each.group === null).map((each) => each.figure)
                  const figure = figuresFor(next, facts.of(next), next.readings.length > 1, definition.period.unit).find((one) => !one.disabled && !taken.includes(one.value))
                  if (figure) onChange({ ...definition, targets: [...targets, { measure: next.id, figure: figure.value, group: null, value: null, better: "lower", ...length }] })
                }}
              >
                Add a target
              </Add>
            }
          >
            {targets.length === 0 && <p className="text-body text-muted-foreground">No targets yet.</p>}
            {targets.map((one, i) => {
              const of = measures.find((each) => each.id === one.measure)
              const about = facts.of(of)
              const several = covered(definition, of, one.group ? { group: one.group } : null).length > 1
              const otherPeriod = forAnother(one, definition.period.unit, period)
              return (
                <div key={i} role="group" aria-label={`Target ${i + 1}`} className="flex flex-col gap-3 rounded-box border p-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <SelectField
                      label="Measure"
                      value={one.measure}
                      options={measures.map((each) => ({ value: each.id, label: each.name }))}
                      error={error(`targets.${i}.measure`) ?? error(`targets.${i}`)}
                      onChange={(id) => {
                        const next = measures.find((each) => each.id === id)!
                        const choices = figuresFor(next, facts.of(next), next.readings.length > 1, definition.period.unit).filter((each) => !each.disabled)
                        target(i, { measure: id, group: null, figure: choices.some((each) => each.value === one.figure) ? one.figure : (choices[0]?.value ?? one.figure) })
                      }}
                    />
                    <SelectField label="Figure" value={one.figure} options={of ? figuresFor(of, about, several, definition.period.unit) : []} error={error(`targets.${i}.figure`)} onChange={(figure) => target(i, { figure })} />
                    <SelectField
                      label="Of"
                      value={one.group ?? "all"}
                      options={[{ value: "all", label: "All devices" }, ...groups.filter((each) => covered(definition, of, { group: each.id }).length).map((each) => ({ value: each.id, label: each.name }))]}
                      error={error(`targets.${i}.group`)}
                      onChange={(id) => target(i, { group: id === "all" ? null : id })}
                    />
                    <SelectField
                      label="Better is"
                      value={one.better}
                      options={[
                        { value: "lower", label: "Lower" },
                        { value: "higher", label: "Higher" },
                      ]}
                      onChange={(better) => target(i, { better: better as ReportTarget["better"] })}
                    />
                    <NumberField
                      label={`Target for ${lengthOf(one.for, one.for_days)}`}
                      value={one.value === null ? null : one.value / targetScale(one.figure)}
                      unit={targetUnit(one.figure, about.unit, of?.price?.currency)}
                      help={otherPeriod ? `The report is for ${lengthOf(length.for, length.for_days)} now: enter it again for that.` : "Leave it empty to say only which way is better."}
                      error={error(`targets.${i}.value`)}
                      onChange={(value) => target(i, { value: value === null ? null : value * targetScale(one.figure), ...length })}
                    />
                  </div>
                  {one.set_by && (
                    <p className="text-body text-muted-foreground">
                      <FromAi what={`target ${i + 1}`} onConfirm={() => target(i, {})}>
                        An AI set this target.
                      </FromAi>
                    </p>
                  )}
                  <Button variant="ghost" size="sm" className="self-end" onClick={() => onChange({ ...definition, targets: targets.filter((_, at) => at !== i) })}>
                    Remove target
                  </Button>
                </div>
              )
            })}
          </FormSection>
        </div>
        {adding && <AddMeasure org={org} definition={definition} facts={facts} measure={adding.measure} onClose={() => setAdding(null)} onChange={change} />}
        <Confirm
          open={asking !== null}
          title={lost.length === 1 ? "A page goes with it" : `${lost.length} pages go with it`}
          description={`Without these devices there is nothing left for ${lost.map((page) => `page ${definition.pages.indexOf(page) + 1} (${COMPONENTS[page.component].name})`).join(", ")}. The words on it go too.`}
          action={lost.length === 1 ? "Remove with the page" : "Remove with the pages"}
          onClose={() => setAsking(null)}
          onConfirm={() => onChange(asking!)}
        />
      </SheetContent>
    </Sheet>
  )
}

/** What a target is typed in: hours for a time, percent for a share, else the measure's unit. */
export function targetUnit(figure: string, unit: string | null, currency?: string): string | undefined {
  if (figure.startsWith("share:")) return "%"
  if (figure === "cost") return currency
  if (figure.startsWith("time_")) return "hours"
  return figure === "times_above" || figure === "changes" ? undefined : (unit ?? undefined)
}

/** A time is typed in hours and kept in seconds, as the figures are. */
export const targetScale = (figure: string) => (figure.startsWith("time_") ? 3600 : 1)

/** Devices, then the reading they have alike: a new measure, or more devices of one. */
function AddMeasure({ org, definition, facts, measure, onClose, onChange }: { org: string; definition: ReportDefinition; facts: Facts; measure: ReportMeasure | null; onClose: () => void; onChange: (next: Partial<ReportDefinition>) => void }) {
  const already = measure?.readings.map((reading) => reading.device_uuid) ?? []
  const [chosen, setChosen] = useState<string[]>([])
  const [picked, setPicked] = useState("")
  const added = chosen.filter((device) => !already.includes(device))
  const read = useDevices(org, added)
  const known = added.flatMap((device) => read(device)?.data ?? [])
  const about = facts.of(measure ?? undefined)
  const options = readingOptions(known).filter((option) => !measure || !about.kind || (option.kind === about.kind && option.unit === about.unit))
  const option = options.find((one) => one.key === picked) ?? options[0]
  const others = devicesOf(definition)
  const total = new Set([...others, ...(option?.readings.map((reading) => reading.device_uuid) ?? [])]).size
  const error = added.map((device) => read(device)?.error).find(Boolean)
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="flex max-h-[90dvh] flex-col sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{measure ? `Add devices to ${measure.name}` : "Add a measure"}</DialogTitle>
          <DialogDescription>{measure ? "Devices of another make can be in it, if they report the same kind in the same unit." : "Choose the devices, then what they measure."}</DialogDescription>
        </DialogHeader>
        <div className="-mx-1 flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-1 py-1">
          <DevicePicker org={org} value={chosen} onChange={setChosen} />
          {added.length > 0 && (options.length > 0 || known.length === added.length) && (
            <>
              {options.length ? (
                <SelectField
                  label="Reading"
                  value={option.key}
                  options={options.map((one) => ({ value: one.key, label: `${one.label}${one.unit ? `, ${one.unit}` : ""} (${one.readings.length} of ${added.length} devices)` }))}
                  onChange={setPicked}
                  help={option.readings.length < added.length ? "The others do not report it and are not added." : undefined}
                />
              ) : (
                <p role="alert" className="text-body text-destructive">
                  {measure ? `None of these devices reports ${measure.name.toLowerCase()} in the same unit.` : "None of these devices reports a number, a counter or a state."}
                </p>
              )}
            </>
          )}
          {total > LIMITS.devices && (
            <p role="alert" className="text-body text-destructive">
              A report covers at most {LIMITS.devices} devices. This would make {total}.
            </p>
          )}
          <RequestError error={error} />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button
            disabled={!added.length || !option || total > LIMITS.devices}
            onClick={() => {
              onChange({
                measures: measure
                  ? definition.measures.map((one) => (one.id === measure.id ? { ...one, readings: [...one.readings, ...option.readings] } : one))
                  : [...definition.measures, { id: freshId("m", definition.measures.map((one) => one.id)), name: option.label.slice(0, LIMITS.name), readings: option.readings, limit: null, price: null }],
              })
              onClose()
            }}
          >
            {measure ? "Add devices" : "Add measure"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
