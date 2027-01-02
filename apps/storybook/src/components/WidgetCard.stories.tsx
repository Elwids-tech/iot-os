import { useMemo, type ReactNode } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import {
  EChart,
  gaugeAspect,
  gaugeCentre,
  gaugeEndInset,
  gaugeLimitAnchor,
  gaugeOption,
  timeSeriesOption,
  useChartTheme,
  type TimeLine,
} from "@iot-os/charts"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status, StatusMark } from "@iot-os/ui/components/status-mark"
import {
  WidgetBody,
  WidgetCard,
  WidgetFooter,
  WidgetHeader,
  WidgetSubtitle,
  WidgetTile,
  WidgetTitle,
  WidgetValue,
  type WidgetSignal,
} from "@iot-os/ui/components/widget-card"
import { now } from "../fixtures"

const meta: Meta = { title: "Components/WidgetCard" }
export default meta

/** A card with the dashboard's chrome: mark, title, subtitle and a quiet actions button. */
function Card({
  title,
  subtitle,
  signal,
  children,
  className,
}: {
  title: string
  subtitle?: string
  signal?: WidgetSignal
  children: ReactNode
  className?: string
}) {
  return (
    <WidgetCard signal={signal} className={className}>
      <WidgetHeader>
        <div className="min-w-0 flex-1">
          <WidgetTitle>{title}</WidgetTitle>
          {subtitle && <WidgetSubtitle>{subtitle}</WidgetSubtitle>}
        </div>
      </WidgetHeader>
      <WidgetBody className="flex flex-col gap-2">{children}</WidgetBody>
    </WidgetCard>
  )
}

const ASPECT = gaugeAspect("widget")

/** A limit's value, outside the ring at its tick. */
function LimitValue({ at, children }: { at: number; children: React.ReactNode }) {
  const anchor = gaugeLimitAnchor(at)
  return (
    <span
      className="absolute font-mono text-meta leading-none text-muted-foreground"
      style={{
        left: `${anchor.left * 100}%`,
        top: `${anchor.top * 100}%`,
        transform: `translate(calc(-50% + ${anchor.dx * 50}%), calc(-50% + ${anchor.dy * 50}%))`,
      }}
    >
      {children}
    </span>
  )
}

function Gauge({
  value,
  unit,
  min,
  max,
  limit,
  color,
  device,
  faded,
}: {
  value: number | null
  unit: string
  min: number
  max: number
  limit?: number
  color: string
  device: string
  /** A stale reading: the arc keeps its range's colour but fades. */
  faded?: boolean
}) {
  const theme = useChartTheme()
  const option = useMemo(
    () =>
      gaugeOption(theme, {
        look: "widget",
        min,
        max,
        value,
        thickness: 11,
        color,
        bands: limit
          ? [
              { to: (limit - min) / (max - min), color: "var(--widget-ok)" },
              { to: 1, color: "var(--widget-critical)" },
            ]
          : [],
        limits: limit ? [(limit - min) / (max - min)] : [],
        faded,
      }),
    [theme, value, min, max, limit, color, faded],
  )
  return (
    <div className="mx-auto w-full max-w-48">
      <div className="relative" style={{ aspectRatio: ASPECT }}>
        <div className="absolute inset-0">
          <EChart option={option} label={`${device} gauge`} className="size-full" />
        </div>
        {limit !== undefined && <LimitValue at={(limit - min) / (max - min)}>{limit}</LimitValue>}
        <div
          className="absolute inset-x-0 flex -translate-y-1/2 flex-col items-center"
          style={{ top: `${gaugeCentre("widget") * 100}%` }}
        >
          <p
            className={`font-mono text-display leading-none font-medium tabular-nums ${value === null ? "text-muted-foreground" : ""}`}
          >
            {value ?? "—"}
          </p>
          <p className="mt-1 text-meta text-muted-foreground">{unit}</p>
        </div>
      </div>
      <div className="relative mt-1 h-4 font-mono text-meta text-muted-foreground">
        <span className="absolute -translate-x-1/2" style={{ left: `${gaugeEndInset() * 100}%` }}>{min}</span>
        <span className="absolute -translate-x-1/2" style={{ left: `${(1 - gaugeEndInset()) * 100}%` }}>{max}</span>
      </div>
    </div>
  )
}

const minute = 60_000
const start = now - 6 * 60 * minute
function phase(base: number, offset: number, rise = 0) {
  return Array.from({ length: 73 }, (_, index) => ({
    time: start + index * 5 * minute,
    value: Math.round((base + Math.sin(index / 6 + offset) * 0.8 + (index > 66 ? rise : 0)) * 10) / 10,
  }))
}
const lines: TimeLine[] = [
  { key: "l2", name: "Voltage L2", color: "var(--widget-series-2)", points: phase(232, 1, 11) },
  { key: "l1", name: "Voltage L1", color: "var(--widget-series-1)", points: phase(231, 0) },
  { key: "l3", name: "Voltage L3", color: "var(--widget-series-3)", points: phase(229, 2) },
]
const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: "UTC" })

function PhaseVoltage() {
  const theme = useChartTheme()
  const option = useMemo(
    () =>
      timeSeriesOption(theme, {
        look: "widget",
        lines,
        from: start,
        to: now,
        formatTick: (time) => clock.format(time),
        formatTime: (time) => clock.format(time),
        formatValue: (value) => `${value.toFixed(1)} V`,
        limits: [{ value: 240, label: "Phase voltage band > 240 V" }],
        areas: [{ from: start + 66 * 5 * minute, to: now, color: "var(--warning)" }],
      }),
    [theme],
  )
  return <EChart option={option} label="Phase voltage over the last 6 hours" className="h-56 w-full" />
}

/** `footerEnd` stands in the body's own footer, or in one the card adds when it has none, or several. */
export const FooterEnd: StoryObj = {
  render: () => {
    const links = <a href="#energy" className="font-medium text-foreground hover:underline">Energy overview</a>
    return (
      <div className="grid max-w-4xl gap-2 p-2 md:grid-cols-3">
        <WidgetCard footerEnd={links}>
          <WidgetHeader><WidgetTitle>With a footer</WidgetTitle></WidgetHeader>
          <WidgetBody className="flex flex-col gap-2">
            <WidgetValue value="97" unit="kWh" />
            <WidgetFooter><StatusMark tone="good">Live</StatusMark></WidgetFooter>
          </WidgetBody>
        </WidgetCard>
        <WidgetCard footerEnd={links}>
          <WidgetHeader><WidgetTitle>Without one</WidgetTitle></WidgetHeader>
          <WidgetBody><WidgetValue value="97" unit="kWh" /></WidgetBody>
        </WidgetCard>
        <WidgetCard footerEnd={links}>
          <WidgetHeader><WidgetTitle>One for each reading</WidgetTitle></WidgetHeader>
          <WidgetBody className="flex flex-col gap-2">
            <WidgetFooter><StatusMark tone="good">L1 normal</StatusMark></WidgetFooter>
            <WidgetFooter><StatusMark tone="critical">L2 above 240 V</StatusMark></WidgetFooter>
          </WidgetBody>
        </WidgetCard>
      </div>
    )
  },
}

/**
 * The dashboard widgets' card: a state mark (tone from the kit's status vocabulary or a
 * series colour), title and subtitle, a body and a quiet footer. Colours, corners and the
 * glow come from the `--widget-*` variables; the glow shows in dark themes only.
 */
export const Dashboard: StoryObj = {
  render: () => (
    <div className="grid max-w-6xl gap-2 p-2 md:grid-cols-4">
      <Card title="Voltage L1" signal={{ tone: "good" }}>
        <Gauge value={231} unit="V" min={220} max={250} limit={240} color="var(--widget-ok)" device="Energy meter" />
        <WidgetFooter>
          <StatusMark tone="good">Normal</StatusMark>
          <span>17s ago</span>
        </WidgetFooter>
      </Card>
      <Card title="Voltage L2" signal={{ tone: "critical", alarm: true }}>
        <Gauge value={243} unit="V" min={220} max={250} limit={240} color="var(--widget-critical)" device="Energy meter" />
        <WidgetFooter>
          <StatusMark tone="critical">Above 240 V</StatusMark>
          <span>19m ago</span>
        </WidgetFooter>
      </Card>
      <Card title="Voltage L3" subtitle="Energy meter · stale" signal={{ tone: "muted" }}>
        <Gauge value={229} unit="V" min={220} max={250} limit={240} color="var(--widget-ok)" device="Energy meter" faded />
        <WidgetFooter>
          <StatusMark tone="muted">Stale</StatusMark>
          <span>2h ago</span>
        </WidgetFooter>
      </Card>
      <Card title="Boiler room temperature" subtitle="Boiler room sensor" signal={{ tone: "muted" }}>
        <Gauge value={null} unit="°C" min={0} max={40} color="var(--muted-foreground)" device="Boiler room sensor" />
        <WidgetFooter>
          <StatusMark tone="muted">No data</StatusMark>
          <span>5d ago</span>
        </WidgetFooter>
      </Card>
      <Card title="Energy today" subtitle="Energy meter">
        <WidgetValue value="97" unit="kWh" />
        <p className="text-meta text-muted-foreground">so far today</p>
        <WidgetFooter>
          <StatusMark tone="good">Live</StatusMark>
          <span>updated 17s ago</span>
        </WidgetFooter>
      </Card>
      <Card title="Phase voltage" subtitle="Energy meter · last 6 hours" className="md:col-span-3" signal={{ tone: "warning" }}>
        <PhaseVoltage />
      </Card>
      <Card title="Device health" subtitle="3 devices" signal={{ tone: "critical" }}>
        <div className="flex items-baseline gap-2">
          <WidgetValue value={<>2<span className="text-muted-foreground"> / 3</span></>} />
          <span className="text-meta text-muted-foreground">online · 1 offline</span>
        </div>
        <div aria-hidden className="flex gap-1">
          <span className="widget-glow h-2 flex-1 rounded-xs bg-current text-widget-ok" />
          <span className="widget-glow h-2 flex-1 rounded-xs bg-current text-widget-ok" />
          <span className="h-2 flex-1 rounded-xs border border-muted-foreground/60" />
        </div>
        {(["online", "online", "offline"] as const).map((presence, index) => (
          <div key={index} className="flex items-center justify-between border-t border-border/70 py-1">
            <div className="flex flex-col">
              <span className="font-medium">{["Energy meter", "Load contactor", "Boiler room sensor"][index]}</span>
              <Status value={presence} className="text-meta" />
            </div>
            <span className="text-meta text-muted-foreground">{["17s", "1m", "5d"][index]} ago</span>
          </div>
        ))}
      </Card>
      <Card title="Energy per day" subtitle="kWh · last 7 days" className="md:col-span-2">
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
          {[
            ["Last 7 days", "852"],
            ["Average a day", "126"],
            ["Highest day", "152"],
            ["Today so far", "97"],
          ].map(([label, value]) => (
            <WidgetTile key={label}>
              <p className="truncate text-meta text-muted-foreground">{label}</p>
              <WidgetValue size="sm" value={value} unit="kWh" />
            </WidgetTile>
          ))}
        </div>
      </Card>
      <Card title="Loading" subtitle="While the first reading loads">
        <Skeleton className="h-8 w-24" />
        <Skeleton className="h-4 w-32" />
      </Card>
      <Card title="Unavailable" signal={{ tone: "muted" }}>
        <p className="text-body text-muted-foreground">The latest reading could not be loaded.</p>
        <Button variant="outline" size="sm" className="self-start">
          Retry latest reading
        </Button>
      </Card>
    </div>
  ),
}

/** On a phone the cards stack in one column. */
export const Phone: StoryObj = {
  ...Dashboard,
  globals: { viewport: { value: "phone", isRotated: false } },
}
