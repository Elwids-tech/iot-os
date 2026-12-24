/**
 * A dialog and a sheet close when the person presses outside them. The marker of a guided
 * step stands outside, so pressing it is not that.
 */
export function keepOpenForGuide(event: CustomEvent<{ originalEvent: Event }>) {
  const target = event.detail.originalEvent.target
  if (target instanceof Element && target.closest('[data-slot="guide-marker"]')) event.preventDefault()
}
