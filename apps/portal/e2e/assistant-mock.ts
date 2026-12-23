import type { Page } from "@playwright/test"

// The one assistant (spec 045) for specs that open it. Registered after a spec's own
// catch-all, so these answer first. Conversations are plain objects a test changes as it goes.

type Json = Record<string, any>
type Kind = "general" | "profile" | "onboarding" | "automation"

export type MockConversation = {
  id: string
  title: string
  kind?: Kind
  adapter_uuid?: string | null
  profile_uuid?: string | null
  profile_name?: string | null
  workflow_uuid?: string | null
  updated_at?: string
  runs?: Json[]
  share_page?: boolean
  /** What it says beyond its runs: proposals, sources, subjects or `state` of its one subject. */
  detail?: () => Json
}

const scopes: Record<Kind, string> = { general: "help", profile: "profile", onboarding: "onboarding", automation: "automation" }

export const mockRun = (id: string, prompt: string, answer: string | null, more: Json = {}): Json => ({
  id,
  request_id: `q-${id}`,
  status: answer === null ? "running" : "completed",
  prompt,
  answer,
  source_ids: [],
  usage: null,
  cost_usd: 0.01,
  error_code: null,
  error_message: null,
  created_at: new Date(Date.now() - 300000).toISOString(),
  ...more,
})

export async function mockAssistant(
  page: Page,
  {
    conversations = [],
    enabled = true,
    kinds = {},
    guides = true,
    readings = { enabled: false, may_change: false },
    onMessage,
    decide = () => ({ status: "applied", adapter: null, run: null, notice: null }),
  }: {
    conversations?: MockConversation[]
    enabled?: boolean
    kinds?: Partial<Record<Kind, boolean>>
    /** Whether this answers for the page's guides too, with none. */
    guides?: boolean
    /** The organization's switch for looking up readings, which a test may change. */
    readings?: { enabled: boolean; may_change: boolean }
    /** The run a message starts; without it, one that waits. */
    onMessage?: (conversation: MockConversation, body: Json) => Json
    /** Answers a decision on a proposal, or refuses it: `{refused: 409, message}`. */
    decide?: (path: string, body: Json) => unknown
  } = {},
) {
  // What each conversation last said, so a change is an event, as on the server.
  const seen = new Map<string, string>()
  const now = (item: MockConversation) => JSON.stringify([item.runs, item.detail?.()])
  const requests: { method: string; path: string; body: Json }[] = []
  const row = (item: MockConversation) => ({
    id: item.id,
    title: item.title,
    scope: scopes[item.kind ?? "general"],
    adapter_uuid: item.adapter_uuid ?? null,
    profile_uuid: item.profile_uuid ?? null,
    profile_name: item.profile_name ?? null,
    workflow_uuid: item.workflow_uuid ?? null,
    updated_at: item.updated_at ?? new Date().toISOString(),
  })
  // Listed as loaded: what a detail says since is not in the list, as on the server.
  const target = (item: MockConversation, detail: Json) => {
    const uuid = { general: null, profile: detail.profile_uuid ?? item.profile_uuid, onboarding: detail.adapter_uuid ?? item.adapter_uuid, automation: item.workflow_uuid }[item.kind ?? "general"]
    return uuid ? { uuid, name: detail.target_name ?? detail.profile_name ?? item.profile_name ?? item.title } : null
  }
  const full = (item: MockConversation) => {
    const { state = null, target_name: _, ...detail } = item.detail?.() ?? {}
    const subject = `s-${item.id}`
    const owned = (list: Json[] = []) => list.map((one) => ({ subject_id: subject, ...one }))
    return {
      ...row(item),
      share_page: item.share_page ?? true,
      runs: item.runs ?? [],
      sources: [],
      cursor: 0,
      subjects: [
        {
          id: subject,
          kind: item.kind ?? "general",
          target: target(item, item.detail?.() ?? {}),
          removed: false,
          allowed: true,
          state,
          last_used_at: new Date().toISOString(),
        },
      ],
      onboarding_state: null,
      ...detail,
      proposals: owned(detail.proposals),
      // As the API does, only a conversation with onboarding in it has these.
      ...(detail.adapter_proposals && { adapter_proposals: owned(detail.adapter_proposals) }),
    }
  }
  if (guides)
    await page.route("**/help/page**", (route) =>
      route.fulfill({
        contentType: "application/json",
        body: JSON.stringify({ data: { key: "home", title: "Home", overview: "home", articles: [] } }),
      }),
    )
  await page.route("**/api/v1/organizations/*/assistant/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace(/^.*\/assistant/, "")
    const method = request.method()
    const json = (value: unknown, status = 200) =>
      route.fulfill({ status, contentType: "application/json", body: JSON.stringify(value) })
    if (method !== "GET") requests.push({ method, path, body: request.postDataJSON() })
    if (path === "/settings")
      return json({
        data: {
          enabled,
          provider: { id: "openai", label: "OpenAI" },
          kinds: { general: true, profile: true, onboarding: true, automation: true, ...kinds },
          readings,
          supported_extensions: [],
          max_file_bytes: 100000,
        },
      })
    if (path === "/readings" && method === "PUT") {
      readings.enabled = request.postDataJSON().enabled
      return json({ data: readings })
    }
    if (path === "/conversations" && method === "POST") {
      const { kind, uuid } = request.postDataJSON().starts_with as { kind: Kind; uuid?: string }
      const made: MockConversation = {
        id: `new-${conversations.length + 1}`,
        title: "New conversation",
        kind,
        adapter_uuid: kind === "onboarding" ? uuid : null,
        profile_uuid: kind === "profile" ? uuid : null,
        workflow_uuid: kind === "automation" ? uuid : null,
        runs: [],
      }
      conversations.unshift(made)
      return json({ data: row(made) }, 201)
    }
    if (path === "/conversations") {
      const words = url.searchParams.get("query")?.toLowerCase()
      const uuid = url.searchParams.get("subject_uuid")
      const found = conversations.filter(
        (item) =>
          (!words || JSON.stringify([item.title, item.runs ?? [], item.detail?.().runs ?? []]).toLowerCase().includes(words)) &&
          (!uuid || [item.adapter_uuid, item.profile_uuid, item.workflow_uuid].includes(uuid)),
      )
      return json({ data: found.map(row), meta: { per_page: 30, next_cursor: null } })
    }
    const [, , id, action] = path.split("/")
    const item = conversations.find((one) => one.id === id)
    if (!item) return json({ message: "Not found." }, 404)
    if (action === "messages") {
      const body = request.postDataJSON()
      if (item.title === "New conversation") item.title = body.text.slice(0, 80)
      const run = onMessage?.(item, body) ?? mockRun(`sent-${requests.length}`, body.text, null, { status: "queued" })
      if (item.runs) item.runs.push(run)
      return json({ data: run }, 202)
    }
    if (action === "events") {
      const runs = item.detail?.().runs ?? item.runs ?? []
      const changed = seen.get(id) !== now(item)
      return json({
        data: {
          events: changed ? [{ id: 1, type: "changed", payload: {} }] : [],
          active: ["queued", "running"].includes(runs.at(-1)?.status),
        },
      })
    }
    if (action) {
      const decided = decide(path, request.postDataJSON()) as Json
      return typeof decided?.refused === "number" ? json({ message: decided.message }, decided.refused) : json({ data: decided })
    }
    if (method === "PATCH") {
      item.title = request.postDataJSON().title ?? item.title
      item.share_page = request.postDataJSON().share_page ?? item.share_page
      return json({ data: { ...row(item), share_page: item.share_page ?? true } })
    }
    if (method === "DELETE") {
      conversations.splice(conversations.indexOf(item), 1)
      return route.fulfill({ status: 204 })
    }
    seen.set(id, now(item))
    return json({ data: full(item) })
  })
  return { requests, conversations }
}

/** Opens the panel from the page's header and gives its conversation. */
export async function openAssistant(page: Page) {
  await page.locator('[data-slot="page-header"]').first().getByRole("button", { name: "Assistant", exact: true }).click()
  return page.getByRole("complementary", { name: "Assistant", exact: true })
}

/** Opens a conversation from the panel's list. */
export async function openConversation(page: Page, title: string) {
  const panel = await openAssistant(page)
  await panel.getByRole("combobox", { name: "Conversation" }).click()
  await page.getByRole("option", { name: title }).click()
  return panel
}
