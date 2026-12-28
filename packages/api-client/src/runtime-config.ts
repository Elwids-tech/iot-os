/** Public, non-secret values injected by the web container before modules load. */
type RuntimeUrls = Partial<Record<"VITE_API_URL" | "VITE_PORTAL_URL" | "VITE_ADMIN_URL" | "VITE_MAP_STYLE_URL", string>>
/** The brand of the portal address the page was opened on (spec 036, contracts/portal-bootstrap.md). */
export type RuntimeBrand = {
  product_name: string
  short_name: string
  support_url: string | null
  logo: string | null
  logo_dark: string | null
  icon: string | null
  touch_icon: string | null
  /** The platform's name for the **Powered by** line, or null when the account's plan hides it. */
  powered_by: string | null
  /** The platform's site, which the line links to (`PLATFORM_URL`); null or absent leaves it plain text. */
  powered_by_url?: string | null
}
/** The portal address the page was opened on. Absent on the platform's own address. */
export type RuntimeAddress =
  | { kind: "name" | "domain"; host: string; state: "active" | "unreachable" }
  | { state: "not_in_use" }
  | { state: "moved"; to: string }
export type RuntimeConfig = RuntimeUrls & {
  environment?: string
  address?: RuntimeAddress
  brand?: RuntimeBrand | null
  sign_up?: boolean
  /** The deployment's name for the platform (`PLATFORM_NAME`), drawn as its wordmark. */
  platform_name?: string
}
declare global { interface Window { __IOT_CONFIG__?: RuntimeConfig } }
const config = (): RuntimeConfig | undefined => (typeof window !== "undefined" ? window.__IOT_CONFIG__ : undefined)
export function runtimeConfig(key: keyof RuntimeUrls | "environment", fallback?: string): string | undefined {
  return config()?.[key] || fallback
}
/** The billing account's address this page runs on, or null on the platform's own. */
export function runtimeAddress(): Extract<RuntimeAddress, { host: string }> | null {
  const address = config()?.address
  return address && "host" in address ? address : null
}
/** The brand to show before anyone signs in, or null for the platform's own name. */
export function runtimeBrand(): RuntimeBrand | null {
  return (runtimeAddress() && config()?.brand) || null
}
/** The platform's own product name: the one place the web apps spell it (spec 036, FR-009). */
export const PLATFORM_NAME = "IoT OS"
/**
 * The platform's name, for its wordmark where no account's brand is in effect (the sign-in
 * pages): what the API answers (loadPlatform), else `PLATFORM_NAME` on the web container,
 * else PLATFORM_NAME here.
 */
export function platformName(): string {
  return config()?.platform_name?.trim() || PLATFORM_NAME
}
/** What the product is called on this page's host: the address's brand, else the platform's name. */
export function productName(): string {
  return runtimeBrand()?.product_name ?? PLATFORM_NAME
}
/**
 * The API's origin. On an address an empty `VITE_API_URL` means the page's own origin
 * (a custom domain serves the API itself); elsewhere it means "use the build's value".
 */
export function runtimeApiUrl(fallback?: string): string | undefined {
  const configured = config()?.VITE_API_URL
  if (!configured && runtimeAddress() && typeof window !== "undefined") return window.location.origin
  return configured || fallback
}

/** How long a page waits for the platform's name before it starts without it. */
const PATIENCE = 2_000

/**
 * Asks the platform for its name and map, which a super administrator can change (spec 049),
 * and lays the answer over what the container was started with. Call it before the first
 * render, so that no page shows an old name for a moment. Without an answer the container's
 * values stand. An account's address does not ask: its `runtime-config.js` is the API's own.
 */
export async function loadPlatform(apiUrl: string): Promise<void> {
  if (config()?.address) return
  try {
    const response = await fetch(`${apiUrl.replace(/\/+$/, "")}/api/v1/platform`, { credentials: "omit", headers: { Accept: "application/json" }, signal: AbortSignal.timeout(PATIENCE) })
    if (!response.ok) return
    const { data } = (await response.json()) as { data?: { name?: unknown; map_style_url?: unknown } }
    if (typeof data?.name !== "string") return
    window.__IOT_CONFIG__ = { ...config(), platform_name: data.name, VITE_MAP_STYLE_URL: typeof data.map_style_url === "string" ? data.map_style_url : "" }
  } catch {
    // Offline, too slow, or not JSON.
  }
}
