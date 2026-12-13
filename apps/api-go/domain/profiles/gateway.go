package profiles

import (
	"context"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/php"
)

// gatewayHealthCode is PrepareGatewayHealthProfile::CODE.
const gatewayHealthCode = "gateway-health"

// gatewayHealthParameters are what a gateway built with the embedded SDK reports about
// itself (PrepareGatewayHealthProfile::PARAMETERS): key, label, data type, kind, unit,
// description.
var gatewayHealthParameters = [][6]string{
	{"uptime", "Uptime", "integer", "counter", "s", "Seconds since the gateway started; a reboot starts a new segment."},
	{"connection_type", "Connection", "enum", "state", "", "How the gateway reaches the broker."},
	{"signal_strength", "Signal strength", "number", "measurement", "dBm", "Unknown when the network does not report it, as on Ethernet."},
	{"firmware_version", "Firmware version", "string", "state", "", "The version the gateway firmware reports."},
	{"sdk_version", "SDK version", "string", "state", "", "The embedded SDK version the firmware was built with."},
	{"devices_configured", "Devices configured", "integer", "measurement", "", "Downstream devices the gateway has added."},
	{"devices_online", "Devices online", "integer", "measurement", "", "Downstream devices not marked offline."},
	{"reconnects", "Reconnects", "integer", "counter", "", "Broker reconnections since the gateway started."},
}

// The connection rule and the settings every health parameter shares, as the model
// casts store them: three default health intervals before a reading is stale.
const (
	connectionRule = `{"engine":"json_logic","rule":{"in":[{"var":"value"},["ethernet","wifi","cellular","other"]]},` +
		`"diagnostic_code":"unknown_connection_type","message":"The connection is ethernet, wifi, cellular or other."}`
	healthReporting = `{"stale_after_seconds":180}`
	healthCounter   = `{"monotonic":true,"reset_behavior":"new_segment"}`
)

// GatewayHealth answers POST .../device-profiles/gateway-health: the organization's
// gateway health profile made and published from the SDK's health metrics (201), or the
// one it has, edited or not (200).
func GatewayHealth(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, permissionCreate); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, permissionPublish); refused != nil {
		return refused
	}
	in := access.In(ctx)
	organization, actor := in.OrganizationID, in.User.ID
	answer, created := php.NewObject(), false
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, organization); err != nil {
			return err
		}
		existing, err := db.Select[struct {
			ID      int64
			UUID    string
			Trashed bool
		}](ctx, `select id, uuid::text as uuid, deleted_at is not null as trashed from public.device_profiles
			where organization_id = ? and code = ? order by id limit 1`, organization, gatewayHealthCode)
		if err != nil {
			return err
		}
		if len(existing) > 0 && !existing[0].Trashed {
			latest, err := db.Select[string](ctx, `select uuid::text from public.device_profile_artifacts where device_profile_id = ?
				order by revision desc limit 1`, existing[0].ID)
			if err != nil {
				return err
			}
			answer.Set("profile_uuid", existing[0].UUID)
			if len(latest) > 0 {
				answer.Set("artifact_uuid", latest[0])
			} else {
				answer.Set("artifact_uuid", nil)
			}
			answer.Set("created", false)

			return nil
		}
		// A deleted profile is always an unpublished draft, but it still holds the code.
		if len(existing) > 0 {
			if _, err := db.Exec(ctx, `delete from public.device_profiles where id = ?`, existing[0].ID); err != nil {
				return err
			}
		}
		stamp := now(ctx)
		id, err := db.SelectOne[int64](ctx, `insert into public.device_profiles (organization_id, code, name, category, description, created_by, updated_by,
				uuid, status, revision, draft_revision, updated_at, created_at)
			values (?, ?, 'Gateway health', 'gateways', ?, ?, ?, gen_random_uuid(), 'draft', 0, 1, ?, ?) returning id`,
			organization, gatewayHealthCode,
			"What a gateway built with the embedded SDK reports about itself: uptime, connection, signal strength, versions and device counts.",
			actor, actor, stamp, stamp)
		if err != nil {
			return err
		}
		for order, p := range gatewayHealthParameters {
			var unit, rule, counter any
			if p[4] != "" {
				unit = p[4]
			}
			if p[2] == "enum" {
				rule = connectionRule
			}
			if p[3] == "counter" {
				counter = healthCounter
			}
			if _, err := db.Exec(ctx, `insert into public.profile_parameters (device_profile_id, key, label, description, kind, data_type, unit,
					reports_state, accepts_command, validation_logic, reporting_config, counter_config, sort_order, uuid, updated_at, created_at)
				values (?, ?, ?, ?, ?, ?, ?, true, false, ?::jsonb, ?::jsonb, ?::jsonb, ?, gen_random_uuid(), ?, ?)`,
				id, p[0], p[1], p[5], p[3], p[2], unit, rule, healthReporting, counter, order, stamp, stamp); err != nil {
				return err
			}
		}
		found, err := db.Select[profileRow](ctx, `select `+profileColumns+` from public.device_profiles where id = ? for update`, id)
		if err != nil {
			return err
		}
		artifact, err := publishLocked(ctx, &found[0], actor)
		if err != nil {
			return err
		}
		revision := artifact.Values["revision"]
		if err := audit.Record(ctx, audit.Entry{Action: "device_profile.gateway_health.created", Organization: &organization, Actor: &actor,
			Subject: subject(&found[0]), Details: map[string]any{"revision": int64(revision.(php.Int))}}); err != nil {
			return err
		}
		answer.Set("profile_uuid", found[0].UUID)
		answer.Set("artifact_uuid", artifact.Values["uuid"])
		answer.Set("created", true)
		created = true

		return nil
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}
	res := web.JSON(dataOf(answer))
	if created {
		res.Status = http.StatusCreated
	}

	return res
}
