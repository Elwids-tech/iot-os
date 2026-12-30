import * as React from "react"

import type { StatusTone } from "@iot-os/ui/components/status-mark"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * A widget's overall state: a status tone from the kit's vocabulary, or a CSS colour
 * (a series or a threshold band). Only `alarm` is drawn: it frames and washes the card
 * in the critical colour, for a reading past a critical limit, and never replaces the
 * words that say so. The body states everything else in words.
 */
export type WidgetSignal = {
  tone?: StatusTone
  color?: string
  alarm?: boolean
}

/** What stands at the right of a widget's footer, and whether the body's own footer shows it. */
const FooterEndContext = React.createContext<{ end: React.ReactNode; own: boolean; claim: () => () => void } | null>(null)

const ReportContext = React.createContext<((signal: WidgetSignal | null) => void) | null>(null)

/**
 * Called by a widget's body to report its state to its card, which washes when `alarm`.
 * Outside a WidgetCard it does nothing, so a body can render anywhere.
 */
export function useWidgetSignal(signal: WidgetSignal | null) {
  const report = React.useContext(ReportContext)
  const key = signal ? `${signal.tone ?? ""}|${signal.color ?? ""}|${signal.alarm ? 1 : 0}` : ""
  const latest = React.useRef(signal)
  latest.current = signal
  // The key holds everything the signal says, so a new object with the same state reports nothing.
  React.useEffect(() => {
    report?.(latest.current)
  }, [report, key])
  React.useEffect(() => () => report?.(null), [report])
}

/**
 * A dashboard widget: a rounded card with a header (title, optional subtitle,
 * actions), a body and an optional quiet footer. Its colours, corners and
 * glow come from the `--widget-*` variables, so a palette, brand colour or corner
 * setting re-values them without touching widgets. The body reports its state with
 * `useWidgetSignal`; `signal` fixes it from outside instead. `footerEnd` stands at the right
 * of the footer: in the body's own WidgetFooter when it has one, else in one the card adds.
 */
function WidgetCard({
  signal: fixed,
  footerEnd,
  className,
  style,
  children,
  ...props
}: React.ComponentProps<"section"> & { signal?: WidgetSignal; footerEnd?: React.ReactNode }) {
  const [reported, setReported] = React.useState<WidgetSignal | null>(null)
  const signal = fixed ?? reported
  // A body with a footer for each of several readings has none for the whole card.
  const [footers, setFooters] = React.useState(0)
  const claim = React.useCallback(() => {
    setFooters((count) => count + 1)
    return () => setFooters((count) => count - 1)
  }, [])
  const own = footers === 1
  const footer = React.useMemo(() => ({ end: footerEnd, own, claim }), [footerEnd, own, claim])
  return (
    <ReportContext.Provider value={setReported}>
      <section
        data-slot="widget-card"
        data-alarm={signal?.alarm ? "true" : undefined}
        className={cn(
          "flex min-w-0 flex-col overflow-hidden rounded-widget border bg-card text-body text-card-foreground",
          className,
        )}
        style={style}
        {...props}
      >
        <FooterEndContext.Provider value={footer}>{children}</FooterEndContext.Provider>
        {footerEnd && !own && (
          <div data-slot="widget-footer" className={cn(FOOTER, "mx-3 mb-2 shrink-0 justify-end")}>
            {footerEnd}
          </div>
        )}
      </section>
    </ReportContext.Provider>
  )
}

/** The title row: a block with WidgetTitle and WidgetSubtitle, then actions. */
function WidgetHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="widget-header"
      className={cn("flex items-start gap-2 pt-2 pr-2 pl-3", className)}
      {...props}
    />
  )
}

function WidgetTitle({ className, ...props }: React.ComponentProps<"h2">) {
  return (
    <h2
      data-slot="widget-title"
      className={cn("skin-label truncate text-heading", className)}
      {...props}
    />
  )
}

function WidgetSubtitle({ className, ...props }: React.ComponentProps<"p">) {
  return (
    <p
      data-slot="widget-subtitle"
      className={cn("truncate text-meta text-muted-foreground", className)}
      {...props}
    />
  )
}

function WidgetBody({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="widget-body"
      className={cn("min-h-0 flex-1 px-3 pt-1.5 pb-2.5", className)}
      {...props}
    />
  )
}

const FOOTER =
  "mt-auto flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 border-t border-border/70 pt-1.5 text-meta text-muted-foreground"

/** The quiet last line: a state on the left, a time or range on the right, then the card's `footerEnd`. */
function WidgetFooter({ className, children, ...props }: React.ComponentProps<"div">) {
  const card = React.useContext(FooterEndContext)
  const claim = card?.claim
  React.useLayoutEffect(() => claim?.(), [claim])
  return (
    <div data-slot="widget-footer" className={cn(FOOTER, className)} {...props}>
      {children}
      {card?.own && card.end && <div className="ml-auto flex min-w-0 max-w-full">{card.end}</div>}
    </div>
  )
}

/** An inset tile inside a widget, for one figure among several (Last 7 days, Average a day). */
function WidgetTile({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="widget-tile"
      className={cn(
        "min-w-0 rounded-[calc(var(--widget-radius)*0.6)] border border-border/70 bg-sunken px-2 py-1.5",
        className,
      )}
      {...props}
    />
  )
}

/**
 * A reading as the widget's headline: a big tabular number with its unit in a quieter
 * weight. `size="sm"` is the size inside a WidgetTile.
 */
function WidgetValue({
  value,
  unit,
  size = "lg",
  className,
  ...props
}: Omit<React.ComponentProps<"p">, "children"> & {
  value: React.ReactNode
  unit?: React.ReactNode
  size?: "lg" | "sm"
}) {
  return (
    <p
      data-slot="widget-value"
      className={cn(
        "font-mono font-medium tracking-normal break-words text-foreground tabular-nums",
        size === "lg" ? "text-display" : "text-heading",
        className,
      )}
      {...props}
    >
      {value}
      {unit ? (
        <span className="ml-1 font-sans text-meta font-normal text-muted-foreground">{unit}</span>
      ) : null}
    </p>
  )
}

export {
  WidgetBody,
  WidgetCard,
  WidgetFooter,
  WidgetHeader,
  WidgetSubtitle,
  WidgetTile,
  WidgetTitle,
  WidgetValue,
}
