package administration

import (
	"context"
	"encoding/json"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/conformance"
	"app/support/php"
	"app/support/settings"
)

// BuildingWritesRedeploy names what this build does not do yet: redeploying an
// organization's connections when its building writes switch changes (spec 041).
const BuildingWritesRedeploy = "building writes redeploy"

// buildingWritesAnswer is the switch as the platform's page shows it.
func buildingWritesAnswer(r *web.Request, enabled bool) *web.Response {
	return web.JSON(map[string]any{"data": map[string]bool{"enabled": enabled, "deployment_enabled": settings.From(r).BuildingWrites}})
}

// PlatformBuildingWrites is whether an organization may write to its buildings' servers
// (`v1.admin.organizations.building-writes.show`).
func PlatformBuildingWrites(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	enabled, err := db.SelectOne[bool](r, `select coalesce(building_writes_enabled, false) from public.organizations where id = ?`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}

	return buildingWritesAnswer(r, enabled)
}

// UpdatePlatformBuildingWrites turns an organization's building writes on or off
// (`v1.admin.organizations.building-writes.update`). A change that would redeploy the
// organization's connections with a write sign-in is refused by name, untouched.
func UpdatePlatformBuildingWrites(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := platformStaff(r)
	if refused != nil {
		return refused
	}
	value := authentication.Fields(r)["enabled"]
	enabled, isBoolean := phpBoolean(value)
	switch {
	case !authentication.Filled(value):
		return api.Refused("enabled", "The enabled field is required.")
	case !isBoolean:
		return api.Refused("enabled", "The enabled field must be true or false.")
	}
	current, err := db.SelectOne[bool](r, `select coalesce(building_writes_enabled, false) from public.organizations where id = ?`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	if current != enabled {
		writers, err := db.SelectOne[bool](r, `select exists (select 1 from public.adapter_connections
			where organization_id = ? and write_identity is not null)`, organization.ID)
		if err != nil {
			return web.Fail(err)
		}
		if writers {
			return conformance.Refuse(BuildingWritesRedeploy, conformance.NotPorted)
		}
		action := "organization.building_writes_turned_off"
		if enabled {
			action = "organization.building_writes_turned_on"
		}
		err = db.Transaction(r, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, `update public.organizations set building_writes_enabled = ?, updated_at = ? where id = ?`,
				enabled, date.Now(ctx).UTC().Truncate(time.Second), organization.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{
				Action: action, Organization: &organization.ID, Actor: &user.ID,
				Subject: &audit.Subject{Type: php.Organization, ID: organization.ID, UUID: organization.UUID, Name: organization.Name},
			})
		})
		if err != nil {
			return web.Fail(err)
		}
	}

	return buildingWritesAnswer(r, enabled)
}

// PlatformPrivateRanges are the private address ranges an organization's adapters may
// reach (`v1.admin.organizations.adapter-private-ranges.show`).
func PlatformPrivateRanges(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	stored, err := db.Select[*string](r, `select private_ranges::text from public.device_adapter_tenants where organization_id = ? order by id limit 1`, organization.ID)
	if err != nil {
		return web.Fail(err)
	}
	ranges := json.RawMessage(`[]`)
	if len(stored) > 0 && stored[0] != nil && *stored[0] != "null" {
		ranges = json.RawMessage(*stored[0])
	}

	return web.JSON(map[string]any{"data": map[string]any{"private_ranges": ranges}})
}

// StreamSession is an integration application's open stream, as the platform sees it.
type StreamSession struct {
	ID           int64             `json:"id"`
	Application  BillingAccountRef `json:"application"`
	OpenedAt     string            `json:"opened_at"`
	LastSeenAt   string            `json:"last_seen_at"`
	DeviceCount  int               `json:"device_count"`
	LastPosition *string           `json:"last_position"`
}

// streamOpenWindow is StreamSessions::OPEN_WINDOW_SECONDS: a stream not heard from for
// longer is no longer open.
const streamOpenWindow = 90 * time.Second

// PlatformIntegrationStreams lists an organization's open integration streams, oldest
// first (`v1.admin.organizations.integration-streams.index`).
func PlatformIntegrationStreams(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	rows, err := db.Select[struct {
		ID              int64
		ApplicationUUID string
		ApplicationName string
		OpenedAt        time.Time
		LastSeenAt      time.Time
		DeviceCount     int
		LastPosition    *string
	}](r, `select stream.id, application.uuid::text as application_uuid, application.name as application_name,
			stream.opened_at, stream.last_seen_at, stream.device_count, stream.last_position
		from public.integration_stream_sessions stream
		join public.integration_applications application on application.id = stream.integration_application_id
		where stream.organization_id = ? and stream.closed_at is null and stream.last_seen_at > ?
		order by stream.opened_at, stream.id`, organization.ID, date.Now(r).UTC().Add(-streamOpenWindow))
	if err != nil {
		return web.Fail(err)
	}
	sessions := make([]StreamSession, len(rows))
	for i, row := range rows {
		sessions[i] = StreamSession{ID: row.ID, Application: BillingAccountRef{UUID: row.ApplicationUUID, Name: row.ApplicationName},
			OpenedAt: row.OpenedAt.UTC().Format("2006-01-02T15:04:05.000000Z"), LastSeenAt: row.LastSeenAt.UTC().Format("2006-01-02T15:04:05.000000Z"),
			DeviceCount: row.DeviceCount, LastPosition: row.LastPosition}
	}

	return web.JSON(map[string]any{"data": sessions})
}
