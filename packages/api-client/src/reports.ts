import type { DashboardAccessInput, DashboardAccessSettings, DashboardShareTarget } from "./dashboards"

/**
 * Management reports (spec 046, ADR-083): a report says what to show as pages of one component
 * each, and an edition holds one period of it. No page has a value of its own: the platform
 * calculates every figure.
 */
export type ReportCapabilities = { view: boolean; create: boolean; manage: boolean }

export type ReportPerson = { user_id: number; name: string }

/** Devices of a measure: a group, or one device. `null` where it is used stands for all. */
export type ReportOf = { group: string } | { device: string }

/** Who set something. An AI's stays marked until a person confirms it: by saving it without the mark. */
export type ReportSetBy = "agent" | "assistant"

export type ReportMeasure = {
  id: string
  name: string
  /** One for each device, all of one kind and one unit. */
  readings: { device_uuid: string; parameter_uuid: string }[]
  /** Only for a number. */
  limit: { value: number; set_by: "person" | "agent" | "assistant" } | null
  /** Only for a counter: what one unit costs. */
  price: { amount: number; currency: string; set_by?: ReportSetBy } | null
}

export type ReportGroup = { id: string; name: string; device_uuids: string[] }

/** `dates` are two chosen days, at most a year apart. */
export type ReportPeriodUnit = "day" | "week" | "month" | "quarter" | "year" | "dates"

/** The period before, or the same one a year earlier. `week_before` is for a day: the same weekday. */
export type ReportComparison = "previous" | "week_before" | "year_before" | "none"

export type ReportTarget = {
  measure: string
  figure: string
  /** `null` for all devices of the measure. */
  group: string | null
  /** `null` to say only which way is better. */
  value: number | null
  better: "lower" | "higher"
  /** The length of period the value was typed for. */
  for: ReportPeriodUnit
  /** With `dates`: for how many days a total or a cost was typed. */
  for_days?: number
  set_by?: ReportSetBy
}

/** `label` is `null` for the platform's own words. */
export type ReportFigure = { measure: string; figure: string; of: ReportOf | null; label: string | null }

export type ReportComponent =
  | { component: "figures"; items: ReportFigure[] }
  | {
      component: "comparison"
      draw: "bars" | "doughnut" | "pie"
      rows: "groups" | "devices"
      columns: { measure: string; figure: string; label: string | null }[]
      /** A column from 0, `target` for the furthest from its target, or `null` for the order given. */
      order_by: number | "target" | null
      combined: boolean
      print_devices: boolean
    }
  | { component: "trend"; measure: string; series: (ReportOf | null)[]; bucket: "1h" | "1d" | "1w"; compared: boolean }
  | { component: "times"; measure: string; figure: string; rows: "groups" | "devices"; of: ReportOf | null; when: boolean }
  | { component: "alerts"; of: ReportOf | null; show: "list" | "groups"; most: number }
  | { component: "text" | "actions" | "about" }

export type ReportPage = { id: string } & ReportComponent

/** What lasts from one period to the next. */
export type ReportDefinition = {
  title: string
  subtitle: string | null
  audience: string | null
  /** `null` for the zone the devices share, else the organization's. */
  timezone: string | null
  period: { unit: ReportPeriodUnit; comparison: ReportComparison }
  measures: ReportMeasure[]
  groups: ReportGroup[]
  targets: ReportTarget[]
  /** The page about the data is always last. */
  pages: ReportPage[]
}

export type ReportText = {
  text: string
  by: "person" | "platform" | "assistant" | "agent"
  /** The figures it was written from; `null` for a person's. */
  based_on: Record<string, unknown> | null
  /** The numbers of an agent's text that match no figure. */
  unmatched: { text: string; confirmed_by: number | null }[]
}

export type ReportAction = {
  id: string
  what: string
  who: string | null
  by_date: string | null
  state: "open" | "done"
  note: string | null
  set_by?: ReportSetBy
}

export type ReportPageTexts = {
  message: ReportText | null
  body: ReportText | null
  /** For a page of actions. */
  actions?: ReportAction[]
  decision?: string
  decision_by?: ReportSetBy
  /** For a trend: the day from which its bars are drawn stronger. */
  marked_day?: string
  /** For a page of alerts: the alerts chosen for it. */
  listed?: string[]
}

/** By the id of the page. */
export type ReportTexts = Record<string, ReportPageTexts>

/** Texts as they are saved: only the words of a text are read. */
export type ReportTextsInput = Record<
  string,
  Omit<Partial<ReportPageTexts>, "message" | "body"> & { message?: { text: string } | null; body?: { text: string } | null }
>

export type ReportEdition = {
  uuid: string
  state: "draft" | "issued"
  version: number
  /** The first and the last day, both included. */
  starts_on: string
  ends_on: string
  timezone: string
  /** Whether a later version of the same period was issued. */
  replaced: boolean
  issued_at: string | null
  issued_by: ReportPerson | null
  updated_at: string
  /** Whether a schedule issued it without review. */
  automatic: boolean
  /** Why a draft that should have been sent by itself waits. */
  held: ReportHeld | null
}

/** Why a draft waits for a person. */
export type ReportHeld = { code: string; message: string }

/** How far the figures of a draft are: `done` of `of` readings are there. */
export type ReportCalculation = {
  uuid: string
  status: "queued" | "running" | "ready" | "failed"
  done: number
  of: number
  finished_at: string | null
}

/** Why a draft cannot be issued, or what to read before it is. */
export type ReportRemark = { code: string; page_id: string | null; message: string }

/** Issues what was looked at: the draft's `revision` and its calculation. `accept` has the codes of the warnings that were shown. */
export type ReportIssueInput = { revision: number; calculation_uuid: string; accept?: string[] }

/** Why a draft was not issued: `blocks` to put right, or `warnings` to accept. */
export type ReportIssueRefusal = { message: string; blocks?: ReportRemark[]; warnings?: ReportRemark[] }

/** An edition opened. */
export type ReportOpenEdition = ReportEdition & {
  /** The report's, which a save of the draft names. */
  revision: number
  texts: ReportTexts
  /** `null` before the figures were asked for. */
  calculation: ReportCalculation | null
  /** What the pages show, as far as it is read. `null` when `figures_hidden`. */
  content: ReportContent | null
  /** What keeps the draft from being issued. */
  blocks: ReportRemark[]
  /** What to read before issuing it. */
  warnings: ReportRemark[]
  /** `null` for a correction, for an issued edition, and when nothing was written. */
  for_reference: ReportReference | null
  /** Whether the person may not see devices, and so no figures. */
  figures_hidden: boolean
}

/** The texts of the period before, beside a draft of a new one. They are in no document. */
export type ReportReference = {
  uuid: string
  starts_on: string
  ends_on: string
  /** By the id of the page. */
  texts: Record<string, { message: string | null; body: string | null; decision: string | null }>
}

/** What the signed-in person may do with a report, beyond reading its issued editions. */
export type ReportAbilities = { edit: boolean; share: boolean; delete: boolean; /** Have it prepared by itself, which is done as them. */ schedule: boolean }

/** The day after a period on which its draft is prepared. The last two are for a daily report: the days it is about. */
export type ReportScheduleDay = "first_day" | "first_working_day" | "before_meeting" | "every_day" | "monday_to_friday"

/** A day of every month, such as the second Thursday, and how long before it. */
export type ReportMeeting = {
  week: "first" | "second" | "third" | "fourth" | "last"
  weekday: "monday" | "tuesday" | "wednesday" | "thursday" | "friday" | "saturday" | "sunday"
  working_days_before: number
}

export type ReportScheduleInput = { day: ReportScheduleDay; /** `08:00`, in the report's time zone. */ at_time: string; meeting?: ReportMeeting; /** Issues and sends without review; refused until a person issued an edition. */ automatic?: boolean }

/** A period that will be prepared, and when. */
export type ReportUpcoming = { starts_on: string; ends_on: string; at: string; /** Whether the day before the meeting is one before the period is over. */ early: boolean }

export type ReportSchedule = {
  day: ReportScheduleDay
  meeting: ReportMeeting | null
  at_time: string
  timezone: string
  /** It is prepared as this person, who gets the emails. */
  owner: ReportPerson | null
  /** The next three, none while paused. */
  upcoming: ReportUpcoming[]
  /** Why nothing is prepared until somebody saves the schedule again. */
  paused: { code: "drafts" | "owner"; message: string } | null
  /** Whether editions are issued and sent without review. */
  automatic: boolean
}

/** Somebody who gets a report by email: a member, or an address. */
export type ReportRecipient = {
  user: ReportPerson | null
  email: string | null
  /** They stopped these emails themselves. */
  stopped: boolean
  /** `false` for a member who may not open the report, and for an address while the organization sends to members only. */
  reached: boolean
}
export type ReportRecipients = { recipients: ReportRecipient[]; /** Whether people without an account may be sent a PDF. */ outside: boolean }
export type ReportRecipientInput = { user_id: number } | { email: string }

/** What became of one person's email. */
export type ReportDelivery = {
  user: ReportPerson | null
  email: string | null
  /** `uncertain` may have gone out, so it is not repeated. */
  status: "queued" | "sent" | "failed" | "uncertain"
  error: "cannot_open" | "emails_off" | "not_confirmed" | "members_only" | "stopped" | "refused" | "removed" | "replaced" | null
  sent_at: string | null
  sent_by: ReportPerson | null
}
export type ReportDeliveries = { deliveries: ReportDelivery[]; /** How many people have not had this version. */ unsent: number }

/** What the link in an email to somebody without an account stops. */
export type ReportEmailLink = { title: string; organization: string; stopped: boolean }

/** When a report is prepared next. `at` is `null` while its schedule is paused. */
export type ReportNextRun = { at: string | null; timezone: string; paused: boolean }

/** Who can open a report: every reader of the organization, or only its author and the shares. */
export type ReportAccess = DashboardAccessSettings
export type ReportAccessInput = DashboardAccessInput
export type ReportShareTargets = { roles: DashboardShareTarget[]; users: DashboardShareTarget[] }

export type Report = {
  uuid: string
  title: string
  revision: number
  /** Whether somebody beside the author and people who manage reports may open it. */
  shared: boolean
  /** `null` for somebody who may not change the report. */
  definition: ReportDefinition | null
  /** The latest period first, drafts only for somebody who may change the report. */
  editions: ReportEdition[]
  /** The period after the latest edition, `null` while it has not begun. */
  next_period: { starts_on: string; ends_on: string; /** Whether it has ended. */ over: boolean } | null
  /** `null` without a schedule, and for somebody who may not change it. */
  schedule: ReportNextRun | null
  abilities: ReportAbilities
  author: ReportPerson | null
  updated_by: ReportPerson | null
  created_at: string
  updated_at: string
}

/** A report for somebody who may change it. */
export type EditableReport = Report & { definition: ReportDefinition }

export type ReportListItem = {
  uuid: string
  title: string
  shared: boolean
  /** Who may open it beside the author and people who manage reports. */
  open_to: { everyone: boolean; people: number; roles: number }
  author: ReportPerson | null
  latest_issued: { uuid: string; starts_on: string; ends_on: string } | null
  drafts: { uuid: string; starts_on: string; ends_on: string }[]
  /** Why the latest draft that should have been sent by itself waits. */
  held: ReportHeld | null
  schedule: ReportNextRun | null
  abilities: ReportAbilities
  updated_at: string
}

export type ReportPageOf<T> = { data: T[]; meta: { current_page: number; last_page: number; total: number } }

export type ReportListQuery = { search?: string; sort?: "title" | "-title" | "updated_at" | "-updated_at"; page?: number; per_page?: number }

export type ReportCreateInput = { definition: ReportDefinition; starts_on: string; ends_on: string }

/** The report and, when named, one draft of it: a field left out stays as it is. */
export type ReportSaveInput = {
  /** The revision that was read; another one is refused with 409. */
  revision: number
  definition: ReportDefinition
  edition_uuid?: string
  starts_on?: string
  ends_on?: string
  /** Replaces all texts of the draft. */
  texts?: ReportTextsInput
}

/** The report as it is now, with the draft that was saved with it. */
export type ReportSaved = { report: EditableReport; draft: ReportOpenEdition | null }

/** What a save left: the last 50 are kept. A person's within ten minutes are one. */
export type ReportVersion = {
  revision: number
  /** `null` for a person's own save. */
  origin: ReportSetBy | null
  title: string
  pages: number
  /** The edition whose words it has. */
  edition: { uuid: string; starts_on: string; ends_on: string } | null
  by: ReportPerson | null
  at: string
  current: boolean
}

/** The number as `unmatched` writes it. */
export type ReportNumberInput = { page_id: string; text: string }

export type ReportStarter = "management" | "maintenance" | "limits" | "empty"

export type ReportPreviewInput = ReportCreateInput & { texts?: ReportTexts | null }

/** A report that is not saved, with its figures as far as they are read. */
export type ReportPreview = { calculation: ReportCalculation; content: ReportContent; blocks: ReportRemark[]; warnings: ReportRemark[] }

export type ReportSuggestionInput = { starter: ReportStarter; device_uuids: string[]; groups?: { name: string; device_uuids: string[] }[] }

export type ReportSuggestion = {
  definition: ReportDefinition
  /** One for each device profile that has several readings a measure could have. */
  choices: {
    measure: string
    profile: { uuid: string; name: string }
    device_uuids: string[]
    parameter_uuid: string
    options: { parameter_uuid: string; label: string }[]
  }[]
  /** The devices no measure has: they report nothing a report can show, or nothing it has room for. */
  left_out: string[]
}

/**
 * What an edition shows (contracts/reports/v1): the pages, the PDF and agents read this and
 * nothing else. Every text is ready to print; no value is worked out or rounded again.
 */
export type ReportContent = {
  schema_version: 1
  calculation_version: number
  title: string
  subtitle: string | null
  organization: string
  /** Whether the organization has a logo of its own. */
  logo: boolean
  timezone: string
  period: ReportShownPeriod
  compared: ReportShownPeriod | null
  pages: ReportContentPage[]
}

export type ReportShownPeriod = {
  starts_on: string
  ends_on: string
  label: string
  days: number
  /** Set while the period lasts: its figures stop here. */
  counted_until: string | null
}

export type ReportSaid = { text: string; by: ReportText["by"] }

export type ReportContentPage = { id: string; message: ReportSaid | null; body: ReportSaid | null } & (
  | { component: "figures"; figures: ReportShownFigure[] }
  | { component: "comparison"; comparison: ReportShownComparison }
  | { component: "trend"; trend: ReportShownTrend }
  | { component: "times"; times: ReportShownTimes }
  | { component: "alerts"; alerts: ReportShownAlerts }
  | { component: "text" }
  | { component: "actions"; actions: ReportAction[]; decision?: string }
  | { component: "about"; coverage: ReportShownCoverage[]; devices: ReportShownDevice[]; notes: ReportNote[] }
)

/** `calculating` is only in a draft. A report with `no_readings` can be issued, with another problem it cannot. */
export type ReportProblem = {
  code: "no_readings" | "calculating" | "device_gone" | "unit_changed" | "took_too_long" | "not_kept" | "unavailable"
  message: string
}

/** What a reader must know of a figure. The notes of the last page explain each. */
export type ReportMark =
  | "low_coverage"
  | "use_after_gap"
  | "range_shortened"
  | "averages_differ"
  | "other_day_start"
  | "limit_not_confirmed"
  | "from_edition"

/** `met` is `null` when the readings are too few to say, and while the period lasts. */
export type ReportShownTarget = { value: number; text: string; difference_text: string; met: boolean | null }

export type ReportShownLimit = { value: number; text: string; set_by: "person" | "agent" | "assistant" }

export type ReportVerdict = "better" | "worse"

export type ReportShownFigure = {
  id: string
  measure: string
  label: string
  of: { name: string; devices: number; device_uuid?: string | null; reading?: string | null }
  figure: string
  unit: string | null
  text: string
  /** `null` without a figure; `text` then says so. */
  value: number | null
  compared_text: string | null
  compared_value: number | null
  difference_text: string | null
  difference_percent: number | null
  /** A total for each day, where the periods have different lengths. */
  per_day: { text: string; compared_text: string | null; difference_text: string | null } | null
  target: ReportShownTarget | null
  verdict: ReportVerdict | null
  limit: ReportShownLimit | null
  price: string | null
  covered_percent: number | null
  compared_covered_percent: number | null
  marks: ReportMark[]
  from_edition: string | null
  problem: ReportProblem | null
}

export type ReportCell = {
  text: string
  value: number | null
  compared_value: number | null
  difference_text: string | null
  target: ReportShownTarget | null
  verdict: ReportVerdict | null
  marks: ReportMark[]
  problem: ReportProblem | null
}

export type ReportShownComparison = {
  columns: { measure: string; label: string; unit: string | null; figure: string; limit: ReportShownLimit | null; price: string | null }[]
  draw: "bars" | "doughnut" | "pie"
  /** The scale of the bars, which belong to one column; `null` for a doughnut or a pie. */
  bars: { column: number; lowest: number; highest: number } | null
  shares: ReportShownShares | null
  rows: ReportShownRow[]
  combined: { name: string; cells: (ReportCell | null)[] } | null
  print_devices: boolean
  described: string
}

export type ReportShownRow = {
  name: string
  group: string | null
  device_uuid: string | null
  /** `null` where a device is not in the column. */
  cells: (ReportCell | null)[]
  /** What opening a group shows. */
  devices: { name: string; device_uuid: string; reading: string | null; cells: (ReportCell | null)[] }[]
}

/** `from` and `to` are parts of the circle, clockwise from the top. The percentages add up to 100. */
export type ReportShownShares = {
  whole_text: string
  parts: { row: number; percent: number; text: string; from: number; to: number }[]
  others: { percent: number; text: string; from: number; to: number; rows: { row: number; percent: number; text: string }[] } | null
  /** The rows without readings. */
  left_out: string[]
}

export type ReportShownTrend = {
  /** Bars of use for a counter, or a line. */
  kind: "use" | "line"
  label: string
  unit: string | null
  bucket: "1h" | "1d" | "1w" | null
  marked_from: string | null
  axis: { lowest: number; highest: number; steps: number[] } | null
  lines: { kind: "target" | "limit"; value: number; label: string }[]
  series: { name: string; period: "current" | "compared"; points: ReportTrendPoint[] }[]
  marks: ReportMark[]
  described: string
  problem: ReportProblem | null
}

/** For use `[start, use, whether it is cut]`, and for a line `[time, value, lowest, highest]`. No line joins over a `null`. */
export type ReportTrendPoint = [string, number | null, boolean] | [string, number | null, number | null, number | null]

/** Values are in seconds. */
export type ReportShownTimes = {
  figure: string
  label: string
  limit: ReportShownLimit | null
  highest: number
  steps: number[]
  rows: {
    name: string
    device_uuid: string | null
    text: string
    value: number | null
    compared_text: string | null
    compared_value: number | null
    /** Left out of editions issued before it was shown. */
    target?: ReportShownTarget | null
    /** `[from, to, whether it was so]`, the last `null` where it is not known; `null` when not drawn. */
    spans: [string, string, boolean | null][] | null
    marks: ReportMark[]
    problem: ReportProblem | null
  }[]
  combined: { text: string; value: number | null; compared_text: string | null; compared_value: number | null; target?: ReportShownTarget | null } | null
  described: string
}

export type ReportShownAlerts = {
  count: number
  compared_count: number | null
  /** How many more were held back, and are not counted. */
  muted: number
  /** Whether `listed` has every one of them. */
  shown_all: boolean
  groups: { name: string; count: number; compared_count: number | null; longest: string | null }[]
  listed: { uuid: string; name: string; severity: "info" | "warning" | "critical"; started_at: string; lasted_text: string; active_at_end: boolean }[]
  problem: ReportProblem | null
}

export type ReportShownCoverage = { name: string; devices: number; lowest_covered_percent: number | null; lowest_device: string | null }

export type ReportShownDevice = {
  device: string
  reading: string
  group: string | null
  covered_percent: number | null
  compared_covered_percent: number | null
  /** The measures the reading is of, by their ids. */
  measures?: string[]
}

/** `measures` (ids) and `devices` (names) are what it is about; a note about everything has neither. */
export type ReportNote = { code: string; message: string; measures?: string[]; devices?: string[] }

/** The pages whose message and text the platform writes again. */
export type ReportMessagesInput = { page_ids: string[] }
