import { ApiError } from "@iot-os/api-client"

/**
 * The session is the browser's, so a sign-in or sign-out in one tab changes it under
 * every other. Tabs tell each other here; `GET me` stays the source of who is signed in.
 */
export type SessionChange = "signed-in" | "signed-out"

const channel = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel("iot-os.session")

/** Tells the other tabs; this one does not hear itself. */
export function announceSession(change: SessionChange) {
  channel?.postMessage(change)
}

/** Whether this sign-out ended the session: the other tabs only hear of one that did. */
export const sessionEnded = (logout: Promise<void>) =>
  logout.then(
    () => true,
    (error) => error instanceof ApiError && (error.status === 401 || error.status === 419),
  )

export function onSessionChange(listener: (change: SessionChange) => void) {
  const heard = (event: Event) => listener((event as MessageEvent<SessionChange>).data)
  channel?.addEventListener("message", heard)
  return () => channel?.removeEventListener("message", heard)
}
