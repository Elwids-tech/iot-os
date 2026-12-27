import { describe, expect, it } from "vitest"
import type { Organization } from "@iot-os/api-client"
import { agentAccessOffered, canManageAgents, connectSteps, isAuthorizeUrl, isSignOutUrl, revocationLabel } from "./model"

const organization = (capabilities: Organization["capabilities"]): Organization => ({
  uuid: "org",
  name: "Acme",
  slug: "acme",
  capabilities,
})

describe("agent access visibility", () => {
  it("is hidden while the deployment does not offer it", () => {
    expect(agentAccessOffered(undefined)).toBe(false)
    expect(agentAccessOffered(organization({ manage_administration: true, features: { device_adapters: true } }))).toBe(false)
    expect(
      agentAccessOffered(organization({ manage_administration: true, features: { device_adapters: false, agent_access: false } })),
    ).toBe(false)
    expect(
      agentAccessOffered(organization({ manage_administration: false, features: { device_adapters: false, agent_access: true } })),
    ).toBe(true)
  })

  it("is shown for applications acting for a person alone (ADR-033)", () => {
    expect(
      agentAccessOffered(
        organization({ manage_administration: false, features: { device_adapters: false, agent_access: false, partner_connections: true } }),
      ),
    ).toBe(true)
    expect(revocationLabel("application_changed")).toBe("Its application was changed or revoked")
  })

  it("lets only administrators switch it", () => {
    expect(canManageAgents(organization({ manage_administration: false, agents: { enabled: true, manage: false } }))).toBe(false)
    expect(canManageAgents(organization({ manage_administration: true, agents: { enabled: false, manage: true } }))).toBe(true)
    expect(canManageAgents(organization({ manage_administration: true }))).toBe(false)
  })

  it("puts the connector address into every client's steps", () => {
    const url = "https://api.example.com/mcp"
    const steps = connectSteps(url)
    expect(steps.map((item) => item.client)).toEqual(["Claude.ai and Claude Desktop", "Claude Code", "Other MCP clients"])
    for (const item of steps) expect(item.steps.join(" ")).toContain(url)
  })
})

describe("returning to an agent's authorize request", () => {
  const api = "https://api.example.com/"

  it("accepts only the API's authorize endpoint", () => {
    expect(isAuthorizeUrl("https://api.example.com/oauth/authorize?client_id=x", api)).toBe(true)
    expect(isAuthorizeUrl("https://evil.example.org/oauth/authorize", api)).toBe(false)
    expect(isAuthorizeUrl("https://api.example.com.evil.org/oauth/authorize", api)).toBe(false)
    expect(isAuthorizeUrl("http://api.example.com/oauth/authorize", api)).toBe(false)
    expect(isAuthorizeUrl("https://api.example.com/oauth/token", api)).toBe(false)
    expect(isAuthorizeUrl("https://user:pass@api.example.com/oauth/authorize", api)).toBe(false)
    expect(isAuthorizeUrl("javascript:alert(1)", api)).toBe(false)
    expect(isAuthorizeUrl("not a url", api)).toBe(false)
  })

  it("keeps signing out apart", () => {
    expect(isSignOutUrl("https://api.example.com/oauth/logout?state=x", "https://api.example.com")).toBe(true)
    expect(isSignOutUrl("https://api.example.com/oauth/authorize", "https://api.example.com")).toBe(false)
    expect(isAuthorizeUrl("https://api.example.com/oauth/logout", "https://api.example.com")).toBe(false)
    expect(isSignOutUrl("https://evil.example.org/oauth/logout", "https://api.example.com")).toBe(false)
  })

  it("treats loopback names alike in development", () => {
    expect(isAuthorizeUrl("http://127.0.0.1:8001/oauth/authorize?x=1", "http://localhost:8001/")).toBe(true)
    expect(isAuthorizeUrl("http://127.0.0.1:9000/oauth/authorize", "http://localhost:8001/")).toBe(false)
  })
})
