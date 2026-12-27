import { afterEach, describe, expect, it, vi } from "vitest"
import { ApiClient } from "./index"

/** An app that signs the person in again in place sets `waitForSession`. */
describe("ApiClient reads refused for an ended session", () => {
  afterEach(() => vi.unstubAllGlobals())

  function server() {
    const state = { signedIn: false }
    const calls: string[] = []
    const expired = vi.fn()
    vi.stubGlobal("document", { cookie: "" })
    vi.stubGlobal("window", { dispatchEvent: expired, localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${String(input).replace("https://api.example.test", "")}`)
      return state.signedIn
        ? new Response(JSON.stringify({ data: [{ id: 1 }] }), { status: 200 })
        : new Response(JSON.stringify({ message: "Unauthenticated." }), { status: 401 })
    }))
    let settle: (signedIn: boolean) => void = () => {}
    const session = new Promise<boolean>((resolve) => (settle = resolve))
    const client = new ApiClient("https://api.example.test")
    client.waitForSession = () => session
    return { state, calls, expired, client, settle }
  }

  it("waits and sends the read once more, one for every caller of the same address", async () => {
    const { state, calls, expired, client, settle } = server()
    const first = client.adminTicketAssignees()
    const second = client.adminTicketAssignees()
    await vi.waitFor(() => expect(expired).toHaveBeenCalledTimes(2))

    state.signedIn = true
    settle(true)

    await expect(first).resolves.toEqual([{ id: 1 }])
    await expect(second).resolves.toEqual([{ id: 1 }])
    expect(calls).toHaveLength(3)
  })

  it("fails the read without sending it again when someone else signed in", async () => {
    const { calls, client, settle } = server()
    const read = client.adminTicketAssignees()
    settle(false)

    await expect(read).rejects.toMatchObject({ status: 401 })
    expect(calls).toHaveLength(1)
  })

  it("never holds or repeats a change", async () => {
    const { calls, client } = server()

    await expect(client.acknowledgeAlert("org", "alert")).rejects.toMatchObject({ status: 401 })
    expect(calls).toEqual(["POST /api/v1/organizations/org/alerts/alert/acknowledge"])
  })

  /** Answers of the dead session held back, to arrive after the person has signed in again. */
  function slow() {
    const calls: string[] = []
    const expired = vi.fn()
    const late: Array<() => void> = []
    vi.stubGlobal("document", { cookie: "" })
    vi.stubGlobal("window", { dispatchEvent: expired, localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} } })
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${String(input).replace("https://api.example.test", "")}`)
      if (calls.length > 1) return Promise.resolve(new Response(JSON.stringify({ data: [{ id: 1 }] }), { status: 200 }))
      return new Promise<Response>((resolve) =>
        late.push(() => resolve(new Response(JSON.stringify({ message: "Unauthenticated." }), { status: 401 }))))
    }))
    const client = new ApiClient("https://api.example.test")
    client.waitForSession = () => new Promise<boolean>(() => {})
    return { calls, expired, client, answer: () => late.forEach((send) => send()) }
  }

  it("sends a read again, without asking for a second sign-in, when its 401 arrives after the session was restored", async () => {
    const { calls, expired, client, answer } = slow()
    const read = client.adminTicketAssignees()
    client.sessionRestored()
    answer()

    await expect(read).resolves.toEqual([{ id: 1 }])
    expect(expired).not.toHaveBeenCalled()
    expect(calls).toHaveLength(2)
  })

  it("fails a change whose late 401 arrives after the session was restored, without repeating it or asking again", async () => {
    const { calls, expired, client, answer } = slow()
    const change = client.acknowledgeAlert("org", "alert")
    client.sessionRestored()
    answer()

    await expect(change).rejects.toMatchObject({ status: 401 })
    expect(expired).not.toHaveBeenCalled()
    expect(calls).toHaveLength(1)
  })
})
