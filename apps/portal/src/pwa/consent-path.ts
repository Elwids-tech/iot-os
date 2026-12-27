/**
 * Whether the router draws the agent consent page (`/connect`) for this path. It ignores case,
 * trailing slashes and percent encoding, so the service worker must too: only nginx sends the
 * headers that stop that page being framed.
 */
export function isConsentPath(pathname: string): boolean {
  let path = pathname
  try {
    path = decodeURIComponent(pathname)
  } catch {
    // A malformed escape: the router reads the path as it is.
  }
  return /^\/connect\/*$/i.test(path)
}
