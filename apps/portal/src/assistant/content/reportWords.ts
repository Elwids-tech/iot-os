import type { AssistantReportChange, AssistantReportDifference, AssistantReportProposal } from "@iot-os/api-client"
import { COMPONENTS, periodLabel } from "../../reports/model"
import { list } from "./draftWords"

/* What a draft of a report does, in words (spec 046 US2). */

export type ReportDraft = AssistantReportProposal & { changes: AssistantReportChange & { document: NonNullable<AssistantReportChange["document"]> } }

/** Whether it waits, with the report as it would be. */
export const reportWaits = (proposal: AssistantReportProposal): proposal is ReportDraft =>
  proposal.status === "pending" && !Array.isArray(proposal.changes) && Boolean(proposal.changes.document)

/** The parts by the names the server gives them. What is not here is a setting. */
const parts: Record<string, string> = {
  title: "the title",
  subtitle: "the subtitle",
  audience: "who it is for",
  timezone: "the time zone",
  comparison: "the period it is compared with",
  "order of the pages": "the order of the pages",
  message: "message",
  explanation: "explanation",
  actions: "actions",
  decision: "decision",
  marked_day: "marked day",
  alerts: "alerts it lists",
  component: "kind of page",
  items: "figures",
  columns: "figures",
  figure: "figure",
  measure: "measure",
  series: "lines",
  bucket: "step of the chart",
  compared: "the period before beside it",
  draw: "kind of chart",
  rows: "rows",
  order_by: "order of the rows",
  of: "devices",
  show: "what is counted",
  readings: "devices",
  device_uuids: "devices",
  name: "name",
  limit: "limit",
  price: "price",
  value: "value",
}
const named = (fields: string[] | undefined) => (fields?.length ? list([...new Set(fields.map((one) => parts[one] ?? "settings"))]) : "")

const verbs = {
  will: { added: "Add", changed: "Change", removed: "Remove", cover: "Cover", prepare: "Prepare" },
  did: { added: "Added", changed: "Changed", removed: "Removed", cover: "Covers", prepare: "Prepared" },
}

/** Each thing a change does, one line each: a page's words and settings are one thing. */
export function reportChangeInWords(change: AssistantReportChange, tense: keyof typeof verbs = "will"): { key: string; text: string }[] {
  const say = verbs[tense]
  const pages = change.document?.definition.pages ?? []
  const pageName = ({ id, name = "" }: AssistantReportDifference) => {
    const at = pages.findIndex((page) => page.id === id)
    const component = COMPONENTS[name as keyof typeof COMPONENTS]?.name
    return [at >= 0 ? `page ${at + 1}` : "the page", component].filter(Boolean).join(", ")
  }
  const ofPage = (one: AssistantReportDifference) => one.what === "page" || one.what === "words"
  const lines: { key: string; text: string }[] = []
  for (const one of change.changes) {
    const key = `${ofPage(one) ? "page" : one.what} ${one.id ?? ""}`
    if (ofPage(one)) {
      if (lines.some((line) => line.key === key)) continue
      const same = change.changes.filter((other) => ofPage(other) && other.id === one.id)
      const whole = same.find((other) => other.change !== "changed")
      const what = whole ? "" : named(same.flatMap((other) => other.fields ?? []))
      lines.push({ key, text: `${say[whole?.change ?? "changed"]} ${pageName(one)}${what && `: ${what}`}` })
    } else if (one.what === "period") lines.push({ key, text: `${one.change === "added" ? say.prepare : say.cover} ${periodLabel(change)}` })
    else if (one.what === "report") {
      if (one.change === "changed") lines.push({ key: `${key}${one.fields}`, text: `${say.changed} ${named(one.fields)}` })
    } else {
      const what = one.change === "changed" ? named(one.fields) : ""
      lines.push({ key, text: `${say[one.change]} the ${one.what} ${one.name ?? ""}${what && `: ${what}`}` })
    }
  }
  return lines
}

/** Whether it is a new period of a saved report. */
export const prepares = (change: AssistantReportChange) => change.report.uuid !== null && change.changes.some((one) => one.what === "period" && one.change === "added")

/** The pages of a new report: what each says, or what it is. */
export const pagesInWords = ({ document }: AssistantReportChange) =>
  (document?.definition.pages ?? []).filter((page) => page.component !== "about").map((page) => ({ key: page.id, text: document?.texts?.[page.id]?.message?.text || COMPONENTS[page.component].name }))
