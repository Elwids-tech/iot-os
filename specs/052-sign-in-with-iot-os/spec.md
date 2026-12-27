# Feature Specification: Sign in with IoT OS

**Feature Branch**: `spec/052-sign-in-with-iot-os`

**Created**: 2026-12-26

**Status**: Built and frozen (2026-12-27). Lasting behaviour: [sign-in applications](../../docs/features/sign-in-apps.md)

**Input**: User description: "IoT OS becomes an OpenID Connect provider so other
applications can sign people in with their IoT OS account. Both our own apps and
customers' own apps: each organization registers its own sign-in apps and only its
members can sign in to them; platform administrators can also register apps open to
everyone. Any member can sign in. The app learns who the person is and gets no access
to devices or data. Sign-out included."

## Why

People who use IoT OS also use other tools: dashboards, a digital twin, a customer's
own portal. Each one keeps its own accounts and passwords today. IoT OS already signs
people in, with two-step sign-in and passkeys, but it cannot tell another application
who signed in. It approves applications that act on devices or read data, never one
that only wants to know the person.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - An organization's members sign in to its own application (Priority: P1)

An organization administrator registers an application, such as a Grafana server or a
company portal, and receives the details to paste into it. A member opens that
application, chooses to sign in with IoT OS, signs in once, approves, and arrives in
the application as themselves.

**Why this priority**: This is the feature. Without it no application can use IoT OS
accounts.

**Independent Test**: Register an application in one organization, configure an
off-the-shelf product with the details shown, and sign in as a member who may only view.

**Acceptance Scenarios**:

1. **Given** an administrator with the right to manage sign-in applications, **When**
   they register one with a name and return address, **Then** they are shown everything
   the application needs, and the secret only this once.
2. **Given** a registered application and a signed-out member, **When** the member
   chooses to sign in there, **Then** they sign in on IoT OS as usual (including
   two-step or a passkey), approve, and return to the application signed in.
3. **Given** a member who has approved the application before and is signed in to
   IoT OS, **When** they open it again, **Then** they are signed in with no password
   and no approval screen.
4. **Given** a person who is not a member of the organization, **When** they try to
   sign in to its application, **Then** they are told why, and the application learns
   nothing about them.
5. **Given** a member who may not command devices or change anything, **When** they
   sign in, **Then** it works the same as for anyone else.
6. **Given** a signed-in application, **When** it uses what it received to read
   devices, readings or anything else, **Then** every request is refused.

---

### User Story 2 - Administrators and people stay in control (Priority: P2)

An administrator turns an application off, replaces its secret or removes it. A person
sees which applications they signed in to and disconnects one. A member who leaves the
organization can no longer sign in to any of its applications.

**Why this priority**: Customers cannot adopt sign-in they cannot withdraw. It must
ship before anyone relies on the feature.

**Independent Test**: With one signed-in member, remove them from the organization and
confirm the application cannot sign them in again or renew their sign-in.

**Acceptance Scenarios**:

1. **Given** a member signed in to an application, **When** they are removed from the
   organization, **Then** the next sign-in is refused and the application's attempt to
   renew their sign-in or ask who they are fails.
2. **Given** an application, **When** an administrator turns it off or removes it,
   **Then** nobody can sign in to it and existing sign-ins cannot be renewed.
3. **Given** an application, **When** an administrator replaces its secret, **Then**
   the old secret stops working, the application keeps its identifier, and members are
   not asked to approve again.
4. **Given** a person's list of connected applications, **When** they disconnect one,
   **Then** it asks them to approve again the next time.
5. **Given** any of these changes, or a sign-in, **When** an administrator opens the
   activity log, **Then** it says who, which application and when.

---

### User Story 3 - Applications open to everyone on the platform (Priority: P3)

A platform administrator registers one of the operator's own applications once, and
people of every organization can sign in to it. The operator may mark it as its own,
so people are not asked to approve it. An application that already acts for a person,
such as the digital twin sending commands, can learn who that person is in the same
approval.

**Why this priority**: It serves the operator's own products. Customers get value
from stories 1 and 2 without it.

**Independent Test**: Register a platform application and sign in to it with members of
two different organizations; confirm neither sees anything about the other.

**Acceptance Scenarios**:

1. **Given** a platform application, **When** any person with an account signs in,
   **Then** it learns who they are and nothing about their organizations.
2. **Given** a platform application marked as the operator's own, **When** a person
   signs in the first time, **Then** no approval screen appears.
3. **Given** someone who is not a platform administrator, **When** they try to
   register, change or remove a platform application, **Then** they are refused.
4. **Given** an application that acts for a person, **When** it also asks who they are,
   **Then** one approval names both, and it receives their identity.

---

### User Story 4 - Signing out (Priority: P4)

A person who signs out of an application can be signed out of IoT OS too. An
application that gives an address for it is told when a person signs out of IoT OS or
loses access, so it can end its own session.

**Why this priority**: Sign-in is useful without it, and many applications only clear
their own session.

**Independent Test**: With two applications signed in, sign out from one through
IoT OS and confirm the other is told.

**Acceptance Scenarios**:

1. **Given** a signed-in application, **When** it sends the person to IoT OS to sign
   out, **Then** their IoT OS session ends and they return to an address the
   application registered.
2. **Given** an application with a sign-out notice address, **When** the person signs
   out of IoT OS, is removed from the organization, or the application is turned off,
   **Then** the application is told which person within a minute.
3. **Given** an application that cannot be reached, **When** the notice fails, **Then**
   it is retried for a limited time, sign-out on IoT OS still succeeds, and the failure
   is visible to the application's managers.

### Edge Cases

- A person belongs to several organizations: an organization's application only ever
  learns about their membership of that one, and a platform application learns none.
- A super administrator who is not a member of an organization cannot sign in to its
  application.
- A super administrator acting as someone else cannot sign in to any application in
  that person's name.
- A person who must set up two-step sign-in finishes that before any application
  learns who they are.
- A person's email has not been confirmed: the application is told so, not told it is
  confirmed.
- A person's name or email changes: the identifier stays the same, and the next
  sign-in carries the new values.
- The return address does not exactly match a registered one: the person stays on
  IoT OS with an explanation, and is never sent to the unregistered address.
- The same person approved an application in one browser and removes the approval in
  another: the application cannot renew.
- The feature is switched off for the platform: nothing about it is offered, and
  applications' registrations are kept for when it is switched on again.
- An account reached through a customer's own web address: see Assumptions; sign-in
  for applications happens on the platform's address.

## Requirements *(mandatory)*

### Functional Requirements

**Standard behaviour**

- **FR-001**: The platform MUST act as an OpenID Connect provider, so that a product or
  library supporting the standard can be configured from the platform's issuer address,
  a client identifier and a secret, with no code written for IoT OS.
- **FR-002**: The application MUST receive a stable identifier for the person that
  never changes and is never given to anyone else, and, when it asks and the person
  agrees, their name, their email and whether the email is confirmed. Nothing else
  about the person is shared.
- **FR-003**: Signing in MUST use the platform's own sign-in, with its two-step,
  passkey, rate limits and requirements. The application never sees a password.
- **FR-004**: A sign-in MUST grant no access to devices, readings, dashboards, alerts
  or any other platform data, and MUST NOT be usable where an application token or an
  agent or partner connection is required.
- **FR-005**: A person already signed in to the platform MUST reach an approved
  application without entering anything.
- **FR-006**: An application MUST be able to renew a sign-in without the person, for
  as long as they still qualify.

**Who may sign in**

- **FR-007**: An organization's application MUST admit only current members of that
  organization, checked at sign-in and again at every renewal and identity request.
- **FR-008**: A platform application MUST admit any person with an account, and MUST
  NOT reveal their organizations.
- **FR-009**: The platform MUST ask for the person's approval the first time, naming
  the application, who registered it and what it will learn. It remembers the approval
  until the person disconnects, the application asks for more, or it is unused for 90
  days. A platform application marked as the operator's own skips the approval.

**Registering and managing**

- **FR-010**: People allowed to manage an organization's sign-in applications MUST be
  able to register, rename, turn off, remove, and replace the secret of them, and see
  who signed in and when. This is a permission of its own, held by organization
  administrators by default.
- **FR-011**: Platform administrators MUST be able to do the same for platform
  applications, and to turn off any organization's application.
- **FR-012**: A registration MUST state its return addresses (secure addresses, or the
  person's own machine for testing), and may be a server application that keeps a
  secret or a browser or device application that cannot. Every sign-in MUST be
  protected against a stolen return code, for both kinds.
- **FR-013**: The secret MUST be shown once and stored so it cannot be read back.
- **FR-014**: An application that acts for a person (ADR-033) MUST be able to ask for
  their identity within the same approval.

**Control and sign-out**

- **FR-015**: A person MUST see every application they signed in to, with the date of
  last use, and be able to disconnect it.
- **FR-016**: Removing a member, turning off or removing an application, or
  disconnecting it MUST stop renewals and identity requests at once.
- **FR-017**: An application MUST be able to send a person to the platform to sign
  out, returning only to a registered address. Signing out of the platform MUST stop
  renewals of the sign-ins made in that browser.
- **FR-018**: An application that registers a sign-out notice address MUST be told,
  with proof that the notice comes from the platform, when a person it signed in signs
  out or loses access.

**Platform rules**

- **FR-019**: The feature MUST be off until the platform's operator switches it on.
- **FR-020**: Registrations, changes, approvals, sign-ins, disconnections and refused
  sign-ins MUST appear in the activity log, without secrets or codes.
- **FR-021**: The assistant and outside AI agents MUST NOT register, change or approve
  sign-in applications. The assistant can explain how and link to the page.
- **FR-022**: Existing sign-in, agent connections, partner connections and application
  tokens MUST keep working unchanged.

### Key Entities

- **Sign-in application**: a registered application. Name, who registered it (an
  organization or the platform), return addresses, optional sign-out addresses, kind
  (keeps a secret or not), on or off, and whether it is the operator's own.
- **Approval**: a person's agreement that one application may learn who they are.
  What it may learn, when it was given and last used.
- **Sign-in**: one occasion a person signed in to an application, used for renewal,
  sign-out notices and the activity log.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An administrator connects an off-the-shelf product in under 10 minutes
  using only what the platform shows and the published guide.
- **SC-002**: A person already signed in reaches an approved application in under 3
  seconds with nothing to type.
- **SC-003**: At least two unrelated off-the-shelf products and one standard library
  sign people in with no code written for IoT OS, and the standard's basic
  conformance checks pass.
- **SC-004**: After a member is removed, no sign-in or renewal for that organization's
  applications succeeds, from the next request on.
- **SC-005**: In tests with two organizations, neither can see, change or sign in
  through the other's applications.
- **SC-006**: With the feature switched off, the platform behaves as before.

## Assumptions

- **One issuer, the platform's own address.** Organizations with their own web address
  (ADR-050) sign in on the platform's address, see the platform's name there, and may
  have to sign in again. Signing in on a customer's own address is a later decision.
- **No roles or groups.** An application learns who the person is, not their role.
  Products that map roles from the provider set them in the product. Sharing roles is
  a later addition.
- **No organization list.** A platform application cannot tell which organizations a
  person belongs to.
- **No organization switch.** Registering an application is the organization's
  opt-in, and each one can be turned off. The platform has one switch.
- **No plan limit.** Sign-in applications are not a paid allowance in this version.
- **The platform switch** joins the admin app's settings if spec 049 is built first;
  until then the operator sets it on the server.
- Web and browser applications are covered. Phone apps with their own address schemes
  are out of scope.

## Out of scope

- Signing in **to** IoT OS with Google, Microsoft, SAML or another provider.
- Directory sync (SCIM) and creating accounts from another system.
- Letting a sign-in application read data or act on devices. That remains application
  tokens and partner connections.
