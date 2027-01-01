package devices

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Muting offline alerts for maintenance (spec 018, US5, D8): of a device, a gateway, a
// place with everything below it, or a profile, until a time. The runtime knows nothing of
// it and goes on detecting. An alert that opens while muted is kept aside (suppressed_at)
// and, if it is still open when its mutes have ended, shown then. One that was open before
// stays open.

const (
	longestMute = 30 * 24 * time.Hour
	// mutesListed is the most a list answers.
	mutesListed = 200
)

// muteTargets is where each kind of target is found, in an organization.
var muteTargets = map[string]struct{ table, class, scope string }{
	"device":  {"devices", php.Device, "lifecycle != 'archived'"},
	"gateway": {"sparkplug_gateways", `App\Domain\Devices\Models\SparkplugGateway`, "true"},
	"place":   {"entities", `App\Domain\Entities\Models\Entity`, "archived_at is null"},
	"profile": {"device_profiles", deviceProfileClass, "deleted_at is null"},
}

// muteActive is whether a mute `m` is in effect at a time, the condition's argument.
const muteActive = `m.ended_at is null and m.until > ?`

// muteCovers is whether a mute `m` covers a device `d`. A place covers what stands in it
// and below it, and a group what belongs to it.
const muteCovers = `m.organization_id = d.organization_id and case m.target_type
	when 'device' then m.target_id = d.id
	when 'gateway' then exists (select 1 from public.device_discovery_candidates source where source.id = d.device_discovery_candidate_id and source.sparkplug_gateway_id = m.target_id)
	when 'place' then exists (select 1 from public.entity_closure branch where branch.ancestor_id = m.target_id and branch.descendant_id = d.entity_id)
		or exists (select 1 from public.entity_memberships membership join public.entity_closure branch on branch.ancestor_id = membership.member_id
			where membership.group_id = m.target_id and membership.ended_at is null and branch.descendant_id = d.entity_id)
	when 'profile' then m.target_id = (select artifact.device_profile_id from public.device_configurations configuration
			join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
			where configuration.device_id = d.id
			and configuration.uuid = coalesce(d.desired_configuration_uuid, d.applied_configuration_uuid, d.last_applied_configuration_uuid))
	end`

// alertMuted is whether an offline alert `a` is muted at a time, given three times: its
// device is, its gateway is, or every device it lists is.
const alertMuted = `case
	when a.kind = 'device_offline' then exists (select 1 from public.devices d join public.connectivity_mutes m on ` + muteCovers + `
		where d.id = a.subject_device_id and ` + muteActive + `)
	when a.kind in ('gateway_offline', 'connection_lost') then
		exists (select 1 from public.connectivity_mutes m where m.organization_id = a.organization_id and m.target_type = 'gateway'
			and m.target_id = a.subject_gateway_id and ` + muteActive + `)
		or (exists (select 1 from public.automation_alert_devices l where l.automation_alert_id = a.id)
			and not exists (select 1 from public.automation_alert_devices l join public.devices d on d.id = l.device_id
				where l.automation_alert_id = a.id
				and not exists (select 1 from public.connectivity_mutes m where ` + muteCovers + ` and ` + muteActive + `)))
	else false end`

// suppressMuted keeps an alert that has just opened aside while it is muted.
func suppressMuted(ctx context.Context, alert int64, now time.Time) error {
	_, err := db.Exec(ctx, `update public.automation_alerts a set suppressed_at = ? where a.id = ? and `+alertMuted, now, alert, now, now, now)

	return err
}

// RevealMuted shows the offline alerts kept aside that are still open and no longer
// muted, in every organization, and answers how many. The scheduler calls it every minute.
func RevealMuted(ctx context.Context) (int, error) { return revealMuted(ctx, 0) }

// revealMuted is RevealMuted in one organization, or in all of them for 0.
func revealMuted(ctx context.Context, organization int64) (int, error) {
	now := date.Now(ctx).UTC()
	waiting, err := db.Select[int64](ctx, `select a.id from public.automation_alerts a
		where a.suppressed_at is not null and a.cleared_at is null and (? = 0 or a.organization_id = ?) and not (`+alertMuted+`) order by a.id`,
		organization, organization, now, now, now)
	if err != nil {
		return 0, err
	}
	shown := 0
	for _, id := range waiting {
		err := db.Transaction(ctx, func(ctx context.Context) error {
			locked, err := db.Select[struct {
				episodeAlert
				OrganizationID   int64
				OrganizationUUID string
				ActivatedAt      *time.Time
				Subject          *string
			}](ctx, `select a.id, a.uuid::text as uuid, a.episode, a.kind, a.severity, a.cause, a.stopped_reason, a.activation_transition_id as activation,
					a.clear_transition_id as clear, a.cleared_at, a.last_seen_at, a.suppressed_at, a.organization_id, o.uuid::text as organization_uuid, a.activated_at,
					coalesce((select name from public.devices where id = a.subject_device_id), (select name from public.sparkplug_gateways where id = a.subject_gateway_id),
						(select name from public.device_adapters where id = a.subject_adapter_id)) as subject
				from public.automation_alerts a join public.organizations o on o.id = a.organization_id
				where a.id = ? and a.suppressed_at is not null and a.cleared_at is null and not (`+alertMuted+`) for update of a`, id, now, now, now)
			if err != nil || len(locked) == 0 {
				return err
			}
			alert := locked[0]
			if _, err := db.Exec(ctx, `update public.automation_alerts set suppressed_at = null, updated_at = ? where id = ?`, now.Truncate(time.Second), id); err != nil {
				return err
			}
			opened := now
			if alert.ActivatedAt != nil {
				opened = *alert.ActivatedAt
			}
			shown++

			return recordEpisode(ctx, alert.episodeAlert, alert.OrganizationID, alert.OrganizationUUID, "opened", derefText(alert.Subject), opened, now)
		})
		if err != nil {
			return shown, err
		}
	}

	return shown, nil
}

/* ------------------------------------------------------------------- their views */

type muteRow struct {
	ID          int64
	UUID        string
	TargetType  string
	TargetID    int64
	TargetUUID  *string
	TargetName  *string
	Until       time.Time
	Reason      *string
	CreatedBy   *int64
	CreatorName *string
	CreatedAt   time.Time
	EndedAt     *time.Time
}

const muteQuery = `select m.id, m.uuid::text as uuid, m.target_type, m.target_id, m.until, m.reason, m.created_by, creator.name as creator_name, m.created_at, m.ended_at,
	coalesce(device.uuid, gateway.uuid, place.uuid, profile.uuid)::text as target_uuid, coalesce(device.name, gateway.name, place.name, profile.name) as target_name
	from public.connectivity_mutes m
	left join public.users creator on creator.id = m.created_by
	left join public.devices device on m.target_type = 'device' and device.id = m.target_id
	left join public.sparkplug_gateways gateway on m.target_type = 'gateway' and gateway.id = m.target_id
	left join public.entities place on m.target_type = 'place' and place.id = m.target_id
	left join public.device_profiles profile on m.target_type = 'profile' and profile.id = m.target_id
	where m.organization_id = ?`

func (m muteRow) view() *php.Object {
	var by php.Value
	if m.CreatedBy != nil {
		by = pairs("user_id", php.Int(*m.CreatedBy), "name", orNull(m.CreatorName))
	}

	return pairs("uuid", m.UUID, "target", pairs("type", m.TargetType, "uuid", orNull(m.TargetUUID), "name", orNull(m.TargetName)),
		"until", api.Stamp(m.Until), "reason", orNull(m.Reason), "created_by", by, "created_at", api.Stamp(m.CreatedAt), "ended_at", orNull(api.StampOrNull(m.EndedAt)))
}

// muteOfDevice is the mute that holds a device's offline alerts longest, or null.
func muteOfDevice(ctx context.Context, organization, device int64, now time.Time) (php.Value, error) {
	found, err := db.Select[muteRow](ctx, muteQuery+` and `+muteActive+` and exists (select 1 from public.devices d where d.id = ? and `+muteCovers+`)
		order by m.until desc, m.id desc limit 1`, organization, now, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return found[0].view(), nil
}

// muteTarget finds what a mute is about in the organization, or answers 404.
func muteTarget(ctx context.Context, organization int64, kind, uuid string) (*audit.Subject, error) {
	target := muteTargets[kind]
	found, err := db.Select[struct {
		ID   int64
		UUID string
		Name string
	}](ctx, `select id, uuid::text as uuid, name from public.`+target.table+` where organization_id = ? and uuid = ?::uuid and `+target.scope, organization, uuid)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, refuse(api.Message(http.StatusNotFound, "No query results for model ["+target.class+"] "+uuid))
	}

	return &audit.Subject{Type: target.class, ID: found[0].ID, UUID: found[0].UUID, Name: found[0].Name}, nil
}

/* ----------------------------------------------------------------- the operations */

const muteTargetRule = "string|in:device,gateway,place,profile"

// ConnectivityMutes answers GET /v1/organizations/{organization}/connectivity/mutes: the
// mutes in effect, those that end first first, and with include_ended the past ones too.
func ConnectivityMutes(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	fields, query := php.NewObject(), api.Query(r)
	for _, name := range []string{"target_type", "target_uuid", "include_ended"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"target_type", "nullable|required_with:target_uuid|" + muteTargetRule},
		{"target_uuid", "nullable|required_with:target_type|uuid"},
		{"include_ended", "sometimes|nullable|boolean"},
	}); invalid.Any() {
		return invalid.Response()
	}
	condition, args := "", []any{in.OrganizationID}
	if kind, _ := fields.Values["target_type"].(string); kind != "" {
		target, err := muteTarget(ctx, in.OrganizationID, kind, fields.Values["target_uuid"].(string))
		if answer := answerOf(err); answer != nil {
			return answer
		} else if err != nil {
			return web.Fail(err)
		}
		condition += ` and m.target_type = ? and m.target_id = ?`
		args = append(args, kind, target.ID)
	}
	if ended := fields.Values["include_ended"]; ended != nil && boolOf(ended) {
		condition += ` order by coalesce(m.ended_at, m.until) desc, m.id desc`
	} else {
		condition += ` and ` + muteActive + ` order by m.until, m.id`
		args = append(args, date.Now(ctx))
	}
	found, err := db.Select[muteRow](ctx, muteQuery+condition+` limit ?`, append(args, mutesListed)...)
	if err != nil {
		return web.Fail(err)
	}
	listed := make(php.List, len(found))
	for i, mute := range found {
		listed[i] = mute.view()
	}

	return runtime.JSON(data(listed))
}

// CreateConnectivityMute answers POST /v1/organizations/{organization}/connectivity/mutes.
// The client chooses the mute's UUID: sending it again answers the mute it made.
func CreateConnectivityMute(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	fields := commandFields(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"uuid", "required|uuid"},
		{"target_type", "required|" + muteTargetRule},
		{"target_uuid", "required|uuid"},
		{"until", "required|string|date"},
		{"reason", "sometimes|nullable|string|max:500"},
	}); invalid.Any() {
		return invalid.Response()
	}
	text := func(name string) string { value, _ := fields.Values[name].(string); return value }
	now := date.Now(ctx).UTC().Truncate(time.Second)
	until, readable := rules.ParseTime(text("until"))
	until = until.UTC().Truncate(time.Second)
	if !readable || !until.After(now) {
		return api.Refused("until", "Choose a time in the future.")
	}
	if until.After(now.Add(longestMute + time.Minute)) {
		return api.Refused("until", "A mute lasts at most 30 days.")
	}
	var reason *string
	if given := strings.TrimSpace(text("reason")); given != "" {
		reason = &given
	}
	status := http.StatusCreated
	var mute muteRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		target, err := muteTarget(ctx, in.OrganizationID, text("target_type"), text("target_uuid"))
		if err != nil {
			return err
		}
		made, err := db.Select[int64](ctx, `insert into public.connectivity_mutes (uuid, organization_id, target_type, target_id, until, reason, created_by, created_at, updated_at)
			values (?::uuid, ?, ?, ?, ?, ?, ?, ?, ?) on conflict (organization_id, uuid) do nothing returning id`,
			text("uuid"), in.OrganizationID, text("target_type"), target.ID, until, reason, in.User.ID, now, now)
		if err != nil {
			return err
		}
		found, err := db.Select[muteRow](ctx, muteQuery+` and m.uuid = ?::uuid`, in.OrganizationID, text("uuid"))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return refuse(api.Message(http.StatusConflict, "This mute could not be saved. Try again."))
		}
		mute = found[0]
		if len(made) == 0 {
			if mute.TargetType != text("target_type") || mute.TargetID != target.ID {
				return refuse(api.Message(http.StatusConflict, "Another mute has this UUID."))
			}
			status = http.StatusOK

			return nil
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "offline_alerts.muted", Organization: &organization, Actor: &in.User.ID, Subject: target,
			Details: map[string]any{"mute_uuid": mute.UUID, "target_type": mute.TargetType, "until": api.Stamp(mute.Until), "reason": mute.Reason}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(data(mute.view())).WithStatus(status)
}

// EndConnectivityMute answers POST /v1/organizations/{organization}/connectivity/mutes/{mute}/end.
// What it kept aside and is still offline is shown at once.
func EndConnectivityMute(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	fields := php.NewObject()
	fields.Set("mute", r.PathValue("mute"))
	if invalid := rules.Validate(fields, [][2]string{{"mute", "required|uuid"}}); invalid.Any() {
		return api.Message(http.StatusNotFound, "")
	}
	var mute muteRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		read := func(lock string) error {
			found, err := db.Select[muteRow](ctx, muteQuery+` and m.uuid = ?::uuid`+lock, in.OrganizationID, r.PathValue("mute"))
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return refuse(api.Message(http.StatusNotFound, ""))
			}
			mute = found[0]

			return nil
		}
		if err := read(" for update of m"); err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		// It has ended already: a retry, or its time came.
		if mute.EndedAt != nil || !mute.Until.After(now) {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.connectivity_mutes set ended_at = ?, ended_by = ?, updated_at = ? where id = ?`, now, in.User.ID, now, mute.ID); err != nil {
			return err
		}
		if err := read(""); err != nil {
			return err
		}
		organization := in.OrganizationID

		return audit.Record(ctx, audit.Entry{Action: "offline_alerts.unmuted", Organization: &organization, Actor: &in.User.ID,
			Subject: &audit.Subject{Type: muteTargets[mute.TargetType].class, ID: mute.TargetID, UUID: derefText(mute.TargetUUID), Name: derefText(mute.TargetName)},
			Details: map[string]any{"mute_uuid": mute.UUID, "target_type": mute.TargetType}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	if _, err := revealMuted(ctx, in.OrganizationID); err != nil {
		// The mute has ended; the scheduler shows them within a minute.
		r.Report(err)
	}

	return runtime.JSON(data(mute.view()))
}
