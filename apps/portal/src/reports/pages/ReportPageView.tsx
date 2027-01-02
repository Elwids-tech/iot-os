import { useLayoutEffect, useRef, useState, type ReactNode } from "react"
import type { ReportCell, ReportContent, ReportContentPage, ReportShownComparison, ReportShownFigure, ReportShownTarget, ReportVerdict } from "@iot-os/api-client"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@iot-os/ui/components/table"
import { cn } from "@iot-os/ui/lib/utils"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"
import type { FigureDetail } from "../FigureDetails"
import { dayStart } from "../../dashboards/calendar"
import { longDay, today } from "../model"
import { Bar, SharesChart, TrendChart, TrendKeys, part, sharesOf } from "./charts"

/** A page of the PDF, 13⅓ by 7½ inches, in CSS pixels. */
export const PAGE_WIDTH = 960
export const PAGE_HEIGHT = 540

type Open = (detail: FigureDetail) => void

export type PageProps = {
  content: ReportContent
  page: ReportContentPage
  number: number
  total: number
  /** Marked as a draft on every page (FR-048). */
  draft?: boolean
  version?: number
  issuedOn?: string | null
  /** The logo the edition's pages have. */
  logo?: string
  /** On a phone: under each other at the phone's own size, instead of the PDF's proportions. */
  stacked?: boolean
  /** Opens what stands behind a figure. */
  onOpen?: Open
  /** In the editor: goes to the field of the words that were pressed. */
  onWords?: (words: "message" | "body") => void
  /** A small picture of the page, beside something that names it: it has no address of its own. */
  picture?: boolean
  className?: string
}

/**
 * One page of an edition, for the editor, the reader and full screen. It shows the content
 * document and nothing else: no figure is worked out, rounded or compared here. A page whose
 * rows need more room than the PDF's grows, where the PDF goes on to another page.
 */
export function ReportPageView({ content, page, number, total, draft = false, version = 1, issuedOn, logo, stacked = false, onOpen, onWords, picture = false, className }: PageProps) {
  const heading = picture ? undefined : `report-page-${page.id}`
  // Words alone take the page; words about a component stand beside it.
  const bodyBeside = page.body && !stacked && page.component !== "text" && hasRoomBeside(page)
  const component = <PageComponent content={content} page={page} stacked={stacked} onOpen={onOpen} />
  const words = page.body && <Paragraphs text={page.body.text} className={page.component === "text" ? "max-w-3xl text-title font-normal" : "text-body"} />
  const body =
    words && onWords ? (
      // The words stay text to read and select; pressing them goes to their field.
      <div title="Change the text" className="-mx-2 -my-1 cursor-text rounded-box px-2 py-1 hover:bg-muted" onClick={() => onWords("body")}>
        {words}
      </div>
    ) : (
      words
    )
  const message = page.message?.text ?? <span className="text-muted-foreground">No message yet</span>
  return (
    <article
      aria-labelledby={heading}
      data-slot={picture ? "report-page-picture" : "report-page"}
      data-component={page.component}
      className={cn("flex min-w-0 flex-col bg-card text-card-foreground", stacked ? "gap-3 p-4" : "gap-4 px-12 pt-6 pb-4", className)}
      style={stacked ? undefined : { width: PAGE_WIDTH, minHeight: PAGE_HEIGHT }}
    >
      <header className="flex min-h-8 items-center gap-3 text-meta">
        <p className="min-w-0 flex-1 text-muted-foreground">
          <span className="font-semibold text-foreground">{content.title}</span>{" "}
          <span>
            {content.period.label}
            {content.compared && `, compared with ${content.compared.label}`}
            {version > 1 && ` · version ${version}`}
          </span>
          {content.subtitle && number === 1 && <span className="block">{content.subtitle}</span>}
        </p>
        {draft && <span className="font-semibold text-destructive">Draft</span>}
        {logo && content.logo ? (
          // A logo is made for paper: on a dark page it keeps a light ground.
          <img src={logo} alt={content.organization} className="max-h-8 max-w-40 object-contain dark:rounded-xs dark:bg-foreground dark:p-1" />
        ) : (
          <span className="font-semibold">{content.organization}</span>
        )}
      </header>
      <h2 id={heading} className={cn("text-balance", stacked ? "text-title" : "text-display")}>
        {onWords ? (
          <button type="button" title="Change the message" className="-mx-2 -my-1 cursor-text rounded-box px-2 py-1 text-left text-balance outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50" onClick={() => onWords("message")}>
            {message}
          </button>
        ) : (
          message
        )}
      </h2>
      <div className={cn("flex min-h-0 flex-1 gap-8", !bodyBeside && "flex-col gap-4")}>
        {page.component !== "text" && <div className="flex min-w-0 flex-1 flex-col">{component}</div>}
        {body && <div className={cn(bodyBeside && "w-56 shrink-0 border-l pl-4")}>{body}</div>}
      </div>
      <footer className="flex justify-between gap-4 border-t pt-2 text-meta text-muted-foreground">
        <span>
          {content.organization}
          {draft ? " · Draft, not issued" : issuedOn ? ` · Issued on ${longDay(today(content.timezone, new Date(issuedOn)))}` : ""}
        </span>
        <span className="shrink-0 tabular-nums">
          Page {number} of {total}
        </span>
      </footer>
    </article>
  )
}

/** A table with several columns, or a doughnut beside its rows, needs the width; its explanation goes under it. */
function hasRoomBeside(page: ReportContentPage) {
  if ((page.body?.text.length ?? 0) > 420) return false
  if (page.component === "comparison") return page.comparison.columns.length === 1 && !page.comparison.shares && !page.comparison.rows.some((row) => row.cells[0]?.target)
  return page.component !== "about" && !(page.component === "figures" && page.figures.length === 3)
}

const Paragraphs = ({ text, className }: { text: string; className?: string }) => <p className={cn("whitespace-pre-line wrap-anywhere", className)}>{text}</p>

/** Draws a page at the width there is, as a drawing is made smaller: nothing on it moves. */
export function FittedPage({ stacked, children, className }: { stacked: boolean; children: ReactNode; className?: string }) {
  const outer = useRef<HTMLDivElement>(null)
  const inner = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState({ scale: 1, height: PAGE_HEIGHT })
  useLayoutEffect(() => {
    if (stacked || !outer.current || !inner.current) return
    const measure = () => {
      const scale = outer.current!.clientWidth / PAGE_WIDTH
      const height = inner.current!.offsetHeight * scale
      setFit((before) => (Math.abs(before.scale - scale) < 0.001 && Math.abs(before.height - height) < 0.5 ? before : { scale, height }))
    }
    const observer = new ResizeObserver(measure)
    observer.observe(outer.current)
    observer.observe(inner.current)
    measure()
    return () => observer.disconnect()
  }, [stacked])
  if (stacked) return <div className={className}>{children}</div>
  return (
    <div ref={outer} className={cn("overflow-hidden", className)} style={{ height: fit.height }}>
      <div ref={inner} className="origin-top-left" style={{ width: PAGE_WIDTH, transform: `scale(${fit.scale})` }}>
        {children}
      </div>
    </div>
  )
}

function PageComponent({ content, page, stacked, onOpen }: { content: ReportContent; page: ReportContentPage; stacked: boolean; onOpen?: Open }) {
  switch (page.component) {
    case "figures":
      return <Figures figures={page.figures} stacked={stacked} onOpen={onOpen} />
    case "comparison":
      return page.comparison.shares ? <Shares content={content} comparison={page.comparison} stacked={stacked} onOpen={onOpen} /> : <Rows content={content} comparison={page.comparison} stacked={stacked} onOpen={onOpen} />
    case "trend":
      return <Trend content={content} trend={page.trend} stacked={stacked} />
    case "times":
      return <Times content={content} times={page.times} stacked={stacked} />
    case "alerts":
      return <Alerts content={content} alerts={page.alerts} />
    case "actions":
      return <Actions page={page} />
    case "about":
      return <About page={page} content={content} stacked={stacked} />
    default:
      return null
  }
}

/* Words that several components share. */

const upper = (text: string) => text.charAt(0).toUpperCase() + text.slice(1)

/** Better or worse in a word with its sign, so that nothing depends on the colour. */
function Verdict({ verdict }: { verdict: ReportVerdict | null }) {
  if (!verdict) return null
  return <span className={cn("font-semibold whitespace-nowrap", verdict === "better" ? "text-success" : "text-destructive")}>{verdict === "better" ? "✓ Better" : "! Worse"}</span>
}

function Target({ target, whole = false }: { target: ReportShownTarget; whole?: boolean }) {
  return (
    <span className={cn(target.met === true && "font-semibold text-success", target.met === false && "font-semibold text-destructive", target.met === null && "text-muted-foreground")}>
      {target.difference_text}
      {whole && `, which is ${target.text}`}
    </span>
  )
}

const Star = () => (
  <span title="A note on this figure stands on the last page">
    <span aria-hidden> *</span>
    <span className="sr-only">, with a note on the last page</span>
  </span>
)
const SeeNotes = () => <p className="pt-2 text-meta text-muted-foreground">* A note on this figure stands on the last page.</p>

/** A table with few rows gives them more height, so that it is read from across a room and fills its page. */
const roomy = (rows: number, stacked: boolean) => !stacked && rows <= 6 && "[&_tbody_td]:py-2.5 [&_tbody_th]:py-2.5"

const None = ({ message }: { message: string }) => <p className="rounded-box bg-sunken px-4 py-8 text-center text-muted-foreground">{message}</p>

/* The components. */

function Figures({ figures, stacked, onOpen }: { figures: ReportShownFigure[]; stacked: boolean; onOpen?: Open }) {
  const across = stacked || figures.length === 1 ? "grid-cols-1" : figures.length === 3 ? "grid-cols-3" : "grid-cols-2"
  return (
    <ul className={cn("grid flex-1 gap-4", !stacked && "auto-rows-fr", across)}>
      {figures.map((figure) => {
        const name = figure.of.name ? `${figure.label} · ${figure.of.name}` : figure.label
        return (
          <li key={figure.id} className="relative flex max-h-52 min-w-0 flex-col gap-1 rounded-box bg-sunken p-4 text-meta text-muted-foreground has-focus-visible:ring-3 has-focus-visible:ring-ring/50">
            <h3 className="line-clamp-2 text-body font-semibold text-foreground">
              {onOpen ? (
                // The whole card opens it; the name says what.
                <button type="button" className="text-left outline-none after:absolute after:inset-0 after:cursor-pointer hover:underline" onClick={() => onOpen({ kind: "figure", figure })}>
                  {name}
                </button>
              ) : (
                name
              )}
            </h3>
            <p className={cn(figure.problem ? "text-title text-muted-foreground" : "text-display text-foreground", "wrap-anywhere tabular-nums")}>
              {figure.text}
              {figure.marks.length > 0 && <Star />}
            </p>
            {figure.difference_text && (
              <p className="text-body text-foreground">
                {upper(figure.difference_text)} <Verdict verdict={figure.verdict} />
              </p>
            )}
            {figure.target && (
              <p>
                <Target target={figure.target} whole />
              </p>
            )}
            {figure.compared_text && <p>{figure.compared_text}</p>}
            {figure.per_day && (
              <p>
                {figure.per_day.text}
                {figure.per_day.difference_text && `, ${figure.per_day.difference_text}`}
              </p>
            )}
            {figure.price && <p>{figure.price}</p>}
          </li>
        )
      })}
    </ul>
  )
}

function Keys({ items }: { items: { label: string; look: "bar" | "compared" | "target" | "was" | "was-not" | "unknown" }[] }) {
  const looks = {
    bar: "bg-series-1",
    compared: "border border-muted-foreground bg-muted",
    target: "w-0.5 rounded-none bg-foreground",
    was: "bg-series-1",
    "was-not": "border bg-sunken",
    unknown: "border border-dashed border-muted-foreground",
  }
  return (
    <ul className="flex flex-wrap gap-x-5 gap-y-1 pb-2 text-meta text-muted-foreground">
      {items.map((item) => (
        <li key={item.look} className="flex items-center gap-1.5">
          <ColorMark className={looks[item.look]} />
          {item.label}
        </li>
      ))}
    </ul>
  )
}

function CellValue({ cell }: { cell: ReportCell | null }) {
  if (!cell) return <span className="text-muted-foreground">–<span className="sr-only">Not in this column</span></span>
  return (
    <span className={cn(cell.problem && "text-muted-foreground")}>
      {cell.text}
      {cell.marks.length > 0 && <Star />}
    </span>
  )
}

const headOf = (column: ReportShownComparison["columns"][number]) => (column.unit ? `${column.label}, ${column.unit}` : column.label)
const cellsOf = (comparison: ReportShownComparison) => [...comparison.rows.map((row) => row.cells), ...(comparison.combined ? [comparison.combined.cells] : [])]

/** Whether a column has changes and targets, which a page of one or two figures writes beside the value. */
const writes = (comparison: ReportShownComparison, i: number) => ({
  change: cellsOf(comparison).some((cells) => cells[i]?.difference_text),
  target: cellsOf(comparison).some((cells) => cells[i]?.target),
})

const Change = ({ cell }: { cell: ReportCell | null }) =>
  cell?.difference_text ? (
    <span className="text-meta text-muted-foreground">
      {cell.difference_text} <Verdict verdict={cell.verdict} />
    </span>
  ) : null

/** The value, change and target of a cell under each other. */
const Together = ({ cell }: { cell: ReportCell | null }) => (
  <span className="flex flex-col items-end">
    <CellValue cell={cell} />
    <Change cell={cell} />
    {cell?.target && (
      <span className="text-meta">
        <Target target={cell.target} />
      </span>
    )}
  </span>
)

function Rows({ content, comparison, stacked, onOpen }: { content: ReportContent; comparison: ReportShownComparison; stacked: boolean; onOpen?: Open }) {
  const [opened, toggle] = useOpened()
  const bars = comparison.bars
  const together = stacked || comparison.columns.length > 2
  const columns = comparison.columns.map((_, i) => writes(comparison, i))
  const barred = (has: (cell: ReportCell) => unknown) => bars && comparison.rows.some((row) => row.cells[bars.column] && has(row.cells[bars.column]!))
  const cells = (list: (ReportCell | null)[]) =>
    comparison.columns.map((column, i) =>
      together ? (
        <TableCell key={i} className="text-right tabular-nums">
          <Together cell={list[i]} />
        </TableCell>
      ) : (
        [
          <TableCell key={`${i} value`} className="text-right tabular-nums">
            <CellValue cell={list[i]} />
          </TableCell>,
          columns[i].change && (
            <TableCell key={`${i} change`} className="text-right tabular-nums">
              <Change cell={list[i]} />
            </TableCell>
          ),
          columns[i].target && (
            <TableCell key={`${i} target`} className="text-right text-meta tabular-nums">
              {list[i]?.target && <Target target={list[i]!.target!} />}
            </TableCell>
          ),
        ]
      ),
    )
  const shown = comparison.rows.reduce((sum, row, i) => sum + 1 + (opened.includes(i) ? row.devices.length : 0), comparison.combined ? 1 : 0)
  const bar = (list: (ReportCell | null)[]) => {
    const cell = bars && list[bars.column]
    return bars && !stacked && <TableCell className="w-2/5">{cell && <Bar value={cell.value} compared={cell.compared_value} target={cell.target?.value} lowest={bars.lowest} highest={bars.highest} />}</TableCell>
  }
  return (
    <div>
      {bars && !stacked && (
        <Keys
          items={[
            { label: `${comparison.columns[bars.column].label}, ${content.period.label}`, look: "bar" },
            ...(content.compared && barred((cell) => cell.compared_value !== null) ? [{ label: content.compared.label, look: "compared" as const }] : []),
            ...(barred((cell) => cell.target) ? [{ label: "Target", look: "target" as const }] : []),
          ]}
        />
      )}
      <Table className={cn("text-body", roomy(shown, stacked))}>
        <caption className="sr-only">{comparison.described}</caption>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            {/* The bars and columns leave room for names, which else break between any two letters. */}
            <TableHead scope="col" className={cn(!stacked && "min-w-36")}>
              <span className="sr-only">Name</span>
            </TableHead>
            {bars && !stacked && (
              <TableHead>
                <span className="sr-only">Bars</span>
              </TableHead>
            )}
            {comparison.columns.map((column, i) =>
              together ? (
                <TableHead key={i} scope="col" className="text-right whitespace-normal">
                  {headOf(column)}
                </TableHead>
              ) : (
                [
                  <TableHead key={`${i} value`} scope="col" className="text-right">
                    {headOf(column)}
                  </TableHead>,
                  columns[i].change && (
                    <TableHead key={`${i} change`} scope="col" className="text-right">
                      Change
                    </TableHead>
                  ),
                  columns[i].target && (
                    <TableHead key={`${i} target`} scope="col" className="text-right">
                      Against its target
                    </TableHead>
                  ),
                ]
              ),
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {comparison.rows.map((row, i) => {
            const isOpen = opened.includes(i)
            return [
              <TableRow key={i} className="hover:bg-transparent">
                <th scope="row" className="px-2 py-1 text-left font-normal wrap-anywhere">
                  <span className="flex items-center gap-1">
                    {row.devices.length > 0 && <Opener name={row.name} open={isOpen} onToggle={() => toggle(i)} />}
                    <RowName name={row.name} onOpen={onOpen && (() => onOpen({ kind: "row", name: row.name, group: row.group, columns: comparison.columns, cells: row.cells }))} />
                  </span>
                </th>
                {bar(row.cells)}
                {cells(row.cells)}
              </TableRow>,
              ...(isOpen
                ? row.devices.map((device) => (
                    <TableRow key={device.device_uuid} className="bg-sunken hover:bg-sunken">
                      <th scope="row" className="py-1 pr-2 pl-8 text-left font-normal wrap-anywhere">
                        <RowName name={device.name} onOpen={onOpen && (() => onOpen({ kind: "row", name: device.name, group: null, reading: device.reading, columns: comparison.columns, cells: device.cells }))} />
                      </th>
                      {bar(device.cells)}
                      {cells(device.cells)}
                    </TableRow>
                  ))
                : []),
            ]
          })}
          {comparison.combined && (
            <TableRow className="border-t-2 border-foreground/60 font-semibold hover:bg-transparent">
              <th scope="row" className="px-2 py-1 text-left">
                {comparison.combined.name}
              </th>
              {bars && !stacked && <TableCell />}
              {cells(comparison.combined.cells)}
            </TableRow>
          )}
        </TableBody>
      </Table>
      {comparison.rows.some((row) => row.cells.some((cell) => cell?.marks.length)) && <SeeNotes />}
    </div>
  )
}

/** Which groups are open to their devices, also while presenting. */
function useOpened() {
  const [opened, setOpened] = useState<number[]>([])
  return [opened, (row: number) => setOpened((before) => (before.includes(row) ? before.filter((one) => one !== row) : [...before, row]))] as const
}

const Opener = ({ name, open, onToggle }: { name: string; open: boolean; onToggle: () => void }) => (
  <button
    type="button"
    aria-expanded={open}
    aria-label={`Devices of ${name}`}
    className="tap-target -ml-1 rounded-sm p-0.5 outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50 max-md:p-2"
    onClick={onToggle}
  >
    {open ? <ChevronDownIcon className="size-4" /> : <ChevronRightIcon className="size-4" />}
  </button>
)

const RowName = ({ name, onOpen }: { name: string; onOpen?: () => void }) =>
  onOpen ? (
    <button type="button" className="tap-target rounded-xs text-left outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50 max-md:min-h-9" onClick={onOpen}>
      {name}
    </button>
  ) : (
    <span>{name}</span>
  )

function Shares({ comparison, stacked, onOpen }: { content: ReportContent; comparison: ReportShownComparison; stacked: boolean; onOpen?: Open }) {
  const shares = comparison.shares!
  const { rows, order } = sharesOf(comparison)
  const drawn = shares.parts.length > 0
  const [opened, toggle] = useOpened()
  const { change, target } = writes(comparison, 0)
  const line = (cells: (ReportCell | null)[]) => (
    <>
      <TableCell className="text-right tabular-nums">
        <CellValue cell={cells[0]} />
      </TableCell>
      {(change || target) && (
        <TableCell className="text-right tabular-nums">
          <span className="flex flex-col items-end">
            <Change cell={cells[0]} />
            {cells[0]?.target && (
              <span className="text-meta">
                <Target target={cells[0].target} />
              </span>
            )}
          </span>
        </TableCell>
      )}
    </>
  )
  return (
    <div className={cn("flex flex-1 gap-8", stacked && "flex-col gap-4")}>
      {drawn && <SharesChart comparison={comparison} className={cn("shrink-0", stacked ? "h-72 w-full" : "h-90 w-90")} />}
      <div className="min-w-0 flex-1">
        <Table className="text-body">
          <caption className="sr-only">{comparison.described}</caption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">
                <span className="sr-only">Name</span>
              </TableHead>
              <TableHead scope="col" className="text-right">
                Share
              </TableHead>
              <TableHead scope="col" className="text-right whitespace-normal">
                {headOf(comparison.columns[0])}
              </TableHead>
              {(change || target) && (
                <TableHead scope="col" className="text-right">
                  {change ? "Change" : "Against its target"}
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {order.map((i) => {
              const row = comparison.rows[i]
              const isOpen = opened.includes(i)
              return [
                <TableRow key={i} className="hover:bg-transparent">
                  <th scope="row" className="px-2 py-1 text-left font-normal wrap-anywhere">
                    <span className="flex items-center gap-2">
                      {rows.has(i) ? <ColorMark color={rows.get(i)!.color} /> : <ColorMark className="bg-transparent" />}
                      {row.devices.length > 0 && <Opener name={row.name} open={isOpen} onToggle={() => toggle(i)} />}
                      <RowName name={row.name} onOpen={onOpen && (() => onOpen({ kind: "row", name: row.name, group: row.group, columns: comparison.columns, cells: row.cells, share: rows.get(i)?.text }))} />
                    </span>
                  </th>
                  <TableCell className="text-right font-semibold tabular-nums">{rows.get(i)?.text ?? <span className="font-normal text-muted-foreground">–</span>}</TableCell>
                  {line(row.cells)}
                </TableRow>,
                ...(isOpen
                  ? row.devices.map((device) => (
                      <TableRow key={device.device_uuid} className="bg-sunken hover:bg-sunken">
                        <th scope="row" className="py-1 pr-2 pl-10 text-left font-normal wrap-anywhere">
                          <RowName name={device.name} onOpen={onOpen && (() => onOpen({ kind: "row", name: device.name, group: null, reading: device.reading, columns: comparison.columns, cells: device.cells }))} />
                        </th>
                        <TableCell />
                        {line(device.cells)}
                      </TableRow>
                    ))
                  : []),
              ]
            })}
            {comparison.combined && (
              <TableRow className="border-t-2 border-foreground/60 font-semibold hover:bg-transparent">
                <th scope="row" className="px-2 py-1 text-left">
                  {comparison.combined.name}
                </th>
                <TableCell className="text-right tabular-nums">{drawn && "100%"}</TableCell>
                {line(comparison.combined.cells)}
              </TableRow>
            )}
          </TableBody>
        </Table>
        <div className="flex flex-col gap-1 pt-2 text-meta text-muted-foreground">
          {shares.others && <p>The last part is the smallest ones together, {shares.others.text}.</p>}
          {drawn && shares.left_out.length > 0 && <p>Shares are of the ones with readings. Without: {shares.left_out.join(", ")}.</p>}
          {comparison.rows.some((row) => row.cells[0]?.marks.length) && <p>* A note on this figure stands on the last page.</p>}
        </div>
      </div>
    </div>
  )
}

const BUCKETS = { "1h": " an hour", "1d": " a day", "1w": " a week" }

function Trend({ content, trend, stacked }: { content: ReportContent; trend: Extract<ReportContentPage, { component: "trend" }>["trend"]; stacked: boolean }) {
  return (
    <div className="flex flex-1 flex-col gap-2">
      <h3 className="text-body font-semibold">
        {trend.label}
        {trend.unit && `, ${trend.unit}`}
        {trend.bucket && BUCKETS[trend.bucket]}
      </h3>
      {trend.problem || !trend.axis ? (
        <None message={trend.problem?.message ?? "No readings"} />
      ) : (
        <>
          <TrendKeys content={content} trend={trend} />
          <TrendChart content={content} trend={trend} className={cn("w-full flex-1", stacked ? "h-64 flex-none" : "min-h-72")} />
          <p className="sr-only">{trend.described}</p>
          {trend.marks.length > 0 && <SeeNotes />}
        </>
      )}
    </div>
  )
}

function Times({ content, times, stacked }: { content: ReportContent; times: Extract<ReportContentPage, { component: "times" }>["times"]; stacked: boolean }) {
  const compares = content.compared !== null && times.rows.some((row) => row.compared_text !== null)
  const targeted = Boolean(times.combined?.target) || times.rows.some((row) => row.target)
  const drawn = times.rows.filter((row) => row.spans?.length)
  const [from, to] = [dayStart(content.period.starts_on, content.timezone), dayStart(content.period.ends_on, content.timezone, 1)]
  const zone = new Intl.DateTimeFormat("en-GB", { timeZone: content.timezone, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
  return (
    <div>
      <h3 className="pb-1 text-body font-semibold">{times.label}</h3>
      <Table className={cn("text-body", roomy(times.rows.length + (times.combined ? 1 : 0) + (drawn.length ? 2 * drawn.length : 0), stacked))}>
        <caption className="sr-only">{times.described}</caption>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col" className={cn(!stacked && "min-w-36")}>
              <span className="sr-only">Name</span>
            </TableHead>
            {!stacked && (
              <TableHead>
                <span className="sr-only">Bars</span>
              </TableHead>
            )}
            <TableHead scope="col" className="text-right">
              {content.period.label}
            </TableHead>
            {compares && (
              <TableHead scope="col" className="text-right">
                {content.compared!.label}
              </TableHead>
            )}
            {targeted && (
              <TableHead scope="col" className="text-right">
                Against its target
              </TableHead>
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {times.rows.map((row, i) => (
            <TableRow key={i} className="hover:bg-transparent">
              <th scope="row" className="px-2 py-1 text-left font-normal wrap-anywhere">
                {row.name}
              </th>
              {!stacked && (
                <TableCell className={targeted ? "w-1/3" : "w-2/5"}>
                  <Bar value={row.value} compared={row.compared_value} target={row.target?.value} lowest={0} highest={times.highest} />
                </TableCell>
              )}
              <TableCell className={cn("text-right tabular-nums", row.problem ? "text-muted-foreground" : "font-semibold")}>
                {row.text}
                {row.marks.length > 0 && <Star />}
              </TableCell>
              {compares && <TableCell className="text-right text-muted-foreground tabular-nums">{row.compared_text}</TableCell>}
              {targeted && <TableCell className="text-right text-meta">{row.target && <Target target={row.target} />}</TableCell>}
            </TableRow>
          ))}
          {times.combined && (
            <TableRow className="border-t-2 border-foreground/60 font-semibold hover:bg-transparent">
              <th scope="row" className="px-2 py-1 text-left">
                All together
              </th>
              {!stacked && <TableCell />}
              <TableCell className="text-right tabular-nums">{times.combined.text}</TableCell>
              {compares && <TableCell className="text-right tabular-nums">{times.combined.compared_text}</TableCell>}
              {targeted && <TableCell className="text-right text-meta">{times.combined.target && <Target target={times.combined.target} />}</TableCell>}
            </TableRow>
          )}
        </TableBody>
      </Table>
      {times.rows.some((row) => row.marks.length > 0) && <SeeNotes />}
      {drawn.length > 0 && (
        <section className="pt-5">
          <h3 className="pb-1 text-body font-semibold">When</h3>
          <Keys
            items={[
              { label: times.label, look: "was" },
              { label: "Not so", look: "was-not" },
              ...(drawn.some((row) => row.spans!.some(([, , so]) => so === null)) ? [{ label: "No readings", look: "unknown" as const }] : []),
            ]}
          />
          <ul className="flex flex-col gap-2">
            {drawn.map((row) => (
                <li key={row.name} className={cn("flex items-center gap-3", stacked && "flex-col items-stretch gap-1")}>
                  <span className={cn("wrap-anywhere", !stacked && "w-36 shrink-0")}>{row.name}</span>
                  <span aria-hidden className="relative h-5 flex-1 overflow-hidden rounded-xs border bg-sunken">
                    {row.spans!.map(([start, end, so]) => {
                      const left = part(Date.parse(start), from, to)
                      return so === false ? null : (
                        <span
                          key={start}
                          title={`${zone.format(new Date(start))} to ${zone.format(new Date(end))}${so === null ? ", no readings" : ""}`}
                          className={cn("absolute inset-y-0 min-w-px", so ? "bg-series-1" : "border-x border-dashed border-muted-foreground bg-card")}
                          style={{ left: `${left}%`, width: `${part(Date.parse(end), from, to) - left}%` }}
                        />
                      )
                    })}
                  </span>
                </li>
            ))}
          </ul>
          <p aria-hidden className={cn("flex justify-between pt-1 text-meta text-muted-foreground", !stacked && "pl-39")}>
            <span>{longDay(content.period.starts_on)}</span>
            <span>{longDay(content.period.ends_on)}</span>
          </p>
        </section>
      )}
    </div>
  )
}

function Alerts({ content, alerts }: { content: ReportContent; alerts: Extract<ReportContentPage, { component: "alerts" }>["alerts"] }) {
  if (alerts.problem) return <None message={alerts.problem.message} />
  const compares = content.compared !== null && alerts.groups.some((group) => group.compared_count !== null)
  const began = new Intl.DateTimeFormat("en-GB", { timeZone: content.timezone, day: "numeric", month: "long", hour: "2-digit", minute: "2-digit" })
  return (
    <div className="flex flex-col gap-4">
      <p className="flex items-center gap-3">
        <span className="text-display tabular-nums">{alerts.count}</span>
        <span>
          <span className="block font-semibold">
            {alerts.count === 1 ? "alert" : "alerts"}, {content.period.label}
          </span>
          {alerts.compared_count !== null && content.compared && (
            <span className="block text-meta text-muted-foreground">
              {alerts.compared_count}, {content.compared.label}
            </span>
          )}
        </span>
      </p>
      {alerts.groups.length > 0 && (
        <Table className="text-body">
          <caption className="sr-only">Alerts by group</caption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">Where</TableHead>
              <TableHead scope="col" className="text-right">
                Alerts
              </TableHead>
              {compares && (
                <TableHead scope="col" className="text-right">
                  Before
                </TableHead>
              )}
              <TableHead scope="col">The longest</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {alerts.groups.map((group) => (
              <TableRow key={group.name} className="hover:bg-transparent">
                <th scope="row" className="px-2 py-1 text-left font-normal">
                  {group.name}
                </th>
                <TableCell className="text-right font-semibold tabular-nums">{group.count}</TableCell>
                {compares && <TableCell className="text-right tabular-nums">{group.compared_count}</TableCell>}
                <TableCell className="whitespace-normal">{group.longest}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {alerts.listed.length > 0 && (
        <Table className="text-body">
          <caption className="sr-only">Alerts one by one</caption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">Severity</TableHead>
              <TableHead scope="col">Alert</TableHead>
              <TableHead scope="col">Began</TableHead>
              <TableHead scope="col">Lasted</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {alerts.listed.map((alert) => (
              <TableRow key={alert.uuid} className="hover:bg-transparent">
                <TableCell>
                  <StatusMark tone={alert.severity}>{upper(alert.severity)}</StatusMark>
                </TableCell>
                <th scope="row" className="px-2 py-1 text-left font-normal wrap-anywhere">
                  {alert.name}
                </th>
                <TableCell>{began.format(new Date(alert.started_at))}</TableCell>
                <TableCell>
                  {alert.lasted_text}
                  {alert.active_at_end && <span className="block text-meta text-muted-foreground">still active at the end</span>}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {alerts.listed.length > 0 && !alerts.shown_all && (
        <p className="text-meta text-muted-foreground">
          {alerts.listed.length} of the {alerts.count} alerts are listed.
        </p>
      )}
    </div>
  )
}

function Actions({ page }: { page: Extract<ReportContentPage, { component: "actions" }> }) {
  return (
    <div className="flex flex-col gap-5">
      {page.actions.length > 0 && (
        <Table className="text-body">
          <caption className="sr-only">Actions</caption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">What</TableHead>
              <TableHead scope="col">Who</TableHead>
              <TableHead scope="col">By</TableHead>
              <TableHead scope="col">State</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.actions.map((action) => (
              <TableRow key={action.id} className="hover:bg-transparent">
                <th scope="row" className="px-2 py-1.5 text-left font-normal wrap-anywhere">
                  {action.what}
                  {action.note && <span className="block text-meta text-muted-foreground">{action.note}</span>}
                </th>
                <TableCell>{action.who}</TableCell>
                <TableCell>{action.by_date && longDay(action.by_date)}</TableCell>
                <TableCell className={cn(action.state === "open" && "font-semibold")}>{action.state === "done" ? "✓ Done" : "Open"}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {page.decision && (
        <div className="rounded-box border-l-4 border-l-primary bg-sunken px-5 py-4">
          <h3 className="text-meta text-muted-foreground">Decision needed</h3>
          <p className="text-title wrap-anywhere">{page.decision}</p>
        </div>
      )}
      {page.actions.length === 0 && !page.decision && <None message="No actions yet" />}
    </div>
  )
}

const percent = (value: number | null) => (value === null || value === 0 ? "No readings" : `${value.toFixed(1)}%`)

function About({ page, content, stacked }: { page: Extract<ReportContentPage, { component: "about" }>; content: ReportContent; stacked: boolean }) {
  const compares = content.compared !== null && page.devices.some((device) => device.compared_covered_percent !== null)
  const grouped = page.devices.some((device) => device.group)
  return (
    <div className="flex flex-col gap-5">
      <section>
        <h3 className="pb-1 text-body font-semibold">How complete the readings are</h3>
        <Table className="text-body">
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">Devices of</TableHead>
              <TableHead scope="col" className="text-right">
                Devices
              </TableHead>
              <TableHead scope="col" className="text-right whitespace-normal">
                Readings for at least
              </TableHead>
              <TableHead scope="col">The least complete</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.coverage.map((one) => (
              <TableRow key={one.name} className="hover:bg-transparent">
                <th scope="row" className="px-2 py-1 text-left font-normal">
                  {one.name}
                </th>
                <TableCell className="text-right tabular-nums">{one.devices}</TableCell>
                <TableCell className="text-right tabular-nums">{percent(one.lowest_covered_percent)}</TableCell>
                <TableCell className="whitespace-normal">{one.lowest_device}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </section>
      {page.notes.length > 0 && (
        <section>
          <h3 className="pb-1 text-body font-semibold">What to know</h3>
          <ul className="flex list-disc flex-col gap-1 pl-5">
            {page.notes.map((note) => (
              <li key={note.message}>{note.message}</li>
            ))}
          </ul>
        </section>
      )}
      <details className="group/devices">
        <summary className="w-fit cursor-pointer rounded-xs text-body font-semibold outline-none focus-visible:ring-3 focus-visible:ring-ring/50 max-md:py-2">Every device, {page.devices.length}</summary>
        <Table className="mt-1 text-body">
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col">Device</TableHead>
              {!stacked && <TableHead scope="col">Reading</TableHead>}
              {grouped && !stacked && <TableHead scope="col">Group</TableHead>}
              <TableHead scope="col" className="text-right">
                {content.period.label}
              </TableHead>
              {compares && (
                <TableHead scope="col" className="text-right">
                  {content.compared!.label}
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.devices.map((device, i) => (
              <TableRow key={i} className="hover:bg-transparent">
                <th scope="row" className="px-2 py-1 text-left font-normal wrap-anywhere">
                  {device.device}
                  {stacked && <span className="block text-meta text-muted-foreground">{device.reading}</span>}
                </th>
                {!stacked && <TableCell>{device.reading}</TableCell>}
                {grouped && !stacked && <TableCell>{device.group}</TableCell>}
                <TableCell className="text-right tabular-nums">{percent(device.covered_percent)}</TableCell>
                {compares && <TableCell className="text-right tabular-nums">{percent(device.compared_covered_percent)}</TableCell>}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </details>
    </div>
  )
}
