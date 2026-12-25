import { useCallback, useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { RowsCard, type RowsCardProps } from "@iot-os/ui/components/rows-card"
import { WidgetBody, WidgetCard, WidgetHeader, WidgetSubtitle, WidgetTitle } from "@iot-os/ui/components/widget-card"
import type { CardBox } from "@iot-os/ui/lib/rows-card"

const meta: Meta = { title: "Components/RowsCard" }
export default meta

type Card = Omit<RowsCardProps, "box"> & { title: string; subtitle?: string }
const live = { tone: "good", label: "Live" } as const
const phases = (current: (number | null)[], voltage: (number | null)[], more: { marked?: number; old?: boolean } = {}) => ({
  columns: ["L1", "L2", "L3"].slice(0, current.length).map((name, index) => ({ name, marked: more.marked === index })),
  rows: [
    { label: "Current", cells: current.map((value) => ({ value: value?.toLocaleString("en-US") ?? null, unit: "A", old: more.old, share: (value ?? 0) / Math.max(...current.map((one) => one ?? 0), 1) })) },
    ...(voltage.length ? [{ label: "Voltage", cells: voltage.map((value) => ({ value: value === null ? null : String(value), unit: "V", old: more.old })) }] : []),
  ],
})
const figures = (kva: string | null, month: string | null, label = "This month") => [
  { label: "Apparent power now", value: kva, unit: "kVA" },
  { label, value: month, unit: "kWh" },
]
const today = (value: string | null) => ({ label: "Today, from 00:00", value, unit: "kWh" })

const even: Card = { title: "Transformer 01", headline: today("60,000"), ...phases([2000, 2040, 1960], [230, 230, 230]), finding: { head: "Phases are even, within 2%" }, figures: figures("1,380", "900,000"), state: live, total: "Meter total 20,000,000 kWh" }
const uneven: Card = { title: "Compressor 02", headline: today("7,500"), ...phases([300, 300, 210], [230, 230, 230], { marked: 2 }), finding: { head: "L3 carries 22% less than the average", sub: "For 25 min", short: "L3 22% below average", warning: true }, figures: figures("186", "120,000"), state: live, total: "Meter total 5,000,000 kWh" }
const missing: Card = { title: "Compressor 03", headline: today("2,500"), ...phases([250, 0, 250], [230, 230, 230], { marked: 1 }), finding: { head: "L2 has no current", sub: "Since 03:10, while L1 and L3 carry load", warning: true }, figures: figures("115", "35,000"), state: live, total: "Meter total 1,000,000 kWh" }
const noLoad: Card = { title: "Compressor 01", headline: today("500"), ...phases([0, 0, 0], [230, 230, 230]), finding: { head: "No load since 21:00. The meter is reporting." }, figures: figures("0", "8,000"), state: live, total: "Meter total 750,000 kWh" }
const offline: Card = { title: "Winding 11", headline: today(null), ...phases([10, 11, 9], [230, 230, 230], { old: true }), age: "Last readings, 11 Dec, 09:00", figures: figures(null, "1,500", "This month, only to 11 Dec"), state: { tone: "warning", label: "Device offline" }, total: "Meter total 250,000 kWh" }
const waiting: Card = { title: "Winding 12", headline: today(null), ...phases([null, null, null], [null, null, null]), figures: figures(null, null), state: { tone: "muted", label: "Waiting for first data" } }

const noVoltage: Card = { title: "Compressor 04", headline: today("900"), ...phases([60, 62, 58], []), finding: { head: "Phases are even, within 3.3%" }, figures: figures(null, "15,000").slice(1), state: live, total: "Meter total 100,000 kWh" }
const single: Card = {
  title: "Office",
  headline: today("25.5"),
  columns: [{ name: "" }],
  rows: [{ label: "Current", cells: [{ value: "15.0", unit: "A" }] }, { label: "Voltage", cells: [{ value: "230", unit: "V" }] }],
  figures: figures("3.45", "600"),
  state: live,
  total: "Meter total 4,000 kWh",
}
/** Rows a person filled: names over the values, a name for each row, and bars where they compare. */
const byHand: Card = {
  title: "Hot water",
  subtitle: "Tank and pumps",
  rows: [
    { label: "Tank", cells: [{ name: "Top", value: "65.0", unit: "°C" }, { name: "Middle", value: "60.0", unit: "°C" }, { name: "Bottom", value: "45.0", unit: "°C", color: "var(--warning)", mark: "var(--warning)", note: "Low" }] },
    { label: "Flow", cells: [{ name: "Pump 1", value: "10.0", unit: "L/min", share: 1 }, { name: "Pump 2", value: "6.5", unit: "L/min", share: 0.65 }] },
    { label: "State", cells: [{ name: "Heater", value: "On", word: true, mark: "var(--success)" }, { name: "Valve", value: null }] },
  ],
}

/** The card in a widget of this size, as the dashboard's grid gives it. */
function Meter({ width, height, card: { title, subtitle = "Energy meter", ...card } }: { width: number | string; height: number; card: Card }) {
  const [box, setBox] = useState<CardBox | null>(null)
  const measure = useCallback((node: HTMLDivElement | null) => {
    if (node) setBox({ width: node.clientWidth, height: node.clientHeight })
  }, [])
  return (
    <WidgetCard style={{ width, height }}>
      <WidgetHeader>
        <div className="min-w-0 flex-1">
          <WidgetTitle>{title}</WidgetTitle>
          <WidgetSubtitle>{subtitle}</WidgetSubtitle>
        </div>
      </WidgetHeader>
      <WidgetBody className="overflow-auto" role="group" tabIndex={0} aria-label={title}>
        <div ref={measure} className="h-full">
          <RowsCard {...card} box={box} />
        </div>
      </WidgetBody>
    </WidgetCard>
  )
}
const all = [even, uneven, missing, noLoad, offline, waiting]

/** Every state at the size a new card has: 4 columns and 11 rows. */
export const States: StoryObj = {
  render: () => <div className="flex flex-wrap gap-4">{all.map((card) => <Meter key={card.title} width={397} height={300} card={card} />)}</div>,
}
/** 3 columns and 6 rows: the use today, the currents, and what is wrong. */
export const Small: StoryObj = {
  render: () => <div className="flex flex-wrap gap-4">{all.map((card) => <Meter key={card.title} width={296} height={160} card={card} />)}</div>,
}
/** The width of a phone, and a tablet's narrow column, where the row names give way to the figures. */
export const Phone: StoryObj = { render: () => <div className="flex flex-col gap-4">{[even, uneven, offline].map((card) => <Meter key={card.title} width="100%" height={300} card={card} />)}</div> }
export const Narrow: StoryObj = { render: () => <div className="flex flex-wrap gap-4">{[even, uneven, offline].map((card) => <Meter key={card.title} width={245} height={300} card={card} />)}</div> }
export const Uneven: StoryObj = { render: () => <Meter width={397} height={300} card={uneven} /> }
export const PhaseWithoutCurrent: StoryObj = { render: () => <Meter width={397} height={300} card={missing} /> }
export const NoLoad: StoryObj = { render: () => <Meter width={397} height={300} card={noLoad} /> }
export const Offline: StoryObj = { render: () => <Meter width={397} height={300} card={offline} /> }
export const WaitingForData: StoryObj = { render: () => <Meter width={397} height={300} card={waiting} /> }

/** What a meter does not measure is left out. */
export const SmallerMeters: StoryObj = { render: () => <div className="flex flex-wrap gap-4">{[noVoltage, single].map((card) => <Meter key={card.title} width={397} height={300} card={card} />)}</div> }
export const RowsByHand: StoryObj = { render: () => <div className="flex flex-wrap gap-4"><Meter width={397} height={300} card={byHand} /><Meter width={245} height={300} card={byHand} /></div> }
