import { useEffect, useLayoutEffect, useMemo, useRef } from "react"
import { useLocation, useNavigate, useNavigationType, type Location } from "react-router-dom"

/*
 * What a phone's tabs remember, and where back leads (spec 056, R2). The address decides
 * the tab. All of it is in memory: it goes with the page, the person and the organization.
 */

/** Given with a tab's address, so that back knows the screen was not opened from the one before. */
export const VIA_TAB = { viaTab: true }
const viaTab = (location: Pick<Location, "state">) => (location.state as { viaTab?: boolean } | null)?.viaTab === true

type Kept = { address: string; scroll: number }
export type TabMemory = {
  /** The address a tab shows now, and how far down it is. */
  keep: (tab: string, address: string, scroll: number) => void
  scrolled: (tab: string, scroll: number) => void
  recall: (tab: string) => Kept | undefined
}
export function tabMemory(): TabMemory {
  const kept = new Map<string, Kept>()
  return {
    keep: (tab, address, scroll) => void kept.set(tab, { address, scroll }),
    scrolled: (tab, scroll) => {
      const one = kept.get(tab)
      if (one) one.scroll = scroll
    },
    recall: (tab) => kept.get(tab),
  }
}

/**
 * What tapping a tab does: another tab opens where it was left, the current one goes to
 * its main screen, and on the main screen to the top (FR-003).
 */
export function tapped(tab: { id: string; main: string }, current: string | undefined, pathname: string, memory: TabMemory): { to: string } | "top" {
  if (tab.id !== current) return { to: memory.recall(tab.id)?.address ?? tab.main }
  return pathname === tab.main ? "top" : { to: tab.main }
}

/** The organization, the section and the record: the parts of an address that make a screen. */
const screen = (pathname: string) => pathname.split("/").slice(0, 5).join("/")

type Step = { pathname: string; viaTab: boolean }
/** The screens of this visit by their place in the browser's history. */
const trail = new Map<number, Step>()
/** Puts a screen under the one the app opened on (shell/appStart.ts). */
export const startedOver = (pathname: string) => void trail.set(0, { pathname, viaTab: false })

/**
 * How far back the previous screen is: the one named, or else the last one that is not a part
 * of the same record. Null when this screen was opened by a tab or a link from outside:
 * the named screen is then the way back (FR-006).
 */
export function stepsBack(at: number, pathname: string, to: string, steps: ReadonlyMap<number, Step> = trail): number | null {
  for (let index = at; index > 0; index--) {
    const before = steps.get(index - 1)
    if (!before || steps.get(index)?.viaTab) return null
    if (before.pathname === to || screen(before.pathname) !== screen(pathname)) return index - 1 - at
  }
  return null
}

const historyIndex = () => (window.history.state as { idx?: number } | null)?.idx ?? 0

type Page = Pick<Window, "scrollTo" | "innerHeight" | "addEventListener" | "removeEventListener" | "requestAnimationFrame"> & {
  document: { documentElement: { scrollHeight: number } }
  performance: { now: () => number }
}
/**
 * Scrolls back to where a tab was once its page is tall enough. It gives up after 2 s, and
 * at once when the person scrolls or types. Returns a way to stop it.
 */
export function returnTo(top: number, done: () => void = () => {}, page: Page = window): () => void {
  const begun = page.performance.now()
  let over = false
  const stop = () => {
    if (over) return
    over = true
    for (const event of ["wheel", "touchstart", "keydown"] as const) page.removeEventListener(event, stop)
    done()
  }
  for (const event of ["wheel", "touchstart", "keydown"] as const) page.addEventListener(event, stop, { passive: true })
  const look = () => {
    if (over) return
    const tall = page.document.documentElement.scrollHeight - page.innerHeight >= top
    if (tall) page.scrollTo(0, top)
    if (tall || page.performance.now() - begun >= 2000) return stop()
    page.requestAnimationFrame(look)
  }
  page.scrollTo(0, 0)
  look()
  return stop
}

/**
 * The shell's part: remembers each tab's screen, brings it back, opens new screens at their
 * top and says what back does. `current` is the tab of the address, if it has one.
 * `owner` changes with the person or the organization, which start with nothing remembered.
 */
export function useTabMemory({ on, owner, current }: { on: boolean; owner: string; current: string | undefined }) {
  const location = useLocation()
  const navigate = useNavigate()
  const how = useNavigationType()
  const memory = useMemo(tabMemory, [owner])
  const live = useRef({ current, returning: false })
  const before = useRef<string | undefined>(undefined)

  useLayoutEffect(() => {
    trail.set(historyIndex(), { pathname: location.pathname, viaTab: viaTab(location) })
  }, [location])

  // Before the page's own effects, so that a page that scrolls to something still does.
  useLayoutEffect(() => {
    const opened = before.current !== undefined && before.current !== screen(location.pathname)
    before.current = screen(location.pathname)
    const back = current ? memory.recall(current) : undefined
    live.current = { current, returning: false }
    const address = location.pathname + location.search + location.hash
    if (!on) return
    let stop: (() => void) | undefined
    if (viaTab(location) && back?.address === address) {
      live.current.returning = true
      stop = returnTo(back.scroll, () => (live.current.returning = false))
    } else {
      // Going back is the browser's to scroll, and filters or a record's own parts stay where they are.
      if (opened && how !== "POP") window.scrollTo(0, 0)
      if (current) memory.keep(current, address, window.scrollY)
    }
    return stop
  }, [location, on, current, memory])

  useEffect(() => {
    if (!on) return
    const scrolled = () => {
      const { current, returning } = live.current
      if (current && !returning) memory.scrolled(current, window.scrollY)
    }
    window.addEventListener("scroll", scrolled, { passive: true })
    return () => window.removeEventListener("scroll", scrolled)
  }, [on, memory])

  const onBack = (to: string) => {
    const steps = stepsBack(historyIndex(), location.pathname, to.split(/[?#]/)[0])
    if (steps === null) return false
    navigate(steps)
    return true
  }
  return { memory, onBack }
}
