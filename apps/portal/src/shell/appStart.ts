import { standalone } from "../pwa/install"
import { startedOver } from "./tabMemory"

/**
 * The main screen of the section an address is in, when the address is further in: the
 * list for an alert, the device's list for a device. Null for a main screen and for
 * pages outside an organization.
 */
export function mainScreenOf(path: string): string | null {
  const found = /^(\/organizations\/[^/?#]+\/([^/?#]+))\/[^/?#]/.exec(path)
  return found ? found[1] : null
}

/**
 * A push opens the installed app on its alert with nothing before it, and a phone's back
 * gesture would then leave the app. This puts the alert's list under it, before the router
 * starts (spec 056, R12). Only on a phone, in the installed app, at the start of a window.
 */
export function putMainScreenUnder(page: Pick<Window, "history" | "location" | "matchMedia"> = window, installed: () => boolean = standalone) {
  const { history, location } = page
  const here = location.pathname + location.search + location.hash
  const main = mainScreenOf(location.pathname)
  if (!main || history.length > 1 || history.state || !installed() || !page.matchMedia("(max-width: 767px)").matches) return
  // `idx` is the router's own count of the steps in this window.
  history.replaceState({ idx: 0, key: "start", usr: null }, "", main)
  history.pushState({ idx: 1, key: "opened", usr: null }, "", here)
  startedOver(main)
}
