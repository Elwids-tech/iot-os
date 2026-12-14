package adapters

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"go.laravel.com/db"

	"app/domain/devices"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// An OPC UA data source deployed (spec 038, spec 040, spec 041 Part 16e): the connection
// as the revision saved it, with the certificate trusted since and the organization's
// private ranges as they are now; the write sign-in while every writing switch is on;
// and after a deployment, the devices already collected following the revision's
// command points (AdapterService::operation and ::deploy, BuildingWrites::deployment,
// PointMaps::carryCommands).

// opcuaRefusal is what AdapterService::operation refuses of an OPC UA revision collected
// (not paused): a paused connection, and a map that goes over the organization's point
// limit when it is not the one already running.
func opcuaRefusal(ctx context.Context, adapter *adapterRow, revision *revisionRow) error {
	var state *string
	if adapter.ConnectionID != nil {
		found, err := db.Select[string](ctx, `select state from public.adapter_connections where id = ?`, *adapter.ConnectionID)
		if err != nil {
			return err
		}
		if len(found) > 0 {
			state = &found[0]
		}
	}
	if state != nil && *state == "paused" {
		return &answer{status: http.StatusConflict, message: "The connection is paused. Resume it before collecting."}
	}
	if adapter.Applied != nil && *adapter.Applied == revision.UUID {
		return nil
	}
	pointMap := or(get(get(decoded(&revision.Definition), "source"), "point_map"), php.List{})
	limit, err := pointLimit(ctx, adapter.OrganizationID, pointMap, adapter.ID)
	if err != nil {
		return err
	}
	over := rules.Whole(get(limit, "over"))
	if over <= 0 {
		return nil
	}
	points := "points"
	if over == 1 {
		points = "point"
	}

	return &answer{status: http.StatusUnprocessableEntity, message: "This point map is " + strconv.FormatInt(over, 10) + " " + points +
		" over this organization's limit of " + strconv.FormatInt(rules.Whole(get(limit, "max")), 10) + ". Remove points or ask the platform operator for a higher limit."}
}

// opcuaSource is the source an OPC UA revision is deployed with: its point map, the
// connection as it saved it, its secrets with the write sign-in's, and the ranges.
func opcuaSource(ctx context.Context, a *adapterRow, definition *php.Object, snapshot *php.Object) (*php.Object, error) {
	if a.ConnectionID == nil {
		return nil, &errDeploy{"No query results for model [" + php.AdapterConnection + "]."}
	}
	connection, err := connectionByID(ctx, *a.ConnectionID)
	if err != nil {
		return nil, err
	}
	current, err := connectionPayload(ctx, connection)
	if err != nil {
		return nil, err
	}
	pointMap := get(get(definition, "source"), "point_map")
	// Trusting a server's certificate is a person's decision recorded on the connection:
	// the revision runs with the certificate accepted last for the same address (FR-012).
	saved := get(definition, "connection")
	if fingerprint := get(get(current, "connection"), "server_fingerprint"); filled(fingerprint) {
		if now, isText := get(get(current, "connection"), "endpoint_url").(string); isText {
			if then, isText := get(saved, "endpoint_url").(string); isText && now == then {
				copied := spread(saved)
				copied.Set("server_fingerprint", fingerprint)
				saved = copied
			}
		}
	}
	write, writeSecrets, err := buildingWrite(ctx, connection, pointMap)
	if err != nil {
		return nil, err
	}
	merged := php.NewObject()
	for _, key := range snapshot.Keys {
		merged.Set(key, snapshot.Values[key])
	}
	for _, key := range writeSecrets.Keys {
		merged.Set(key, writeSecrets.Values[key])
	}
	var secrets php.Value = merged
	if len(merged.Keys) == 0 {
		secrets = php.List{}
	}
	source := php.NewObject()
	source.Set("type", "opcua")
	source.Set("point_map", pointMap)
	source.Set("connection", saved)
	source.Set("secrets", secrets)
	source.Set("private_ranges", get(current, "private_ranges"))
	source.Set("platform_ranges", get(current, "platform_ranges"))
	if write != nil {
		source.Set("write", write)
	}

	return source, nil
}

// buildingWrite is BuildingWrites::deployment: the write sign-in and the connection's
// write rate, only while the map has a command point and every switch is on.
func buildingWrite(ctx context.Context, c *connectionRow, pointMap php.Value) (*php.Object, *php.Object, error) {
	secrets := php.NewObject()
	if len(mapCommands(pointMap)) == 0 || !settings.From(ctx).BuildingWrites || !c.OrganizationOn || c.WriteIdentity == nil || !c.WriteEnabled {
		return nil, secrets, nil
	}
	stored, err := openArray(ctx, c.WriteSecrets)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range stored.Keys {
		if value := stored.Values[key]; filled(value) {
			secrets.Set("write_"+key, value)
		}
	}
	config := settings.From(ctx)
	rate := php.NewObject()
	rate.Set("per_second", php.Int(max(1, int64(config.WritesPerSecond))))
	rate.Set("burst", php.Int(max(1, int64(config.WriteBurst))))
	write := php.NewObject()
	write.Set("identity", *c.WriteIdentity)
	write.Set("rate", rate)

	return write, secrets, nil
}

// carryCommands is PointMaps::carryCommands after a deployment: the active devices
// collected through the data source, in its organization, follow the revision's command
// points. A device someone is editing, moving or commanding is left for later and
// logged; anything else that goes wrong stops it, and the caller logs that.
func carryCommands(ctx context.Context, a *adapterRow, definition *php.Object, actor int64) error {
	pointMap := or(get(get(definition, "source"), "point_map"), php.List{})
	artifacts, err := db.Select[struct {
		UUID       string
		Definition string
	}](ctx, `select uuid::text as uuid, definition::text as definition from public.device_profile_artifacts where uuid = ?::uuid limit 1`,
		text(get(definition, "artifact_uuid")))
	if err != nil {
		return err
	}
	if len(artifacts) == 0 {
		return &errDeploy{"No query results for model [" + artifactClass + "]."}
	}
	artifact := artifacts[0]
	collected, err := db.Select[struct {
		ID            int64
		UUID          string
		Applied       *string
		Candidate     *string
		BirthRevision *int64
		Metrics       *string
	}](ctx, `select d.id, d.uuid::text as uuid, c.definition::text as applied, k.uuid::text as candidate, k.birth_revision, k.metrics::text as metrics
		from public.devices d
		left join public.device_configurations c on c.id = (select id from public.device_configurations where device_id = d.id and uuid = d.applied_configuration_uuid order by id limit 1)
		left join public.device_discovery_candidates k on k.id = d.device_discovery_candidate_id
		where d.id in (select i.device_id from public.device_installations i join public.device_adapter_candidates s on s.id = i.device_adapter_candidate_id
			where s.device_adapter_id = ? and i.ended_at is null)
		and d.organization_id = ? and d.lifecycle = 'active' and d.applied_configuration_uuid is not null order by d.id`, a.ID, a.OrganizationID)
	if err != nil {
		return err
	}
	profile := decoded(&artifact.Definition)
	parameters := map[string]bool{}
	for _, parameter := range list(get(profile, "parameters")) {
		parameters[text(get(parameter, "uuid"))] = true
	}
	commands := map[string]bool{}
	for _, key := range mapCommands(pointMap) {
		commands[key] = true
	}
	for _, device := range collected {
		if device.Applied == nil || device.Candidate == nil {
			continue
		}
		applied := decoded(device.Applied)
		reported := map[string]bool{}
		for _, metric := range list(decoded(device.Metrics)) {
			if name, isText := get(metric, "name").(string); isText {
				reported[name] = true
			}
		}
		wanted := profileMappings(profile, reported, commands)
		sameType := text(get(applied, "profile_artifact_uuid")) == artifact.UUID
		if slices.Equal(commanding(list(get(applied, "mappings"))), commanding(wanted)) && (len(commands) == 0 || sameType) {
			continue
		}
		// Mappings a person chose are kept; a reading they have not mapped is added as an
		// activation would.
		kept := map[string]php.Value{}
		for _, mapping := range list(get(applied, "mappings")) {
			if parameter := text(get(mapping, "parameter_uuid")); parameters[parameter] {
				kept[parameter] = mapping
			}
		}
		mappings := php.List{}
		for _, mapping := range wanted {
			own, has := kept[text(get(mapping, "parameter_uuid"))]
			if !has {
				mappings = append(mappings, mapping)

				continue
			}
			carried := php.NewObject()
			if object, isArray := php.ObjectOf(own); isArray {
				for _, key := range object.Keys {
					switch key {
					case "parameter_uuid", "metric", "conversion_mode", "ingress_conversion":
						carried.Set(key, object.Values[key])
					}
				}
			}
			if _, commanded := mapping.(*php.Object).Get("command_metric"); commanded {
				carried.Set("command_metric", get(own, "metric"))
			} else {
				carried.Set("command_metric", nil)
			}
			mappings = append(mappings, carried)
		}
		draft := php.NewObject()
		draft.Set("artifact_uuid", artifact.UUID)
		draft.Set("candidate_uuid", *device.Candidate)
		if device.BirthRevision != nil {
			draft.Set("birth_revision", php.Int(*device.BirthRevision))
		} else {
			draft.Set("birth_revision", nil)
		}
		draft.Set("mappings", mappings)
		if err := devices.CarryConfiguration(ctx, device.ID, actor, draft); err != nil {
			refused := input.AnswerOf(err)
			if refused == nil {
				return err
			}
			// The reason as PHP logs it: the refusal's message.
			body := string(refused.Body)
			reason := text(get(decoded(&body), "message"))
			slog.WarnContext(ctx, "A device keeps its configuration after its data source's command points changed.",
				"adapter_uuid", a.UUID, "device_uuid", device.UUID, "reason", reason)
		}
	}

	return nil
}

// commanding is the parameters a configuration's mappings command, sorted.
func commanding(mappings php.List) []string {
	out := []string{}
	for _, mapping := range mappings {
		if filled(get(mapping, "command_metric")) {
			out = append(out, text(get(mapping, "parameter_uuid")))
		}
	}
	slices.Sort(out)

	return out
}
