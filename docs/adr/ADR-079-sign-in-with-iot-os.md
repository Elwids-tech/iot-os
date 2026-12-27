# ADR-079: IoT OS Is an OpenID Connect Provider for Other Applications

**Status:** Accepted (spec 052)
**Date:** 2026-12-26
**Amends:** [ADR-018](ADR-018-agent-access-oauth.md),
[ADR-033](ADR-033-partner-applications-act-for-a-person.md)
**Relates to:** [spec 052](../../specs/052-sign-in-with-iot-os/spec.md),
[ADR-013](ADR-013-integer-user-ids.md),
[ADR-048](ADR-048-two-step-sign-in-and-passkeys.md),
[ADR-050](ADR-050-brands-and-portal-addresses.md)

## Context

The API is already an OAuth authorization server: AI agents (ADR-018) and partner
applications (ADR-033) send a person to sign in and approve, and get tokens. Both
grant access to the platform. Neither tells the application who the person is, so no
other product can use an IoT OS account to sign people in. The owner asked for that,
for the operator's own applications and for customers'.

Partner applications cannot serve as sign-in. Only a person who may command devices
can approve one, and the token can send commands.

## Decision

1. **The API becomes an OpenID Connect provider**, on the authorization server it
   already has. No separate identity product is added: a single VM or on-premise
   deployment keeps one service and one account per person.
2. **Sign-in is its own kind of client.** It grants identity only. Its tokens are
   refused by the integration API, the MCP server and the portal's API. Agent access
   levels and `operate` are unchanged; a partner client may also ask who the person is.
3. **Two owners.** An organization's client admits only its current members, checked
   at sign-in, at renewal and at each identity request. A platform client, made by a
   platform administrator, admits any account and says nothing about organizations.
4. **The person's identifier is their integer user id** (ADR-013), never reused.
   Email is not the identifier.
5. **One issuer, the platform's own address.** Portal addresses of ADR-050 do not
   serve it, as they do not serve OAuth today.
6. **Approval is remembered.** Unlike agent and partner connections, a person approves
   a sign-in application once, until they disconnect, it asks for more, or it is
   unused for 90 days. A platform client marked as the operator's own needs none.
7. **Off until the operator switches it on.**

This does not decide signing in to IoT OS with another provider, which stays open
(ADR-048, decision 8).

## Alternatives

- **A separate identity server** (Keycloak, Authentik) in front of the platform.
  Rejected: accounts, two-step sign-in and passkeys would move or be copied, and every
  deployment would run another service.
- **A hosted identity service.** Rejected for the reasons in ADR-048.
- **Partner connections with a "who am I" call.** Rejected: not a standard other
  products speak, and it ties sign-in to the power to command devices.
- **A different identifier for each application.** Rejected: the operator's own
  applications need to recognize the same person.

## Consequences

- Other products connect with a standard setup, and the platform's account, with its
  second step, protects them too.
- The token signing keys become something third parties trust. Their public half is
  published, and replacing them must not need any application to be reconfigured.
- The platform now sends personal data (name, email) to applications that
  organizations choose. Each needs the person's approval, except the operator's own,
  and each is listed and revocable.
- Customers with their own web address send their people to the platform's address to
  sign in to applications. Changing that needs an issuer per address and a later ADR.
- A second sign-in surface to defend: return addresses, stolen codes, and consent
  given to an application with a misleading name. The approval screen names the
  organization that registered it.
