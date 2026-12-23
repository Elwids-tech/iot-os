# Activity log

The platform's one audit trail: who changed what, in which organization, and when
([spec 024](../../specs/024-activity-log/spec.md),
[ADR-028](../adr/ADR-028-activity-log.md)). Platform administrators read what people did
as a timeline in the admin app.

Code: API [`domain/audit`](../../apps/api-go/domain/audit) (recording:
[`activity.go`](../../apps/api-go/domain/audit/activity.go), words:
[`catalogue_list.go`](../../apps/api-go/domain/audit/catalogue_list.go)) and the admin feed
[`platformactivity.go`](../../apps/api-go/domain/administration/platformactivity.go);
admin [`ActivityPage`](../../apps/admin/src/pages/ActivityPage.tsx); kit
[`activity-timeline`](../../packages/ui/src/components/activity-timeline.tsx).

## Storage

Events live in the table `activity_log`:

| Column | Holds |
| --- | --- |
| `event` | The action code, such as `device.updated` |
| `causer_type`, `causer_id` | The person who acted (integer id); empty for system events |
| `organization_id` | The organization whose data changed; empty at platform level |
| `subject_type`, `subject_id` | The record acted on, when the recorder was given one |
| `subject_uuid`, `subject_name` | The subject's UUID and its name at the time |
| `attribute_changes` | `{attributes, old}`: new and old values of the fields an edit changed |
| `properties` | Details of the action; `changed` lists fields that changed but are not diffed |

The `*_type` columns hold names such as `App\Domain\Shared\Models\User`. They are stored
values, listed in [`support/php/classes.go`](../../apps/api-go/support/php/classes.go), and do not name
code.

## Recording

Record in the transaction of the change, so a rolled-back change leaves nothing:

```go
audit.Record(ctx, audit.Entry{Action: "site.updated", Organization: &organization, Actor: &actor,
	Subject: subject, Changed: changed, Old: old})
```

- The actor is never taken from the signed-in user implicitly; pass it, or `nil` for
  a system event.
- Fields named like secrets (`password`, `token`, `secret`, `api_key`, `private_key`,
  `client_secret`, `credentials`) are dropped from details and changes at any depth.
- Large documents (dashboard layouts and widgets, profile extensions) are listed in
  `details.changed` instead of diffed.
- A new action gets a sentence and a subject kind in
  [`catalogue_list.go`](../../apps/api-go/domain/audit/catalogue_list.go); without one
  it shows its code in words.

Recorded so far: devices (including moves to another organization: `device_move.started`,
`.completed` and `.failed` in both organizations, `device.moved_out` and `device.moved_in`
per device, and `device_link.history_stopped` in both organizations when the source stops
sharing the readings from before a move), configurations, commands, sites, location bindings,
geofences, telemetry captures and retention; device profiles (created, edited, each
draft change, published, deleted); adapters; dashboards (created, edited, duplicated,
a version restored, sharing changed, archived, restored from the archive, deleted);
automations (including archived and restored) and alerts; applications and
webhooks; organization members, roles, invitations, time zone, permission ceiling and
billing account; organizations created and edited by platform administrators; billing
accounts; platform administrators and super administrators; AI agent access; support
ticket deletion; assistant settings. Sign-ins and reads are not recorded.

## Reading

**Activity** in the admin app (`/activity`, platform administrators who manage
organizations) lists what people did, newest first, a heading per day: the person,
the action in words, the subject, the organization (or **Platform**), the time, and
what changed. Lists such as roles and permissions show the items added and removed.
**Person** and **Organization** are searchable selectors; the filters stay in the
address (`?user=7&organization=<uuid>`). **Load older activity** pages back 50 at a
time.

API: `GET /api/v1/admin/activity?user_id=&organization=&cursor=`
([contract](../../contracts/openapi/openapi.json)). System events are left
out; billing account history and the retention page still read them.

A deleted person keeps their events and shows as "Deleted user". A subject shows its
current name, or the name it had when it is gone. Deleting an organization deletes its
events (spec 006). Nothing is pruned: no retention period is decided.

## Not included

An activity view for organization admins in the portal, sign-in auditing, exporting
the log and an audit retention period.
