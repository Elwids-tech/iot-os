# Feature Specification: One Agent Connection for Every Organization a Person Can Open

**Feature Branch**: `feat/044-agents-across-organizations`

**Created**: 2026-12-21

**Status**: Draft

**Input**: Owner request, 2026-12-21, after an agent connected to one organization could
not reach another that the same person opens in the portal: "I think if the MCP access is
allowed in an account and a user has access to it, based on the permissions the user has
the functions exposed by the MCP should be accessible for all available Organizations for
the user." On platform staff: "I think a super admin should have access to everything
he/she can open."

Decision record: [ADR-063](../../docs/adr/ADR-063-agent-connections-across-organizations.md).

## Context

[Spec 004](../004-ai-agent-access/spec.md) ties an agent connection to one organization,
chosen when the person approves it. Two of its rules cause the problem:

- **One connection, one organization.** An agent that holds one connection per address
  cannot work in two organizations. To change organization, the person disconnects the
  agent and approves it again.
- **Members only.** Spec 004 keeps agents out of organizations a platform administrator
  can open without being a member (FR-008, FR-016, FR-017).

Nothing tells the agent or the person that other organizations exist, so a request about
another organization's devices just finds nothing.

This spec lets a connection cover every organization the person can open. It changes
**where** an agent may work, not **what** it may do: agents still only read and prepare
drafts, and every call is still decided by the person's permissions at that moment.

### Words used here

- **Can open**: the portal's own rule. A member can open their organizations; a super
  administrator can open every organization.
- **Reach**: which organizations a connection covers, chosen when it is approved.
- **Reachable now**: an organization in the connection's reach that the person can open,
  with agent access switched on, where no administrator has stopped the connection.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Work in any of my organizations through one connection (Priority: P1)

A person who belongs to several organizations connects their agent once. They ask about
devices in one, then prepare a dashboard in another, without reconnecting.

**Why this priority**: It is the request. Everything else supports it.

**Independent Test**: Connect as a member of two organizations with agent access on.
Read devices in both and prepare a dashboard in one.

**Acceptance Scenarios**:

1. **Given** a person who can open two organizations with agent access on, **When** they
   connect with **All my organizations**, **Then** the agent can list both and use every
   tool in each.
2. **Given** that connection, **When** the agent calls a tool without naming an
   organization, **Then** the call is refused with the organizations to choose from, and
   nothing is read or prepared.
3. **Given** a person who may edit dashboards in A but only view them in B, **When** the
   agent prepares a dashboard in each, **Then** A's is prepared and B's is refused for
   lack of permission.
4. **Given** a dashboard prepared in A, **When** the agent adds to that review while
   naming B, **Then** it gets the answer for a review that does not exist.
5. **Given** a person who joins an organization after connecting, **When** the agent
   lists organizations, **Then** the new one is there without reconnecting.

---

### User Story 2 - A super administrator's agent reaches what they can open (Priority: P1)

A super administrator connects an agent and works in an organization they are not a member
of, as they do in the portal.

**Why this priority**: The owner asked for it directly, and it is the case that failed.

**Independent Test**: As a super administrator who is a member of nothing, connect with
all organizations and read devices in an organization with agent access on.

**Acceptance Scenarios**:

1. **Given** a super administrator, **When** they open the connect page, **Then** it
   offers every organization they can open, and says plainly that **All organizations**
   means every organization on the platform with agent access on, now or later.
2. **Given** such a connection, **When** the agent calls a tool in an organization the
   person is not a member of, **Then** it is answered as it would be for a super
   administrator in the portal.
3. **Given** an organization with agent access off, **When** the agent names it, **Then**
   the call is refused, for a super administrator too.
4. **Given** a person who stops being a super administrator, **When** the agent makes its
   next call, **Then** only organizations they belong to are reachable.
5. **Given** a member who connected all their organizations and later becomes a super
   administrator, **When** the agent makes its next call, **Then** it still reaches only
   their own organizations until they connect again.

---

### User Story 3 - Each organization keeps control (Priority: P1)

An organization administrator sees which agents can work in their organization, what they
did there, and can stop them, without learning about any other organization.

**Why this priority**: A wider connection must not weaken an organization's control or
leak one customer's activity to another.

**Independent Test**: Use one connection in A and B. As A's administrator, read its
activity and stop it; check that B is unaffected and never mentioned.

**Acceptance Scenarios**:

1. **Given** a connection used in A and B, **When** A's administrator opens its activity,
   **Then** they see only the calls made in A.
2. **Given** that connection, **When** A's administrator disconnects it, **Then** it stops
   in A at its next call and keeps working in B, and the person sees where it was stopped.
3. **Given** A's administrator switches agent access off, **When** the agent next calls A,
   **Then** it is refused, and B still answers.
4. **Given** a super administrator who is not a member of A, **When** their agent has
   worked in A, **Then** A's administrator sees that connection with the person's name.
5. **Given** a person removed from A, **When** the agent next calls A, **Then** it gets
   the answer for an organization that does not exist, and B still answers.

---

### User Story 4 - Keep an agent in one organization (Priority: P2)

A person who wants an agent limited to one organization can still choose just that one.

**Why this priority**: Least privilege stays available, and today's connections keep
their meaning.

**Independent Test**: Connect to one organization and check that no tool, list or message
reveals or reaches another.

**Acceptance Scenarios**:

1. **Given** the connect page, **When** the person chooses one organization, **Then** the
   connection behaves exactly as today's do.
2. **Given** a connection made before this feature, **When** it is next used, **Then** it
   still covers only its own organization.

### Edge Cases

- **No organization is reachable now.** Listing answers an empty list that names the
  organizations the person can open whose agent access is off, so the agent can say what
  to switch on.
- **Exactly one is reachable.** A call that names none uses it, and the result says which
  organization answered.
- **An unknown organization, or one the person cannot open.** Both get the same answer.
- **A connection to one organization names another.** The call is refused; it is never
  answered from the connected organization.
- **Two organizations with the same name.** Lists and results carry the identifier too.
- **Text from one organization's devices asks the agent to act in another.** Such text is
  labelled as data. Drafts are the only thing an agent can write, each stays in one
  organization, and a person reviews it there.
- **An organization is deleted.** It leaves the reach. A connection to that one
  organization ends, as today.
- **A partner application acting for a person** ([ADR-033](../../docs/adr/ADR-033-partner-applications-act-for-a-person.md))
  keeps exactly one organization.

## Requirements *(mandatory)*

### Functional Requirements

**Connecting**

- **FR-001**: The connect page MUST let the person choose **All my organizations** or one
  organization, plus the access level. **All** is preselected when the person can open
  more than one organization. *(Amends spec 004 FR-010.)*
- **FR-002**: The connect page MUST offer the organizations the person can open, which for
  a super administrator is every organization. *(Amends spec 004 FR-008.)*
- **FR-003**: For **All**, the page MUST list the organizations reachable now and say that
  organizations the person can open later are included. For a super administrator it MUST
  say that this means every organization on the platform with agent access on.
- **FR-004**: Approving MUST replace the person's earlier connection for the same agent.
- **FR-005**: Existing connections MUST keep their one organization. None may gain reach
  without a new approval.

**Working in an organization**

- **FR-006**: A connection with all organizations MUST offer a tool that lists the
  organizations reachable now, and names those the person can open whose agent access is
  off.
- **FR-007**: Every other tool on such a connection MUST accept the organization it is
  for. When none is named and exactly one is reachable, that one is used; when several
  are, the call MUST be refused and MUST NOT guess.
- **FR-008**: Every call MUST be decided at that moment: the deployment's switch, the
  connection's reach, whether the person can open the organization now, its agent access
  switch, any stop by its administrator, the access level, and the person's permissions
  there. *(Amends spec 004 FR-015 to FR-017.)*
- **FR-009**: A call MUST run within the one organization it names. A record of another
  organization MUST get the answer for one that does not exist, even when the connection
  reaches that organization too.
- **FR-010**: Every result on such a connection MUST name the organization it came from.
- **FR-011**: A review MUST belong to one organization. No proposal may use a device,
  dashboard or review of another.
- **FR-012**: Super administrator reach MUST require both that the person was a super
  administrator when approving and that they are one now. Otherwise the connection
  reaches only the organizations they belong to.
- **FR-013**: Agents MUST NOT gain access to the administration app, to platform-level
  operations or to any action beyond reading and preparing drafts.

**Control and records**

- **FR-014**: An organization's administrators MUST see each such connection whose person
  is a member, or that has made a call in the organization.
- **FR-015**: What they see MUST cover their organization only: calls made there and the
  last use there. It MUST NOT name or count other organizations.
- **FR-016**: An administrator's disconnect of such a connection MUST stop it in their
  organization only, from the next call, and be recorded in that organization's activity
  log.
- **FR-017**: The person MUST see each connection's reach, where it was stopped, and its
  activity in every organization, and be able to end it everywhere at once.
- **FR-018**: Removing a person from an organization MUST take that organization out of the
  reach from the next call. A password reset, account removal and 90 days without use MUST
  end the connection, as today.
- **FR-019**: Every call MUST be recorded against the organization it named. Calls with no
  organization MUST be visible to the person only.

**Builds**

- **FR-020**: The feature is built in the Go build only ([ADR-060](../../docs/adr/ADR-060-new-work-in-the-go-build.md)).
  A deployment that goes back to PHP MUST refuse such a connection with a clear message,
  and MUST NOT fail or widen it.

### Key Entities

- **Connection**: one person, one agent, one access level and a reach: one organization,
  the person's organizations, or every organization a super administrator can open.
- **Stop**: an organization administrator's decision that a connection no longer works in
  their organization.
- **Activity entry**: one tool call, in the organization it named, or in none.

## Success Criteria *(mandatory)*

- **SC-001**: A person with ten organizations asks questions about all ten after
  connecting an agent once.
- **SC-002**: In isolation tests, no call returns, prepares or records anything outside
  the organization it named, for members and super administrators.
- **SC-003**: Losing access (removal, switch off, stop, loss of super administrator) takes
  effect at the next call in every test.
- **SC-004**: Every connection made before the release answers exactly as before.
- **SC-005**: Naming the organization adds no more than 20 ms to a call at the 95th
  percentile.

## Assumptions

- The organization switch keeps its meaning: off by default, set by its administrator.
  It is each customer's consent, so it binds super administrators too.
- One access level covers the whole connection. The person's permissions narrow it in
  each organization.
- The rate limits stay per connection.
- Platform staff who are not super administrators can open only their own organizations
  in the portal, so the same holds for their agents.

## Out of Scope

- Comparing or combining organizations in one call.
- Choosing several but not all organizations.
- The portal page where a person reviews and applies proposals (spec 004, User Story 5).
  It is built separately and works unchanged with this feature.
- Any new write or live action for agents.
