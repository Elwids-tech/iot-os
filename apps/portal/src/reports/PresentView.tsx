import { useCallback, useEffect, useRef, useState } from "react"
import { createPortal } from "react-dom"
import type { ReportContent } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { ChevronLeftIcon, ChevronRightIcon, XIcon } from "lucide-react"
import { FittedPage, PAGE_HEIGHT, PAGE_WIDTH, ReportPageView } from "./pages/ReportPageView"

const NEXT = ["ArrowRight", "ArrowDown", "PageDown", " ", "Enter"]
const BACK = ["ArrowLeft", "ArrowUp", "PageUp", "Backspace"]

/**
 * The pages one after another, full screen (FR-048): by keyboard, a presenter's remote (Page Up
 * and Page Down) or touch. Everything is there before it starts, so it needs no connection. A
 * phone shows the pages stacked instead.
 */
export function PresentView({
  content,
  start = 0,
  draft,
  version,
  issuedOn,
  logo,
  onClose,
}: {
  content: ReportContent
  start?: number
  draft: boolean
  version: number
  issuedOn: string | null
  /** The logo as data, so that it does not need the network later. */
  logo?: string
  onClose: () => void
}) {
  const [at, setAt] = useState(Math.min(start, content.pages.length - 1))
  const root = useRef<HTMLDivElement>(null)
  const stacked = useIsMobile()
  const last = content.pages.length - 1
  const touch = useRef<{ x: number; y: number } | null>(null)
  const close = useRef(onClose)
  close.current = onClose
  const go = useCallback((to: number) => setAt(Math.max(0, Math.min(last, to))), [last])
  const page = content.pages[at]

  useEffect(() => {
    const before = document.activeElement as HTMLElement | null
    const element = root.current!
    element.focus()
    let entered = false
    // Where a browser has no full screen for a page, as on many phones, the pages still cover it.
    element.requestFullscreen?.().then(
      () => {
        entered = true
      },
      () => undefined,
    )
    // Escape leaves the browser's full screen without telling the page of the key.
    const left = () => {
      if (entered && !document.fullscreenElement) close.current()
    }
    document.addEventListener("fullscreenchange", left)
    return () => {
      document.removeEventListener("fullscreenchange", left)
      if (document.fullscreenElement) void document.exitFullscreen()
      before?.focus?.()
    }
  }, [])

  // Each page begins at its top. What had the focus may have gone with the page before, and the
  // keys of a remote must still arrive here.
  useEffect(() => {
    if (!root.current?.contains(document.activeElement)) root.current?.focus()
    root.current?.querySelector("[data-present-page]")?.scrollTo(0, 0)
  }, [at])

  return createPortal(
    <div
      ref={root}
      role="dialog"
      aria-modal="true"
      aria-label={`${content.title}, full screen`}
      tabIndex={-1}
      className="fixed inset-0 z-50 flex flex-col bg-card outline-none"
      onKeyDown={(event) => {
        const control = (event.target as HTMLElement).closest("button, summary, a")
        if (event.key === "Escape") onClose()
        else if (event.key === "Home") go(0)
        else if (event.key === "End") go(last)
        // Space and Enter on a button press it.
        else if (control && (event.key === " " || event.key === "Enter")) return
        else if (NEXT.includes(event.key)) go(at + 1)
        else if (BACK.includes(event.key)) go(at - 1)
        else if (event.key === "Tab") {
          const stops = [...root.current!.querySelectorAll<HTMLElement>("button:not(:disabled), summary, [tabindex='0']")]
          const [first, end] = [stops[0], stops[stops.length - 1]]
          if (!event.shiftKey && document.activeElement === end) first?.focus()
          else if (event.shiftKey && (document.activeElement === first || document.activeElement === root.current)) end?.focus()
          else return
        } else return
        event.preventDefault()
      }}
      onTouchStart={(event) => {
        touch.current = event.touches.length === 1 ? { x: event.touches[0].clientX, y: event.touches[0].clientY } : null
      }}
      onTouchEnd={(event) => {
        if (!touch.current) return
        const [x, y] = [event.changedTouches[0].clientX - touch.current.x, event.changedTouches[0].clientY - touch.current.y]
        touch.current = null
        if (Math.abs(x) > 60 && Math.abs(x) > 2 * Math.abs(y)) go(at + (x < 0 ? 1 : -1))
      }}
    >
      <div data-present-page className="flex min-h-0 flex-1 overflow-y-auto">
        {/* As large as the screen allows with a whole page in sight; a longer page scrolls. */}
        <div className="m-auto w-full" style={stacked ? undefined : { maxWidth: `calc((100dvh - 3.5rem) * ${PAGE_WIDTH / PAGE_HEIGHT})` }}>
          <FittedPage key={page.id} stacked={stacked}>
            <ReportPageView content={content} page={page} number={at + 1} total={content.pages.length} draft={draft} version={version} issuedOn={issuedOn} logo={logo} stacked={stacked} />
          </FittedPage>
        </div>
      </div>
      <div className="flex h-14 shrink-0 items-center justify-between gap-3 border-t px-3">
        <Button variant="ghost" size="sm" onClick={onClose}>
          <XIcon data-icon="inline-start" />
          Close
        </Button>
        <p aria-live="polite" className="text-meta text-muted-foreground tabular-nums">
          Page {at + 1} of {content.pages.length}
          <span className="sr-only">: {page.message?.text}</span>
        </p>
        <div className="flex gap-1">
          <Button variant="ghost" size="icon-sm" aria-label="Previous page" disabled={at === 0} onClick={() => go(at - 1)}>
            <ChevronLeftIcon />
          </Button>
          <Button variant="ghost" size="icon-sm" aria-label="Next page" disabled={at === last} onClick={() => go(at + 1)}>
            <ChevronRightIcon />
          </Button>
        </div>
      </div>
    </div>,
    document.body,
  )
}
