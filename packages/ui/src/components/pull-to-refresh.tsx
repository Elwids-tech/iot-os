import * as React from "react"
import { RotateCwIcon } from "lucide-react"

import { cn } from "@iot-os/ui/lib/utils"

/** How far the mark comes down before letting go refreshes, and the furthest it goes, in px. */
const ENOUGH = 64
const FURTHEST = 96
/** A finger moves this far before it is a pull and not a tap. */
const SLOP = 8
/** A quick answer still shows that something happened. */
const SHOWN = 600

/** The mark follows the finger at half its speed, and ever less near the end. */
export const pulled = (distance: number) => (distance <= 0 ? 0 : FURTHEST * (1 - Math.exp(-distance / (2 * FURTHEST))))

/**
 * Whether a pull that starts here is the page's: not in something that scrolls down itself,
 * nor in what follows the finger, such as a map, a slider or a handle.
 */
export function pullsPage(target: Element, page: Element) {
  if (target.closest("input[type=range], [role=slider], [data-no-pull]")) return false
  for (let element: Element | null = target; element && element !== page; element = element.parentElement) {
    const style = getComputedStyle(element)
    if (style.touchAction !== "" && !/auto|manipulation|pan-y/.test(style.touchAction)) return false
    if (/auto|scroll/.test(style.overflowY) && element.scrollHeight > element.clientHeight + 1) return false
  }
  return true
}

/**
 * Pulling a page down from its top asks for everything on it again, as in any phone app.
 * It sits inside the page it refreshes and listens to its parent, so sheets and dialogs,
 * which are drawn elsewhere, keep their own gestures. An installed app has no reload of its
 * own; a browser tab has, so leave it out there. Lists keep refreshing by themselves: this
 * is never the only way.
 */
export function PullToRefresh({ onRefresh }: { onRefresh: () => Promise<unknown> }) {
  const mark = React.useRef<HTMLDivElement>(null)
  const [state, setState] = React.useState<"idle" | "pulling" | "ready" | "refreshing">("idle")
  const refresh = React.useRef(onRefresh)
  refresh.current = onRefresh

  React.useEffect(() => {
    const node = mark.current
    const page = node?.parentElement
    if (!node || !page) return
    let from: { x: number; y: number } | null = null
    let pulling = false
    let busy = false
    let gone = false
    let travel = 0
    const place = (to: number, smoothly: boolean) => {
      travel = to
      node.style.transition = smoothly ? "" : "none"
      node.style.transform = `translate(-50%, ${to ? to : -48}px) rotate(${to * 3}deg)`
      node.style.opacity = String(Math.min(1, to / 24))
    }
    const end = () => {
      from = null
      pulling = false
    }
    const cancel = () => {
      end()
      if (busy) return
      place(0, true)
      setState("idle")
    }
    const start = (event: TouchEvent) => {
      if (busy) return
      if (event.touches.length !== 1) return cancel()
      const touch = event.touches[0]
      if (window.scrollY > 0 || !(event.target instanceof Element) || !pullsPage(event.target, page)) return
      from = { x: touch.clientX, y: touch.clientY }
    }
    const move = (event: TouchEvent) => {
      if (!from) return
      const down = event.touches[0].clientY - from.y
      const across = Math.abs(event.touches[0].clientX - from.x)
      if (!pulling) {
        if (Math.max(Math.abs(down), across) < SLOP) return
        // Up, or sideways: the page's own scrolling, or a swipe back.
        if (down <= across || window.scrollY > 0) return end()
        pulling = true
      }
      if (event.cancelable) event.preventDefault()
      place(pulled(down - SLOP), false)
      setState(travel >= ENOUGH ? "ready" : "pulling")
    }
    const release = () => {
      if (!pulling) return end()
      end()
      if (travel < ENOUGH) return cancel()
      busy = true
      place(ENOUGH, true)
      setState("refreshing")
      void Promise.allSettled([refresh.current(), new Promise((done) => setTimeout(done, SHOWN))]).then(() => {
        busy = false
        if (!gone) cancel()
      })
    }
    place(0, true)
    page.addEventListener("touchstart", start, { passive: true })
    // Not passive: the page must not move under the pull.
    page.addEventListener("touchmove", move, { passive: false })
    page.addEventListener("touchend", release)
    page.addEventListener("touchcancel", cancel)
    return () => {
      gone = true
      page.removeEventListener("touchstart", start)
      page.removeEventListener("touchmove", move)
      page.removeEventListener("touchend", release)
      page.removeEventListener("touchcancel", cancel)
    }
  }, [])

  return (
    <>
      <div
        ref={mark}
        aria-hidden="true"
        data-slot="pull-to-refresh"
        data-state={state}
        className={cn(
          "pointer-events-none fixed top-[env(safe-area-inset-top)] left-1/2 z-40 grid size-10 place-items-center rounded-full border bg-popover text-muted-foreground shadow-raised transition-[transform,opacity] duration-200 ease-out",
          (state === "ready" || state === "refreshing") && "text-primary",
        )}
      >
        <RotateCwIcon className={cn("size-5", state === "refreshing" && "animate-spin")} />
      </div>
      <span role="status" className="sr-only">
        {state === "refreshing" && "Refreshing"}
      </span>
    </>
  )
}
