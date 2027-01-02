import type { ReactNode } from "react"
import type { ReportCell, ReportContent, ReportShownComparison, ReportShownFigure } from "@iot-os/api-client"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { notesOn } from "./model"

/** A figure or a row that was opened, as the page has it. */
export type FigureDetail =
  | { kind: "figure"; figure: ReportShownFigure }
  | { kind: "row"; name: string; group: string | null; reading?: string | null; columns: ReportShownComparison["columns"]; cells: (ReportCell | null)[]; share?: string }

const Line = ({ name, children }: { name: string; children: ReactNode }) =>
  children ? (
    <div className="flex justify-between gap-4 border-b py-2 last:border-0">
      <dt className="shrink-0 text-muted-foreground">{name}</dt>
      <dd className="text-right wrap-anywhere tabular-nums">{children}</dd>
    </div>
  ) : null

const percent = (value: number | null) => (value === null ? null : value === 0 ? "No readings" : `Readings for ${value.toFixed(1)}% of the time`)
const verdicts = { better: "Better", worse: "Worse" }

/**
 * What stands behind a figure (FR-009, FR-011): its devices, reading, periods, limit, target and
 * how complete the readings are, all from the edition itself, so it works while presenting offline.
 */
export function FigureDetails({ content, detail, onClose }: { content: ReportContent; detail: FigureDetail | null; onClose: () => void }) {
  const about = content.pages.find((page) => page.component === "about")
  const devices = about?.component === "about" ? about.devices : []
  const notes = about?.component === "about" ? about.notes : []
  let title = ""
  let shown: ReactNode = null
  let behind: typeof devices = []
  let marks: string[] = []
  let measures: string[] = []
  // An edition issued before its readings named their measures shows all of them.
  const ofThem = (list: typeof devices) => list.filter((device) => !device.measures || device.measures.some((measure) => measures.includes(measure)))
  if (detail?.kind === "figure") {
    const { figure } = detail
    title = `${figure.label} · ${figure.of.name}`
    marks = figure.marks
    measures = [figure.measure]
    // A figure of all devices, of a group, or of one.
    behind = figure.of.reading
      ? devices.filter((device) => device.device === figure.of.name && device.reading === figure.of.reading)
      : ofThem(devices.some((device) => device.group === figure.of.name) ? devices.filter((device) => device.group === figure.of.name) : devices)
    shown = (
      <dl className="text-body">
        <Line name={content.period.label}>{figure.text}</Line>
        {content.compared && <Line name={content.compared.label}>{figure.compared_text}</Line>}
        <Line name="Difference">
          {figure.difference_text}
          {figure.verdict && `, ${verdicts[figure.verdict].toLowerCase()}`}
        </Line>
        <Line name="For each day">{figure.per_day && [figure.per_day.text, figure.per_day.compared_text].filter(Boolean).join(", ")}</Line>
        <Line name="Target">{figure.target && `${figure.target.text}, ${figure.target.difference_text}`}</Line>
        <Line name="Limit">{figure.limit?.text}</Line>
        <Line name="Price">{figure.price}</Line>
        <Line name="Devices">{String(figure.of.devices)}</Line>
        <Line name="Reading">{figure.of.reading}</Line>
        <Line name={content.period.label}>{percent(figure.covered_percent)}</Line>
        {content.compared && <Line name={content.compared.label}>{percent(figure.compared_covered_percent)}</Line>}
      </dl>
    )
  } else if (detail?.kind === "row") {
    title = detail.name
    marks = detail.cells.flatMap((cell) => cell?.marks ?? [])
    measures = detail.columns.map((column) => column.measure)
    behind = ofThem(devices.some((device) => device.group === detail.name) ? devices.filter((device) => device.group === detail.name) : devices.filter((device) => device.device === detail.name))
    shown = detail.columns.map((column, i) => {
      const cell = detail.cells[i]
      return (
        <section key={i}>
          <h3 className="text-heading">{column.unit ? `${column.label}, ${column.unit}` : column.label}</h3>
          <dl className="text-body">
            <Line name={content.period.label}>{cell?.text ?? "Not in this column"}</Line>
            <Line name="Share">{detail.share}</Line>
            {content.compared && (
              <Line name={`Against ${content.compared.label}`}>
                {cell?.difference_text}
                {cell?.verdict && `, ${verdicts[cell.verdict].toLowerCase()}`}
              </Line>
            )}
            <Line name="Target">{cell?.target && `${cell.target.text}, ${cell.target.difference_text}`}</Line>
            <Line name="Limit">{column.limit?.text}</Line>
            <Line name="Price">{column.price}</Line>
          </dl>
        </section>
      )
    })
  }
  const said = notesOn(notes, marks, measures, behind.map((device) => device.device))
  return (
    <Sheet open={detail !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 overflow-y-auto sm:max-w-md">
        <SheetHeader>
          <SheetTitle className="pr-8 wrap-anywhere">{title}</SheetTitle>
          <SheetDescription>What stands behind this figure, in {content.timezone} time.</SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-5 p-4 pt-0">
          {shown}
          {said.length > 0 && (
            <section>
              <h3 className="text-heading">What to know</h3>
              <ul className="flex list-disc flex-col gap-1 pl-5 text-body">
                {said.map((note) => (
                  <li key={note.message}>{note.message}</li>
                ))}
              </ul>
            </section>
          )}
          {behind.length > 0 && (
            <section>
              <h3 className="text-heading">Devices and readings</h3>
              <ul className="text-body">
                {behind.map((device, i) => (
                  <li key={i} className="flex justify-between gap-4 border-b py-2 last:border-0">
                    <span className="wrap-anywhere">
                      {device.device}
                      <span className="block text-meta text-muted-foreground">{device.reading}</span>
                    </span>
                    <span className="shrink-0 tabular-nums">{device.covered_percent ? `${device.covered_percent.toFixed(1)}%` : "No readings"}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
