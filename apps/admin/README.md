# Admin

The platform administration React app, served on http://localhost:5174:
organizations (create, edit, delete empty ones), their permission ceilings and telemetry
streams, each organization's roles (create, rename, delete, edit permissions), users and
invitations, super administrators (promote, remove, invite), platform administrators
(grant, remove), billing accounts with their branding and portal addresses, plans,
invoices and billing settings ([billing](../../docs/features/billing.md)), the activity
log, telemetry retention, the AI assistant's provider, model, keys and spend limits, and
the support ticket queue ([support](../../docs/features/support.md)); the last two are for
super administrators only. It requires `PlatformAdministration.access`
([access](../../docs/features/access.md#platform-administration)).

```sh
pnpm --filter @iot-os/admin dev      # hot reload; stop the admin container first
pnpm --filter @iot-os/admin lint     # tsc + design-system guardrails
pnpm --filter @iot-os/admin test     # Playwright against a Vite dev server on 4174
```
