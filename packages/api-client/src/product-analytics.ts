/**
 * Product analytics (spec 055, ADR-085): what people do in the portal, sent through the API.
 * What may be sent is contracts/analytics/v1/activities.json; the API drops anything else.
 */

/** The person's side, in their account; null where they have nothing to be told or choose. */
export type ProductAnalytics = {
  included: boolean
  /** Whether they were shown the notice. Nothing may be sent before. */
  notice_seen: boolean
  privacy_notice_url: string
}

export type OrganizationProductAnalytics = {
  included: boolean
  /** Whether somebody chose for the organization; until then it is included unless `own_brand`. */
  chosen: boolean
  own_brand: boolean
}

export type SentActivity = {
  /** A UUID made once for the activity. */
  id: string
  name: string
  /** Milliseconds since it happened. */
  ago: number
  can_manage: boolean
  details: Record<string, string | number | boolean | string[]>
}

export type ActivityBatch = {
  /** A UUIDv7 made for this visit. */
  session: string
  app: { version: string; device: "phone" | "desktop"; installed: boolean }
  /** 1 to 50. */
  activities: SentActivity[]
}

/**
 * Sends a batch once and says nothing of how it went. It keeps out of the way of the
 * person's work (research R8): `ApiClient.request` would call the page offline when this
 * fails and ask for a sign-in when the session has ended, and would send it again.
 * `keepalive` lets it finish when the page is closed.
 */
export async function postActivity(url: string, readToken: () => string | null, batch: ActivityBatch): Promise<void> {
  try {
    const token = readToken()
    await fetch(url, {
      method: "POST",
      credentials: "include",
      keepalive: true,
      headers: { Accept: "application/json", "Content-Type": "application/json", ...(token ? { "X-XSRF-TOKEN": token } : {}) },
      body: JSON.stringify(batch),
    })
  } catch {
    // Lost.
  }
}
