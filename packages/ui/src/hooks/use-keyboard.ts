import * as React from "react"

/** At least this much shorter than the window, the visible part has a keyboard under it. */
const KEYBOARD = 150

const typing = () =>
  document.activeElement instanceof HTMLElement &&
  document.activeElement.matches("input:not([type=checkbox], [type=radio], [type=range], [type=button]), textarea, select, [contenteditable=true], [contenteditable='']")

/** What a phone's keyboard leaves of the window: its height, where it starts in the window and where on the page. */
export type VisiblePart = { height: number; top: number; pageTop: number }

// Measured at 1×: pinching makes the visible part smaller too.
const keyboardOpen = (view: VisualViewport) => window.innerHeight - view.height * view.scale >= KEYBOARD && typing()

function useViewport<T>(read: (view: VisualViewport) => T, none: T, same: (a: T, b: T) => boolean = Object.is) {
  const [value, setValue] = React.useState(none)
  const latest = React.useRef({ read, same })
  latest.current = { read, same }
  React.useEffect(() => {
    const view = window.visualViewport
    if (!view) return
    const look = () => setValue((was) => {
      const next = latest.current.read(view)
      return latest.current.same(was, next) ? was : next
    })
    view.addEventListener("resize", look)
    view.addEventListener("scroll", look)
    document.addEventListener("focusin", look)
    document.addEventListener("focusout", look)
    return () => {
      view.removeEventListener("resize", look)
      view.removeEventListener("scroll", look)
      document.removeEventListener("focusin", look)
      document.removeEventListener("focusout", look)
    }
  }, [])
  return value
}

/** True while a field has the focus and the phone's keyboard covers part of the page. */
export const useKeyboardOpen = () => useViewport(keyboardOpen, false)

/**
 * The part of the window above the phone's keyboard, or null while there is none. Phones lay
 * the keyboard over the page, so something that fills the screen with a field at its bottom
 * takes this size meanwhile, or the field would be under the keys.
 */
export const useVisiblePart = () =>
  useViewport<VisiblePart | null>(
    (view) => (keyboardOpen(view) ? { height: view.height, top: view.offsetTop, pageTop: view.pageTop } : null),
    null,
    (a, b) => a === b || (a !== null && b !== null && a.height === b.height && a.top === b.top && a.pageTop === b.pageTop),
  )
