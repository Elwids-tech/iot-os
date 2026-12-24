import * as React from "react"
import { Popover as PopoverPrimitive } from "radix-ui"
import { XIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"

/** Where the marker stands when there is no control to mark: the middle of the bottom edge. */
const nowhere = {
  getBoundingClientRect: () => new DOMRect(window.innerWidth / 2, window.innerHeight - 16, 0, 0),
}

/**
 * One step of a guided tour: it outlines a control on the page and says beside it, with the
 * step's number, what to do. The person uses the control themselves; the marker never
 * presses it, covers it or takes the focus. Without a target it stands at the bottom of the
 * page and marks nothing.
 */
function GuideMarker({
  target,
  step,
  steps,
  children,
  actions,
  onStop,
}: {
  target: HTMLElement | null
  /** The step's number, from 1. */
  step: number
  steps: number
  /** What to do, in a sentence. */
  children: React.ReactNode
  /** Buttons such as Next. */
  actions?: React.ReactNode
  /** Leaves the tour: the cross, or Escape. */
  onStop: () => void
}) {
  React.useEffect(() => {
    if (!target) return
    target.setAttribute("data-guide-marked", "")
    return () => target.removeAttribute("data-guide-marked")
  }, [target])
  const anchor = React.useRef<{ getBoundingClientRect: () => DOMRect }>(nowhere)
  anchor.current = target ?? nowhere
  // Beside a control, so that what stands under it stays in view; under one in the top bar.
  // A tall one is read from its top.
  const [side, align] = React.useMemo((): ["top" | "right" | "bottom", "start" | "center"] => {
    if (!target) return ["top", "center"]
    const at = target.getBoundingClientRect()
    if (at.top <= 72 || window.innerWidth - at.right <= 320) return ["bottom", "center"]
    return ["right", at.height > 240 ? "start" : "center"]
  }, [target])
  return (
    <PopoverPrimitive.Root open>
      <PopoverPrimitive.Anchor virtualRef={anchor} />
      <PopoverPrimitive.Portal>
        <PopoverPrimitive.Content
          data-slot="guide-marker"
          role="region"
          aria-label={`Step ${step} of ${steps}`}
          side={side}
          align={align}
          sideOffset={target ? 10 : 0}
          collisionPadding={12}
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onInteractOutside={(event) => event.preventDefault()}
          onEscapeKeyDown={(event) => {
            event.preventDefault()
            onStop()
          }}
          className="z-60 flex w-72 flex-col gap-2 rounded-box border border-primary/60 bg-popover p-3 text-body text-popover-foreground shadow-raised outline-hidden data-open:animate-in data-open:fade-in-0"
        >
          <div className="flex items-start gap-2.5">
            <span
              aria-hidden
              className="flex size-6 shrink-0 items-center justify-center rounded-full bg-primary text-meta font-semibold text-primary-foreground tabular-nums"
            >
              {step}
            </span>
            <div className="min-w-0 flex-1 pt-0.5">{children}</div>
            <Button variant="ghost" size="icon-sm" aria-label="Stop" title="Stop" className="-mt-1 -mr-1" onClick={onStop}>
              <XIcon />
            </Button>
          </div>
          <div className="flex items-center gap-2 pl-8.5">
            <span className="flex-1 text-meta text-muted-foreground tabular-nums">
              {step} of {steps}
            </span>
            {actions}
          </div>
          {target && <PopoverPrimitive.Arrow className="fill-primary/60" />}
        </PopoverPrimitive.Content>
      </PopoverPrimitive.Portal>
    </PopoverPrimitive.Root>
  )
}

export { GuideMarker }
