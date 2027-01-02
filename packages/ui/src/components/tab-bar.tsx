import * as React from "react"
import { Link, type To } from "react-router-dom"

import { cn } from "@iot-os/ui/lib/utils"
import { keepToastsAbove } from "@iot-os/ui/components/sonner"

/** At least this much shorter than the window, the visible part has a keyboard under it. */
const KEYBOARD = 150

const typing = () =>
  document.activeElement instanceof HTMLElement &&
  document.activeElement.matches("input:not([type=checkbox], [type=radio], [type=range], [type=button]), textarea, select, [contenteditable=true], [contenteditable='']")

/** True while a field has the focus and the phone's keyboard covers part of the page. */
export function useKeyboardOpen() {
  const [open, setOpen] = React.useState(false)
  React.useEffect(() => {
    const view = window.visualViewport
    if (!view) return
    // Measured at 1×: pinching makes the visible part smaller too.
    const look = () => setOpen(window.innerHeight - view.height * view.scale >= KEYBOARD && typing())
    view.addEventListener("resize", look)
    document.addEventListener("focusin", look)
    document.addEventListener("focusout", look)
    return () => {
      view.removeEventListener("resize", look)
      document.removeEventListener("focusin", look)
      document.removeEventListener("focusout", look)
    }
  }, [])
  return open
}

export type TabBarItem = {
  id: string
  label: string
  icon: React.ReactNode
  to: To
  /** Given to the page with the address, for a shell that tells a tab from a link. */
  state?: unknown
  current?: boolean
  /** How many things wait there; nothing shows for 0. */
  count?: number
  /** What the count counts, for screen readers: "waiting for you". */
  countLabel?: string
  onClick?: (event: React.MouseEvent<HTMLAnchorElement>) => void
}

/**
 * Phones: the app's main screens, along the bottom (spec 056). Put it last in the shell's
 * column, where it sticks to the bottom of the screen and takes its own room. It makes
 * way for a page's own bottom bar (`data-sticky-bar`, in globals.css) and for the phone's
 * keyboard, and toasts stand above it.
 */
export function TabBar({ items, label = "Main", className }: { items: TabBarItem[]; label?: string; className?: string }) {
  const keyboard = useKeyboardOpen()
  return (
    <nav
      ref={keepToastsAbove}
      data-slot="tab-bar"
      aria-label={label}
      hidden={keyboard}
      className={cn("sticky bottom-0 z-30 border-t bg-card pb-[env(safe-area-inset-bottom)] [&[hidden]]:hidden", className)}
    >
      <ul className="grid h-[min(--spacing(14),72px)] auto-cols-fr grid-flow-col pr-[max(--spacing(1),env(safe-area-inset-right))] pl-[max(--spacing(1),env(safe-area-inset-left))]">
        {items.map((item) => (
          <li key={item.id} className="min-w-0">
            <Link
              to={item.to}
              state={item.state}
              onClick={item.onClick}
              aria-label={item.count ? `${item.label}, ${item.count > 99 ? "more than 99" : item.count} ${item.countLabel ?? ""}`.trim() : undefined}
              aria-current={item.current ? "page" : undefined}
              className="flex h-full flex-col items-center justify-center gap-0.5 rounded-sm text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-[current]:text-primary"
            >
              <span className="relative [&_svg]:size-[min(1.375rem,28px)]">
                {item.icon}
                {item.count ? (
                  <span
                    aria-hidden="true"
                    className="absolute -top-1 left-1/2 ml-1 grid min-w-4.5 place-items-center rounded-full bg-destructive px-1 text-micro leading-4.5 font-semibold text-background tabular-nums ring-2 ring-card"
                  >
                    {item.count > 99 ? "99+" : item.count}
                  </span>
                ) : null}
              </span>
              {/* The bar and its icons stop growing with the text before they cover the page. A name fits its fifth of the screen at every text size, as a phone's own tab bars do. */}
              <span data-slot="tab-bar-label" className="max-w-full truncate font-medium">
                {item.label}
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
