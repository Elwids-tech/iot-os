import * as React from "react"
import { ChevronDownIcon, ChevronUpIcon, XIcon } from "lucide-react"
import { Dialog as DialogPrimitive } from "radix-ui"

import { ToolbarButton } from "@iot-os/ui/components/data-table"
import { keepToastsLeftOf } from "@iot-os/ui/components/sonner"
import { cn } from "@iot-os/ui/lib/utils"

/** What the sheet dims: the page and the navigation, never a panel docked beside them. */
const BEHIND = '[data-slot="sidebar-inset"], [data-slot="sidebar"]'

/**
 * One row of a list, opened over it: the sheet slides in from the right and the list stays
 * in place behind it, so closing it returns to the same row, filters and scroll. The arrows
 * (and J and K) step through the list without closing it.
 *
 * The page behind cannot be used while it is open, but a panel docked to the right edge
 * can: the sheet stands to its left, by the shell's `--docked-right`, so the assistant and
 * the guides can be read beside the record. For phones give the record a page of its own.
 */
export function RecordSheet({
  open,
  onClose,
  title,
  position,
  previous,
  next,
  actions,
  returnFocus,
  className,
  children,
}: {
  open: boolean
  onClose: () => void
  /** What kind of record this is, e.g. "Alert"; the content carries its name. */
  title: string
  /** Where the record stands in the list, e.g. "1 of 5". */
  position?: string
  /** Steps to the neighbouring row; leave both out when the record is not in the list. */
  previous?: { label: string; onSelect?: () => void }
  next?: { label: string; onSelect?: () => void }
  /** Icon buttons before the arrows. */
  actions?: React.ReactNode
  /** The element to focus once closed, usually the row's link. */
  returnFocus?: () => HTMLElement | null | undefined
  className?: string
  children: React.ReactNode
}) {
  const content = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    if (!open) return
    const behind = [...document.querySelectorAll<HTMLElement>(BEHIND)].filter((element) => !element.inert)
    for (const element of behind) element.inert = true
    return () => {
      for (const element of behind) element.inert = false
    }
  }, [open])
  // On the document: at either end of the list the arrow just clicked is disabled, which
  // drops the focus to the page, and the keys must go on working.
  const step = React.useEffectEvent((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return
    const target = event.target as HTMLElement
    if (target !== document.body && !content.current?.contains(target)) return
    if (target.closest("input,textarea,select,[contenteditable],[role=combobox]")) return
    const to = event.key === "j" ? next : event.key === "k" ? previous : undefined
    if (!to?.onSelect) return
    event.preventDefault()
    to.onSelect()
  })
  React.useEffect(() => {
    if (!open) return
    document.addEventListener("keydown", step)
    return () => document.removeEventListener("keydown", step)
  }, [open])
  return (
    <DialogPrimitive.Root modal={false} open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogPrimitive.Portal>
        <div
          aria-hidden="true"
          data-slot="record-sheet-scrim"
          data-state={open ? "open" : "closed"}
          onClick={onClose}
          className="fixed inset-0 z-40 bg-black/40 duration-200 data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0 xl:right-[var(--docked-right,0px)]"
        />
        <DialogPrimitive.Content
          ref={content}
          data-slot="record-sheet"
          aria-describedby={undefined}
          tabIndex={-1}
          onOpenAutoFocus={(event) => {
            // The sheet itself, not its first button, so it is announced and read from the top.
            event.preventDefault()
            content.current?.focus({ preventScroll: true })
          }}
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            returnFocus?.()?.focus({ preventScroll: true })
          }}
          // Only the scrim, Close and Escape close it: a docked panel is used beside it.
          onInteractOutside={(event) => event.preventDefault()}
          onEscapeKeyDown={(event) => {
            const focused = document.activeElement
            if (focused && focused !== document.body && !content.current?.contains(focused)) event.preventDefault()
          }}
          className={cn(
            "fixed inset-y-0 right-0 z-40 flex w-[min(54rem,94vw)] flex-col border-l bg-background text-foreground shadow-overlay outline-none",
            "xl:right-[var(--docked-right,0px)] xl:w-[min(54rem,calc(100vw-var(--docked-right,0px)-3rem))]",
            "transition-[right] duration-200 ease-out data-open:animate-in data-open:slide-in-from-right-16 data-open:fade-in-0 data-closed:animate-out data-closed:slide-out-to-right-16 data-closed:fade-out-0",
            className,
          )}
        >
          <ToastRoom sheet={content} />
          <header className="flex min-h-(--bar-h) shrink-0 items-center gap-2 border-b px-4">
            <DialogPrimitive.Title className="mr-auto text-heading">{title}</DialogPrimitive.Title>
            {actions}
            {position && <span className="text-meta text-muted-foreground tabular-nums">{position}</span>}
            {previous && (
              <ToolbarButton icon={<ChevronUpIcon />} label={previous.label} disabled={!previous.onSelect} onClick={previous.onSelect} />
            )}
            {next && <ToolbarButton icon={<ChevronDownIcon />} label={next.label} disabled={!next.onSelect} onClick={next.onSelect} />}
            <ToolbarButton icon={<XIcon />} label="Close" onClick={onClose} />
          </header>
          {/* Its own width decides the layout inside, not the window's. */}
          <div data-slot="record-sheet-body" className="@container/record min-h-0 flex-1 overflow-y-auto overscroll-contain">
            {children}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}

/** Toasts stack to the left of the open sheet, so they never cover its buttons. */
function ToastRoom({ sheet }: { sheet: React.RefObject<HTMLElement | null> }) {
  React.useEffect(() => keepToastsLeftOf(sheet.current), [sheet])
  return null
}
