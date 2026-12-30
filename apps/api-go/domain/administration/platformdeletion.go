package administration

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/organizations"
	"app/domain/signin"
	"app/support/api"
	"app/support/input"
	"app/support/php"
)

// RecoverAssistant releases the reservations of an organization's assistant replies
// whose worker stopped; package assistant, which imports this one, sets it.
var RecoverAssistant func(ctx context.Context, organization int64) error

// BlockingTables are the tables that keep an organization from being deleted.
func BlockingTables() []string {
	var tables []string
	for _, blocker := range deletionBlockers {
		tables = append(tables, blocker.tables...)
	}

	return tables
}

// errNoAssistant is a deletion check in a build without package assistant.
var errNoAssistant = errors.New("the assistant is not part of this build")

// DeletionEntry is OrganizationDeletionEntryResource: one kind of data and how much of it.
type DeletionEntry struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// deletionBlocker is one group of OrganizationDeletion::BLOCKERS: its count is that of
// its first table with rows.
type deletionBlocker struct {
	key, label string
	tables     []string
}

var deletionBlockers = []deletionBlocker{
	{"devices", "Devices", []string{"devices", "device_location_bindings"}},
	{"broker_connections", "Broker connections", []string{"sparkplug_connections"}},
	{"gateways", "Gateways", []string{"sparkplug_gateways", "device_discovery_candidates"}},
	{"device_adapters", "Device adapters", []string{"device_adapters"}},
	{"adapter_runtimes", "Adapter runtimes", []string{"device_adapter_tenants"}},
	{"device_profiles", "Device profiles", []string{"device_profiles"}},
	{"automations", "Automations", []string{"automation_workflows", "automation_alerts", "automation_actions"}},
	{"integrations", "Integration applications", []string{"integration_stream_sessions", "integration_applications", "integration_streams", "integration_events"}},
	{"geofences", "Geofences", []string{"geofences", "geofence_assignments", "geofence_activation_batches", "geofence_events"}},
}

// blockersOf is OrganizationDeletion::blockers: what keeps the organization from
// being deleted, the kinds with none left out.
func blockersOf(ctx context.Context, organization int64) ([]DeletionEntry, error) {
	entries := []DeletionEntry{}
	for _, blocker := range deletionBlockers {
		count := 0
		for _, table := range blocker.tables {
			found, err := db.SelectOne[int](ctx, `select count(*) from public.`+table+` where organization_id = ?`, organization)
			if err != nil {
				return nil, err
			}
			if count = found; count > 0 {
				break
			}
		}
		entries = append(entries, DeletionEntry{blocker.key, blocker.label, count})
	}
	reserved, err := reservedRuns(ctx, organization)
	if err != nil {
		return nil, err
	}
	entries = append(entries, DeletionEntry{"assistant_runs", "Assistant replies in progress", reserved})
	hosted, err := hostedDevices(ctx, organization)
	if err != nil {
		return nil, err
	}
	entries = append(entries, DeletionEntry{"hosted_devices", "Devices hosted across organizations", hosted})

	return nonZero(entries), nil
}

// reservedRuns counts the assistant replies in progress. Those whose worker stopped
// release their reservations first; live ones keep theirs.
func reservedRuns(ctx context.Context, organization int64) (int, error) {
	count := func() (int, error) {
		return db.SelectOne[int](ctx, `select count(*) from public.assistant_runs run
			join public.assistant_conversations conversation on conversation.id = run.conversation_id
			where conversation.organization_id = ? and run.reserved_usd > 0`, organization)
	}
	reserved, err := count()
	if err != nil || reserved == 0 {
		return 0, err
	}
	if RecoverAssistant == nil {
		return 0, errNoAssistant
	}
	if err := RecoverAssistant(ctx, organization); err != nil {
		return 0, err
	}

	return count()
}

// hostedDevices counts Pipes::crossings: its devices on other organizations' pipes, by
// pipe owner; others' devices on its pipes, by their organization; and the devices of
// moves still stopping, by the other side. A name counts once per organization.
func hostedDevices(ctx context.Context, organization int64) (int, error) {
	return db.SelectOne[int](ctx, `select count(*) from (
		select owner.name as organization, device.name
			from public.devices device
			join public.device_discovery_candidates candidate on candidate.id = device.device_discovery_candidate_id
			join public.organizations owner on owner.id = candidate.organization_id
			where device.organization_id = ? and device.lifecycle <> 'archived' and candidate.organization_id <> ?
		union
		select owner.name, device.name
			from public.devices device
			join public.device_discovery_candidates candidate on candidate.id = device.device_discovery_candidate_id
			join public.organizations owner on owner.id = device.organization_id
			where device.organization_id <> ? and device.lifecycle <> 'archived' and candidate.organization_id = ?
		union
		select coalesce(other.name, ''), case when move.source_organization_id = ? then predecessor.name else row.name end
			from public.device_moves move
			join public.device_move_devices row on row.device_move_id = move.id
			left join public.devices predecessor on predecessor.id = row.predecessor_device_id
			left join public.organizations other on other.id = case when move.source_organization_id = ?
				then move.target_organization_id else move.source_organization_id end
			where move.status = 'stopping' and (move.source_organization_id = ? or move.target_organization_id = ?)
	) crossing`, organization, organization, organization, organization, organization, organization, organization, organization)
}

// removesOf is OrganizationDeletion::removes: what deletion takes with it, for the
// confirmation.
func removesOf(ctx context.Context, organization int64) ([]DeletionEntry, error) {
	counts, err := db.SelectOne[struct {
		Members, Roles, Invitations, Dashboards, Reports, Sites, Entities, Agents, Conversations, Events int
	}](ctx, `select
		(select count(*) from public.organization_user where organization_id = ?) as members,
		(select count(*) from public.roles where organization_id = ?) as roles,
		(select count(*) from public.organization_invitations where organization_id = ? and accepted_at is null and revoked_at is null) as invitations,
		(select count(*) from public.dashboards where organization_id = ?) as dashboards,
		(select count(*) from public.reports where organization_id = ?) as reports,
		(select count(*) from public.entities where organization_id = ? and archived_at is null
			and entity_type_id in (select id from public.entity_types where key = 'site')) as sites,
		(select count(*) from public.entities where organization_id = ? and archived_at is null) as entities,
		(select count(*) from public.agent_connections where organization_id = ? and revoked_at is null) as agents,
		(select count(*) from public.assistant_conversations where organization_id = ?) as conversations,
		(select count(*) from public.activity_log where organization_id = ?) as events`,
		organization, organization, organization, organization, organization, organization, organization, organization, organization, organization)
	if err != nil {
		return nil, err
	}

	return nonZero([]DeletionEntry{
		{"members", "Members (their accounts stay)", counts.Members},
		{"roles", "Roles", counts.Roles},
		{"invitations", "Open invitations", counts.Invitations},
		{"dashboards", "Dashboards", counts.Dashboards},
		{"reports", "Reports with their issued editions", counts.Reports},
		{"sites", "Sites", counts.Sites},
		{"entities", "Other hierarchy entities", counts.Entities - counts.Sites},
		{"agent_connections", "AI agent connections", counts.Agents},
		{"assistant_conversations", "Assistant conversations", counts.Conversations},
		{"audit_events", "Audit events", counts.Events},
	}), nil
}

func nonZero(entries []DeletionEntry) []DeletionEntry {
	kept := []DeletionEntry{}
	for _, entry := range entries {
		if entry.Count > 0 {
			kept = append(kept, entry)
		}
	}

	return kept
}

// PlatformOrganizationDeletion says whether an organization can be deleted, what blocks
// it and what goes with it (`v1.admin.organizations.deletion.show`).
func PlatformOrganizationDeletion(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	blockers, err := blockersOf(r, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	removes, err := removesOf(r, organization.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{
		"organization": InvitationOrganization{UUID: organization.UUID, Name: organization.Name, Slug: organization.Slug},
		"deletable":    len(blockers) == 0,
		"blockers":     blockers,
		"removes":      removes,
	}})
}

// blockedDeletion is OrganizationNotEmptyException, answered with what blocks.
type blockedDeletion struct{ blockers []DeletionEntry }

func (blockedDeletion) Error() string {
	return "This organization still holds data that blocks deletion."
}

// DeletePlatformOrganization permanently deletes an organization that holds nothing
// worth keeping (`v1.admin.organizations.destroy`, spec 006): typed slug to confirm,
// blockers checked again under the organization's lock.
func DeletePlatformOrganization(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	// The admin app sends the slug in the query, as the contract says; a body may too.
	slug, _ := input.All(r).Get("slug")
	text, isText := slug.(string)
	switch {
	case slug == nil:
		return api.Refused("slug", "The slug field is required.")
	case !isText:
		// `in` runs after `string` fails too, with its own message.
		invalid := &api.Invalid{}
		invalid.Add("slug", "The slug field must be a string.")
		invalid.Add("slug", "Type the organization's slug exactly to confirm.")
		return invalid.Response()
	case text != organization.Slug:
		return api.Refused("slug", "Type the organization's slug exactly to confirm.")
	}

	var conversations []string
	err := db.Transaction(r, func(ctx context.Context) error {
		locked, err := db.Select[int64](ctx, `select id from public.organizations where id = ? and deleted_at is null for update`, organization.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return errOrganizationGone
		}
		blockers, err := blockersOf(ctx, organization.ID)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			return blockedDeletion{blockers}
		}
		if conversations, err = db.Select[string](ctx, `select id::text from public.assistant_conversations where organization_id = ?`, organization.ID); err != nil {
			return err
		}

		return deleteOrganization(ctx, *organization, user.ID)
	})
	var blocked blockedDeletion
	switch {
	case errors.As(err, &blocked):
		return web.JSON(map[string]any{"message": blocked.Error(), "blockers": blocked.blockers}).WithStatus(http.StatusConflict)
	case errors.Is(err, errOrganizationGone):
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Organization+"] "+strconv.FormatInt(organization.ID, 10))
	case err != nil:
		return web.Fail(err)
	}
	// The files people gave the assistant, once the rows are gone for good.
	for _, conversation := range conversations {
		if err := storage.Use("local").DeleteDirectory(r, "assistant/"+conversation); err != nil {
			return web.Fail(err)
		}
	}

	return web.NoContent()
}

var errOrganizationGone = errors.New("organization gone")

// deleteOrganization is the body of OrganizationDeletion::delete once nothing blocks.
func deleteOrganization(ctx context.Context, organization organizations.Organization, actor int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	connections, err := db.Select[struct {
		ID       int64
		UserID   int64
		ClientID string
	}](ctx, `select id, user_id, oauth_client_id::text as client_id from public.agent_connections
		where organization_id = ? and revoked_at is null order by id`, organization.ID)
	if err != nil {
		return err
	}
	for _, connection := range connections {
		if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = 'administrator',
			revoked_by_user_id = ?, updated_at = ? where id = ?`, now, actor, now, connection.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true where access_token_id in
			(select id from public.oauth_access_tokens where user_id = ? and client_id = ?)`, connection.UserID, connection.ClientID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true, updated_at = ?
			where user_id = ? and client_id = ?`, now, connection.UserID, connection.ClientID); err != nil {
			return err
		}
	}
	if err := signin.EndOrganization(ctx, organization.ID, now); err != nil {
		return err
	}
	// What the assistant remembers of a conversation is kept by subject (spec 045); a
	// conversation an older release made may have none yet.
	const rememberedMessages = `select coalesce(s.sdk_conversation_id, c.sdk_conversation_id)::text from public.assistant_conversations c
		left join public.assistant_subjects s on s.conversation_id = c.id
		where c.organization_id = ? and coalesce(s.sdk_conversation_id, c.sdk_conversation_id) is not null`
	statements := []string{
		`delete from public.agent_conversation_messages where conversation_id in (` + rememberedMessages + `)`,
		`delete from public.agent_conversations where id::text in (` + rememberedMessages + `)`,
		`delete from public.activity_log where organization_id = ?`,
		`delete from public.telemetry_retention_settings where organization_id = ?`,
		`delete from public.support_ticket_participants where ticket_id in (select id from public.support_tickets where organization_id = ?)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(ctx, statement, organization.ID); err != nil {
			return err
		}
	}
	// Bell notifications name their organization inside `data`, so no key cascades them.
	if _, err := db.Exec(ctx, `delete from public.notifications where type = 'alert' and data->>'organization_uuid' = ?`, organization.UUID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.billing_account_assignments set ended_at = ?, ended_by = ?
		where organization_id = ? and ended_at is null`, now, actor, organization.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `delete from public.organizations where id = ?`, organization.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{
		Action: "organization.deleted", Actor: &actor, SubjectUUID: organization.UUID,
		Details: map[string]any{"name": organization.Name, "slug": organization.Slug},
	})
}
