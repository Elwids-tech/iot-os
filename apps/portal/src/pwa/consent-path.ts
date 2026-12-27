/**
 * Whether the router draws a consent page for this path: an AI agent asking to connect
 * (`/connect`), a sign-in to another application (`/authorize`), or one asking to sign the
 * person out (`/sign-out`). It ignores case,
 * trailing slashes and percent encoding, so the service worker must too: only nginx sends the
 * headers that stop those pages being framed.
 */
export function isConsentPath(pathname: string): boolean {
  let path = pathname
  try {
    path = decodeURIComponent(pathname)
  } catch {
    // A malformed escape: the router reads the path as it is.
  }
  return /^\/(connect|authorize|sign-out)\/*$/i.test(path)
}
