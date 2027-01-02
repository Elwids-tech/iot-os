import { afterEach, describe, expect, it, vi } from "vitest"
import { ApiClient } from "./index"

/** What a successful answer turns into when its body is not the JSON the API sends. */
describe("ApiClient answers", () => {
  afterEach(() => vi.unstubAllGlobals())

  function answering(response: () => Response) {
    vi.stubGlobal("document", { cookie: "" })
    vi.stubGlobal("window", { dispatchEvent: vi.fn(), localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    vi.stubGlobal("fetch", vi.fn(async () => response()))
    return new ApiClient("https://api.example.test")
  }

  it("fails when a proxy or an app page answers in the API's place", async () => {
    const client = answering(() => new Response("<!doctype html><title>Portal</title>", { status: 200, headers: { "Content-Type": "text/html" } }))

    await expect(client.organizationRoles("org")).rejects.toMatchObject({ name: "Error", status: 200, payload: { message: "The server sent an answer that could not be read. Try again." } })
  })

  it("does not ask to repeat a change whose answer could not be read", async () => {
    for (const body of ["<!doctype html><title>Portal</title>", '{"data":{"uuid":"0'])
      await expect(answering(() => new Response(body, { status: 201 })).recordInvoicePayment("invoice", { amount: 500, note: "Bank transfer" })).rejects.toMatchObject({
        status: 201,
        payload: { message: "The server's answer could not be read, so this may have gone through all the same. Check before you do it again." },
      })
  })

  it("fails as a lost connection when the answer stops half way", async () => {
    const client = answering(() => new Response(new ReadableStream({ pull: (controller) => controller.error(new TypeError("network error")) }), { status: 200 }))

    await expect(client.organizationRoles("org")).rejects.toMatchObject({ status: 0 })
  })

  it("takes an empty answer for a change that returns nothing", async () => {
    await expect(answering(() => new Response(null, { status: 204 })).revokeOrganizationInvitation("org", "invitation")).resolves.toBeFalsy()
    await expect(answering(() => new Response("", { status: 202 })).revokeOrganizationInvitation("org", "invitation")).resolves.toBeFalsy()
  })

  it("keeps the status of a refusal whose body is not JSON", async () => {
    const client = answering(() => new Response("<h1>502 Bad Gateway</h1>", { status: 502 }))

    await expect(client.organizationRoles("org")).rejects.toMatchObject({ status: 502, payload: null })
  })

  it("asks for a report's logo, PDF and presentation as files", async () => {
    const client = answering(() => new Response("bytes", { status: 200, headers: { "Content-Type": "image/png" } }))

    expect(await (await client.reportEditionLogo("org", "report", "edition")).text()).toBe("bytes")
    expect(await (await client.reportEditionPdf("org", "report", "edition")).text()).toBe("bytes")
    expect(await (await client.reportEditionPresentation("org", "report", "edition")).text()).toBe("bytes")
    expect(vi.mocked(fetch).mock.calls.map(([url]) => String(url))).toEqual([
      "https://api.example.test/api/v1/organizations/org/reports/report/editions/edition/logo",
      "https://api.example.test/api/v1/organizations/org/reports/report/editions/edition/pdf",
      "https://api.example.test/api/v1/organizations/org/reports/report/editions/edition/presentation",
    ])
    await expect(answering(() => Response.json({ message: "Not found." }, { status: 404 })).reportEditionLogo("org", "report", "edition")).rejects.toMatchObject({ status: 404 })
  })
})
