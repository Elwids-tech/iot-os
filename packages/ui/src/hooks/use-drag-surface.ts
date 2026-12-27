import { useRef } from "react"

/** A place on the surface, 0 to 1 from its left and its top. */
export type SurfacePoint = { x: number; y: number }

const share = (at: number, from: number, length: number) => Math.max(0, Math.min(1, (at - from) / length))

/**
 * Pointer handling of a bar or a colour area: press or drag anywhere on it. A finger that
 * turns out to scroll the page cancels the drag, so scrolling past a control sets nothing.
 * The surface says which way it leaves to the page with `touch-pan-y` or `touch-none`.
 */
export function useDragSurface({
  inset = 0,
  disabled = false,
  onDrag,
  onDrop,
  onCancel,
}: {
  /** Pixels at the left and right that hold the grip at either end. */
  inset?: number
  disabled?: boolean
  onDrag: (point: SurfacePoint) => void
  onDrop?: (point: SurfacePoint) => void
  onCancel?: () => void
}) {
  const pointer = useRef<number | null>(null)
  const place = (event: React.PointerEvent<HTMLElement>): SurfacePoint => {
    const box = event.currentTarget.getBoundingClientRect()
    return {
      x: share(event.clientX, box.left + inset, box.width - inset * 2),
      y: share(event.clientY, box.top, box.height),
    }
  }
  function cancel() {
    if (pointer.current === null) return
    pointer.current = null
    onCancel?.()
  }
  return {
    cancel,
    handlers: {
      onPointerDown(event: React.PointerEvent<HTMLElement>) {
        if (disabled || event.button !== 0 || !event.isPrimary) return
        event.currentTarget.setPointerCapture(event.pointerId)
        pointer.current = event.pointerId
        // Keys carry on from where the finger or mouse left off.
        event.currentTarget.querySelector("input")?.focus({ preventScroll: true })
        event.preventDefault()
        onDrag(place(event))
      },
      onPointerMove(event: React.PointerEvent<HTMLElement>) {
        if (pointer.current === event.pointerId) onDrag(place(event))
      },
      onPointerUp(event: React.PointerEvent<HTMLElement>) {
        if (pointer.current !== event.pointerId) return
        pointer.current = null
        onDrop?.(place(event))
      },
      onPointerCancel: cancel,
    },
  }
}
