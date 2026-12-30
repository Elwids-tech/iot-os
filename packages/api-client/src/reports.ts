/**
 * Management reports (spec 046, ADR-083): a report says what to show as pages of one component
 * each, and an edition holds one period of it. No page has a value of its own: the platform
 * calculates every figure.
 */
export type ReportCapabilities = { view: boolean; create: boolean; manage: boolean }

export type ReportPerson = { user_id: number; name: string }

/** Devices of a measure: a group, or one device. `null` where it is used stands for all. */
export type ReportOf = { group: string } | { device: string }

export type ReportMeasure = {
  id: string
  name: string
  /** One for each device, all of one kind and one unit. */
  readings: { device_uuid: string; parameter_uuid: string }[]
  /** Only for a number. */
  limit: { value: number; set_by: "person" | "agent" | "assistant" } | null
  /** Only for a counter: what one unit costs. */
  price: { amount: number; currency: string } | null
}

export type ReportGroup = { id: string; name: string; device_uuids: string[] }

export type ReportPeriodUnit = "month" | "week"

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
  period: { unit: ReportPeriodUnit; comparison: "previous" | "none" }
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
}

export type ReportPageTexts = {
  message: ReportText | null
  body: ReportText | null
  /** For a page of actions. */
  actions?: ReportAction[]
  decision?: string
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
}

/** An edition opened. `revision` is the report's, which a save of the draft names. */
export type ReportOpenEdition = ReportEdition & { revision: number; texts: ReportTexts }

export type ReportAbilities = { edit: boolean; delete: boolean }

export type Report = {
  uuid: string
  title: string
  revision: number
  definition: ReportDefinition
  /** The latest period first. */
  editions: ReportEdition[]
  abilities: ReportAbilities
  author: ReportPerson | null
  updated_by: ReportPerson | null
  created_at: string
  updated_at: string
}

export type ReportListItem = {
  uuid: string
  title: string
  author: ReportPerson | null
  latest_issued: { uuid: string; starts_on: string; ends_on: string } | null
  drafts: { uuid: string; starts_on: string; ends_on: string }[]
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
export type ReportSaved = { report: Report; draft: ReportOpenEdition | null }

export type ReportStarter = "management" | "maintenance" | "limits" | "empty"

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
