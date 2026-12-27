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
  /** What a partner application also learns of the person (spec 052). Absent when it asked for nothing. */
  identity_scopes?: import("./sign-in-apps").SignInScope[]
}

export type AgentAuthorizationDecision = { redirect_to: string }

export type AgentConnectionState = "active" | "expired" | "revoked" | "unavailable"

/**
 * A connection's reach (spec 044): one organization, every organization the person
 * belongs to, or every organization for a super administrator. Only the Go build
 * serves the wider two.
 */
export type AgentConnectionReach = "organization" | "member" | "platform"

/** One person's agent, in one organization or across them. */
export type AgentConnection = {
  uuid: string
  agent: { name: string; redirect_host: string }
  reach: AgentConnectionReach
  /** Null in the person's own list for a connection across organizations. */
  organization: { uuid: string; name: string } | null
  /** Where an administrator stopped a connection across organizations (person's list). */
  stopped_in: { uuid: string; name: string }[]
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
  /** The person's own activity across organizations only: where the call ran, or none. */
  organization?: { uuid: string; name: string } | null
}

export type AgentActivityPage = {
  data: AgentActivityEntry[]
  meta: { current_page: number; last_page: number; total: number }
}

/**
 * A review of what an agent prepared (spec 004 US5, served by the Go build only, ADR-060).
 * Titles, summaries and names come from the agent: untrusted text, shown as text.
 */
export type AgentProposalStatus = "open" | "applied" | "discarded" | "expired" | "superseded"

export type AgentDiagnostic = { severity: "error" | "warning"; path: string; message: string }

/** What an applied proposal saved. */
export type AgentProposalResult = { dashboard_uuid: string; portal_url: string } | null

export type AgentReviewProposal = {
  uuid: string
  kind: "dashboard"
  status: AgentProposalStatus
  summary: string
  diagnostics: AgentDiagnostic[]
  /** An error diagnostic stops it from being applied. */
  blocking: boolean
  waiting_for: null
  /** Sent back on apply: the proposal is applied only as it was reviewed. */
  content_hash: string
  created_at: string
  expires_at: string
  applied_at: string | null
  result: AgentProposalResult
  dashboard: {
    /** The dashboard it changes; null for a new one. */
    uuid: string | null
    base_revision: number | null
    name: string | null
    panels: number
    devices: { uuid: string; name: string | null }[]
    /** For a copy: the dashboard copied and the device it shows instead. */
    copy_of: { dashboard_uuid: string; revision: number; device_uuid: string; source_device_uuid: string } | null
    omitted_panels: { id: string; title: string }[]
  }
}

export type AgentReview = {
  uuid: string
  title: string
  status: "open" | "done"
  agent: { name: string } | null
  created_at: string
  untrusted: string
  proposals: AgentReviewProposal[]
}

/** A dashboard proposal's document, to render read-only. */
export type AgentDashboardPreview = {
  name: string
  widgets: unknown[]
  layouts: Record<string, { i: string; x: number; y: number; w: number; h: number }[]> | []
  defaults: unknown
  tags: string[]
  folder: string | null
}

export type AgentReviewApplied = {
  applied: { uuid: string; result: AgentProposalResult }[]
  /** The proposal that stopped the run, if one did; what was applied before it stays applied. */
  failed: { uuid: string; status: number; message: string } | null
}
