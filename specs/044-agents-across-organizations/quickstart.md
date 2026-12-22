# Quickstart: Agent Connections Across Organizations (Spec 044)

Run against the dev stack with the Go API (`IOT_API_BUILD=go ./taskw devices:up`),
`IOT_AGENTS_ENABLED=true`, and two organizations A and B with agent access on, plus C with
it off. Use the MCP Inspector or Claude Code as the agent.

1. **Member, all organizations.** As a member of A, B and C, connect and choose **All my
   organizations**. `list_organizations` returns A and B and names C as switched off.
2. **A call must name its organization.** `find_devices` without `organization_uuid` is
   refused with `organization_required`; with A it returns A's devices and names A.
3. **Isolation.** `get_device_health` in B with a device of A answers `not_found`.
4. **Drafts per organization.** Prepare a dashboard in A; open its `review_url`, apply it,
   and check it exists in A only.
5. **Super administrator.** As a super administrator who is a member of nothing, connect
   with all organizations and read devices in A. Switch A's agent access off: the next
   call to A is refused and B still answers.
6. **Administrator stop.** As A's administrator, open Settings → AI apps: the connection is
   listed with A's calls only. Disconnect it: A refuses the next call, B still answers, and
   the person's list shows it stopped in A.
7. **One organization.** Connect again choosing only A: no `organization_uuid` in the tool
   schemas, no `list_organizations`, and answers as before.
8. **PHP build.** With `IOT_API_BUILD=php`, a wider connection's call answers the refusal
   message, and Settings → AI apps lists it without failing.
