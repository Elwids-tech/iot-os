/**
 * For the `onCloseAutoFocus` of a menu or popover. Radix returns focus to the trigger a
 * task after the closed layer goes. On a busy page a dialog or the next picker may have
 * opened by then; moving focus would close it, so focus that has already moved on stays
 * where it is.
 */
export function keepMovedFocus(event: Event) {
  if (document.activeElement && document.activeElement !== document.body) event.preventDefault()
}
