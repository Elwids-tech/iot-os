import { useMemo } from "react"
import type { CounterBucket } from "@iot-os/api-client"
import {
  axisStyle,
  EChart,
  escapeHtml,
  tooltipStyle,
  useChartTheme,
  withAlpha,
  type ChartEvents,
  type ChartOption,
} from "@iot-os/charts"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Button } from "@iot-os/ui/components/button"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@iot-os/ui/components/empty"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { useWidgetSignal, WidgetValue } from "@iot-os/ui/components/widget-card"
import { formatNumber } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"
import { errorMessage } from "../components/forms"
import { PERIOD_LABELS } from "./calendar"
import { consumptionModel, largestFirst, togetherModel, zoneNote } from "./consumption"
import { profilePrecision, seriesColor, sourceKey } from "./model"
import { recordedInName, reportingTimezone, useConsumption, useDevices } from "./panelData"
import type { PanelProps } from "./registry"

const BUCKET_NAMES: Record<CounterBucket, string> = {
  "15m": "15 minutes",
  "1h": "hour",
  "1d": "day",
  "1w": "week",
  "1mo": "month",
  "1y": "year",
}
/** The most counters a tooltip lists: the largest, then how many more there are. */
const TOOLTIP_ROWS = 8
/** Six colours serve up to 30 counters: each time round they are mixed, so two never look the same. */
const ROUNDS = ["", "65%, var(--foreground)", "62%, var(--card)", "40%, var(--foreground)", "82%, var(--foreground)"]
const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 })

/**
 * Counter usage as bars per hour, day, week or month. Days and months start
 * in each device's site time zone, meter resets and rollovers are counted by
 * the runtime, and the bucket still in progress is hatched. Stacked, the
 * counters add up: each bar is what they used together (fainter while it
 * still counts), and the legend lists the largest first.
 */
export default function ConsumptionPanel({ org, widget, view, window, onZoom, preview, legend = true }: PanelProps) {
  const theme = useChartTheme()
  const sources = widget.config.sources
  const period = widget.config.period ?? "dashboard"
  const devices = useDevices(org, sources.map((s) => s.device_uuid))
  const queries = useConsumption(org, widget, view, window, (id) => reportingTimezone(devices(id)?.data))
  const viewerZone = view.timezone === "utc" ? "UTC" : Intl.DateTimeFormat().resolvedOptions().timeZone
  const results = queries.map((q) => q.data)
  const model = useMemo(
    () => consumptionModel(results, { period, viewerZone }),
    [period, viewerZone, ...results],
  )
  // Stacked, the counters add up: a bar is what they used together.
  const stacked = Boolean(widget.config.stacked) && sources.length > 1
  const together = useMemo(() => (stacked && model ? togetherModel(model) : null), [stacked, model])
  // One reading of many devices is told apart by its device alone.
  const oneReading = stacked && new Set(sources.map((s) => s.label)).size === 1 && new Set(sources.map((s) => s.device_uuid)).size === sources.length
  const name = (index: number) => {
    const device = sources[index].device_name ?? devices(sources[index].device_uuid)?.data?.name ?? "Device"
    return oneReading ? device : `${sources[index].label} · ${device}`
  }
  const precision = (index: number) =>
    sources[index].precision ?? profilePrecision(devices(sources[index].device_uuid)?.data, sources[index].parameter_uuid)
  const unit = model?.series.find(Boolean)?.unit ?? sources[0]?.unit ?? ""
  const amount = (value: number, index: number) =>
    `${formatNumber(value, precision(index))}${unit ? ` ${unit}` : ""}`
  const colors = sources.map((s, index) => {
    const color = seriesColor(s.color)
    const mix = stacked && ROUNDS[sources.slice(0, index).filter((before) => before.color === s.color).length % ROUNDS.length]
    return theme.color(mix ? `color-mix(in oklab, ${color} ${mix})` : color)
  })
  // A moved device's readings from before its move, shared by where they were recorded (spec 031).
  const earlier = [
    ...new Set(
      queries.flatMap((query, index) =>
        query.data?.increase.points.some((point) => point.recorded_in === "source")
          ? [recordedInName(devices(sources[index].device_uuid)?.data)]
          : [],
      ),
    ),
  ]

  const option = useMemo<ChartOption | null>(() => {
    if (!model?.hasData) return null
    const now = Date.now()
    const radius = Math.min(theme.radius, 4)
    const axis = axisStyle(theme)
    return {
      // First render grows the bars in; later refreshes swap values without passing through intermediate sizes.
      animation: !theme.reducedMotion,
      animationDurationUpdate: 0,
      grid: { left: 4, right: 8, top: 20, bottom: 4, containLabel: true },
      xAxis: {
        type: "category",
        data: model.categories.map((c) => c.label),
        ...axis,
        axisLine: { lineStyle: { color: withAlpha(theme.foreground, 0.12) } },
        splitLine: { show: false },
      },
      yAxis: {
        type: "value",
        name: unit,
        nameGap: 8,
        nameLocation: "end",
        ...axis,
        nameTextStyle: { ...axis.nameTextStyle, align: "left" },
        axisLine: { show: false },
        axisLabel: { ...axis.axisLabel, fontFamily: theme.monoFamily, formatter: (value: number) => compact.format(value) },
        splitLine: { lineStyle: { color: withAlpha(theme.foreground, 0.07), width: 1 } },
      },
      tooltip: {
        trigger: "axis",
        axisPointer: { type: "shadow", shadowStyle: { color: withAlpha(theme.muted, 0.12) } },
        ...tooltipStyle(theme),
        formatter: (raw: unknown) => {
          const params = (Array.isArray(raw) ? raw : [raw]) as { dataIndex: number }[]
          const at = params[0]?.dataIndex ?? 0
          const category = model.categories[at]
          const values = model.series.map((s) => s?.values[at] ?? null)
          const partial = values.some((v) => v?.partial)
          const resets = values.reduce((sum, v) => sum + (v?.resets ?? 0), 0)
          const row = (label: string, figure: string, color?: string) =>
            `<div style="display:flex;justify-content:space-between;gap:16px;align-items:center">
                <span style="display:flex;align-items:center;gap:6px;min-width:0">${color ? `<span style="width:8px;height:8px;flex:none;background:${color}"></span>` : ""}${escapeHtml(label)}</span>
                <span style="font-family:${escapeHtml(theme.monoFamily)};font-variant-numeric:tabular-nums">${escapeHtml(figure)}</span>
              </div>`
          const many = sources.length > TOOLTIP_ROWS
          const order = together || many ? largestFirst(values.map((v) => v?.value)) : sources.map((_, index) => index)
          const rest = order.slice(TOOLTIP_ROWS)
          const total = together?.bars[at]?.total
          const rows = [
            together && row("Total", total == null ? "No readings" : amount(total, 0)),
            ...order.slice(0, TOOLTIP_ROWS).map((index) => {
              const value = values[index]
              return row(sources.length > 1 ? name(index) : sources[index].label, value ? amount(value.value, index) : "No readings", colors[index])
            }),
            // Side by side they may not add up, so the others are only counted.
            many && row(`${rest.length} more`, together ? amount(rest.reduce((sum, index) => sum + (values[index]?.value ?? 0), 0), 0) : ""),
          ]
            .filter(Boolean)
            .join("")
          const notes = [
            partial && (category.end > now ? "So far: this period is still counting." : "Partly outside the selected range."),
            resets > 0 && (resets === 1 ? "A meter reset or rollover was handled." : `${resets} meter resets or rollovers were handled.`),
            onZoom && !preview && period === "dashboard" && model.bucket !== "15m" && "Click to zoom in.",
          ].filter(Boolean)
          return `<div style="font-weight:600;margin-bottom:4px">${escapeHtml(category.title)}</div>${rows}${notes
            .map((note) => `<div style="color:${theme.muted};margin-top:4px">${escapeHtml(note)}</div>`)
            .join("")}`
        },
      },
      series: sources.map((source, index) => ({
        type: "bar" as const,
        name: name(index),
        ...(stacked && { stack: "together" }),
        barMaxWidth: 36,
        barGap: "8%",
        barCategoryGap: "28%",
        // Full colour at the top, fading toward the axis; a glow in dark themes. Parts of one
        // bar are plain, with a line between them.
        itemStyle: stacked ? { color: colors[index], borderColor: theme.surface, borderWidth: 0.5 } : {
          color: {
            type: "linear",
            x: 0,
            y: 0,
            x2: 0,
            y2: 1,
            colorStops: [
              { offset: 0, color: colors[index] },
              { offset: 1, color: withAlpha(colors[index], theme.widget.bar) },
            ],
          },
          borderRadius: [radius, radius, 0, 0],
          ...(theme.widget.glow > 0 ? { shadowBlur: theme.widget.glow, shadowColor: withAlpha(colors[index], 0.45) } : {}),
        },
        emphasis: { disabled: true },
        data: (model.series[index]?.values ?? []).map((value, at) =>
          value === null
            ? null
            : stacked
              ? {
                  value: value.value,
                  itemStyle: {
                    ...(together?.bars[at]?.top === index && { borderRadius: [radius, radius, 0, 0] }),
                    // The period still counting: fainter.
                    ...(value.partial && { color: withAlpha(colors[index], 0.4) }),
                  },
                }
            : {
                value: value.value,
                // The period still counting: a dashed outline with a faint fill.
                itemStyle: value.partial
                  ? {
                      color: withAlpha(colors[index], 0.14),
                      borderColor: colors[index],
                      borderWidth: 1,
                      borderType: [3, 3],
                      shadowBlur: 0,
                    }
                  : undefined,
              },
        ),
      })),
    }
  }, [model, together, stacked, oneReading, theme, unit, colors.join(), sources, onZoom, preview, period])

  const events = useMemo<ChartEvents | undefined>(() => {
    if (!onZoom || preview || period !== "dashboard" || !model || model.bucket === "15m") return undefined
    return {
      click: (params) => {
        const category = model.categories[(params as { dataIndex: number }).dataIndex]
        if (category) onZoom(new Date(category.start).toISOString(), new Date(Math.min(category.end, Date.now())).toISOString())
      },
    }
  }, [onZoom, preview, period, model])

  // Half the counters would show too small a total, so stacked bars wait for all of them. A
  // counter whose device cannot be read never comes.
  const pending = stacked
    ? queries.some((q, index) => q.isPending && !devices(sources[index].device_uuid)?.isError)
    : queries.every((q) => q.isPending)
  useWidgetSignal(
    !sources.length || pending ? null : model?.hasData ? { color: seriesColor(sources[0].color) } : { tone: "muted" },
  )
  if (!sources.length)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>Add counters to preview consumption</EmptyTitle>
        </EmptyHeader>
      </Empty>
    )
  const failed = queries.flatMap((query, index) => (query.error ? [{ query, index }] : []))
  const note = model ? zoneNote(model, period, viewerZone) : null
  const single = sources.length === 1 ? model?.series[0] : null
  const partialNow = model?.series.some((s) => s?.values.some((v) => v?.partial)) ?? false
  const resets = model?.series.reduce((sum, s) => sum + (s?.resets ?? 0), 0) ?? 0
  // Nothing is said of the counters together, nor sorted, until all have come.
  const counted = pending ? 0 : (together?.counted.filter(Boolean).length ?? 0)
  // Left out of a total: said beside it.
  const left = counted > 0 ? sources.length - counted : 0
  const inOrder = together && !pending ? largestFirst(together.counted.map((has, index) => (has ? model!.series[index]!.total : null))) : sources.map((_, index) => index)

  return (
    // Previews sit in small cards, so they drop the minimum heights.
    <div className={`@container flex h-full flex-col gap-2 ${preview ? "" : "min-h-56"}`}>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        {(single || counted > 0) && (
          <WidgetValue
            className="in-data-kiosk:text-4xl"
            value={formatNumber(single ? single.total : together!.total, precision(0))}
            unit={unit || undefined}
          />
        )}
        <p className="text-meta text-muted-foreground">
          {period === "dashboard" ? (counted > 0 ? `Total of ${counted} counters for the time range` : "Total for the time range") : PERIOD_LABELS[period]}
          {partialNow && (period === "dashboard" ? "" : " so far")}
          {counted > 0 && period !== "dashboard" && ` · ${counted} counters together`}
          {model && ` · per ${BUCKET_NAMES[model.bucket]}`}
        </p>
      </div>
      {(model?.coarsened || note || resets > 0 || earlier.length > 0 || left > 0) && !pending && (
        <p role="note" className="text-meta text-muted-foreground">
          {left > 0 && `${left} of ${sources.length} counters ${failed.length > 0 ? "could not be read or have no readings here" : left === 1 ? "has no readings here" : "have no readings here"}, so the total leaves ${left === 1 ? "it" : "them"} out. `}
          {model?.coarsened && "Too many bars for this range, so bar size is automatic. "}
          {resets > 0 && (resets === 1 ? "1 meter reset or rollover handled. " : `${resets} meter resets or rollovers handled. `)}
          {earlier.length > 0 && `Includes readings recorded in ${earlier.join(", ")} before the move. `}
          {note}
        </p>
      )}
      {pending ? (
        <Skeleton className={`flex-1 ${preview ? "min-h-20" : "min-h-40"}`} />
      ) : option ? (
        <EChart
          option={option}
          events={events}
          label={`${widget.title}: ${unit || "usage"} per ${model ? BUCKET_NAMES[model.bucket] : "period"}`}
          className={`flex-1 ${preview ? "min-h-20" : "min-h-40"}`}
        />
      ) : (
        !failed.length && (
          <Empty className="min-h-40 flex-1">
            <EmptyHeader>
              <EmptyTitle>No usage recorded</EmptyTitle>
              <EmptyDescription>
                {period === "dashboard"
                  ? "The counters reported nothing in this time range."
                  : `The counters reported nothing ${PERIOD_LABELS[period].toLowerCase()}.`}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        )
      )}
      {model?.hasData && (
        // The box is what hides: a table keeps the width of its columns, and 30 would scroll the page.
        <div className="sr-only">
          <table>
            <caption>{widget.title}</caption>
            <thead>
              <tr>
                <th scope="col">Period</th>
                {together && <th scope="col">Total</th>}
                {sources.map((source, index) => (
                  <th key={sourceKey(source)} scope="col">{name(index)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {model.categories.map((category, at) => (
                <tr key={category.key}>
                  <th scope="row">{category.title}</th>
                  {together && <td>{together.bars[at].total === null ? "No readings" : amount(together.bars[at].total, 0)}</td>}
                  {sources.map((source, index) => {
                    const value = model.series[index]?.values[at]
                    return (
                      <td key={sourceKey(source)}>
                        {value ? `${amount(value.value, index)}${value.partial ? " (partial)" : ""}` : "No readings"}
                      </td>
                    )
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {((legend && sources.length > 1) || failed.length > 0) && (
        <ul aria-label="Chart legend" className={cn("text-xs", stacked && "gap-x-6 @lg:columns-2 @4xl:columns-3")}>
          {legend && sources.length > 1 &&
            inOrder.map((index) => (
              <li key={sourceKey(sources[index])} className="grid min-h-6 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2">
                <span className="flex min-w-0 items-center gap-2">
                  <ColorMark color={colors[index]} />
                  <span className="truncate" title={name(index)}>{name(index)}</span>
                </span>
                <span className="text-right font-mono tabular-nums">
                  <span className="sr-only">Total </span>
                  {model?.series[index] && together?.counted[index] !== false ? amount(model.series[index]!.total, index) : "—"}
                </span>
              </li>
            ))}
          {failed.map(({ query, index }) => (
            <li key={`error-${sourceKey(sources[index])}`} className="flex flex-wrap items-center gap-x-2 gap-y-1 py-1">
              <span className="text-destructive">
                {name(index)}: {errorMessage(query.error)}
              </span>
              <Button size="sm" variant="outline" onClick={() => query.refetch()}>
                Retry {sources[index].label}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
