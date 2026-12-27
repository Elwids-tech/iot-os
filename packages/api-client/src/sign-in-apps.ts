/** Applications people sign in to with their account here (spec 052, ADR-079). */

/** What `organization.capabilities.sign_in_apps` says; absent while the platform does not offer it. */
export type SignInAppsCapabilities = { manage: boolean }

export type SignInApplication = {
  uuid: string
  name: string
  /** The platform's address the application is configured with. */
  issuer: string
  client_id: string
  /** Whether it keeps a secret; one in a browser or on a device cannot. */
  confidential: boolean
  /** Where a person may be sent back to. */
  redirect_uris: string[]
  enabled: boolean
  revision: number
  created_at: string
}

/** The answer to registering one: `client_secret` is never shown again. */
export type RegisteredSignInApplication = SignInApplication & { client_secret?: string }

export type SignInApplicationInput = Pick<SignInApplication, "name" | "confidential" | "redirect_uris">

export type SignInScope = "openid" | "profile" | "email"

/** The sign-in waiting in this browser for the person's approval. */
export type SignInAuthorization = {
  /** Sent back with the decision; it ties the decision to this request. */
  auth_token: string
  /** `organization` is who registered it; null for the platform. */
  application: { name: string; organization: string | null }
  redirect_host: string
  scopes: SignInScope[]
  /** Why the person is not let in; null when they may approve. */
  refusal: "not_member" | "application_off" | null
  /** Starts the same request again, for someone who signs in with another account. */
  again_url: string
}
