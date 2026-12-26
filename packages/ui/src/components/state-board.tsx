import * as React from "react"

import { StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark"
import { WidgetFooter } from "@iot-os/ui/components/widget-card"
import {
  BOARD_TEXT,
  WALL_TEXT,
  WALL_TILE,
  wallFit,
  wallGap,
  type BoardState,
  type BoardTextSize,
  type SpanPart,
  type WallBox,
  type WallTextSize,
} from "@iot-os/ui/lib/state-board"
import { cn } from "@iot-os/ui/lib/utils"

/** A part of a strip, in percent of the period. */
export type BoardStripPart = { from: number; to: number; state: BoardState; color?: string; title?: string }

export type BoardItem = {
  id: string
  name: string
  /** What it is of, such as its device, where the name does not say. */
  about?: string
  state: BoardState
  /** What the state is called: Running, Open, No data. */
  word: string
  /** The state's own colour. Without one, running is good and anything else a warning, never critical. */
  color?: string
  /** For how long, or for one that is silent when it was last heard: "3 May". */
  span: SpanPart[] | string | null
  /** It has been so for longer than this: how long is not known. */
  over?: boolean
  /** Said on hover, and to a screen reader. */
  title?: string
}
export type BoardRowItem = BoardItem & {
  strip: BoardStripPart[]
  /** The share of the known time that it ran, written out; null without any known time. */
  share: string | null
  shareTitle?: string
}
export type BoardGroup = { label?: string; items: BoardRowItem[] }

/** How many run, of how many that report. */
export type BoardCount = { running: number; reporting: number; silent: number; word: string }

/** The name in full with what it is of, for hovering, and read out after the name. */
const fullName = ({ name, about }: BoardItem) => (about ? `${name} (${about})` : name)
const About = ({ about }: BoardItem) => (about ? <span className="sr-only"> ({about})</span> : null)

const COLORS: Record<Exclude<BoardState, "unknown">, string> = { running: "var(--success)", stopped: "var(--warning)" }
const colorOf = (state: BoardState, color?: string) => (state === "unknown" ? undefined : (color ?? COLORS[state]))

/**
 * A state as a shape: full height for running, half height for anything else, and hatched
 * without data. The shape says it without the colour.
 */
export function StateMark({ state, color, size, className }: { state: BoardState; color?: string; size?: number; className?: string }) {
  return (
    <span
      aria-hidden
      data-slot="state-mark"
      data-state={state}
      className={cn("relative inline-block size-2.5 shrink-0 overflow-hidden rounded-xs", state === "unknown" ? "state-hatched" : state === "stopped" && "bg-widget-track", className)}
      style={size ? { width: size, height: size } : undefined}
    >
      {state !== "unknown" && <span className={cn("absolute inset-x-0 bottom-0", state === "running" ? "top-0" : "top-1/2")} style={{ background: colorOf(state, color) }} />}
    </span>
  )
}

/** A period as a strip: what comes after `until` is empty, and a line stands there. */
function StateStrip({ parts, until, height, label }: { parts: BoardStripPart[]; until: number; height: number; label: string }) {
  return (
    <span role="img" aria-label={label} data-slot="state-strip" className="relative block w-full rounded-xs bg-widget-track" style={{ height: `${height}rem` }}>
      {parts.map((part, index) => (
        <span
          key={index}
          title={part.title}
          data-state={part.state}
          className={cn("absolute bottom-0 min-w-px rounded-[1px]", part.state === "stopped" ? "h-1/2" : "h-full", part.state === "unknown" && "state-hatched")}
          style={{ left: `${part.from}%`, width: `calc(${(part.to - part.from).toFixed(3)}% - 1px)`, background: colorOf(part.state, part.color) }}
        />
      ))}
      {until < 100 && <span aria-hidden className="absolute -inset-y-0.5 w-0.5 -translate-x-1/2 bg-foreground" style={{ left: `${until}%` }} />}
    </span>
  )
}

function Span({ span, over, unit }: { span: BoardItem["span"]; over?: boolean; unit: React.CSSProperties }) {
  if (span === null) return null
  if (typeof span === "string") return <>{span}</>
  return (
    <>
      {over && <span className="font-sans font-normal text-muted-foreground" style={unit}>over </span>}
      {span.map((part, index) => (
        <React.Fragment key={index}>
          {/* A space of the unit's own font: one of the figures' is as wide as a digit. */}
          {index > 0 && <span className="font-sans" style={unit}> </span>}
          {part.value}
          {part.unit && <span className="font-sans font-normal text-muted-foreground" style={unit}> {part.unit}</span>}
        </React.Fragment>
      ))}
    </>
  )
}

export type StateBoardProps = Omit<React.ComponentProps<"div">, "children"> & {
  count: BoardCount
  /** Small print beside the count, such as the period or the time an old period ended. */
  note?: string
  groups: BoardGroup[]
  /** Names under the strips' period, in percent of it. */
  ticks: { at: number; label: string }[]
  /** How far of the period has passed, in percent. */
  until: number
  /** Heads the column of shares. */
  shareLabel: string
  /** Under the rows, such as how the share is worked out. */
  explanation?: string
  size?: BoardTextSize
  state: { tone: StatusTone; label: string }
  time?: string
}

/**
 * Things that run or do not, one row each: a name, the state as a mark and a word, for how
 * long, a strip of the period and the share of it. On a narrow panel the strip stands under
 * the name. It draws what it is given: the panel decides what counts as running and the order.
 */
export function StateBoard({ count, note, groups, ticks, until, shareLabel, explanation, size = "normal", state, time, className, ...props }: StateBoardProps) {
  const text = BOARD_TEXT[size]
  const small = { fontSize: `${text.unit}rem` }
  const columns = "@[40rem]:grid-cols-[minmax(5rem,11rem)_minmax(8.5rem,12rem)_minmax(0,1fr)_3.5rem]"
  return (
    <div data-slot="state-board" className={cn("@container flex min-h-full flex-col", className)} {...props}>
      <p className="flex flex-wrap items-baseline gap-x-2">
        <span className="leading-[1.2]"><Count count={count} size={text.headline} /></span>
        {count.silent > 0 && <span className="text-body text-muted-foreground">{count.silent} not reporting</span>}
        {note && <span className="ml-auto text-meta text-muted-foreground">{note}</span>}
      </p>
      <div aria-hidden className={cn("mt-2 grid items-end gap-x-3 text-meta text-muted-foreground", columns)}>
        <span className="relative h-4 @[40rem]:col-start-3">
          {ticks.map((tick) => (
            <span
              key={tick.at}
              className={cn("absolute font-mono whitespace-nowrap", tick.at > 94 ? "-translate-x-full" : tick.at > 4 && "-translate-x-1/2")}
              style={{ left: `${tick.at}%` }}
            >
              {tick.label}
            </span>
          ))}
        </span>
        <span className="hidden text-right @[40rem]:block">{shareLabel}</span>
      </div>
      {groups.map((group, index) => (
        <section key={group.label ?? index} aria-label={group.label} className={cn(index > 0 && "mt-3")}>
          <div className={cn("flex justify-between gap-3 text-meta text-muted-foreground", !group.label && "@[40rem]:hidden")}>
            {group.label ? <h3 className="pb-1 text-meta font-normal">{group.label}</h3> : <span />}
            {index === 0 && <span aria-hidden className="@[40rem]:hidden">{shareLabel}</span>}
          </div>
          <ul className="divide-y divide-border/70 border-t border-border/70">
            {group.items.map((item) => (
              <li
                key={item.id}
                data-state={item.state}
                className={cn("grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 py-1.5 @[40rem]:py-0", columns)}
                style={{ minHeight: `${text.line}rem` }}
              >
                <span className="flex min-w-0 items-center gap-2 @[40rem]:contents">
                  <span className="min-w-0 truncate font-semibold" style={{ fontSize: `${text.name}rem` }} title={fullName(item)}>{item.name}<About {...item} /></span>
                  <span className="flex shrink-0 items-center gap-1.5 @[40rem]:min-w-0" title={item.title}>
                    <StateMark state={item.state} color={item.color} />
                    <span className="truncate" style={{ fontSize: `${text.name}rem` }}>{item.word}</span>
                    <span className="ml-0.5 shrink-0 font-mono font-medium tabular-nums" style={{ fontSize: `${text.figure}rem` }}><Span span={item.span} over={item.over} unit={small} /></span>
                  </span>
                </span>
                <span className="order-last col-span-2 @[40rem]:order-none @[40rem]:col-span-1">
                  <StateStrip parts={item.strip} until={until} height={text.strip} label={`${item.name} over the period`} />
                </span>
                <span className="min-w-12 text-right font-mono font-medium tabular-nums" style={{ fontSize: `${text.figure}rem` }} title={item.shareTitle}>
                  {item.share === null ? <><span aria-hidden className="text-muted-foreground">–</span><span className="sr-only">No share</span></> : <>{item.share}<span className="sr-only"> {shareLabel}</span></>}
                </span>
              </li>
            ))}
          </ul>
        </section>
      ))}
      {explanation && <p className="mt-3 mb-2 text-meta text-muted-foreground">{explanation}</p>}
      <WidgetFooter>
        <StatusMark tone={state.tone}>{state.label}</StatusMark>
        {time && <span className="font-mono tabular-nums">{time}</span>}
      </WidgetFooter>
    </div>
  )
}

function Count({ count, size }: { count: BoardCount; size: number }) {
  if (!count.reporting) return <span className="font-semibold" style={{ fontSize: `${size * 0.6}rem` }}>None reporting</span>
  return (
    <>
      <span className="font-mono font-medium tabular-nums" style={{ fontSize: `${size}rem` }}>{count.running}</span>
      <span className="font-semibold" style={{ fontSize: `${size * 0.6}rem` }}> of {count.reporting} {count.word}</span>
    </>
  )
}

export type StateWallProps = Omit<React.ComponentProps<"div">, "children"> & {
  /** Before the count, when nothing else on the screen names the wall. */
  title?: string
  count: BoardCount
  /** In the order they stand, which never changes with the states. */
  items: BoardItem[]
  /** The time of day, or that the wall is not updating. */
  time: string
  late?: boolean
  size?: WallTextSize
  /** The room the wall has. */
  box?: WallBox | null
}

/**
 * The same as large tiles in fixed places, for a screen across the room. It takes the size of
 * its box; every size is in `lib/state-board.ts`. A tile that is not running has the larger
 * figure, because that is where somebody has to go.
 */
export function StateWall({ title, count, items, time, late, size = "normal", box = null, className, ...props }: StateWallProps) {
  const fit = wallFit(box, items.length, size)
  const text = WALL_TEXT[size]
  const px = (value: number) => value * fit.scale
  const head = (value: number) => ({ fontSize: Math.max(12, value * fit.header) })
  const gap = wallGap(fit.scale)
  return (
    <div data-slot="state-wall" className={cn("flex min-h-full flex-col", !fit.scrolls && "h-full", className)} style={{ gap }} {...props}>
      <p className="flex shrink-0 items-baseline font-semibold" style={{ gap: head(text.count).fontSize * 0.5, lineHeight: 1.1 }}>
        {title && <span className="min-w-0 truncate text-muted-foreground" style={head(text.count)}>{title}</span>}
        <span className="shrink-0 tabular-nums" style={head(text.count)}>{count.reporting ? `${count.running} of ${count.reporting} ${count.word}` : "None reporting"}</span>
        {count.silent > 0 && <span className="min-w-0 truncate font-normal text-muted-foreground" style={head(text.note)}>{count.silent} not reporting</span>}
        <span className={cn("ml-auto shrink-0 tabular-nums", late ? "text-warning" : "font-mono")} style={head(late ? text.note : text.count)}>{time}</span>
      </p>
      <ul className={cn("grid min-h-0", !fit.scrolls && "flex-1 auto-rows-fr")} style={{ gap, gridTemplateColumns: `repeat(${fit.columns}, minmax(0, 1fr))` }}>
        {items.map((item) => {
          const figure = item.state === "stopped" ? text.stopped : text.running
          // A long name gets smaller before it is cut, never under the size that can be read.
          const room = WALL_TILE.width - 2 * text.padding - text.mark - item.word.length * text.word * 0.56 - 44
          const name = Math.max(text.name * 0.8, Math.min(text.name, room / (item.name.length * 0.56)))
          return (
            <li
              key={item.id}
              data-state={item.state}
              title={item.title}
              className={cn("flex min-w-0 flex-col overflow-hidden rounded-box border-2 bg-card", item.state === "unknown" && "border-dashed border-muted-foreground/70")}
              style={{ borderColor: colorOf(item.state, item.color), ...(fit.scrolls ? { height: px(WALL_TILE.height) } : {}) }}
            >
              <span className="flex items-center justify-between font-semibold" style={{ padding: `${px(text.padding * 0.75)}px ${px(text.padding)}px 0`, gap: px(16) }}>
                <span className="min-w-0 truncate" style={{ fontSize: px(name), lineHeight: 1.25 }} title={fullName(item)}>{item.name}<About {...item} /></span>
                <span className="flex max-w-[60%] shrink-0 items-center" style={{ gap: px(14) }}>
                  <StateMark state={item.state} color={item.color} size={px(text.mark)} />
                  <span className="truncate" style={{ fontSize: px(text.word), lineHeight: 1.25 }}>{item.word}</span>
                </span>
              </span>
              <span
                className={cn("mt-auto truncate font-mono font-medium tabular-nums", item.state === "running" && "text-muted-foreground")}
                style={{ fontSize: px(figure), lineHeight: 1.05, padding: `0 ${px(text.padding)}px ${px(text.padding * 0.6)}px` }}
              >
                <Span span={item.span} over={item.over} unit={{ fontSize: Math.max(px(figure * text.unit), px(40)) }} />
              </span>
              <span
                aria-hidden
                className={cn("flex shrink-0 items-end", item.state === "unknown" ? "state-hatched" : "bg-widget-track")}
                style={{ height: px(text.bar) }}
              >
                {item.state !== "unknown" && <span className={cn("w-full", item.state === "running" ? "h-full" : "h-1/2")} style={{ background: colorOf(item.state, item.color) }} />}
              </span>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
