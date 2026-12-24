# Contract: Tours and News in Guides

Two optional keys in a guide's front matter
(`apps/api-go/resources/help/*.md`):

```json
"tours": [{
  "id": "dashboards.share",
  "title": "Share a dashboard",
  "steps": [
    {"page": "dashboards.workspace", "control": "dashboard.share",
     "text": "Open Share.", "done": "click", "required_capabilities": ["dashboards.share"]},
    {"page": "dashboards.workspace", "control": "dashboard.share.people",
     "text": "Choose people or roles.", "done": "manual"}
  ]}],
"news": [{
  "id": "2027-01-dashboard-sharing", "contexts": ["dashboards.workspace"],
  "title": "Share a dashboard with a role", "text": "Its members open it from the library.",
  "tour": "dashboards.share", "until": "2027-03-01"}]
```

- `id` is unique across the library. `tour` names one in it.
- `page` is a key of `contexts.json`. A page about one item uses the one in the conversation,
  or asks which.
- `control` is the value of a `data-guide` attribute in the portal.
- `done` is `click`, `visit` (the next step's page opens, so there is one and it is another
  page) or `manual` (the person presses **Next**).
- At most 8 steps. Loading refuses a guide that breaks these rules, as it does today.
- `pnpm --filter @iot-os/portal lint` fails when a guide names a control that no portal
  source file marks.
- `required_capabilities` uses the names in `domain/help`. `dashboards.share` is new there; an
  unknown name is refused.
- A person who lacks a step's capability is told which permission is needed. The control is
  not marked.
- News is hidden once seen, after `until`, and from people who may not read the guide.
