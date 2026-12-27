import { ApiError } from "@iot-os/api-client"

/**
 * The session is the browser's, so a sign-in or sign-out in one tab changes it under
 * every other. Tabs tell each other here; `GET me` stays the source of who is signed in.
 */
export type SessionChange = "signed-in" | "signed-out"

const channel = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel("iot-os.session")

/** When a tab here last signed out. The message itself stays a word, which tabs on an older version read too. */
const SIGNED_OUT_AT = "iot-os.signed-out-at"
/** A sign-out heard after this long waited for a tab the browser had put to sleep: more may have happened since. */
const LATE = 5_000

/** Tells the other tabs; this one does not hear itself. */
export function announceSession(change: SessionChange) {
  try {
    if (change === "signed-out") window.localStorage.setItem(SIGNED_OUT_AT, String(Date.now()))
  } catch {
    // Without storage every sign-out counts as heard at once.
  }
  channel?.postMessage(change)
}

/** Whether the sign-out heard now was said a while ago. */
export function heardLate() {
  try {
    const at = Number(window.localStorage.getItem(SIGNED_OUT_AT))
    return at > 0 && Date.now() - at > LATE
  } catch {
    return false
  }
}

/**
 * A sign-out that ended the session, or found it over. It throws what the server
 * answered when it was refused: the person is still signed in, so nothing is cleared.
 */
export const sessionEnded = (logout: Promise<void>) =>
  logout.catch((error) => {
    if (!(error instanceof ApiError && (error.status === 401 || error.status === 419))) throw error
  })

export function onSessionChange(listener: (change: SessionChange) => void) {
  const heard = (event: Event) => listener((event as MessageEvent<SessionChange>).data)
  channel?.addEventListener("message", heard)
  return () => channel?.removeEventListener("message", heard)
}
