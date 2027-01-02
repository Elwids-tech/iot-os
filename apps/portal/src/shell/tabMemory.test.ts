import { describe, expect, it } from "vitest"
import { returnTo, stepsBack, tabMemory, tapped } from "./tabMemory"

const base = "/organizations/one"
const devices = { id: "devices", main: `${base}/devices` }

describe("tapping a tab", () => {
  it("opens another tab where it was left, with its query, and its main screen the first time", () => {
    const memory = tabMemory()
    expect(tapped(devices, "alerts", `${base}/alerts`, memory)).toEqual({ to: devices.main })
    memory.keep("devices", `${base}/devices/five?range=24h`, 0)
    expect(tapped(devices, "alerts", `${base}/alerts`, memory)).toEqual({ to: `${base}/devices/five?range=24h` })
    // From a page of the menu, which has no tab.
    expect(tapped(devices, undefined, `${base}/reports`, memory)).toEqual({ to: `${base}/devices/five?range=24h` })
  })

  it("goes from a screen of the current tab to its main screen, and there to the top", () => {
    const memory = tabMemory()
    memory.keep("devices", `${base}/devices/five`, 0)
    expect(tapped(devices, "devices", `${base}/devices/five`, memory)).toEqual({ to: devices.main })
    expect(tapped(devices, "devices", devices.main, memory)).toBe("top")
  })

  it("keeps how far down a tab is, and nothing for a tab that was not opened", () => {
    const memory = tabMemory()
    memory.scrolled("devices", 300)
    expect(memory.recall("devices")).toBeUndefined()
    memory.keep("devices", devices.main, 0)
    memory.scrolled("devices", 300)
    expect(memory.recall("devices")).toEqual({ address: devices.main, scroll: 300 })
    // Another person or organization gets a memory of their own.
    expect(tabMemory().recall("devices")).toBeUndefined()
  })
})

describe("back", () => {
  const visit = (...pages: (string | { tab: string })[]) =>
    new Map(pages.map((page, at) => [at, typeof page === "string" ? { pathname: base + page, viaTab: false } : { pathname: base + page.tab, viaTab: true }]))

  it("leads to the screen this one was opened from", () => {
    const steps = visit("/alerts", "/alerts/a1", "/devices/d1")
    expect(stepsBack(2, `${base}/devices/d1`, `${base}/devices`, steps)).toBe(-1)
    expect(stepsBack(1, `${base}/alerts/a1`, `${base}/alerts`, steps)).toBe(-1)
  })

  it("passes the parts of the same record, but stops at the screen it names", () => {
    const steps = visit("/devices", "/devices/d1", "/devices/d1/data", "/devices/d1/setup")
    expect(stepsBack(3, `${base}/devices/d1/setup`, `${base}/devices`, steps)).toBe(-3)
    const editor = visit("/dashboards", "/dashboards/b1", "/dashboards/b1/panels/p1")
    expect(stepsBack(2, `${base}/dashboards/b1/panels/p1`, `${base}/dashboards/b1`, editor)).toBe(-1)
  })

  it("leads to the named screen after a tab, and when a link from outside opened this one", () => {
    const steps = visit("/devices", "/devices/d1", "/alerts", { tab: "/devices/d1" })
    expect(stepsBack(3, `${base}/devices/d1`, `${base}/devices`, steps)).toBeNull()
    expect(stepsBack(0, `${base}/alerts/a1`, `${base}/alerts`, visit("/alerts/a1"))).toBeNull()
    // After a reload the browser's history is there and this visit's is not.
    expect(stepsBack(4, `${base}/alerts/a1`, `${base}/alerts`, new Map([[4, { pathname: `${base}/alerts/a1`, viaTab: false }]]))).toBeNull()
  })
})

describe("scrolling back", () => {
  function page(height: number) {
    const heard = new Map<string, () => void>()
    const frames: (() => void)[] = []
    const fake = {
      now: 0,
      tops: [] as number[],
      document: { documentElement: { scrollHeight: height } },
      innerHeight: 800,
      performance: { now: () => fake.now },
      scrollTo: (_x: number, y: number) => void fake.tops.push(y),
      addEventListener: (name: string, listener: () => void) => void heard.set(name, listener),
      removeEventListener: (name: string) => void heard.delete(name),
      requestAnimationFrame: (next: () => void) => frames.push(next),
      frame: () => frames.shift()?.(),
      person: (name: string) => heard.get(name)?.(),
      heard,
    }
    return fake
  }
  const go = (top: number, fake: ReturnType<typeof page>) => {
    let done = 0
    returnTo(top, () => done++, fake as never)
    return () => done
  }

  it("waits until the page is tall enough", () => {
    const fake = page(800)
    const done = go(900, fake)
    fake.frame()
    expect(fake.tops).toEqual([0])
    fake.document.documentElement.scrollHeight = 2000
    fake.frame()
    expect(fake.tops).toEqual([0, 900])
    expect(done()).toBe(1)
    expect(fake.heard.size).toBe(0)
  })

  it("gives up after two seconds, and when the person scrolls first", () => {
    const slow = page(800)
    const done = go(900, slow)
    slow.now = 2000
    slow.frame()
    expect(slow.tops).toEqual([0])
    expect(done()).toBe(1)

    const moved = page(800)
    go(900, moved)
    moved.person("touchstart")
    moved.document.documentElement.scrollHeight = 2000
    moved.frame()
    expect(moved.tops).toEqual([0])
  })
})
