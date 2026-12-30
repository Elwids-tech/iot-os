import type {
  AssistantDashboardProposal,
  AssistantReportProposal,
  AssistantThresholdsProposal,
  AssistantDetail,
  AssistantEvidence,
  AssistantMessageInput,
  AssistantProposal,
  AssistantSubject,
  AssistantSubjectKind,
} from "@iot-os/api-client"
import type { NodeType, Workflow } from "@iot-os/workflow-editor"
import { draftSignature } from "../automation/assistant-draft"
import type { EvidenceTarget } from "../automation/execution-evidence"

/*
 * What a message is about. The person chooses it by starting a task, or it follows the
 * page they are on; either way it is shown in the message box, where it can be removed.
 */

export type WorkKind = NonNullable<AssistantMessageInput["work"]>["kind"]
/** Work a message is about, and its name in the message box. */
export type Work = { kind: WorkKind; uuid?: string; label: string }
/** What a question is about, which the server reads for itself. */
export type Evidence = { value: AssistantEvidence; label: string }

/** The automation in the open editor, as it is on the canvas. */
export type OpenEditor = {
  /** The saved automation's, once there is one. */
  uuid?: string
  name: string
  graph: Workflow
  revision?: number
  registry: NodeType[]
  /** While it loads or saves. */
  disabled: boolean
  /** Puts a graph on the canvas, which Undo takes back. */
  apply: (graph: Workflow) => void
  showEvidence: (target: EvidenceTarget) => void
}

type AnyProposal = AssistantProposal | AssistantDashboardProposal | AssistantReportProposal | AssistantThresholdsProposal

const forDashboard = (proposal: AnyProposal): proposal is AssistantDashboardProposal =>
  proposal.section === "dashboard_change" || proposal.section === "dashboard_panels"

const forReport = (proposal: AnyProposal): proposal is AssistantReportProposal => proposal.section === "report_change"

const forThresholds = (proposal: AnyProposal): proposal is AssistantThresholdsProposal => proposal.section === "thresholds"

/** The proposals for a profile or an automation: a dashboard's, a report's and thresholds are saved and shown in their own way. */
export const draftProposals = (detail: AssistantDetail | null | undefined) =>
  detail?.proposals.filter((proposal): proposal is AssistantProposal => !forDashboard(proposal) && !forReport(proposal) && !forThresholds(proposal)) ?? []

export const dashboardProposals = (detail: AssistantDetail | null | undefined) => detail?.proposals.filter(forDashboard) ?? []

export const reportProposals = (detail: AssistantDetail | null | undefined) => detail?.proposals.filter(forReport) ?? []

export const thresholdProposals = (detail: AssistantDetail | null | undefined) => detail?.proposals.filter(forThresholds) ?? []

export const kindLabels: Record<AssistantSubjectKind, string> = {
  general: "Question",
  profile: "Device profile",
  onboarding: "Onboarding",
  automation: "Automation",
  dashboard: "Dashboard",
  report: "Report",
}

/** The kind of work a listed conversation last did, from the name the list has for it. */
export const kindOfScope = (scope: string): AssistantSubjectKind =>
  scope === "help" ? "general" : (scope as AssistantSubjectKind)

const usedAt = (subject: AssistantSubject) => (subject.last_used_at ? Date.parse(subject.last_used_at) : 0)

/** What the conversation holds, longest ago first. */
export const subjectsInOrder = (detail: Pick<AssistantDetail, "subjects"> | null) =>
  [...(detail?.subjects ?? [])].sort((a, b) => usedAt(a) - usedAt(b))

/** What the last message was about: a reply names it before the list of subjects does. */
export function latestSubject(detail: Pick<AssistantDetail, "subjects" | "runs"> | null): AssistantSubject | undefined {
  const named = detail?.runs.at(-1)?.subject_id
  return detail?.subjects.find((subject) => subject.id === named) ?? subjectsInOrder(detail).at(-1)
}

/** The work of the page's own kind: a device's setup on an adapter's page, a profile on its page. */
export function pageWork(pathname: string): Omit<Work, "label"> | null {
  const [, root, , section, resource] = pathname.split("/")
  if (root !== "organizations") return null
  if (section === "device-adapters") return { kind: "onboarding", uuid: resource && resource !== "new" ? resource : undefined }
  if (section === "devices" && resource === "onboard") return { kind: "onboarding" }
  if (section === "device-profiles" && resource) return { kind: "profile", uuid: resource }
  return null
}

/**
 * Whether a message sent from the page is about the page's own item. A setup in progress
 * leads through other pages, such as the one that publishes its profile, and stays what the
 * conversation is about on them.
 */
export function followsPage(work: Omit<Work, "label">, latest: AssistantSubject | undefined) {
  if (!latest || latest.removed || !latest.allowed) return true
  if (latest.kind === "onboarding")
    return work.kind === "onboarding" && !!work.uuid && !!latest.target && latest.target.uuid !== work.uuid
  if (latest.kind === work.kind) return !!work.uuid && !!latest.target && latest.target.uuid !== work.uuid
  return true
}

/** A blank automation, which a proposal made without an editor starts from. */
export const blankWorkflow: Workflow = { schema_version: "automation-workflow.v2", bindings: [], nodes: [], edges: [] }

export type AutomationTarget = { name: string; workflow: Workflow } | null | undefined

/** Whether the editor's draft is no longer the one a proposal was made for. */
export function draftMoved(before: AutomationTarget, editor: Pick<OpenEditor, "name" | "graph">) {
  if (!before?.workflow) return editor.graph.nodes.length > 0
  return draftSignature(before.name, before.workflow) !== draftSignature(editor.name, editor.graph)
}

/** When a conversation was last used, as the heading its group stands under. */
export function dayGroup(updatedAt: string, now = new Date()) {
  const midnight = (day: Date) => new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime()
  // Rounded, since a day the clocks change is not 24 hours long.
  const days = Math.round((midnight(now) - midnight(new Date(updatedAt))) / 86_400_000)
  return days <= 0 ? "Today" : days === 1 ? "Yesterday" : days < 7 ? "Earlier this week" : "Older"
}
