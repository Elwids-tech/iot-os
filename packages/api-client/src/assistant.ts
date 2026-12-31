import type { DeviceProfileCapabilities } from "./index"
import type { FirmwareRole } from "./firmware"

export type AssistantSection =
  | "identity"
  | "parameters"
  | "groups"
  | "calculations"
export type AssistantValue =
  | null
  | string
  | number
  | boolean
  | AssistantValue[]
  | { [key: string]: AssistantValue }
export type AssistantChange = {
  operation: "upsert" | "remove"
  uuid?: string | null
  values: Record<string, AssistantValue>
}
export type AssistantSource = {
  id: string
  name: string
  mime: string
  size: number
  pages: number | null
}
export type AssistantQuestion = {
  id: string
  prompt: string
  required: boolean
  options: string[]
}
export type AssistantAnswer = { id: string; answer: string }
export type AssistantSaved = {
  profile_uuid: string
  profile_name: string
  draft_revision: number
}
export type AssistantProposal = {
  id: string
  section: AssistantSection
  summary: string
  status: "pending" | "superseded" | "dismissed" | "approved" | "applied"
  draft_revision: number | null
  content_hash: string
  changes: AssistantChange[]
  before: Record<string, AssistantValue>
  evidence: {
    field: string
    /** user_stated: said in the conversation; user_confirmed: confirmed in a review. */
    origin: "user_stated" | "user_confirmed" | "source" | "suggested" | "unresolved"
    source_id?: string
    location?: string
    note?: string
  }[]
  diagnostics: {
    code: string
    message: string
    pointer?: string
    blocking?: boolean
  }[]
  result: AssistantSaved | null
  /** Orders proposal cards between messages; cards without it go last. */
  created_at?: string
  /** The work it belongs to. */
  subject_id?: string
}
/** Who can open a dashboard, other than the person: everyone in the organization, or these. */
export type AssistantAudience = { everyone: boolean; people: string[]; roles: string[] }
/** The dashboard as it would be, while the draft waits. */
export type AssistantDashboardDocument = Pick<import("./dashboards").Dashboard, "name" | "widgets" | "layouts" | "defaults"> &
  Partial<Pick<import("./dashboards").Dashboard, "folder" | "tags">>
/** What a draft does to a dashboard. `uuid` is null for a new one: its result names it once it is saved. */
export type AssistantDashboardChange = {
  dashboard: { uuid: string | null; name: string }
  renamed: boolean
  panels: {
    change: "added" | "changed" | "removed"
    id: string
    type: import("./dashboards").DashboardWidget["type"]
    title: string
    /** Which parts of a changed panel differ, such as "ranges". */
    what?: string[]
  }[]
  /** What else differs: "name", "period", "refresh", "timezone", "folder", "tags" or "places". */
  other?: string[]
  /** Parts of what was asked for that no panel shows. */
  left_out: string[]
  document?: AssistantDashboardDocument
}
export type AssistantDashboardSaved = { dashboard_uuid: string; name: string; revision: number; created: boolean }
/** Panels for the editor: how they become, how the changed ones were, and the ids of the removed. */
export type AssistantPanelChanges = {
  widgets: import("./dashboards").DashboardWidget[]
  before?: import("./dashboards").DashboardWidget[] | null
  removed?: string[] | null
}
/**
 * A dashboard drafted in the conversation, or a change to one (`dashboard_change`), which the
 * person saves or discards, or panels for the one open in its editor (`dashboard_panels`).
 * `changes` is an empty list once the person may no longer open the dashboard.
 */
export type AssistantDashboardProposal = Omit<AssistantProposal, "section" | "changes" | "before" | "evidence" | "diagnostics" | "result"> &
  (
    | {
        section: "dashboard_change"
        changes: (AssistantDashboardChange & { audience?: AssistantAudience }) | []
        result: AssistantDashboardSaved | null
      }
    | {
        section: "dashboard_panels"
        changes: (AssistantDashboardChange & AssistantPanelChanges) | []
        result: { dashboard_uuid: string; panels: import("./dashboards").DashboardWidget[] } | null
      }
  )
/** One thing a draft really changes in a report. */
export type AssistantReportDifference = {
  change: "added" | "changed" | "removed"
  what: "report" | "period" | "measure" | "group" | "target" | "page" | "words"
  id?: string
  name?: string
  /** The parts that differ. */
  fields?: string[]
}
/** What a draft does to a report. `uuid` is null for a new one: its result names it once it is saved. */
export type AssistantReportChange = {
  report: { uuid: string | null; title: string }
  starts_on: string
  ends_on: string
  changes: AssistantReportDifference[]
  /** Parts of what was asked for that no page shows. */
  left_out: string[]
  /** Sentences left out because nobody gave their number. Older drafts have `null` when there are none. */
  sentences_left_out: { page_id: string; field: "message" | "body" | "decision" | "actions"; sentence: string }[] | null
  /** The report as it would be, while the draft waits. */
  document?: {
    definition: import("./reports").ReportDefinition
    texts?: import("./reports").ReportTexts
    /** Why these readers need each page, by its id. */
    reasons?: Record<string, string>
    /** Its figures: `reportPreview`. */
    calculation_uuid: string
  }
}
export type AssistantReportSaved = {
  report_uuid: string
  edition_uuid: string
  name: string
  revision: number
  created: boolean
  /** Whether it is a new period of a report that was there. */
  prepared?: boolean
}
/** A management report drafted in the conversation, or a change to one, which the person saves or discards (spec 046). */
export type AssistantReportProposal = Omit<AssistantProposal, "section" | "changes" | "before" | "evidence" | "diagnostics" | "result"> & {
  section: "report_change"
  changes: AssistantReportChange | []
  result: AssistantReportSaved | null
}
/** One reading's thresholds as the assistant proposes them (spec 048 story 8). */
export type AssistantThresholds = {
  profile: { uuid: string; name: string; devices: number }
  /** The device the person spoke of; `null` when the proposal is about the profile. */
  device: { uuid: string; name: string } | null
  /** Set when they said whether it is that device alone or all of its profile. */
  applies_to: "device" | "profile" | null
  parameter: { uuid: string; key: string; label: string; unit: string | null; kind: "numeric" | "values" }
  definition: import("./thresholds").ThresholdDefinition
  /** What the values come from. */
  basis: string
  current: {
    profile: import("./thresholds").ThresholdDefinition | null
    device: import("./thresholds").ThresholdDefinition | null
  }
}
/**
 * Thresholds proposed in the conversation, which the person saves or discards. `changes` is
 * an empty list once the person may no longer see what it was about.
 */
export type AssistantThresholdsProposal = Omit<AssistantProposal, "section" | "changes" | "before" | "evidence" | "diagnostics" | "result"> & {
  section: "thresholds"
  changes: { items: AssistantThresholds[] } | []
  result: { saved: { profile_uuid: string; parameter_uuid: string; device_uuid: string | null }[] } | null
}
/** What the person wanted and no panel does, for them to edit and send. */
export type AssistantFeatureRequest = {
  category: "cross_device_total" | "grouping" | "ranking" | "formula" | "custom_visualization" | "sharing_or_kiosk" | "other"
  title: string
  body: string
}
export type AssistantRun = {
  id: string
  request_id: string
  status:
    | "queued"
    | "running"
    | "awaiting_approval"
    | "completed"
    | "failed"
    | "cancelled"
  prompt: string
  /** The person's own agent whose call this was, over MCP. Absent for the assistant's replies. */
  agent?: string
  answer: string | null
  source_ids: string[]
  usage: Record<string, number> | null
  cost_usd: number
  error_code: string | null
  error_message: string | null
  created_at: string
  /** What the reply worked on, of a message sent with an `AssistantPageContext`. */
  subject_id?: string
  subject_kind?: AssistantSubjectKind
  page_context?: AssistantKeptPageContext
  used?: AssistantUsed[]
  /** Figures of the answer that match nothing the platform calculated. */
  unconfirmed?: string[]
  feature_request?: AssistantFeatureRequest | null
  /** A tour of the guides the answer offers, or null. */
  tour?: import("./help").HelpTour | null
  /** The recorded evaluation it explains. */
  execution?: AssistantExecution | null
  /** Of a reply about using the portal: the page it was asked on, and the guides it read. */
  help_context?: { key: string; title: string } | null
  help_answer?: import("./help").HelpAnswer | null
}
/** What a reply read of an evaluation: references only, so an answer can link to them. */
export type AssistantExecution = {
  workflow_uuid: string
  evaluation_id: string
  captured_at: string
  at: string
  generation: number
  draft_revision: number
  trace_truncated: boolean
  steps: { node_id: string; node_type: string }[]
  actions: { id: string; node_id?: string | null }[]
}
export type AssistantConversation = {
  id: string
  title: string
  profile_uuid: string | null
  profile_name: string | null
  updated_at: string
}
/** What a conversation works on; it can hold several (spec 045). */
export type AssistantSubjectKind = "general" | "profile" | "onboarding" | "automation" | "dashboard" | "report"
/** The work a person can start; dashboards and reports are drafted in a general conversation. */
export type AssistantWorkKind = Exclude<AssistantSubjectKind, "dashboard" | "report">
export type AssistantSubject = {
  id: string
  kind: AssistantSubjectKind
  target: { uuid: string; name: string } | null
  /** The target was deleted, as opposed to none chosen yet. */
  removed: boolean
  /** Whether the person may still use it. When not, `target` and `state` are null. */
  allowed: boolean
  state: OnboardingState | null
  last_used_at: string | null
}
/** A row of the one list of conversations, whatever they are about. */
export type AssistantConversationRow = AssistantConversation & {
  scope: "profile" | "automation" | "help" | "onboarding" | "dashboard" | "report"
  adapter_uuid: string | null
  workflow_uuid: string | null
}
export type AssistantConversationPage = {
  data: AssistantConversationRow[]
  meta: { per_page: number; next_cursor: string | null }
}
export type AssistantConversationFilters = {
  /** Words in the title or a message. */
  query?: string
  subject_kind?: AssistantSubjectKind
  /** Needs `subject_kind`. */
  subject_uuid?: string
  cursor?: string
}
/** A firmware starter the assistant offered as a card (spec 027 US5); the person's press downloads it. */
export type FirmwareOffer = {
  profile_uuid: string
  target: string
  role: FirmwareRole
  at: string
}
export type AssistantDetail = AssistantConversation & {
  runs: AssistantRun[]
  sources: AssistantSource[]
  proposals: (AssistantProposal | AssistantDashboardProposal | AssistantReportProposal | AssistantThresholdsProposal)[]
  /** Left out when no onboarding is in the conversation. */
  adapter_proposals?: OnboardingProposal[]
  onboarding_state: OnboardingState | null
  cursor: number
  share_page: boolean
  subjects: AssistantSubject[]
  /** The charts and tables of its replies, in order. */
  views?: AssistantView[]
}
/** When a chart covers: fixed, or ending now. `previous`: the period just before is drawn too. */
export type AssistantViewPeriod = { from: string; to: string; previous?: boolean } | { preset: "1h" | "6h" | "24h" | "7d" | "30d" }
/** What a comparison's table reads. Series name their own period when one reading's periods are compared. */
export type AssistantComparisonDefinition = {
  series: { device_uuid: string; device_name: string; parameter_uuid: string; label: string; from?: string; to?: string }[]
  limit: number | null
  /** The assistant chose the limit: the person never named it. */
  limit_assumed: boolean
  bucket: Exclude<import("./devices").CounterBucket, "15m"> | null
}
/** What the groups below a reply are of (spec 046 US8): places, devices, readings, figure and periods. */
export type AssistantGroupsDefinition = Required<Pick<import("./devices").GroupFiguresQuery, "within" | "by" | "level" | "figure" | "readings" | "limit" | "count_together">> & {
  /** The assistant chose the limit: the person never named it. */
  limit_assumed: boolean
  compared: { from: string; to: string } | null
  /** False for a figure of now, whose period is the moment it was asked for. */
  timed: boolean
  draw: "bars" | "doughnut" | "table"
}
/**
 * A chart or table a reply shows (spec 045): what it is of, never a reading. The definition
 * is null once the person may not open a device it uses, or the device is gone.
 */
export type AssistantView = {
  id: string
  run_id: string
  title: string
  created_at: string
  period: AssistantViewPeriod
} & (
  | { kind: "panel"; definition: import("./dashboards").DashboardWidget | null }
  | { kind: "comparison"; definition: AssistantComparisonDefinition | null }
  | { kind: "groups"; definition: AssistantGroupsDefinition | null }
)
export type AssistantEvent = {
  id: number
  run_id: string | null
  type: string
  payload: {
    delta?: string
    status?: AssistantRun["status"]
    proposal_id?: string
    questions?: AssistantQuestion[]
    message?: string
    /** `subject`: what the reply works on, when it is chosen or changes. `view`: a chart or table it shows. */
    id?: string
    kind?: AssistantSubjectKind
    /** `dashboard`: one that was saved, as this version. */
    uuid?: string
    revision?: number
    created?: boolean
    /** `tool`: one that starts, and what it does in words for people. */
    name?: string
    label?: string
  }
}
export type AssistantThing = {
  kind: "device" | "gateway" | "profile" | "adapter" | "automation" | "alert" | "dashboard" | "entity" | "report"
  uuid: string
}
export type AssistantNamedThing = AssistantThing & { name: string }
type AssistantPageView<Thing> = {
  item?: Thing | null
  /** At most 20; `selected_total` says how many there are. */
  selected?: Thing[] | null
  selected_total?: number | null
  range?: { from?: string | null; to?: string | null; preset?: string | null } | null
  /** At most 10, with values of at most 120 characters. */
  filters?: Record<string, string> | null
  /** What the person added to the message, at most 10. Sent even when the page is not shared. */
  mentions?: Thing[] | null
  /** The open dashboard has changes that are not saved. */
  editing?: boolean | null
  /** What this portal can show beside the conversation: the assistant drafts a report only with `reports`. */
  can_show?: "reports"[] | null
}
/** Where a message is sent from. What the person may not open is left out by the server. */
export type AssistantPageContext = AssistantPageView<AssistantThing> & { page: string }
/** The same as it was kept with the reply, with the names of things. */
export type AssistantKeptPageContext = AssistantPageView<AssistantNamedThing> & {
  page: { key: string; title: string }
}
/** What a reply looked up, for the person to see. Never a value. */
export type AssistantUsed = {
  tool: string
  /** At most 20; `devices_total` says how many there were. */
  devices?: { uuid: string; name: string }[]
  devices_total?: number
  reading?: { uuid: string; name: string | null; unit: string | null }
  from?: string
  to?: string
  kind?: "history" | "increase" | "number" | "counter" | "state"
  points?: number
  bucket?: string | null
}
/** Whether stored readings, states and alerts may go to the AI provider (ADR-068). */
export type AssistantReadings = { enabled: boolean; may_change: boolean }
/** What a message asks about; the server reads it itself. */
export type AssistantEvidence =
  | { kind: "execution"; id: number }
  | { kind: "capture"; capture_uuid: string; message_id: string }
/** A message to the assistant that covers every kind of work (spec 045). */
export type AssistantMessageInput = {
  request_id: string
  text: string
  page_context: AssistantPageContext
  source_ids?: string[]
  answers?: AssistantAnswer[]
  /** The work the person chose; without a UUID, something new. */
  work?: { kind: AssistantWorkKind; uuid?: string | null }
  /** The subject `answers` belong to. */
  subject_id?: string
  /** The automation in the open editor. */
  draft?: { name: string; workflow: unknown; draft_revision: number | null }
  evidence?: AssistantEvidence
}
/** Whether the assistant answers here, and which kinds of work it may do for the person. */
export type AssistantAvailability = {
  enabled: boolean
  provider: AssistantProviderRef
  kinds: Record<AssistantWorkKind, boolean>
  readings: AssistantReadings
  supported_extensions: string[]
  max_file_bytes: number
}
/** The AI provider replies come from, so screens can say where content is sent. */
export type AssistantProviderRef = { id: string; label: string }
export type AssistantSettings = {
  enabled: boolean
  provider: AssistantProviderRef
  capabilities: DeviceProfileCapabilities
  supported_extensions: string[]
  max_file_bytes: number
  schema: Record<string, unknown>
}
export type AssistantPreviewInput = Pick<
  AssistantProposal,
  "section" | "summary" | "changes" | "evidence"
>

/** A selectable model and its price in USD per million tokens (spec 010). */
export type AssistantModelOption = {
  id: string
  label: string
  input_usd_per_million: number
  output_usd_per_million: number
}
export type AssistantKeySource = "saved" | "environment"
export type AssistantProviderOption = {
  id: string
  label: string
  default_model: string
  models: AssistantModelOption[]
  /** Where the provider's key comes from; the key itself is never returned. */
  key: { source: AssistantKeySource | null; last_four: string | null; updated_at: string | null }
}
/** The admin AI assistant page, for super administrators. */
export type AssistantAdminSettings = {
  enabled: boolean
  help_enabled: boolean
  configured: boolean
  provider: string
  model: string
  daily_budget_usd: number
  run_budget_usd: number
  sources: { provider: AssistantKeySource; daily_budget_usd: AssistantKeySource; run_budget_usd: AssistantKeySource }
  revision: number
  updated_at: string | null
  today: { spent_usd: number; reserved_usd: number }
  providers: AssistantProviderOption[]
}
export type AssistantAdminSettingsInput = {
  provider: string
  model: string
  daily_budget_usd: number | null
  run_budget_usd: number | null
  revision: number
  /** A new key for the chosen provider; omit to keep the current one. */
  api_key?: string
}
export type AssistantConnectionTest = { ok: boolean; latency_ms: number | null; error: string | null }

/** A device onboarding assistant proposal (spec 020): reuse or create an adapter, or change its draft. */
export type OnboardingProposal = {
  uuid: string
  kind: "reuse" | "create" | "change"
  name: string | null
  artifact_uuid: string | null
  code: string | null
  source: Record<string, unknown> | null
  fixtures: Record<string, unknown>[] | null
  /** Saved samples a change removes when applied, so new ones fit the adapter's limit of 10. */
  removed_fixtures?: Record<string, unknown>[] | null
  summary: string
  evidence: { origin: string; source_id?: string; location?: string; note?: string }[]
  content_hash: string
  draft_revision: number | null
  status: "pending" | "applied" | "rejected"
  adapter_uuid: string | null
  adapter_name: string | null
  created_at: string | null
  subject_id?: string
}
export type OnboardingState = {
  questions?: AssistantQuestion[]
  answers?: AssistantAnswer[]
  path?: "direct" | "gateway" | "adapter" | null
  source_type?: "platform" | "vendor" | "webhook" | "poll" | null
  next_step?: { step: "credentials" | "secret" | "test" | "deploy" | "activate" | "cursor"; message: string; adapter_uuid: string; at: string } | null
  last_fetch?: { adapter_uuid: string; status: number | null; record_count: number; next_cursor: string | null; error: string | null; at: string } | null
  firmware_offer?: FirmwareOffer | null
}
export type OnboardingConversation = {
  id: string
  title: string
  scope: "onboarding"
  adapter_uuid: string | null
  profile_uuid: string | null
  profile_name: string | null
  updated_at: string
}
export type OnboardingDetail = OnboardingConversation & {
  runs: AssistantRun[]
  sources: AssistantSource[]
  proposals: AssistantProposal[]
  adapter_proposals: OnboardingProposal[]
  onboarding_state: OnboardingState | null
  cursor: number
}
