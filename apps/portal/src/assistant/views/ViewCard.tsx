import { useId, useMemo, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { EllipsisIcon } from "lucide-react"
import { toast } from "sonner"
import type { AssistantComparisonDefinition, DashboardView, DashboardWidget, MeasurementComparison } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ComparisonTable, type ComparisonColumn } from "@iot-os/ui/components/comparison-table"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Input } from "@iot-os/ui/components/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { WidgetBody, WidgetCard, WidgetHeader, WidgetSubtitle, WidgetTitle } from "@iot-os/ui/components/widget-card"
import { cn } from "@iot-os/ui/lib/utils"
import { RequestError } from "../../components/forms"
import { fileName, NEUTRAL, PRESETS, resolveRange, saveFile, seriesColor, toCsv } from "../../dashboards/model"
import { panelCsvRows } from "../../dashboards/panelData"
import { PanelBody } from "../../dashboards/registry"
import { telemetryRequest } from "../../dashboards/requests"
import { TimeControls } from "../../dashboards/TimeControls"
import { devicePath } from "../../devices/shared"
import { api } from "../../lib/api"
import { useAssistant } from "../session"
import { BUCKETS, columnsOf, comparisonCsvRows, ofPeriods, queryOf, rangeLabel, rangeOf, rowsOf, withUnit, type Bucket, type Card } from "./model"

/**
 * A chart, a comparison's table, or both, below the answer that asked for them. The person
 * can change what it covers; that is not kept, and the card says what the answer was about.
 */
export default function ViewCard({ card }: { card: Card }) {
  const widget = card.panel?.definition ?? null
  const compared = card.comparison?.definition ?? null
  const title = useId()
  if (!widget && !compared)
    return (
      <WidgetCard aria-labelledby={title}>
        <WidgetHeader>
          <WidgetTitle id={title} className="whitespace-normal">{card.title}</WidgetTitle>
        </WidgetHeader>
        <WidgetBody>
          <p className="text-meta text-muted-foreground">
            It can’t be shown: a device it uses is gone, or you can’t open it now.
          </p>
        </WidgetBody>
      </WidgetCard>
    )
  return <Shown card={card} widget={widget} compared={compared} title={title} />
}

/** What the person may change. */
type Choices = { view: DashboardView; limit: number | null; bucket: Bucket | null }

function Shown({
  card,
  widget,
  compared,
  title,
}: {
  card: Card
  widget: DashboardWidget | null
  compared: AssistantComparisonDefinition | null
  title: string
}) {
  const { org, visit } = useAssistant()
  const cache = useQueryClient()
  const previous = "previous" in card.period && Boolean(card.period.previous)
  const counter = widget?.type === "consumption" || Boolean(compared?.bucket)
  const [answered] = useState<Choices>(() => ({
    view: { range: rangeOf(card.period), timezone: "browser", refresh: 0 },
    limit: compared?.limit ?? null,
    bucket: compared?.bucket ?? (widget?.config.bucket && widget.config.bucket in BUCKETS ? (widget.config.bucket as Bucket) : null),
  }))
  const [chosen, setChosen] = useState(answered)
  const [compare, setCompare] = useState(previous)
  // A period that ends now is taken again when the person refreshes.
  const [read, setRead] = useState(0)
  const { view, limit, bucket } = chosen
  const window = useMemo(() => resolveRange(view.range), [view.range, read])
  // Periods of one reading are each their own; the card's covers all of them.
  const fixed = Boolean(compared && ofPeriods(compared) && !widget)
  const live = widget?.type === "status" || widget?.type === "table"

  const comparison = useQuery({
    queryKey: ["assistant-comparison", org, compared?.series, limit, bucket, window],
    queryFn: ({ signal }) =>
      telemetryRequest(signal, () => api.compareMeasurements(org, queryOf(compared!, window, { limit, bucket }), signal)),
    enabled: Boolean(compared),
    placeholderData: (before) => before,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: 1,
  })
  const columns = compared ? columnsOf(compared, widget?.config.sources.map((source) => seriesColor(source.color))) : []
  const drawn = useMemo(
    () =>
      widget && {
        ...widget,
        title: card.title,
        config: {
          ...widget.config,
          ...(counter && bucket && bucket !== "1y" && { bucket }),
          // The limit the table splits at, as a line. The neutral colour shades nothing.
          ...(limit !== null &&
            widget.type === "timeseries" && {
              sources: widget.config.sources.map((source) => ({
                ...source,
                thresholds: [{ value: limit, label: "limit", color: NEUTRAL.color }],
              })),
            }),
        },
      },
    [widget, card.title, counter, bucket, limit],
  )

  const rangeChanged = JSON.stringify(view.range) !== JSON.stringify(answered.view.range)
  const about = [
    rangeChanged && rangeLabel(answered.view.range),
    bucket !== answered.bucket && answered.bucket && `each ${BUCKETS[answered.bucket]}`,
    limit !== answered.limit &&
      (answered.limit === null ? "no limit" : `a limit of ${withUnit(answered.limit, comparison.data?.unit ?? null)}`),
  ].filter(Boolean)
  const preset = view.range.mode === "relative" ? view.range.preset : null
  const asked = (card.panel ?? card.comparison)!.created_at
  // Data moves on under a period that ends now, while the answer stays as it was.
  const moved = preset && !about.length && Date.now() - Date.parse(asked) > Math.max(PRESETS[preset] / 10, 600000)

  const readings = compared?.series ?? widget?.config.sources ?? []
  const nameOf = (reading: (typeof readings)[number]) => `${reading.device_name ?? "Device"} · ${reading.label}`
  const opened = [...new Map(readings.map((one) => [`${one.device_uuid} ${one.parameter_uuid}`, one])).values()]
  const open = (reading: (typeof readings)[number]) =>
    visit(
      `${devicePath(org, reading.device_uuid)}/history?${new URLSearchParams({ parameter: reading.parameter_uuid, ...window })}`,
    )
  function download(rows: unknown[][], suffix = "") {
    if (!rows.length) return void toast("Nothing loaded to download yet")
    saveFile(`${fileName(card.title)}${suffix}.csv`, "\ufeff" + toCsv(rows), "text/csv;charset=utf-8")
  }
  function refresh() {
    for (const { device_uuid } of readings)
      for (const key of ["dashboard-latest", "dashboard-history", "dashboard-state-history", "dashboard-consumption"])
        void cache.invalidateQueries({ queryKey: [key, org, device_uuid] })
    if (view.range.mode === "absolute") void comparison.refetch()
    else setRead((count) => count + 1)
  }

  return (
    <WidgetCard aria-labelledby={title} className="w-full">
      <WidgetHeader>
        <div className="min-w-0 flex-1 py-1">
          <WidgetTitle id={title} className="whitespace-normal">{card.title}</WidgetTitle>
          {fixed && <WidgetSubtitle>{columns.length} periods</WidgetSubtitle>}
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${card.title}`}>
              <EllipsisIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-64">
            {drawn && (
              <DropdownMenuItem onSelect={() => download(panelCsvRows(cache, org, drawn, view))}>
                Download readings (CSV)
              </DropdownMenuItem>
            )}
            {compared && (
              <DropdownMenuItem
                disabled={!comparison.data}
                onSelect={() => comparison.data && download(comparisonCsvRows(comparison.data, columns), "-table")}
              >
                Download table (CSV)
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
            {opened.length === 1 ? (
              <DropdownMenuItem onSelect={() => open(opened[0])}>Open in measurement history</DropdownMenuItem>
            ) : (
              <>
                <DropdownMenuLabel>Open in measurement history</DropdownMenuLabel>
                {opened.map((reading) => (
                  <DropdownMenuItem key={`${reading.device_uuid} ${reading.parameter_uuid}`} onSelect={() => open(reading)}>
                    <span className="truncate">{nameOf(reading)}</span>
                  </DropdownMenuItem>
                ))}
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </WidgetHeader>
      {!fixed && !live && (
        <div className="flex flex-wrap items-center gap-2 px-3 pt-1.5">
          <TimeControls
            compact="full"
            label={`Time range of ${card.title}`}
            rangeText={rangeLabel(view.range, view.timezone)}
            view={view}
            defaults={answered.view}
            compare={compare}
            onChange={(next) => setChosen({ ...chosen, view: next })}
            onCompare={widget?.type === "timeseries" ? setCompare : undefined}
            onRefresh={refresh}
          />
          {counter && (
            <Select
              value={bucket ?? "auto"}
              onValueChange={(value) => setChosen({ ...chosen, bucket: value === "auto" ? null : (value as Bucket) })}
            >
              <SelectTrigger size="sm" aria-label={`Detail of ${card.title}`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {!compared && <SelectItem value="auto">Automatic</SelectItem>}
                  {(Object.keys(BUCKETS) as Bucket[])
                    .filter((key) => key !== "1y" || !widget)
                    .map((key) => (
                      <SelectItem key={key} value={key}>
                        Each {BUCKETS[key]}
                      </SelectItem>
                    ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          )}
        </div>
      )}
      {(about.length > 0 || moved) && (
        <p role="status" className="flex flex-wrap items-center gap-x-2 px-3 pt-1.5 text-meta text-muted-foreground">
          {about.length > 0 ? (
            <>
              The answer above is about {about.join(", ")}.
              <Button variant="link" size="sm" className="h-auto p-0" onClick={() => setChosen(answered)}>
                Show that again
              </Button>
            </>
          ) : (
            <span>
              This shows the latest readings. The answer above was written <RelativeTime at={asked} /> ago.
            </span>
          )}
        </p>
      )}
      {drawn && (
        <WidgetBody className={cn(drawn.type === "timeseries" || drawn.type === "consumption" ? (compared ? "h-72 flex-none" : "h-88 flex-none") : "flex-none")}>
          <PanelBody
            org={org}
            widget={drawn}
            view={view}
            window={window}
            compare={compare && drawn.type === "timeseries"}
            legend={!comparison.data}
            onZoom={(from, to) => setChosen({ ...chosen, view: { ...view, range: { mode: "absolute", from, to } } })}
          />
        </WidgetBody>
      )}
      {compared && (
        <div className={cn("flex flex-col", drawn && "border-t")}>
          <Table
            title={card.title}
            columns={columns}
            comparison={comparison.data}
            pending={comparison.isPending}
            error={comparison.error}
            retry={() => void comparison.refetch()}
          />
          {comparison.data?.kind === "number" && (
            <Limit
              key={limit ?? "none"}
              title={card.title}
              limit={limit}
              unit={comparison.data.unit}
              assumed={compared.limit_assumed && limit === answered.limit}
              onChange={(next) => setChosen({ ...chosen, limit: next })}
            />
          )}
          {comparison.data && comparison.data.notes.length > 0 && (
            <ul className="flex flex-col gap-1 border-t px-3 py-2 text-meta text-muted-foreground">
              {comparison.data.notes.map((note, index) => (
                <li key={index}>{note.message}</li>
              ))}
            </ul>
          )}
        </div>
      )}
    </WidgetCard>
  )
}

function Table({
  title,
  columns,
  comparison,
  pending,
  error,
  retry,
}: {
  title: string
  columns: ComparisonColumn[]
  comparison?: MeasurementComparison
  pending: boolean
  error: unknown
  retry: () => void
}) {
  if (error)
    return (
      <div className="p-3">
        <RequestError error={error}>
          <Button size="sm" variant="outline" onClick={retry}>
            Try again
          </Button>
        </RequestError>
      </div>
    )
  if (pending || !comparison) return <Skeleton className="m-3 h-40" />
  return <ComparisonTable caption={`${title}: figures side by side`} columns={columns} rows={rowsOf(comparison)} />
}

/** The value the table splits its readings at. One the assistant chose is said to be its own (FR-024). */
function Limit({
  title,
  limit,
  unit,
  assumed,
  onChange,
}: {
  title: string
  limit: number | null
  unit: string | null
  assumed: boolean
  onChange: (limit: number | null) => void
}) {
  const id = useId()
  const [text, setText] = useState(limit === null ? "" : String(limit))
  const next = text.trim() === "" ? null : Number(text)
  const changed = next !== limit && (next === null || Number.isFinite(next))
  return (
    <form
      aria-label={`Limit of ${title}`}
      className="flex flex-wrap items-center gap-2 border-t px-3 py-2 text-meta"
      onSubmit={(event) => {
        event.preventDefault()
        if (changed) onChange(next)
      }}
    >
      <label htmlFor={id}>Limit{unit ? ` (${unit})` : ""}</label>
      <Input
        id={id}
        type="number"
        step="any"
        inputMode="decimal"
        placeholder="None"
        className="h-7 w-24"
        aria-describedby={assumed ? `${id}-assumed` : undefined}
        value={text}
        onChange={(event) => setText(event.target.value)}
      />
      {changed && (
        <Button type="submit" size="sm" variant="outline">
          Apply
        </Button>
      )}
      {assumed && (
        <span id={`${id}-assumed`} className="basis-full text-muted-foreground">
          The assistant chose this limit. Change it if yours is different.
        </span>
      )}
    </form>
  )
}
