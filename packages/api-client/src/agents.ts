/**
 * AI agent access (spec 004): people connect MCP clients such as Claude to one organization.
 * Partner applications acting for a person (ADR-033) connect the same way at `operate`.
 */

/** The organization's switch and whether the signed-in person may change it. */
export type AgentCapabilities = {
  enabled: boolean
  manage: boolean
}

export type AgentAccessSettings = {
  enabled: boolean
  /** The deployment offers AI agents; the page also serves partner connections. */
  agents_available: boolean
  can_manage: boolean
  /** The address people give their agent. */
  connector_url: string
  /** Applications acting for a person (ADR-033): the deployment's switch and the organization's. */
  partner_connections: { available: boolean; enabled: boolean }
}

/** `operate` is a partner application's (ADR-033), never an AI agent's. */
export type AgentAccessLevel = "read" | "draft" | "operate"

/** An organization the person may connect an agent to. */
export type AgentAuthorizationOrganization = {
  uuid: string
  name: string
  /** False while the organization's agent access (or partner connections) is switched off. */
  available: boolean
  /** `no_permission`: the person may not command devices, so a partner application cannot act for them. */
  reason: "switched_off" | "no_permission" | null
  /** The person may switch agent access on for this organization. */
  can_manage: boolean
}

/** The agent connection waiting for the signed-in person's decision. */
export type AgentAuthorization = {
  /** Sent back with the decision; it ties the decision to this request. */
  auth_token: string
  client: { name: string; self_declared: boolean; client_uri: string | null }
  /** Where the agent receives the result. */
  redirect_host: string
  organizations: AgentAuthorizationOrganization[]
  access_levels: AgentAccessLevel[]
  /** For a partner application acting for the person (ADR-033); null for an AI agent. */
  application: { uuid: string; name: string } | null
}

export type AgentAuthorizationDecision = { redirect_to: string }

export type AgentConnectionState = "active" | "expired" | "revoked" | "unavailable"

/** One person's agent acting in one organization. */
export type AgentConnection = {
  uuid: string
  agent: { name: string; redirect_host: string }
  organization: { uuid: string; name: string }
  access_level: AgentAccessLevel
  /** The partner application acting for the person (ADR-033); null for an AI agent. */
  application: { uuid: string; name: string } | null
  created_at: string
  last_used_at: string | null
  expires_at: string
  state: AgentConnectionState
  revoked_reason: "person" | "administrator" | "membership_removed" | "password_reset" | "refresh_reuse" | "replaced" | "application_changed" | null
  /** Administrators' list only. */
  user?: { id: number; name: string; email: string }
}

/** One tool call; arguments and results are never stored. */
export type AgentActivityEntry = {
  tool: string
  outcome: "answered" | "refused" | "failed"
  reason: string | null
  targets: string[]
  duration_ms: number
  created_at: string
}

export type AgentActivityPage = {
  data: AgentActivityEntry[]
  meta: { current_page: number; last_page: number; total: number }
}
