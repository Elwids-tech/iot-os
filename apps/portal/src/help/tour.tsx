import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { useLocation } from "react-router-dom"
import type { HelpTour } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { GuideMarker } from "@iot-os/ui/components/guide-marker"
import { useAssistantActions } from "../assistant/session"
import { pageAddress } from "./context"

/*
 * Showing the person where something is done (spec 045 US6). A tour comes from the guides:
 * each step names a page and a control the portal marks with `data-guide`. This opens the
 * page and marks the control; it never presses it, fills a form or saves (FR-036). A control
 * that is not there leaves the written step and marks nothing.
 */

/** The item a page of each section is about, by section, such as `{dashboards: uuid}`. */
export type TourItems = Record<string, string | undefined>
type Running = { tour: HelpTour; step: number; items: TourItems }
type TourValue = {
  running: Running | null
  start: (tour: HelpTour, items?: TourItems) => void
  stop: () => void
}
const TourContext = createContext<TourValue | null>(null)

export function useTour() {
  const context = useContext(TourContext)
  if (!context) throw new Error("useTour must be used within an organization.")
  return context
}

/** The control a step names, once it is on the page and can be seen. */
function useControl(name: string | null) {
  const [control, setControl] = useState<HTMLElement | null>(null)
  // A page may still be loading: a control counts as missing only after a while.
  const [missing, setMissing] = useState(false)
  useEffect(() => {
    setControl(null)
    setMissing(false)
    if (!name) return
    let gone = Date.now()
    const look = () => {
      const found = [...document.querySelectorAll<HTMLElement>(`[data-guide="${CSS.escape(name)}"]`)].find(
        (one) => one.getClientRects().length > 0 && getComputedStyle(one).visibility !== "hidden",
      )
      if (found) gone = Date.now()
      setControl(found ?? null)
      setMissing(!found && Date.now() - gone > 1500)
    }
    look()
    const timer = window.setInterval(look, 150)
    return () => window.clearInterval(timer)
  }, [name])
  return { control, missing }
}

const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i
const focusable = 'button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])'

export function TourProvider({ org, organizationName, page, children }: { org: string; organizationName: string; page: string; children: ReactNode }) {
  const { pathname } = useLocation()
  const { visit, leave } = useAssistantActions()
  const [running, setRunning] = useState<Running | null>(null)
  const step = running?.tour.steps[running.step]
  const [, , , section, resource] = pathname.split("/")
  const address = (of: Running) => {
    const next = of.tour.steps[of.step].page
    const [about] = next.split(".")
    return pageAddress(org, next, about === section && uuid.test(resource ?? "") ? resource : of.items[about])
  }
  // Some pages hold several of the guides' pages, such as an editor's tabs.
  const to = running && address(running)
  const here = Boolean(step) && (step!.page === page || (!!to && !to.choose && to.path === pathname))
  const { control, missing } = useControl(step && here && !step.needs ? step.control : null)
  /** The focus goes to the marked control when the person came by a button that is gone. */
  const takeFocus = useRef(false)

  const open = (of: Running) => {
    const to = address(of)
    if (to && to.path !== pathname) visit(to.path)
  }
  const go = (of: Running) => {
    if (of.step >= of.tour.steps.length) return setRunning(null)
    setRunning(of)
  }
  const next = (byButton: boolean) => {
    if (!running) return
    takeFocus.current = byButton
    go({ ...running, step: running.step + 1 })
  }
  const live = useRef({ next, open })
  live.current = { next, open }

  // The person did the step: they pressed the control, or came to the next step's page.
  useEffect(() => {
    if (!control || step?.done !== "click") return
    const pressed = (event: MouseEvent) => {
      if (event.target instanceof Node && control.contains(event.target)) live.current.next(false)
    }
    document.addEventListener("click", pressed, true)
    return () => document.removeEventListener("click", pressed, true)
  }, [control, step])
  const following = running?.tour.steps[running.step + 1]
  useEffect(() => {
    if (step?.done === "visit" && following?.page === page) live.current.next(false)
  }, [step, following, page])

  // A step on another page opens it, once: after that the person may go where they like.
  // What they pressed may already be taking them there.
  const opened = useRef<object | null>(null)
  /** On another page for longer than it takes to open one. */
  const [away, setAway] = useState(false)
  useEffect(() => {
    setAway(false)
    if (here) opened.current = step ?? null
    if (!running || !step || here || step.needs) return
    const timer = window.setTimeout(() => {
      if (opened.current === step) return setAway(true)
      opened.current = step
      live.current.open(running)
      setAway(true)
    }, 700)
    return () => window.clearTimeout(timer)
  }, [running, step, here])

  useEffect(() => {
    if (!control) return
    control.scrollIntoView({ block: "nearest" })
    if (!takeFocus.current) return
    takeFocus.current = false
    const target = control.matches(focusable) ? control : control.querySelector<HTMLElement>(focusable)
    target?.focus({ preventScroll: true })
  }, [control])

  const value = useMemo<TourValue>(
    () => ({
      running,
      start: (tour, items = {}) => {
        const first = { tour, step: 0, items }
        takeFocus.current = true
        opened.current = tour.steps[0]
        setRunning(first)
        if (tour.steps[0].needs) return
        if (tour.steps[0].page === page) leave()
        else live.current.open(first)
      },
      stop: () => setRunning(null),
    }),
    [running, page, leave],
  )

  let marker: ReactNode = null
  if (running && step) {
    const last = running.step + 1 === running.tour.steps.length
    const choosing = !here && to?.choose && to.path === pathname
    const show = step.needs || (here ? control || missing : away)
    const note = step.needs
      ? `You need permission to ${step.needs} for this. Ask an administrator of ${organizationName}.`
      : choosing
        ? `Open the ${to.choose} you mean. The control is marked there.`
        : !here
          ? "This step is on another page."
          : missing
            ? // A phone keeps all but one of a page's actions behind one button.
              document.querySelector('[data-slot="page-header"] [aria-label="More actions"]')
              ? "This control is not in view. Look under More actions (…) at the top."
              : "This control is not on the page right now."
            : null
    marker = show && (
      <GuideMarker
        key={running.step}
        target={control}
        step={running.step + 1}
        steps={running.tour.steps.length}
        onStop={() => setRunning(null)}
        actions={
          step.needs || choosing ? null : !here ? (
            to && (
              <Button size="sm" variant="outline" onClick={() => open(running)}>
                Take me there
              </Button>
            )
          ) : (
            <Button size="sm" variant="outline" onClick={() => next(true)}>
              {last ? "Finish" : "Next"}
            </Button>
          )
        }
      >
        <p>{step.text}</p>
        {note && <p className="mt-1 text-meta text-muted-foreground">{note}</p>}
      </GuideMarker>
    )
  }
  return (
    <TourContext.Provider value={value}>
      {children}
      {marker}
      <p className="sr-only" aria-live="polite">
        {running && step ? `Step ${running.step + 1} of ${running.tour.steps.length}. ${step.text}` : ""}
      </p>
    </TourContext.Provider>
  )
}

/** Starts a tour, or stops it while it runs. */
export function ShowMe({ tour, items, onStart, variant = "default" }: { tour: HelpTour; items?: TourItems; onStart?: () => void; variant?: "default" | "outline" }) {
  const { running, start, stop } = useTour()
  if (running?.tour.id === tour.id)
    return (
      <Button size="sm" variant="outline" onClick={stop}>
        Stop
      </Button>
    )
  return (
    <Button
      size="sm"
      variant={variant}
      onClick={() => {
        start(tour, items)
        onStart?.()
      }}
    >
      Show me
    </Button>
  )
}
