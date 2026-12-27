import { afterEach, describe, expect, it, vi } from "vitest"
import { ApiClient } from "./index"

/** Signing in to other applications (spec 052). */
describe("ApiClient sign-in applications", () => {
  afterEach(() => vi.unstubAllGlobals())

  it("registers one and answers a waiting sign-in", async () => {
    const calls: Array<{ call: string; body: unknown }> = []
    vi.stubGlobal("document", { cookie: "XSRF-TOKEN=token" })
    vi.stubGlobal("window", { dispatchEvent: vi.fn(), localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).replace("https://api.example.test", "")
      calls.push({ call: `${init?.method ?? "GET"} ${path}`, body: init?.body ? JSON.parse(String(init.body)) : null })
      return new Response(JSON.stringify({ data: path.includes("authorizations") ? { redirect_to: "https://app.example.com/?code=c" } : { client_id: "c", client_secret: "s" } }), { status: 200 })
    }))
    const client = new ApiClient("https://api.example.test")
    const values = { name: "Shift log", confidential: true, redirect_uris: ["https://app.example.com/"] }

    await expect(client.registerSignInApplication("org/1", values)).resolves.toMatchObject({ client_secret: "s" })
    await expect(client.answerSignInAuthorization("waiting", "approve")).resolves.toEqual({ redirect_to: "https://app.example.com/?code=c" })
    await client.answerSignInAuthorization("waiting", "deny")
    await client.changeSignInApplication("org/1", "app", { revision: 3, enabled: false })
    await client.removeSignInApplication("org/1", "app")
    await client.signInsTo("org/1", "app", 2)
    await client.disconnectSignIn("mine")
    await client.changeSignInApplication(null, "app", { revision: 1, enabled: true })
    await client.replaceSignInSecret(null, "app")
    await client.adminSignInApplications({ search: "a b", page: 2 })
    expect(calls.filter(({ call }) => !call.startsWith("POST")).slice(-6)).toEqual([
      { call: "PATCH /api/v1/organizations/org%2F1/sign-in-applications/app", body: { revision: 3, enabled: false } },
      { call: "DELETE /api/v1/organizations/org%2F1/sign-in-applications/app", body: null },
      { call: "GET /api/v1/organizations/org%2F1/sign-in-applications/app/sign-ins?page=2", body: null },
      { call: "DELETE /api/v1/me/sign-in-approvals/mine", body: null },
      { call: "PATCH /api/v1/admin/sign-in-applications/app", body: { revision: 1, enabled: true } },
      { call: "GET /api/v1/admin/sign-in-applications?search=a+b&page=2", body: null },
    ])
    expect(calls.filter(({ call }) => call.startsWith("POST"))).toEqual([
      { call: "POST /api/v1/organizations/org%2F1/sign-in-applications", body: values },
      { call: "POST /api/v1/sign-in-authorizations/approve", body: { auth_token: "waiting" } },
      { call: "POST /api/v1/sign-in-authorizations/deny", body: { auth_token: "waiting" } },
      { call: "POST /api/v1/admin/sign-in-applications/app/secret", body: null },
    ])
  })
})
