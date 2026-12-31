import { readFileSync } from "node:fs"
import type { Page } from "@playwright/test"
import type { Report, ReportAccess, ReportAccessInput, ReportContent, ReportContentPage, ReportDefinition, ReportDelivery, ReportHeld, ReportOpenEdition, ReportPage, ReportRecipient, ReportRecipientInput, ReportReference, ReportRemark, ReportSaveInput, ReportSchedule, ReportScheduleInput, ReportShareTargets, ReportTexts, ReportTextsInput, ReportVersion } from "@iot-os/api-client"

// Management reports (spec 046) on a mocked API that keeps what is saved. What the pages show
// comes from the example documents of contracts/reports/v1, as the API writes them.
export const org = "28b842d4-dbe9-44b7-a82f-8409bf31401a"
export const reportId = "28b842d4-dbe9-44b7-a82f-8409bf315a01"
export const draftId = "28b842d4-dbe9-44b7-a82f-8409bf315b01"
export const issuedId = "28b842d4-dbe9-44b7-a82f-8409bf315b02"
/** A draft made here: of another period, or a correction. */
export const nextId = "28b842d4-dbe9-44b7-a82f-8409bf315b03"
export const reports = `/organizations/${org}/reports`
const device = (n: number) => `28b842d4-dbe9-44b7-a82f-8409bf31${String(n).padStart(4, "0")}`
const parameter = (n: number) => `28b842d4-dbe9-44b7-a82f-8409bf32${String(n).padStart(4, "0")}`
const NAMES = ["Dryer 1", "Dryer 2", "Compressor 1", "Cold store 1"]
const profile = { uuid: "28b842d4-dbe9-44b7-a82f-8409bf330001", name: "Energy meter" }

const example = (name: string) => JSON.parse(readFileSync(new URL(`../../../../contracts/reports/v1/fixtures/${name}.json`, import.meta.url), "utf8")) as ReportContent
export const MANAGEMENT = example("management-month")
export const SHARES = example("shares-month")

const readings = (devices: number[], kind: number) => devices.map((n) => ({ device_uuid: device(n), parameter_uuid: parameter(kind) }))
export const definition = (): ReportDefinition => ({
  title: "Operations review",
  subtitle: null,
  audience: null,
  timezone: null,
  period: { unit: "month", comparison: "previous" },
  measures: [
    { id: "energy", name: "Energy", readings: readings([1, 2, 3], 1), limit: null, price: null },
    { id: "cold", name: "Temperature", readings: readings([4], 2), limit: { value: -18, set_by: "person" }, price: null },
  ],
  groups: [
    { id: "g1", name: "Dryers", device_uuids: [device(1), device(2)] },
    { id: "g2", name: "Compressed air", device_uuids: [device(3)] },
  ],
  targets: [],
  pages: [
    { id: "p1", component: "figures", items: [{ measure: "energy", figure: "total", of: null, label: null }] },
    { id: "p2", component: "comparison", draw: "bars", rows: "groups", columns: [{ measure: "energy", figure: "total", label: null }], order_by: 0, combined: true, print_devices: false },
    { id: "p3", component: "trend", measure: "energy", series: [null], bucket: "1d", compared: true },
    { id: "p4", component: "alerts", of: null, show: "groups", most: 5 },
    { id: "p5", component: "actions" },
    { id: "about", component: "about" },
  ],
})

/** A page as the API would show it: the example of its component, with the words of the draft. */
function shown(page: ReportPage, texts: ReportTexts): ReportContentPage {
  const shares = page.component === "comparison" && page.draw !== "bars"
  const from = (shares ? SHARES : MANAGEMENT).pages.find((one) => one.component === page.component)!
  const said = texts[page.id]
  const platform = (text: string | undefined) => (text ? { text, by: "platform" as const } : null)
  return {
    ...from,
    id: page.id,
    message: said?.message ? { text: said.message.text, by: "person" } : platform(from.message?.text),
    body: said?.body ? { text: said.body.text, by: "person" } : null,
    ...(shares && page.draw === "pie" && from.component === "comparison" ? { comparison: { ...from.comparison, draw: "pie" } } : {}),
    ...(page.component === "actions" ? { actions: said?.actions ?? [], decision: said?.decision } : {}),
  } as ReportContentPage
}

/** Texts as the API keeps them: words that stay the same stay their author's. */
function written(sent: ReportTextsInput, before: ReportTexts): ReportTexts {
  const one = (text: { text: string } | null | undefined, was: ReportTexts[string]["message"] | undefined) => (!text ? null : was?.text === text.text ? was : { text: text.text, by: "person" as const, based_on: null, unmatched: [] })
  return Object.fromEntries(Object.entries(sent).map(([id, page]) => [id, { ...page, message: one(page.message, before[id]?.message), body: one(page.body, before[id]?.body) }]))
}

const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPj/HwAEAQH/7yMK/gAAAABJRU5ErkJggg==", "base64")

const SHARE_TARGETS: ReportShareTargets = {
  roles: [{ type: "role", id: 3, name: "Operations", detail: "4 members" }],
  users: [{ type: "user", id: 2, name: "Vik Rao", detail: "vik@example.test" }],
}

/** The next runs as the API would list them. A meeting in the first week comes before December is over. */
const upcoming = (when: ReportScheduleInput): ReportSchedule["upcoming"] =>
  [["2026-12-01", "2026-12-31", "2027-01-01"], ["2027-01-01", "2027-01-31", "2027-02-01"], ["2027-02-01", "2027-02-28", "2027-03-01"]].map(([starts_on, ends_on, on]) => ({ starts_on, ends_on, at: `${on}T${when.at_time}:00+00:00`, early: when.meeting?.week === "first" }))

export async function mockReports(page: Page, { may = { view: true, create: true, manage: false }, edit = true, state = "draft", empty = false, shares = [] }: { may?: { view: boolean; create: boolean; manage: boolean }; edit?: boolean; state?: "draft" | "issued"; empty?: boolean; shares?: ReportAccess["shares"] } = {}) {
  const now = new Date().toISOString()
  const asha = { user_id: 1, name: "Asha Perera" }
  const kept = {
    exists: !empty,
    revision: 1,
    definition: definition(),
    texts: {} as ReportTexts,
      /** The document's pages, instead of the example of each component. */
    pages: null as ReportContentPage[] | null,
    issued: state === "issued",
    // A draft that is issued keeps its id.
    uuid: state === "issued" ? issuedId : draftId,
    version: 1,
    /** The period after the latest. */
    next: null as Report["next_period"],
    reference: null as ReportReference | null,
    /** The other editions, as they were left. */
    before: [] as ReportOpenEdition[],
    starts_on: "2026-11-01",
    ends_on: "2026-11-30",
    blocks: [] as ReportRemark[],
    warnings: [] as ReportRemark[],
    /** The next answers to a save, taken from the front. */
    refuse: [] as { status: number; body: unknown }[],
    calculating: false,
    online: true,
    versions: [] as ReportVersion[],
    schedule: null as ReportSchedule | null,
    /** Why the draft was not sent by itself. */
    held: null as ReportHeld | null,
    automatic: false,
    outside: false,
    recipients: [] as ReportRecipient[],
    deliveries: [] as ReportDelivery[],
    /** Whether the signed-in person gets it by email. */
    own: { listed: false, stopped: false },
    /** What a version brings back, by its revision. */
    back: {} as Record<number, { definition: ReportDefinition; texts: ReportTexts }>,
  }
  const access: ReportAccess = { access: "restricted", owner: { id: 1, name: asha.name }, shares }
  const shared: ReportAccessInput[] = []
  const scheduled: (ReportScheduleInput | null)[] = []
  const listed: ReportRecipientInput[][] = []
  let sends = 0
  const saves: ReportSaveInput[] = []
  // Whoever has not had this version, as the API works it out.
  const unsent = () => kept.recipients.filter((one) => !one.stopped && (one.user || kept.outside) && !kept.deliveries.some((each) => each.status !== "failed" && each.user?.user_id === one.user?.user_id && each.email === one.email))
  const issues: unknown[] = []
  const confirmed: unknown[] = []
  const pdfs: string[] = []
  const suggestions: unknown[] = []
  const created: unknown[] = []
  const prepared: unknown[] = []
  const errors: string[] = []
  const edition = (): ReportOpenEdition => ({
    uuid: kept.uuid,
    state: kept.issued ? "issued" : "draft",
    version: kept.version,
    starts_on: kept.starts_on,
    ends_on: kept.ends_on,
    timezone: "Europe/London",
    replaced: false,
    issued_at: kept.issued ? "2026-12-02T09:00:00Z" : null,
    issued_by: kept.issued ? asha : null,
    updated_at: now,
    automatic: kept.issued && kept.automatic,
    held: kept.issued ? null : kept.held,
    revision: kept.revision,
    texts: kept.texts,
    calculation: { uuid: "28b842d4-dbe9-44b7-a82f-8409bf315c01", status: kept.calculating ? "running" : "ready", done: kept.calculating ? 2 : 8, of: 8, finished_at: kept.calculating ? null : now },
    content: { ...MANAGEMENT, title: kept.definition.title, pages: kept.pages ?? kept.definition.pages.map((one) => shown(one, kept.texts)) },
    blocks: kept.blocks,
    warnings: kept.warnings,
    for_reference: kept.reference,
    figures_hidden: false,
  })
  const plain = (one: ReportOpenEdition) => {
    const { texts: _texts, calculation: _calculation, content: _content, blocks: _blocks, warnings: _warnings, for_reference: _reference, figures_hidden: _hidden, revision: _revision, ...rest } = one
    return rest
  }
  const open = () => access.access === "organization" || access.shares.length > 0
  const nextRun = () => (kept.schedule && { at: kept.schedule.upcoming[0]?.at ?? null, timezone: "Europe/London", paused: kept.schedule.paused !== null })
  const report = (): Report => ({
    uuid: reportId,
    title: kept.definition.title,
    revision: kept.revision,
    shared: open(),
    // Who may only read it is told of issued editions and nothing of the next.
    definition: edit ? kept.definition : null,
    editions: [edition(), ...kept.before].map(plain).filter((one) => edit || one.state === "issued"),
    next_period: edit ? kept.next : null,
    schedule: nextRun(),
    abilities: { edit, share: edit, delete: edit, schedule: edit },
    author: asha,
    updated_by: asha,
    created_at: now,
    updated_at: now,
  })
  const saved = () => ({ data: { report: report(), draft: kept.issued ? null : edition() } })
  page.on("pageerror", (error) => errors.push(error.message))
  await page.route("**/up", (route) => (kept.online ? route.fulfill({ body: "ok" }) : route.abort()))
  await page.route("**/api/**", async (route) => {
    if (!kept.online) return route.abort()
    const request = route.request()
    const path = new URL(request.url()).pathname
    const method = request.method()
    const json = (data: unknown, status = 200) => route.fulfill({ status, json: data })
    const organization = { uuid: org, name: "Example Foods", slug: "example", capabilities: { devices: { view: true, manage: false }, reports: may, manage_administration: may.manage } }
    if (path === "/api/v1/me")
      return json({ data: { ...asha, id: 1, email: "asha@example.test", email_verified_at: "2026-01-01", is_super_admin: false, capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path === `/api/v1/organizations/${org}/context`) return json({ data: organization })
    const base = `/api/v1/organizations/${org}/reports`
    if (path === base && method === "GET")
      return json({ data: kept.exists ? [{ uuid: reportId, title: kept.definition.title, author: asha, latest_issued: kept.issued ? { uuid: edition().uuid, starts_on: kept.starts_on, ends_on: kept.ends_on } : null, shared: open(), open_to: { everyone: access.access === "organization", people: access.shares.filter((one) => one.type === "user").length, roles: access.shares.filter((one) => one.type === "role").length }, drafts: kept.issued || !edit ? [] : [{ uuid: draftId, starts_on: kept.starts_on, ends_on: kept.ends_on }], held: kept.issued ? null : kept.held, schedule: nextRun(), abilities: { edit, share: edit, delete: edit, schedule: edit }, updated_at: now }] : [], meta: { current_page: 1, last_page: 1, total: kept.exists ? 1 : 0 } })
    if (path === base && method === "POST") {
      const input = request.postDataJSON()
      created.push(input)
      Object.assign(kept, { exists: true, definition: input.definition, starts_on: input.starts_on, ends_on: input.ends_on })
      return json(saved(), 201)
    }
    if (path === `${base}/suggestions`) {
      suggestions.push(request.postDataJSON())
      return json({ data: { definition: definition(), choices: [{ measure: "energy", profile, device_uuids: [device(1), device(2)], parameter_uuid: parameter(1), options: [{ parameter_uuid: parameter(1), label: "Energy" }, { parameter_uuid: parameter(3), label: "Energy since the reset" }] }], left_out: [] } })
    }
    if (path === `${base}/${reportId}`) {
      if (method === "DELETE") {
        kept.exists = false
        return route.fulfill({ status: 204 })
      }
      if (method === "PUT") {
        const refusal = kept.refuse.shift()
        if (refusal) return json(refusal.body, refusal.status)
        const input = request.postDataJSON() as ReportSaveInput
        if (input.revision !== kept.revision) return json({ message: "This report was changed elsewhere." }, 409)
        saves.push(input)
        kept.revision++
        kept.definition = input.definition
        if (input.texts) kept.texts = written(input.texts, kept.texts)
        if (input.starts_on) Object.assign(kept, { starts_on: input.starts_on, ends_on: input.ends_on })
        return json(saved())
      }
      return json({ data: report() })
    }
    if (path === `/api/v1/organizations/${org}/report-share-targets`) return json({ data: SHARE_TARGETS })
    if (path === `${base}/${reportId}/access`) {
      if (method === "PUT") {
        const input = request.postDataJSON() as ReportAccessInput
        shared.push(input)
        const people = [...SHARE_TARGETS.roles, ...SHARE_TARGETS.users]
        Object.assign(access, { access: input.access, shares: input.shares.map((one) => ({ ...people.find((who) => who.type === one.type && who.id === one.id), ...one })) })
      }
      return json({ data: access })
    }
    if (path === `${base}/${reportId}/recipients`) {
      if (method === "PUT") {
        const input = (request.postDataJSON() as { recipients: ReportRecipientInput[] }).recipients
        listed.push(input)
        kept.recipients = input.map((one) => ("email" in one ? { user: null, email: one.email, stopped: false, reached: kept.outside } : { user: { user_id: one.user_id, name: one.user_id === 1 ? asha.name : "Vik Rao" }, email: null, stopped: false, reached: one.user_id === 1 || open() }))
      }
      return json({ data: { recipients: kept.recipients, outside: kept.outside } })
    }
    if (path === `${base}/${reportId}/unsubscribe`) {
      if (method !== "GET") kept.own.stopped = method === "POST"
      return json({ data: kept.own })
    }
    if (path === `/api/v1/organizations/${org}/settings/report-email`) {
      if (method === "PUT") kept.outside = request.postDataJSON().outside
      return json({ data: { outside: kept.outside } })
    }
    if (path.endsWith("/deliveries")) {
      if (method === "POST") {
        sends++
        const to = unsent()
        kept.deliveries = [
          ...kept.deliveries.filter((one) => one.status !== "failed" || !to.some((each) => each.user?.user_id === one.user?.user_id)),
          ...to.map((one): ReportDelivery => ({ user: one.user, email: one.email, status: one.reached ? "sent" : "failed", error: one.reached ? null : "cannot_open", sent_at: one.reached ? "2026-12-02T09:05:00Z" : null, sent_by: asha })),
        ]
      }
      return json({ data: { deliveries: kept.deliveries, unsent: unsent().length } }, method === "POST" ? 202 : 200)
    }
    if (path === `${base}/${reportId}/schedule/preview`) return json({ data: { timezone: "Europe/London", upcoming: upcoming(request.postDataJSON()) } })
    if (path === `${base}/${reportId}/schedule`) {
      if (method === "PUT") {
        const input = request.postDataJSON() as ReportScheduleInput
        scheduled.push(input)
        kept.schedule = { meeting: null, automatic: false, ...input, timezone: "Europe/London", owner: asha, upcoming: upcoming(input), paused: null }
      } else if (method === "DELETE") {
        scheduled.push(null)
        kept.schedule = null
      }
      return json({ data: kept.schedule })
    }
    if (path === `${base}/${reportId}/revisions`) return json({ data: kept.versions })
    if (path.startsWith(`${base}/${reportId}/revisions/`)) {
      if (request.postDataJSON().revision !== kept.revision) return json({ message: "This report was changed elsewhere." }, 409)
      Object.assign(kept, kept.back[Number(path.split("/").at(-2))], { revision: kept.revision + 1 })
      return json(saved())
    }
    if (path === `${base}/${reportId}/editions` || path.endsWith("/correction")) {
      const corrects = path.endsWith("/correction")
      const input = request.postDataJSON() as { starts_on?: string; ends_on?: string } | null
      prepared.push(corrects ? "correction" : input)
      const last = edition()
      kept.before = [last, ...kept.before]
      const words = Object.fromEntries(Object.entries(kept.texts).map(([id, one]) => [id, { message: one.message?.text ?? null, body: one.body?.text ?? null, decision: one.decision ?? null }]))
      const open = Object.fromEntries(Object.entries(kept.texts).flatMap(([id, one]) => (one.actions?.length ? [[id, { message: null, body: null, actions: one.actions.filter((action) => action.state === "open") }]] : [])))
      Object.assign(kept, { uuid: nextId, issued: false }, corrects ? { version: last.version + 1 } : { version: 1, starts_on: input?.starts_on ?? kept.next!.starts_on, ends_on: input?.ends_on ?? kept.next!.ends_on, next: null, texts: open, reference: { uuid: last.uuid, starts_on: last.starts_on, ends_on: last.ends_on, texts: words } })
      return json(saved(), 201)
    }
    if (path.startsWith(`${base}/${reportId}/editions/`)) {
      const other = kept.before.find((one) => path.includes(one.uuid))
      if (other && method === "GET" && path.endsWith(other.uuid)) return json({ data: other })
      if (path.endsWith("/numbers")) {
        const input = request.postDataJSON() as { page_id: string; text: string }
        confirmed.push(input)
        const page = kept.texts[input.page_id]
        for (const text of [page.message, page.body]) text?.unmatched.forEach((one) => one.text === input.text && (one.confirmed_by = asha.user_id))
        kept.revision++
        return json(saved())
      }
      if (path.endsWith("/logo")) return route.fulfill({ contentType: "image/png", body: PNG })
      if (path.endsWith("/pdf")) pdfs.push(path)
      if (path.endsWith("/pdf")) return route.fulfill({ contentType: "application/pdf", body: "%PDF-1.7\n%%EOF" })
      if (path.endsWith("/presentation")) return route.fulfill({ contentType: "application/vnd.openxmlformats-officedocument.presentationml.presentation", body: "PK" })
      if (path.endsWith("/calculation")) return json(saved())
      if (path.endsWith("/issue")) {
        const input = request.postDataJSON()
        issues.push(input)
        kept.issued = true
        kept.reference = null
        kept.before = kept.before.map((one) => (one.starts_on === kept.starts_on && one.ends_on === kept.ends_on ? { ...one, replaced: true } : one))
        return json({ data: { report: report(), draft: null } })
      }
      return json({ data: edition() })
    }
    const list = NAMES.map((name, i) => ({ uuid: device(i + 1), name, code: `D-${i + 1}`, profile, profile_uuid: profile.uuid, entity: null, presence: "online" }))
    if (path.endsWith("/devices")) return json({ data: list, meta: { current_page: 1, last_page: 1, total: list.length, per_page: 25 } })
    const at = NAMES.findIndex((_, i) => path.endsWith(`/devices/${device(i + 1)}`))
    if (at >= 0)
      return json({
        data: {
          ...list[at],
          applied_configuration_uuid: "c",
          last_applied_configuration_uuid: "c",
          retention: { days: 90, source: "platform" },
          reporting_timezone: "Europe/London",
          configurations: [{
            uuid: "c",
            revision: 1,
            definition: {
              mappings: [],
              profile_canonical_json: JSON.stringify({
                parameters:
                  at === 3
                    ? [{ uuid: parameter(2), key: "temperature", label: "Temperature", data_type: "number", unit: "°C", kind: "measurement" }]
                    : [
                        { uuid: parameter(1), key: "energy", label: "Energy", data_type: "number", unit: "kWh", kind: "counter" },
                        { uuid: parameter(3), key: "energy2", label: "Energy since the reset", data_type: "number", unit: "kWh", kind: "counter" },
                      ],
              }),
            },
          }],
        },
      })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  return { kept, saves, issues, confirmed, pdfs, suggestions, created, prepared, shared, scheduled, listed, sends: () => sends, open: edition, errors }
}
