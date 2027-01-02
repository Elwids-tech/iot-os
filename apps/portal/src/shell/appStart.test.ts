import { describe, expect, it } from "vitest"
import { mainScreenOf, putMainScreenUnder } from "./appStart"

const org = "/organizations/33b842d4-dbe9-44b7-a82f-8409bf31401a"

function start(address: string, { length = 1, state = null as unknown, phone = true, installed = true } = {}) {
  const url = new URL(address, "https://portal.example.com")
  const entries: { state: unknown; address: string }[] = [{ state, address }]
  const page = {
    location: { pathname: url.pathname, search: url.search, hash: url.hash },
    matchMedia: () => ({ matches: phone }),
    history: {
      length,
      state,
      replaceState: (state: unknown, _: string, address: string) => void entries.splice(-1, 1, { state, address }),
      pushState: (state: unknown, _: string, address: string) => void entries.push({ state, address }),
    },
  }
  putMainScreenUnder(page as never, () => installed)
  return entries.map((entry) => entry.address)
}

describe("starting on an inner screen", () => {
  it("puts the list under it, and keeps the whole address on top", () => {
    expect(start(`${org}/alerts/a1?from=push#activity`)).toEqual([`${org}/alerts`, `${org}/alerts/a1?from=push#activity`])
  })

  it("leaves main screens, other pages and a window with a history alone", () => {
    for (const address of [`${org}/alerts`, `${org}/alerts?view=all`, "/", "/connect?request=1", "/account/security"]) expect(start(address)).toEqual([address])
    const inner = `${org}/alerts/a1`
    expect(start(inner, { length: 2 })).toEqual([inner])
    // A reload of the first page: the router has been here.
    expect(start(inner, { state: { idx: 0 } })).toEqual([inner])
    expect(start(inner, { phone: false })).toEqual([inner])
    expect(start(inner, { installed: false })).toEqual([inner])
  })

  it("knows the main screen of a section", () => {
    expect(mainScreenOf(`${org}/devices/d1/data`)).toBe(`${org}/devices`)
    expect(mainScreenOf(`${org}/devices/`)).toBeNull()
  })
})
