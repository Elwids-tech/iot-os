# Feature Specification: Platform Features Managed in the Admin App

**Feature Branch**: `spec/049-admin-feature-switches`

**Created**: 2026-12-25

**Status**: Built and frozen (2026-12-27). Lasting behaviour: [platform features](../../docs/features/platform-settings.md)

**Input**: The owner found that turning a platform feature on or off by editing an
environment file is painful, and asked for these settings to be kept by the platform so
that an administrator can change them in the admin app. The owner agreed that secrets and
settings that change which services run stay with the server, and that the rest move.

## Context

Today a person with access to the server changes these values in its environment file and
restarts services. Each is read once, when a service starts.

| Setting | Server value today | Unset means |
| --- | --- | --- |
| AI agents | `IOT_AGENTS_ENABLED` | Off |
| Partner connections | `IOT_PARTNER_CONNECTIONS_ENABLED` | Off |
| Sign-in apps | `IOT_SIGN_IN_APPLICATIONS_ENABLED` | Off |
| Assistant | `IOT_ASSISTANT_ENABLED` | Off |
| Assistant answers questions about the portal | `IOT_HELP_AI_ENABLED` | Off |
| Writing to building equipment | `IOT_BUILDING_WRITES_ENABLED` | Off |
| Platform name | `PLATFORM_NAME` | The built-in name |
| Platform website | `PLATFORM_URL` | No link |
| Return addresses agents may register | `IOT_AGENTS_REDIRECT_DOMAINS` | Any |
| Map style | `PUBLIC_MAP_STYLE_URL` | The built-in map |

What exists today, and what this feature has to respect:

- **Some settings are already managed in the admin app.** The assistant's provider, model,
  keys and limits follow the server's values until someone saves them
  ([spec 010](../010-assistant-provider-settings/spec.md)). Self sign-up is opened there
  ([ADR-049](../../docs/adr/ADR-049-self-sign-up.md)).
- **Organizations have their own switches.** AI agents, partner connections and writing to
  buildings are each also switched per organization, and writing per connection as well.
  These stay exactly as they are. The platform's switch remains the outer one.
- **Sign-in apps have no organization switch.** An organization registers its own, and each
  one can be turned off ([spec 052](../052-sign-in-with-iot-os/spec.md)). While the
  platform's switch is off, neither app shows anything about them.
- **Spec 010 kept the assistant's switch on the server.** This feature changes that.
- **Some features need more than a switch.** Agents, partner connections and
  sign-in apps need the platform's signing keys, the assistant needs a provider key, and writing to buildings
  needs device adapters to be installed.

In this document a **platform setting** is one row of the table above, the **server
value** is what the server's environment says, and a **saved value** is what an
administrator has chosen in the admin app.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Turn AI agents, partner connections and sign-in apps on or off (Priority: P1)

A super administrator opens **Platform features** in the admin app, sees what is on, and
switches AI agents, partner connections or sign-in apps on. It works at once. Nobody signs
in to the server or restarts anything.

**Why this priority**: This is the pain the owner reported, and it is enough on its own to
prove the whole path: a saved value, its effect without a restart, and its record.

**Independent Test**: On a deployment where the server value is off, switch partner
connections on in the admin app, then have an organization turn on its own switch and a
person connect an application.

**Acceptance Scenarios**:

1. **Given** AI agents are off and the signing keys exist, **When** a super administrator
   switches them on, **Then** organization administrators see their own switch under
   **Settings → AI apps**, and agents can connect, without any restart.
2. **Given** AI agents are on with connected people, **When** a super administrator
   switches them off, **Then** a confirmation says what stops, and afterwards no agent can
   read or connect. The connections are kept.
3. **Given** they were switched off, **When** they are switched on again, **Then** the kept
   connections work without anyone connecting again.
4. **Given** nothing has ever been saved, **When** the deployment is upgraded to this
   feature, **Then** every setting behaves as it did before the upgrade.
5. **Given** any change, **When** someone opens the platform's activity log, **Then** it
   shows who changed which setting, from what to what, and when.
6. **Given** sign-in apps are off and the signing keys exist, **When** a super administrator
   switches them on, **Then** organizations can register one under **Settings → Sign-in
   apps** and people can sign in to it, without any restart.
7. **Given** people sign in to other applications with their account here, **When** a super
   administrator switches sign-in apps off, **Then** the confirmation says how many
   applications people can no longer sign in to, and afterwards no sign-in starts or is
   renewed. The applications and approvals are kept, and work again when it is switched on.

---

### User Story 2 - Turn the assistant on or off (Priority: P2)

A super administrator switches the assistant, and its answers about the portal, on or off
beside the other features. The AI assistant page still holds the provider, model, keys and
limits.

**Why this priority**: The rest of the assistant's setup is already in the admin app, so
its switch is the one part that still needs the server.

**Independent Test**: With a saved provider key and the server value off, switch the
assistant on and ask it a question in the portal.

**Acceptance Scenarios**:

1. **Given** a provider key is saved or set on the server, **When** the assistant is
   switched on, **Then** people can start a reply without any restart.
2. **Given** no key exists for the chosen provider, **When** a super administrator views
   the switch, **Then** it cannot be turned on, says a key is needed and links to the AI
   assistant page.
3. **Given** the assistant is off, **When** a super administrator views **answers about the
   portal**, **Then** it cannot be turned on and says the assistant is off.
4. **Given** the assistant is switched off, **When** a person opens the portal, **Then** no
   new reply can be started, earlier conversations are kept, and everything that does not
   need the assistant keeps working.

---

### User Story 3 - Turn writing to building equipment on or off (Priority: P2)

A super administrator switches writing to buildings for the whole platform, with a
confirmation that says what will happen to equipment.

**Why this priority**: It controls real equipment, so it needs more care than the others
and follows the pattern once it is proven.

**Independent Test**: With the organization and connection switches on, switch the
platform's switch off and confirm a command is refused; switch it on and confirm the same
command is carried out.

**Acceptance Scenarios**:

1. **Given** writing is off, **When** a super administrator switches it on, **Then** a
   confirmation says that commands will reach real equipment wherever the organization and
   the connection also allow it, and after confirming, connections with a write sign-in can
   write without anyone deploying by hand.
2. **Given** writing is on with overrides in force, **When** a super administrator switches
   it off, **Then** the confirmation says how many overrides are in force and that the
   platform will not be able to release them.
3. **Given** writing is switched off, **When** a person, an application or an automation
   sends a command to a building, **Then** it is refused with the same reason as today, and
   automations show why they stopped.
4. **Given** an override's duration ends while writing is off, **Then** it is listed as not
   released and its alert is raised, as today.
5. **Given** device adapters are not installed, **When** a super administrator views the
   switch, **Then** it cannot be turned on and says why.

---

### User Story 4 - Change the platform's name, website, map and return addresses (Priority: P3)

A super administrator changes the platform's name, its website link, the map style and
the addresses agents may return to.

**Why this priority**: These change rarely. They are the same kind of chore, but nobody is
blocked by them.

**Independent Test**: Change the platform name and website, then load a sign-in page and
a branded portal address.

**Acceptance Scenarios**:

1. **Given** a new platform name is saved, **When** someone loads a sign-in page or a
   portal address afterwards, **Then** the new name is used, and so are the **Powered
   by** line and the places that name the platform when no brand is in effect.
2. **Given** a website or map style that is not a secure web address, **When** it is saved,
   **Then** it is refused and the current value stays.
3. **Given** return addresses are narrowed, **When** an agent registers another address,
   **Then** it is refused. Agents already registered keep working.
4. **Given** a saved value is cleared back to the server's, **Then** the server value
   applies again and the page says so.

### Edge Cases

- **Two super administrators save at once**: the second is refused and offered the saved
  values, as other platform settings pages do.
- **One setting saved, others untouched**: only that setting stops following the server.
  A later change of another server value still applies to it.
- **A server value changed after a value was saved**: the saved value wins, and the page
  shows both, so nobody edits the file and wonders why nothing happened.
- **A prerequisite is lost while a setting is on** (a key removed, adapters taken out): the
  setting shows **on, but not working** with the reason. It can always be turned off.
- **Upgrade with a feature on and its prerequisite missing**: it stays on and is shown the
  same way. The upgrade does not fail and does not switch it off.
- **A service that has been running through a change** (background work, scheduled
  releases, a long reply): it follows the new value for the next piece of work. A reply
  already being written may finish.
- **The settings cannot be read**: features that are off by default are treated as off, and
  writing to buildings is refused.
- **Restore from a backup**: saved values come back with the database. Server values come
  from the restored environment.
- **Someone is already signed in to another application when sign-in apps are switched
  off**: that application keeps its own session until it asks the platform again. The
  confirmation says so.
- **A platform administrator who is not a super administrator** does not see the page and
  is refused if they try to use it directly.

## Requirements *(mandatory)*

### Functional Requirements

**The page**

- **FR-001**: The admin app MUST have one **Platform features** page listing every platform
  setting with its effective value, where that value comes from (saved or server), and who
  last changed it and when.
- **FR-002**: Only super administrators MUST be able to see or change it.
- **FR-003**: A super administrator MUST be able to return any saved setting to following
  the server value.
- **FR-004**: Every change, including returning to the server value, MUST be recorded in
  the activity log with the person, the setting and both values.
- **FR-005**: A save that would overwrite another person's newer change MUST be refused.

**Where a value comes from**

- **FR-006**: A setting with no saved value MUST use the server value, and otherwise the
  same default as today.
- **FR-007**: A saved value MUST override the server value, one setting at a time.
- **FR-008**: Upgrading to this feature MUST NOT change the behaviour of any deployment.
- **FR-009**: A change MUST apply to every part of the platform within 10 seconds, without
  restarting a service. Web pages take it up when next loaded.

**Prerequisites and confirmation**

- **FR-010**: A setting whose prerequisite is missing MUST NOT be turned on. The page MUST
  say what is missing and what to do. It MUST always be possible to turn a setting off.
- **FR-011**: The prerequisites are: signing keys for AI agents, partner connections
  and sign-in apps; a key for the chosen provider for the assistant; the assistant being on for answers about
  the portal; installed device adapters for writing to buildings.
- **FR-012**: Deploying MUST create any missing signing keys for an existing deployment,
  and MUST never replace keys that exist.
- **FR-013**: Turning writing to buildings on or off, and turning off AI agents, partner
  connections, sign-in apps or the assistant, MUST ask for confirmation that states the effect.
- **FR-014**: The confirmation for turning writing off MUST state the number of overrides
  in force.

**What a switch does**

- **FR-015**: Off MUST behave exactly as the server value off behaves today, and on as on.
  Nothing is deleted when a feature is switched off.
- **FR-016**: Changing writing to buildings MUST update every connection that has a write
  sign-in, as changing an organization's switch does today.
- **FR-017**: Organization and connection switches MUST be unchanged, and MUST still be
  required.
- **FR-018**: Nothing on this page MUST be reachable by an AI assistant or agent.

**What stays on the server**

- **FR-019**: Secrets, keys and service credentials, the platform's own address,
  device adapters, portal addresses, staging demo data and every infrastructure setting MUST remain server settings.
- **FR-020**: Release checks that ask whether a feature is on MUST report what is in
  effect, not only the server value.

### Key Entities

- **Platform setting**: one named feature or preference of the deployment, with its server
  value, an optional saved value and its prerequisite.
- **Saved value**: what a super administrator chose, with who and when.
- **Activity entry**: the record of one change, with the old and new effective values.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A super administrator turns a feature on in under one minute, with no access
  to the server and no restart.
- **SC-002**: A change is in effect everywhere within 10 seconds.
- **SC-003**: Upgrading an existing deployment changes none of the ten settings' behaviour.
- **SC-004**: Every change can be traced to a person and a time.
- **SC-005**: No setting can be turned on in a state where it cannot work.
- **SC-006**: After writing is switched off, no new command reaches any building.

## Assumptions

- **Super administrators are the right people.** They already manage the assistant's keys
  and retention, and they sign in with two steps.
- **The server cannot force a feature off.** A saved value wins over the server value. An
  operator who must switch something off without the admin app uses the database, as for
  other saved settings.
- **The application's name in account emails is not this setting.** Invitations, password
  and security emails use the server's application name, which stays on the server.
- **Self sign-up and the assistant's provider settings stay where they are.** This feature
  does not move pages that already work.
- **Portal addresses stay on the server** because they also need DNS and changes outside
  the application. Moving them later would be a separate change.
- **Device adapters stay on the server** because switching them on starts more services.
- **Local development** keeps working from the root environment file, since nothing is
  saved in a fresh database.
