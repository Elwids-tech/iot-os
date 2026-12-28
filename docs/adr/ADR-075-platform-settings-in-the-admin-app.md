# ADR-075: Platform Feature Switches Are Managed in the Admin App

**Status:** Accepted (spec 049)
**Date:** 2026-12-25
**Amends:** [ADR-018](ADR-018-agent-access-oauth.md), [ADR-033](ADR-033-partner-applications-act-for-a-person.md),
[ADR-056](ADR-056-writing-to-a-buildings-server.md)
**Relates to:** [ADR-049](ADR-049-self-sign-up.md), [ADR-079](ADR-079-sign-in-with-iot-os.md), [spec 010](../../specs/010-assistant-provider-settings/spec.md),
[spec 049](../../specs/049-admin-feature-switches/spec.md)

## Context

A deployment switches AI agents, partner connections, sign-in apps, the assistant, its
answers about the portal and writing to buildings with environment variables, and names itself the same way
(`PLATFORM_NAME`, `PLATFORM_URL`, `IOT_AGENTS_REDIRECT_DOMAINS`, `PUBLIC_MAP_STYLE_URL`).
The API reads its settings once, when it starts
([`settings.Read`](../../apps/api-go/support/settings/settings.go)), so each change means
editing a file on the server and restarting services.

ADR-018, ADR-033 and ADR-056 each name the environment variable as the outer switch, and
spec 010 kept the assistant's switch there. ADR-079 leaves sign-in apps off until the
operator switches them on, without saying where. Sign-up (ADR-049) and the assistant's
provider, model, keys and limits are already saved in the database and changed in the
admin app.

## Decision

- **The platform's feature switches and preferences are saved in the database** and changed
  by super administrators on one admin page. The set is the one spec 049 lists.
- **The environment value is the default, not the authority.** It applies, setting by
  setting, until a value is saved, so an upgrade changes nothing. A saved value wins.
- **Changes apply without a restart**, within 10 seconds, in every process. Settings in
  this set are no longer read once at start-up.
- **A switch cannot be turned on without its prerequisite**, and can always be turned off.
  Deployment creates missing signing keys and never replaces existing ones.
- **The layers stay.** Writing to a building still needs the platform, organization and
  connection switches. Agents and partner connections still need the organization's, and a
  sign-in app still has to be registered and turned on.
- **Every change is audited**, and no AI tool can reach these settings (constitution V:
  the assistant stays off by default, and every feature works without it).
- **Secrets and anything that changes what runs stay in the environment**: keys and
  credentials, the platform's own address, device adapters, portal addresses, demo data and
  infrastructure.

## Consequences

- Turning a feature on no longer needs server access or a restart.
- Control of writing to building equipment moves from whoever can edit the server's
  environment to any super administrator. Two-step sign-in, a confirmation and the
  activity log guard it, and the organization and connection switches still apply.
- The environment can no longer force a feature off once a value is saved. An operator
  who must do that without the admin app changes the database.
- The environment file stops telling the whole truth. The admin page shows both values,
  and release checks report the effective one.
- The API must read these values while running, and the portal and admin apps must take
  the platform's name and map style from the platform instead of from their containers.
