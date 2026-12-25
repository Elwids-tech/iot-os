# Assistant

## Tools (general, onboarding and profile subjects)

| Tool | Gives | Rules |
| --- | --- | --- |
| `read_thresholds` | parameters of tagged or named devices and profiles that can have thresholds, what applies, how many devices a profile has, and ranges drawn on a named dashboard | the person's permissions; never a stored reading unless the organization allows it (ADR-068) |
| `propose_thresholds` | a proposal, section `thresholds` | needs `Threshold.manage`, else says who has it; validates as the editor does; each value carries its basis (`person`, `dashboard`, `profile`, `readings`) |

## Proposal

Items of `profile`, `parameter`, the tagged devices, `definition`, `recipients`, `basis`.
Saving takes a `scope` per item, `profile` or `device`, which the person picks on the card
where the profile has other devices (FR-037). It checks permission and each set's revision
again and calls the editor's save. A later proposal supersedes a pending one.

The card shows each range, level, hold and recipients, and counts no devices. When the person
asks for the preview, the portal fetches it itself, so its figures reach no model. Numbers the person or the
proposal supplied count as allowed figures in a reply.

## Offers

A card drawn by the portal from `GET thresholds/offers`. **Suggest thresholds** starts a
conversation with the profile named; nothing calls the model before that. While drafting a
profile the onboarding and profile prompts ask once which readings should alert.
