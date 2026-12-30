import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ApiClient, connection, type ActivityBatch } from "./index"

const batch: ActivityBatch = {
  session: "019b7a52-3c1e-7d0a-9b1f-2f6f0d9e4a11",
  app: { version: "a1b2c3d", device: "desktop", installed: false },
  activities: [{ id: "019b7a52-3c20-7a11-8c55-0a4b6f1d2e33", name: "alert_bell_opened", ago: 40, can_manage: false, details: { unread: "0" } }],
}

/** Product analytics (spec 055) keeps out of the way of the person's work. */
describe("sendActivity", () => {
  const dispatched = vi.fn()
  let fetched: ReturnType<typeof vi.fn<(url: string, init: RequestInit) => Promise<Response>>>

  function client(respond: () => Promise<Response>, cookie = "XSRF-TOKEN=a%3Db") {
    fetched = vi.fn(respond)
    vi.stubGlobal("fetch", fetched)
    vi.stubGlobal("document", { cookie })
    vi.stubGlobal("window", { dispatchEvent: dispatched, localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    return new ApiClient("https://api.example.test")
  }

  const status = (code: number) => async () => new Response(JSON.stringify({ message: "no" }), { status: code })

  beforeEach(() => dispatched.mockClear())
  afterEach(() => vi.unstubAllGlobals())

  it("sends the batch with the session and the token, and lets it outlive the page", async () => {
    await client(status(202)).sendActivity("org 1", batch)

    expect(fetched).toHaveBeenCalledTimes(1)
    const [url, init] = fetched.mock.calls[0]
    expect(url).toBe("https://api.example.test/api/v1/organizations/org%201/activity")
    expect(init).toMatchObject({ method: "POST", credentials: "include", keepalive: true })
    expect(new Headers(init.headers).get("X-XSRF-TOKEN")).toBe("a=b")
    expect(JSON.parse(init.body as string)).toEqual(batch)
  })

  it("leaves the connection state alone when it does not get through", async () => {
    const lost = vi.spyOn(connection, "reportNetworkFailure")
    const reached = vi.spyOn(connection, "reportSuccess")

    await expect(client(() => Promise.reject(new TypeError("Failed to fetch"))).sendActivity("o", batch)).resolves.toBeUndefined()

    expect(connection.getSnapshot().state).toBe("online")
    expect(lost).not.toHaveBeenCalled()
    expect(reached).not.toHaveBeenCalled()
  })

  it("does not ask for a sign-in, and does not wait for one", async () => {
    const api = client(status(401))
    api.waitForSession = vi.fn(async () => true)

    await expect(api.sendActivity("o", batch)).resolves.toBeUndefined()

    expect(dispatched).not.toHaveBeenCalled()
    expect(api.waitForSession).not.toHaveBeenCalled()
  })

  it.each([401, 403, 419, 422, 429, 500, 503])("sends once when the answer is %i", async (code) => {
    await expect(client(status(code)).sendActivity("o", batch)).resolves.toBeUndefined()

    expect(fetched).toHaveBeenCalledTimes(1)
    expect(dispatched).not.toHaveBeenCalled()
  })

  it("does not fail on a cookie it cannot read", async () => {
    await expect(client(status(202), "XSRF-TOKEN=%E0%A4%A").sendActivity("o", batch)).resolves.toBeUndefined()

    expect(fetched).not.toHaveBeenCalled()
  })
})

describe("the choices", () => {
  afterEach(() => vi.unstubAllGlobals())

  it("saves a person's and an organization's", async () => {
    const calls: string[] = []
    vi.stubGlobal("document", { cookie: "XSRF-TOKEN=token" })
    vi.stubGlobal("window", { dispatchEvent: vi.fn(), localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${url.replace("https://api.example.test/api/v1", "")} ${init?.body ?? ""}`.trim())
      return url.endsWith("/notice") ? new Response(null, { status: 204 }) : new Response(JSON.stringify({ data: { included: false } }), { status: 200 })
    }))
    const api = new ApiClient("https://api.example.test")

    await expect(api.saveProductAnalytics(false)).resolves.toMatchObject({ included: false })
    await api.productAnalyticsNoticeSeen()
    await api.organizationProductAnalytics("o")
    await api.saveOrganizationProductAnalytics("o", true)

    expect(calls).toEqual([
      'PUT /me/product-analytics {"included":false}',
      "POST /me/product-analytics/notice",
      "GET /organizations/o/product-analytics",
      'PUT /organizations/o/product-analytics {"included":true}',
    ])
  })
})
