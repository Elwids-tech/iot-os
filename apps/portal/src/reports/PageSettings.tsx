import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import type { ReportAction, ReportContent, ReportDefinition, ReportOf, ReportPage, ReportPageTexts, ReportReference } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { FormSection, SelectField, SwitchField, TextField, TextareaField } from "@iot-os/ui/components/form-fields"
import { SearchableMultiSelect } from "@iot-os/ui/components/searchable-select"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { cn } from "@iot-os/ui/lib/utils"
import { ChevronRightIcon, PlusIcon, XIcon } from "lucide-react"
import { alertTitle } from "../alerts/model"
import { RequestError } from "../components/forms"
import { dayStart } from "../dashboards/calendar"
import { api } from "../lib/api"
import { FromAi } from "./Drafted"
import { LastTime } from "./PageWords"
import type { Facts } from "./facts"
import { COMPONENTS, LIMITS, addsUp, covered, devicesOf, figureName, figuresFor, isTime, newAction, ofFrom, ofKey, shortDay, steps, type Period } from "./model"

type Of<C extends ReportPage["component"]> = Extract<ReportPage, { component: C }>
type Errors = (field: string) => string | undefined
type Shared<P> = { org: string; page: P; definition: ReportDefinition; facts: Facts; onPage: (page: ReportPage) => void; error: Errors }

/** Everything that can be set of one page beside its words, which stand under it. */
export function PageSettings({
  org,
  page,
  definition,
  facts,
  texts,
  content,
  period,
  before,
  onPage,
  onTexts,
  error,
}: Shared<ReportPage> & {
  texts: ReportPageTexts | undefined
  content: ReportContent | null
  period: Period
  /** What was written for the period before. */
  before: ReportReference | null
  onTexts: (texts: ReportPageTexts) => void
}) {
  const said = texts ?? { message: null, body: null }
  const shared = { org, definition, facts, onPage, error }
  switch (page.component) {
    case "about":
      return <p className="text-body text-muted-foreground">The platform writes this page: how complete the readings are, and what to know of the figures. It is always the last one.</p>
    case "text":
      return <p className="text-body text-muted-foreground">This page has only words. Write them under the page.</p>
    case "figures":
      return <FiguresSettings {...shared} page={page} />
    case "comparison":
      return <ComparisonSettings {...shared} page={page} />
    case "trend":
      return <TrendSettings {...shared} page={page} period={period} markedDay={said.marked_day} onMarkedDay={(day) => onTexts({ ...said, marked_day: day })} />
    case "times":
      return <TimesSettings {...shared} page={page} />
    case "alerts":
      return <AlertsSettings {...shared} page={page} period={period} content={content} listed={said.listed ?? []} onListed={(listed) => onTexts({ ...said, listed })} />
    case "actions":
      return (
        <div className="flex flex-col gap-6">
          <ActionsSettings texts={said} onTexts={onTexts} error={error} last={<LastTime from={before} text={before?.texts[page.id]?.decision} />} />
        </div>
      )
  }
}

/** One of a few, with its name above as the other fields have it. */
function Choice<V extends string>({ label, value, options, onChange, help }: { label: string; value: V; options: { value: V; label: string; disabled?: boolean }[]; onChange: (value: V) => void; help?: ReactNode }) {
  return (
    <div className="flex flex-col gap-2">
      <span className="text-body font-medium">{label}</span>
      <SegmentedControl aria-label={label} value={value} onValueChange={(next) => onChange(next as V)} className="self-start">
        {options.map((option) => (
          <SegmentedControlItem key={option.value} value={option.value} disabled={option.disabled}>
            {option.label}
          </SegmentedControlItem>
        ))}
      </SegmentedControl>
      {help && <p className="text-body text-muted-foreground">{help}</p>}
    </div>
  )
}

const measuresOf = (definition: ReportDefinition) => definition.measures.map((measure) => ({ value: measure.id, label: measure.name }))

/** All devices, a group or one: those with a reading in the measure. */
function ofOptions(definition: ReportDefinition, measureId: string, facts: Facts, all = "All devices") {
  const measure = definition.measures.find((one) => one.id === measureId)
  return [
    { value: "all", label: all },
    ...definition.groups.filter((group) => covered(definition, measure, { group: group.id }).length).map((group) => ({ value: `group:${group.id}`, label: group.name })),
    ...(measure?.readings ?? []).map((reading) => ({ value: `device:${reading.device_uuid}`, label: facts.name(reading.device_uuid) })),
  ]
}

/**
 * One of several alike, folded to a line that says what it is: one is open at a time, so that the
 * others stay in sight. One that was refused is open until it is put right.
 */
function Item({ title, summary, mark, open, onOpen, onRemove, children }: { title: string; summary: string; /** What it waits for. */ mark?: ReactNode; open: boolean; onOpen: (open: boolean) => void; onRemove?: () => void; children: ReactNode }) {
  return (
    <div role="group" aria-label={title} className="flex flex-col rounded-box border">
      <div className="flex items-center gap-1 pr-1.5">
        <button type="button" aria-expanded={open} className="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-box px-2.5 py-1.5 text-left text-body outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50" onClick={() => onOpen(!open)}>
          <ChevronRightIcon aria-hidden className={cn("size-4 shrink-0 text-muted-foreground transition-transform duration-100", open && "rotate-90")} />
          <span className="min-w-0">
            <span className="block text-meta text-muted-foreground">{title}</span>
            <span className="line-clamp-2 font-medium wrap-anywhere">{summary}</span>
            {mark}
          </span>
        </button>
        {onRemove && (
          <Button size="icon-sm" variant="ghost" aria-label={`Remove ${title.toLowerCase()}`} onClick={onRemove}>
            <XIcon />
          </Button>
        )}
      </div>
      {open && <div className="flex flex-col gap-3 border-t p-3">{children}</div>}
    </div>
  )
}

/** Which of several is open: the only one there is, else the one that was pressed or added. */
function useOpen(count: number) {
  const [open, setOpen] = useState<number | null>(count === 1 ? 0 : null)
  return { is: (i: number) => open === i, set: (i: number) => (on: boolean) => setOpen(on ? i : null), only: setOpen }
}

const AddButton = ({ children, onClick }: { children: ReactNode; onClick: () => void }) => (
  <Button variant="outline" size="sm" className="self-start" onClick={onClick}>
    <PlusIcon data-icon="inline-start" />
    {children}
  </Button>
)

/** Words of the author's for a figure, else the platform's. */
const labelOf = (words: string) => (words.trim() ? words : null)

/** The figure a measure can give that is nearest to the one it had. */
function fitting(definition: ReportDefinition, facts: Facts, measureId: string, figure: string, several: boolean, only: (figure: string) => boolean = () => true) {
  const measure = definition.measures.find((one) => one.id === measureId)!
  const choices = figuresFor(measure, facts.of(measure), several, definition.period.unit).filter((one) => !one.disabled && only(one.value))
  return choices.some((one) => one.value === figure) ? figure : (choices[0]?.value ?? figure)
}

function FiguresSettings({ page, definition, facts, onPage, error }: Shared<Of<"figures">>) {
  const opened = useOpen(page.items.length)
  const change = (i: number, next: Partial<Of<"figures">["items"][number]>) => onPage({ ...page, items: page.items.map((item, at) => (at === i ? { ...item, ...next } : item)) })
  return (
    <FormSection title={COMPONENTS.figures.name} level={3}>
      {page.items.map((item, i) => {
        const measure = definition.measures.find((one) => one.id === item.measure)
        const several = covered(definition, measure, item.of).length > 1
        return (
          <Item
            key={i}
            title={`Figure ${i + 1}`}
            summary={item.label ?? [measure?.name, figureName(item.figure, facts.of(measure).states), ofOptions(definition, item.measure, facts).find((one) => one.value === ofKey(item.of))?.label].filter(Boolean).join(", ")}
            open={opened.is(i) || ["measure", "figure", "of", "label"].some((field) => error(`items.${i}.${field}`))}
            onOpen={opened.set(i)}
            onRemove={
              page.items.length > 1
                ? () => {
                    onPage({ ...page, items: page.items.filter((_, at) => at !== i) })
                    opened.only(null)
                  }
                : undefined
            }
          >
            <SelectField
              label="Measure"
              value={item.measure}
              options={measuresOf(definition)}
              error={error(`items.${i}.measure`)}
              onChange={(id) => change(i, { measure: id, of: null, label: null, figure: fitting(definition, facts, id, item.figure, (definition.measures.find((one) => one.id === id)?.readings.length ?? 0) > 1) })}
            />
            <SelectField label="Figure" value={item.figure} options={measure ? figuresFor(measure, facts.of(measure), several, definition.period.unit) : []} error={error(`items.${i}.figure`)} onChange={(figure) => change(i, { figure })} />
            <SelectField
              label="Of"
              value={ofKey(item.of)}
              options={ofOptions(definition, item.measure, facts)}
              error={error(`items.${i}.of`)}
              onChange={(key) => change(i, { of: ofFrom(key), figure: fitting(definition, facts, item.measure, item.figure, covered(definition, measure, ofFrom(key)).length > 1) })}
            />
            <TextField label="Name on the page" optional maxLength={LIMITS.name} value={item.label ?? ""} error={error(`items.${i}.label`)} onChange={(event) => change(i, { label: labelOf(event.target.value) })} />
          </Item>
        )
      })}
      {page.items.length < LIMITS.figures && definition.measures.length > 0 && (
        <AddButton
          onClick={() => {
            const next = definition.measures.find((measure) => !page.items.some((item) => item.measure === measure.id)) ?? definition.measures[0]
            onPage({ ...page, items: [...page.items, { measure: next.id, figure: fitting(definition, facts, next.id, "", next.readings.length > 1), of: null, label: null }] })
            opened.only(page.items.length)
          }}
        >
          Add a figure
        </AddButton>
      )}
    </FormSection>
  )
}

/** How many rows a comparison or a page of times has; devices of no group stand in one of their own. */
function rowsOf(definition: ReportDefinition, measureId: string, rows: "groups" | "devices") {
  const measure = definition.measures.find((one) => one.id === measureId)
  if (rows === "devices") return measure?.readings.length ?? 0
  const grouped = definition.groups.map((group) => covered(definition, measure, { group: group.id }).length).filter(Boolean)
  return grouped.length + (grouped.reduce((sum, count) => sum + count, 0) < (measure?.readings.length ?? 0) ? 1 : 0)
}

const rowChoices = (definition: ReportDefinition) => [
  { value: "groups" as const, label: "Groups", disabled: definition.groups.length === 0 },
  { value: "devices" as const, label: "Devices" },
]

function ComparisonSettings({ page, definition, facts, onPage, error }: Shared<Of<"comparison">>) {
  const shares = page.draw !== "bars"
  const opened = useOpen(page.columns.length)
  const change = (i: number, next: Partial<Of<"comparison">["columns"][number]>) => onPage({ ...page, columns: page.columns.map((column, at) => (at === i ? { ...column, ...next } : column)) })
  const [first] = page.columns
  const parts = rowsOf(definition, first.measure, page.rows)
  const whyNot = !addsUp(first.figure)
    ? `${figureName(first.figure, facts.of(definition.measures.find((one) => one.id === first.measure)).states)} does not add up to a whole. Choose a total, a cost, a time or a count.`
    : parts < 2 || parts > 12
      ? `A doughnut has 2 to 12 parts, and this one would have ${parts}.`
      : null
  return (
    <FormSection title={COMPONENTS.comparison.name} level={3}>
      <Choice
        label="Draw as"
        value={page.draw}
        options={[
          { value: "bars", label: "Bars" },
          { value: "doughnut", label: "Doughnut", disabled: whyNot !== null && !shares },
          { value: "pie", label: "Pie", disabled: whyNot !== null && !shares },
        ]}
        help={error("draw") ?? (shares ? "Each part shows its percentage. The rows beside it show the amounts." : (whyNot ?? undefined))}
        onChange={(draw) => onPage(draw === "bars" ? { ...page, draw } : { ...page, draw, columns: [first], order_by: page.order_by === "target" ? "target" : 0, combined: true })}
      />
      <Choice label="Rows" value={page.rows} options={rowChoices(definition)} help={definition.groups.length === 0 ? "Put devices into groups to compare those." : error("rows")} onChange={(rows) => onPage({ ...page, rows })} />
      {page.columns.map((column, i) => {
        const measure = definition.measures.find((one) => one.id === column.measure)
        const only = shares ? addsUp : undefined
        return (
          <Item
            key={i}
            title={shares ? "Parts of" : `Column ${i + 1}`}
            summary={column.label ?? [measure?.name, figureName(column.figure, facts.of(measure).states)].filter(Boolean).join(", ")}
            open={opened.is(i) || ["measure", "figure", "label"].some((field) => error(`columns.${i}.${field}`))}
            onOpen={opened.set(i)}
            onRemove={
              page.columns.length > 1
                ? () => {
                    onPage({ ...page, columns: page.columns.filter((_, at) => at !== i), order_by: typeof page.order_by === "number" ? 0 : page.order_by })
                    opened.only(null)
                  }
                : undefined
            }
          >
            <SelectField
              label="Measure"
              value={column.measure}
              options={measuresOf(definition)}
              error={error(`columns.${i}.measure`)}
              onChange={(id) => change(i, { measure: id, label: null, figure: fitting(definition, facts, id, column.figure, page.rows === "groups", only) })}
            />
            <SelectField
              label="Figure"
              value={column.figure}
              options={measure ? figuresFor(measure, facts.of(measure), page.rows === "groups", definition.period.unit).filter((one) => !only || only(one.value)) : []}
              error={error(`columns.${i}.figure`)}
              onChange={(figure) => change(i, { figure })}
            />
            <TextField label="Name on the page" optional maxLength={LIMITS.name} value={column.label ?? ""} error={error(`columns.${i}.label`)} onChange={(event) => change(i, { label: labelOf(event.target.value) })} />
          </Item>
        )
      })}
      {!shares && page.columns.length < LIMITS.columns && (
        <AddButton
          onClick={() => {
            const next = definition.measures.find((measure) => !page.columns.some((column) => column.measure === measure.id)) ?? definition.measures[0]
            onPage({ ...page, columns: [...page.columns, { measure: next.id, figure: fitting(definition, facts, next.id, "", page.rows === "groups"), label: null }] })
            opened.only(page.columns.length)
          }}
        >
          Add a column
        </AddButton>
      )}
      <SelectField
        label="Order"
        value={page.order_by === null ? "given" : String(page.order_by)}
        options={[
          ...page.columns.map((column, i) => ({ value: String(i), label: `Highest ${column.label ?? definition.measures.find((one) => one.id === column.measure)?.name ?? "figure"} first` })),
          { value: "target", label: "Furthest from its target first" },
          { value: "given", label: page.rows === "groups" ? "As the groups stand" : "As the devices stand" },
        ]}
        error={error("order_by")}
        onChange={(value) => onPage({ ...page, order_by: value === "given" ? null : value === "target" ? "target" : Number(value) })}
      />
      {!shares && <SwitchField label="Last row for all of them" checked={page.combined} onCheckedChange={(combined) => onPage({ ...page, combined })} align="end" />}
      {page.rows === "groups" && (
        <SwitchField label="Print each group's devices" description="On a page of their own in the PDF. On screen a group opens to them." checked={page.print_devices} onCheckedChange={(print_devices) => onPage({ ...page, print_devices })} align="end" />
      )}
    </FormSection>
  )
}

function TrendSettings({ page, definition, facts, onPage, error, period, markedDay, onMarkedDay }: Shared<Of<"trend">> & { period: Period; markedDay?: string; onMarkedDay: (day?: string) => void }) {
  const measure = definition.measures.find((one) => one.id === page.measure)
  const isNumber = facts.of(measure).kind === "number"
  // A number has a line for each device; a group of one device is one too.
  const options = ofOptions(definition, page.measure, facts).filter((one) => !isNumber || covered(definition, measure, ofFrom(one.value)).length === 1)
  const trendable = definition.measures.filter((one) => one.id === page.measure || ["number", "counter"].includes(facts.of(one).kind ?? ""))
  const whole = (series: (ReportOf | null)[]) => (series.length > 1 ? { series, compared: false } : { series })
  return (
    <FormSection title={COMPONENTS.trend.name} level={3}>
      <SelectField
        label="Measure"
        value={page.measure}
        options={trendable.map((one) => ({ value: one.id, label: one.name }))}
        error={error("measure")}
        onChange={(id) => {
          const next = definition.measures.find((one) => one.id === id)!
          onPage({ ...page, measure: id, series: [facts.of(next).kind === "number" && next.readings.length > 1 ? { device: next.readings[0].device_uuid } : null] })
        }}
      />
      <SearchableMultiSelect
        label={isNumber ? "Lines" : "Bars"}
        values={page.series.map(ofKey)}
        options={options}
        showNames
        maximum={LIMITS.series}
        help={`Up to ${LIMITS.series}, in one unit.`}
        error={page.series.map((_, i) => error(`series.${i}`)).find(Boolean) ?? error("series")}
        onChange={(keys) => keys.length && onPage({ ...page, ...whole(keys.map(ofFrom)) })}
      />
      <Choice
        label="A point for each"
        value={page.bucket}
        options={[
          { value: "1h", label: "Hour", disabled: !steps(definition.period.unit)["1h"] },
          { value: "1d", label: "Day", disabled: !steps(definition.period.unit)["1d"] },
          { value: "1w", label: "Week", disabled: !steps(definition.period.unit)["1w"] },
        ]}
        help={error("bucket")}
        onChange={(bucket) => onPage({ ...page, bucket })}
      />
      {definition.period.comparison !== "none" && (
        <SwitchField
          label={definition.period.comparison === "previous" ? "Show the period before" : "Show the same period a year earlier"}
          description={page.series.length > 1 ? "Only beside one line or one set of bars." : undefined}
          disabled={page.series.length > 1}
          checked={page.compared}
          onCheckedChange={(compared) => onPage({ ...page, compared })}
          error={error("compared")}
          align="end"
        />
      )}
      <TextField
        type="date"
        label="Mark from a day"
        optional
        help="Something changed on this day, for example a repair."
        min={period.starts_on}
        max={period.ends_on}
        value={markedDay ?? ""}
        error={error("marked_day")}
        onChange={(event) => onMarkedDay(event.target.value && event.target.value >= period.starts_on && event.target.value <= period.ends_on ? event.target.value : undefined)}
      />
    </FormSection>
  )
}

function TimesSettings({ page, definition, facts, onPage, error }: Shared<Of<"times">>) {
  const measure = definition.measures.find((one) => one.id === page.measure)
  const devices = covered(definition, measure, page.of).length
  const mayDraw = page.rows === "devices" && devices <= LIMITS.timedRows
  // What changes the rows takes the drawing of when it was with it, if there are too many.
  const change = (next: Partial<Of<"times">>) => {
    const after = { ...page, ...next }
    const count = covered(definition, definition.measures.find((one) => one.id === after.measure), after.of).length
    onPage({ ...after, when: after.when && after.rows === "devices" && count <= LIMITS.timedRows })
  }
  const timed = definition.measures.filter((one) => one.id === page.measure || (facts.of(one).kind === "state" && facts.of(one).states.length > 0) || one.limit)
  return (
    <FormSection title={COMPONENTS.times.name} level={3}>
      <SelectField label="Measure" value={page.measure} options={timed.map((one) => ({ value: one.id, label: one.name }))} error={error("measure")} onChange={(id) => change({ measure: id, of: null, figure: fitting(definition, facts, id, page.figure, true, isTime) })} />
      <SelectField label="Time" value={page.figure} options={measure ? figuresFor(measure, facts.of(measure), true, definition.period.unit).filter((one) => isTime(one.value)) : []} error={error("figure")} onChange={(figure) => change({ figure })} />
      <Choice label="Rows" value={page.rows} options={rowChoices(definition)} help={error("rows")} onChange={(rows) => change({ rows })} />
      {page.rows === "devices" && <SelectField label="Of" value={ofKey(page.of)} options={ofOptions(definition, page.measure, facts)} error={error("of")} onChange={(key) => change({ of: ofFrom(key) })} />}
      <SwitchField
        label="Draw when it was"
        description={mayDraw ? undefined : `For up to ${LIMITS.timedRows} devices. Choose devices as rows, and a group or one of them.`}
        disabled={!mayDraw && !page.when}
        checked={page.when}
        error={error("when")}
        onCheckedChange={(when) => onPage({ ...page, when })}
        align="end"
      />
    </FormSection>
  )
}

function AlertsSettings({ org, page, definition, facts, onPage, error, period, content, listed, onListed }: Shared<Of<"alerts">> & { period: Period; content: ReportContent | null; listed: string[]; onListed: (listed: string[]) => void }) {
  const [device, setDevice] = useState("")
  const zone = content?.timezone ?? "UTC"
  const raised = { raised_from: new Date(dayStart(period.starts_on, zone)).toISOString(), raised_to: new Date(dayStart(period.ends_on, zone, 1)).toISOString() }
  const found = useQuery({
    queryKey: ["alerts", org, "for-report", device, raised],
    queryFn: () => api.alerts(org, new URLSearchParams({ device, ...raised, per_page: "100" }).toString()),
    enabled: Boolean(device),
  })
  const began = new Intl.DateTimeFormat("en-GB", { timeZone: zone, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
  const shown = content?.pages.find((one) => one.id === page.id)
  const names = new Map((shown?.component === "alerts" ? shown.alerts.listed : []).map((alert) => [alert.uuid, `${alert.name}, ${began.format(new Date(alert.started_at))}`]))
  const here = (found.data?.data ?? []).filter((alert) => alert.activated_at)
  const more = (found.data?.meta.total ?? 0) - here.length
  here.forEach((alert) => names.set(alert.uuid, `${alertTitle(alert)}, ${began.format(new Date(alert.activated_at!))}`))
  const options = [...new Set([...listed, ...here.map((alert) => alert.uuid)])].map((uuid) => ({ value: uuid, label: names.get(uuid) ?? "An alert" }))
  const devices = devicesOf(definition).filter((uuid) => page.of === null || definition.groups.find((group) => ofKey(page.of) === `group:${group.id}`)?.device_uuids.includes(uuid))
  return (
    <FormSection title={COMPONENTS.alerts.name} level={3}>
      <SelectField
        label="Of"
        value={ofKey(page.of)}
        options={[{ value: "all", label: "All devices of the report" }, ...definition.groups.map((group) => ({ value: `group:${group.id}`, label: group.name }))]}
        error={error("of")}
        onChange={(key) => onPage({ ...page, of: ofFrom(key) })}
      />
      <Choice
        label="Show"
        value={page.show}
        options={[
          { value: "groups", label: "Each group's count", disabled: definition.groups.length === 0 },
          { value: "list", label: "Only the list" },
        ]}
        help={error("show")}
        onChange={(show) => onPage({ ...page, show })}
      />
      <SelectField
        label="List at most"
        value={String(page.most)}
        options={[...new Set([3, 5, 10, 15, 20, page.most])].sort((a, b) => a - b).map((count) => ({ value: String(count), label: `${count} alerts` }))}
        help={listed.length ? "You chose the alerts below." : "The most severe first, then the longest."}
        disabled={listed.length > 0}
        error={error("most")}
        onChange={(value) => onPage({ ...page, most: Number(value) })}
      />
      <SelectField
        label="Choose them yourself: device"
        optional
        value={device}
        options={devices.map((uuid) => ({ value: uuid, label: facts.name(uuid) }))}
        placeholder="Choose a device to see its alerts"
        onChange={setDevice}
      />
      {(device || listed.length > 0) && (
        <SearchableMultiSelect
          label="Alerts on the page"
          values={listed}
          options={options}
          maximum={LIMITS.listed}
          placeholder={found.isFetching ? "Reading the alerts…" : "The platform chooses"}
          emptyText="This device had no alerts in the period."
          help={more > 0 ? `The latest ${here.length} of this device in the period. It had ${more} more.` : listed.length ? "Take all of them away to let the platform choose." : undefined}
          onChange={onListed}
        />
      )}
      <RequestError error={found.error} />
    </FormSection>
  )
}

function ActionsSettings({ texts, onTexts, error, last }: { texts: ReportPageTexts; onTexts: (texts: ReportPageTexts) => void; error: Errors; /** The decision asked for last time. */ last: ReactNode }) {
  const actions = texts.actions ?? []
  const opened = useOpen(actions.length)
  /** What a person changes or confirms is theirs. */
  const change = (i: number, next: Partial<ReportAction>) => onTexts({ ...texts, actions: actions.map((action, at) => (at === i ? { ...action, ...next, set_by: undefined } : action)) })
  return (
    <>
      <FormSection title="Actions" level={3}>
        {actions.map((action, i) => (
          <Item
            key={action.id}
            title={`Action ${i + 1}`}
            summary={[action.what.trim() || "Nothing written yet", action.who, action.by_date && `by ${shortDay(action.by_date)}`, action.state === "done" && "done"].filter(Boolean).join(", ")}
            mark={action.set_by && !opened.is(i) && <span className="block text-meta text-warning">To confirm</span>}
            open={opened.is(i) || ["what", "who", "by_date", "note"].some((field) => error(`actions.${i}.${field}`))}
            onOpen={opened.set(i)}
            onRemove={() => {
              onTexts({ ...texts, actions: actions.filter((_, at) => at !== i) })
              opened.only(null)
            }}
          >
            <TextareaField label="What" rows={2} maxLength={LIMITS.what} value={action.what} help={action.what.trim() ? undefined : "Kept once it says what is to be done."} error={error(`actions.${i}.what`)} onChange={(event) => change(i, { what: event.target.value.replace(/\n/g, " ") })} />
            <TextField label="Who" optional maxLength={LIMITS.who} value={action.who ?? ""} error={error(`actions.${i}.who`)} onChange={(event) => change(i, { who: event.target.value || null })} />
            <TextField label="By" type="date" optional value={action.by_date ?? ""} error={error(`actions.${i}.by_date`)} onChange={(event) => change(i, { by_date: event.target.value || null })} />
            <TextField label="Note" optional maxLength={LIMITS.note} value={action.note ?? ""} error={error(`actions.${i}.note`)} onChange={(event) => change(i, { note: event.target.value || null })} />
            <SwitchField label="Done" checked={action.state === "done"} onCheckedChange={(done) => change(i, { state: done ? "done" : "open" })} align="end" />
            {action.set_by && (
              <p className="text-body text-muted-foreground">
                <FromAi what={`action ${i + 1}`} onConfirm={() => change(i, {})}>
                  An AI wrote this action.
                </FromAi>
              </p>
            )}
          </Item>
        ))}
        {actions.length < LIMITS.actions && (
          <AddButton
            onClick={() => {
              onTexts({ ...texts, actions: [...actions, newAction(actions)] })
              opened.only(actions.length)
            }}
          >
            Add an action
          </AddButton>
        )}
      </FormSection>
      <TextareaField
        label="Decision needed"
        optional
        rows={3}
        maxLength={LIMITS.decision}
        value={texts.decision ?? ""}
        placeholder="What you ask the reader to decide"
        error={error("decision")}
        help={
          texts.decision && texts.decision_by ? (
            <FromAi what="the decision" onConfirm={() => onTexts({ ...texts, decision_by: undefined })}>
              An AI wrote this decision.
            </FromAi>
          ) : undefined
        }
        onChange={(event) => onTexts({ ...texts, decision: event.target.value || undefined, decision_by: undefined })}
      />
      {last}
    </>
  )
}
