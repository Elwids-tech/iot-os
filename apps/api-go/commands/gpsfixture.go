package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/profiles"
	"app/support/php"
)

// The GPS use-case fixture (GpsUseCaseSeeder): an opt-in local fixture for trying
// GPS, geofences, alerts and dashboards. Three simulated trackers with their
// configurations, a geofence workflow each, the shared GPS Demo Boundary, and a
// dashboard on the first tracker. Every piece is made only when missing.

const (
	gpsProfileCode   = "simulator-gps-tracker"
	gpsDeviceCode    = "gps-demo-tracker"
	gpsDashboardUUID = "30000000-0000-4000-8000-000000000300"
)

// madeAt is the time a model stamps, to the second.
func madeAt(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// object is an ordered PHP array of the keys and values given in turn.
func object(pairs ...any) *php.Object {
	made := php.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		made.Set(pairs[i].(string), pairs[i+1])
	}

	return made
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:])
}

type gpsParameter struct {
	Key  string  `db:"key"`
	UUID string  `db:"uuid"`
	Unit *string `db:"unit"`
}

func gpsFixture(ctx context.Context, organization stagingOrganization, actor int64) error {
	profile, err := gpsProfile(ctx, organization.ID, actor)
	if err != nil {
		return err
	}
	artifacts, err := db.Select[struct {
		ID         int64  `db:"id"`
		UUID       string `db:"uuid"`
		Hash       string `db:"definition_hash"`
		Definition string `db:"definition"`
	}](ctx, `select id, uuid::text as uuid, definition_hash, definition::text as definition from public.device_profile_artifacts
		where device_profile_id = ? and status = 'active' order by id limit 1`, profile)
	if err != nil {
		return err
	}
	if len(artifacts) == 0 {
		return errors.New("No query results for model [App\\Domain\\DeviceProfiles\\Models\\DeviceProfileArtifact].")
	}
	artifact := artifacts[0]

	return db.Transaction(ctx, func(ctx context.Context) error {
		connection, err := simulatorConnection(ctx, organization)
		if err != nil {
			return err
		}
		gateway, err := simulatorGateway(ctx, organization, connection.ID, "simulator-gps-edge", "GPS simulator gateway", "sim-gps-edge-"+organization.UUID)
		if err != nil {
			return err
		}
		for tracker := 0; tracker < 3; tracker++ {
			offset := tracker * 10
			source, code, name := "gps-tracker", gpsDeviceCode, "GPS Demo Tracker"
			if tracker > 0 {
				source = fmt.Sprintf("gps-tracker-%d", tracker+1)
				code = fmt.Sprintf("%s-%d", gpsDeviceCode, tracker+1)
				name = fmt.Sprintf("GPS Demo Tracker %d", tracker+1)
			}
			candidate, err := gpsCandidate(ctx, organization.ID, gateway.ID, source, fixtureUUID(102+offset))
			if err != nil {
				return err
			}
			device, created, err := gpsDevice(ctx, organization.ID, actor, code, name, fmt.Sprintf("SIM-GPS-%03d", tracker+1), fixtureUUID(100+offset), candidate)
			if err != nil {
				return err
			}
			parameterRows, err := db.Select[gpsParameter](ctx, `select key, uuid::text as uuid, unit from public.profile_parameters where device_profile_id = ? order by id`, profile)
			if err != nil {
				return err
			}
			parameters := map[string]gpsParameter{}
			for _, row := range parameterRows {
				parameters[row.Key] = row
			}
			decodedArtifact, _ := php.Decode([]byte(artifact.Definition))
			mappings := php.List{}
			for _, mapped := range [][2]string{{"location.latitude", "Latitude"}, {"location.longitude", "Longitude"}, {"location.accuracy", "Accuracy"}} {
				mappings = append(mappings, object("parameter_uuid", parameters[mapped[0]].UUID, "metric", mapped[1], "datatype", "Double",
					"command_metric", nil, "command_datatype", nil))
			}
			configurationUUID := fixtureUUID(101 + offset)
			definition := object(
				"schema_version", "device-configuration.v2", "configuration_uuid", configurationUUID,
				"device_uuid", device.UUID, "organization_uuid", organization.UUID,
				"profile_artifact_uuid", artifact.UUID, "profile_hash", artifact.Hash,
				"profile_canonical_json", php.EncodeCanonical(decodedArtifact),
				"source", object("connection_uuid", connection.UUID, "candidate_uuid", candidate.UUID,
					"group_id", connection.GroupID, "edge_node_id", gateway.EdgeNodeID, "device_id", source),
				"birth_revision", php.Int(1),
				"mappings", mappings,
			)
			exists, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_configurations where uuid = ?::uuid)`, configurationUUID)
			if err != nil {
				return err
			}
			if !exists {
				if _, err := db.Exec(ctx, `insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_by, created_at)
					values (?, ?, ?, 1, ?, ?::jsonb, ?, ?)`, configurationUUID, device.ID, artifact.ID, sha256Hex(php.EncodeCanonical(definition)),
					php.EncodeStored(definition, false), actor, madeAt(ctx)); err != nil {
					return err
				}
			}
			if created {
				if _, err := db.Exec(ctx, `update public.devices set last_applied_configuration_uuid = ?, updated_at = ? where id = ?`,
					configurationUUID, madeAt(ctx), device.ID); err != nil {
					return err
				}
			}
			workflow, err := gpsWorkflow(ctx, organization, actor, device.UUID, configurationUUID, parameters, offset)
			if err != nil {
				return err
			}
			if err := gpsGeospatial(ctx, organization.ID, actor, device.ID, configurationUUID, workflow, parameters); err != nil {
				return err
			}
			if tracker == 0 {
				if err := gpsDashboard(ctx, organization.ID, actor, device, workflow.UUID, parameters); err != nil {
					return err
				}
			}
		}

		return nil
	})
}

// gpsProfile is the organization's GPS tracker profile, made from its contract
// definition and published the first time.
func gpsProfile(ctx context.Context, organization, actor int64) (int64, error) {
	existing, err := db.Select[int64](ctx, `select id from public.device_profiles where organization_id = ? and code = ? and deleted_at is null order by id limit 1`,
		organization, gpsProfileCode)
	if err != nil || len(existing) > 0 {
		if err != nil {
			return 0, err
		}

		return existing[0], nil
	}
	definition, err := profileDefinition(ctx, "gps-tracker.v1")
	if err != nil {
		return 0, err
	}
	// The seeder makes the parameters alone: the definition's calculations are not made.
	definition.Set("calculations", php.List{})
	var made int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		made, err = profiles.CreateFromDefinition(ctx, organization, actor, gpsProfileCode, "GPS Tracker (simulator)", nil, definition)

		return err
	})

	return made, err
}

type gpsSource struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
}

func gpsCandidate(ctx context.Context, organization, gateway int64, source, uuid string) (gpsSource, error) {
	found, err := db.Select[gpsSource](ctx, `select id, uuid::text as uuid from public.device_discovery_candidates
		where sparkplug_gateway_id = ? and source_device_id = ? order by id limit 1`, gateway, source)
	if err != nil || len(found) > 0 {
		if err != nil {
			return gpsSource{}, err
		}

		return found[0], nil
	}
	metrics := php.List{
		object("name", "Latitude", "alias", php.Int(1), "datatype", "Double"),
		object("name", "Longitude", "alias", php.Int(2), "datatype", "Double"),
		object("name", "Accuracy", "alias", php.Int(3), "datatype", "Double"),
	}
	stamp := madeAt(ctx)

	return db.SelectOne[gpsSource](ctx, `insert into public.device_discovery_candidates (uuid, organization_id, sparkplug_gateway_id, source_device_id, status, presence,
			birth_revision, metrics, created_at, updated_at)
		values (?, ?, ?, ?, 'approved', 'unseen', 1, ?::jsonb, ?, ?) returning id, uuid::text as uuid`,
		uuid, organization, gateway, source, php.EncodeStored(metrics, false), stamp, stamp)
}

type gpsTracker struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
	Name string `db:"name"`
}

func gpsDevice(ctx context.Context, organization, actor int64, code, name, serial, uuid string, candidate gpsSource) (gpsTracker, bool, error) {
	found, err := db.Select[gpsTracker](ctx, `select id, uuid::text as uuid, name from public.devices where organization_id = ? and code = ? order by id limit 1`,
		organization, code)
	if err != nil || len(found) > 0 {
		if err != nil {
			return gpsTracker{}, false, err
		}

		return found[0], false, nil
	}
	stamp := madeAt(ctx)
	made, err := db.SelectOne[gpsTracker](ctx, `insert into public.devices (uuid, organization_id, code, name, serial_number, description, lifecycle, presence,
			deployment_status, deployment_generation, device_discovery_candidate_id, reserved_source_uuid, created_by, updated_by, created_at, updated_at)
		values (?, ?, ?, ?, ?, 'Local simulator device following a route across the demo geofence.', 'deactivated', 'offline', 'inactive', 0, ?, ?, ?, ?, ?, ?)
		returning id, uuid::text as uuid, name`,
		uuid, organization, code, name, serial, candidate.ID, candidate.UUID, actor, actor, stamp, stamp)

	return made, true, err
}

type gpsWorkflowRow struct {
	ID         int64
	UUID       string
	Definition *php.Object
	Applied    bool
	Status     string
}

func gpsWorkflow(ctx context.Context, organization stagingOrganization, actor int64, device, configuration string, parameters map[string]gpsParameter, offset int) (gpsWorkflowRow, error) {
	binding := object(
		"schema_version", "location-binding.v1", "uuid", fixtureUUID(201+offset), "revision", php.Int(1),
		"organization_uuid", organization.UUID, "device_uuid", device, "configuration_uuid", configuration,
		"generation", php.Int(1), "latitude_parameter_uuid", parameters["location.latitude"].UUID,
		"longitude_parameter_uuid", parameters["location.longitude"].UUID, "accuracy_parameter_uuid", parameters["location.accuracy"].UUID,
		"pairing", "same_event", "max_age_seconds", php.Int(90), "max_future_skew_seconds", php.Int(5), "allow_unknown_accuracy", true,
	)
	ring := php.List{}
	for _, position := range [][2]float64{{-114.01, 50.99}, {-113.99, 50.99}, {-113.99, 51.01}, {-114.01, 51.01}, {-114.01, 50.99}} {
		ring = append(ring, php.List{php.Float(position[0]), php.Float(position[1])})
	}
	var geometry php.Value = object("type", "Polygon", "coordinates", php.List{ring})
	stored, err := db.Select[string](ctx, `select geometry::text from public.geofences where uuid = ?::uuid order by id limit 1`, gpsWorkflowUUID)
	if err != nil {
		return gpsWorkflowRow{}, err
	}
	if len(stored) > 0 {
		if decoded, ok := php.Decode([]byte(stored[0])); ok && decoded != nil {
			geometry = decoded
		}
	}
	uuid, version := fixtureUUID(200+offset), fixtureUUID(202+offset)
	graph := object(
		"schema_version", "automation-workflow.v1", "uuid", uuid, "version_uuid", version,
		"nodes", php.List{
			object("id", "0", "type", "location.source.v1", "config", object("binding", binding)),
			object("id", "1", "type", "geofence.membership.v1", "config", object("geometry", geometry, "uncertainty_metres", php.Int(2))),
			object("id", "2", "type", "condition.sustained.v1", "config", object("outside_for_seconds", php.Int(60), "max_gap_seconds", php.Int(45), "minimum_samples", php.Int(2))),
			// `(object) []`: an empty object, not a list.
			object("id", "3", "type", "alert.condition.v1", "config", php.NewObject()),
		},
		"edges", php.List{object("source", "0", "target", "1"), object("source", "1", "target", "2"), object("source", "2", "target", "3")},
	)
	definition := object(
		"schema_version", "geofence-rule.v1", "uuid", uuid, "version_uuid", version, "evaluator_version", "geofence.v1",
		"pipeline", php.List{"location.source.v1", "geofence.membership.v1", "condition.sustained.v1", "alert.condition.v1"},
		"binding", binding, "geometry", geometry,
		"policy", object("outside_for_seconds", php.Int(60), "max_gap_seconds", php.Int(45), "minimum_samples", php.Int(2), "uncertainty_metres", php.Int(2)),
	)
	found, err := db.Select[struct {
		ID         int64   `db:"id"`
		Definition *string `db:"definition"`
		Applied    *string `db:"applied_deployment_uuid"`
		Status     *string `db:"deployment_status"`
	}](ctx, `select id, definition::text as definition, applied_deployment_uuid::text as applied_deployment_uuid, deployment_status
		from public.automation_workflows where uuid = ?::uuid order by id limit 1`, uuid)
	if err != nil {
		return gpsWorkflowRow{}, err
	}
	if len(found) > 0 {
		row := gpsWorkflowRow{ID: found[0].ID, UUID: uuid, Applied: found[0].Applied != nil && *found[0].Applied != "", Status: "inactive"}
		if found[0].Status != nil {
			row.Status = *found[0].Status
		}
		if found[0].Definition != nil {
			decoded, _ := php.Decode([]byte(*found[0].Definition))
			row.Definition, _ = php.ObjectOf(decoded)
		}

		return row, nil
	}
	stamp := madeAt(ctx)
	id, err := db.SelectOne[int64](ctx, `insert into public.automation_workflows (uuid, organization_id, name, workflow, definition, definition_hash, updated_by, created_at, updated_at)
		values (?, ?, 'GPS demo geofence', ?::json, ?::json, ?, ?, ?, ?) returning id`,
		uuid, organization.ID, php.EncodeStored(graph, false), php.EncodeStored(definition, false), sha256Hex(php.EncodeCanonical(definition)), actor, stamp, stamp)
	if err != nil {
		return gpsWorkflowRow{}, err
	}
	snapshot := object("uuid", uuid, "name", "GPS demo geofence", "workflow", graph)
	if _, err := db.Exec(ctx, `insert into public.automation_workflow_revisions (automation_workflow_id, revision, snapshot, created_by, created_at)
		values (?, 1, ?::json, ?, ?)`, id, php.EncodeStored(snapshot, false), actor, stamp); err != nil {
		return gpsWorkflowRow{}, err
	}

	// A workflow just made has no deployment loaded: `deployment_status ?? 'inactive'`.
	return gpsWorkflowRow{ID: id, UUID: uuid, Definition: definition, Status: "inactive"}, nil
}

func gpsGeospatial(ctx context.Context, organization, actor, device int64, configuration string, workflow gpsWorkflowRow, parameters map[string]gpsParameter) error {
	definition := workflow.Definition
	if definition == nil {
		definition = php.NewObject()
	}
	bindingValue, _ := php.ObjectOf(definition.Values["binding"])
	if bindingValue == nil {
		bindingValue = php.NewObject()
	}
	stamp := madeAt(ctx)
	bindings, err := db.Select[int64](ctx, `select id from public.device_location_bindings where organization_id = ? and device_id = ? order by id limit 1`, organization, device)
	if err != nil {
		return err
	}
	var binding int64
	if len(bindings) > 0 {
		binding = bindings[0]
	} else if binding, err = db.SelectOne[int64](ctx, `insert into public.device_location_bindings (uuid, organization_id, device_id, configuration_uuid, generation,
			latitude_parameter_uuid, longitude_parameter_uuid, accuracy_parameter_uuid, max_age_seconds, max_future_skew_seconds, allow_unknown_accuracy,
			revision, updated_by, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, 90, 5, true, 1, ?, ?, ?) returning id`,
		bindingValue.Values["uuid"], organization, device, configuration, bindingValue.Values["generation"],
		parameters["location.latitude"].UUID, parameters["location.longitude"].UUID, parameters["location.accuracy"].UUID, actor, stamp, stamp); err != nil {
		return err
	}
	fences, err := db.Select[struct {
		ID       int64 `db:"id"`
		Revision int64 `db:"revision"`
	}](ctx, `select id, revision from public.geofences where uuid = ?::uuid order by id limit 1`, gpsWorkflowUUID)
	if err != nil {
		return err
	}
	var fence, revision int64
	if len(fences) > 0 {
		fence, revision = fences[0].ID, fences[0].Revision
	} else {
		revision = 1
		if fence, err = db.SelectOne[int64](ctx, `insert into public.geofences (uuid, organization_id, name, geometry, revision, created_by, updated_by, created_at, updated_at)
			values (?, ?, 'GPS Demo Boundary', ?::json, 1, ?, ?, ?, ?) returning id`,
			gpsWorkflowUUID, organization, storedOrNull(definition.Values["geometry"]), actor, actor, stamp, stamp); err != nil {
			return err
		}
	}
	assigned, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.geofence_assignments where geofence_id = ? and device_location_binding_id = ?)`, fence, binding)
	if err != nil || assigned {
		return err
	}
	var applied any
	if workflow.Applied {
		applied = revision
	}
	_, err = db.Exec(ctx, `insert into public.geofence_assignments (uuid, geofence_id, device_location_binding_id, organization_id, automation_workflow_id, policy,
			desired_geofence_revision, applied_geofence_revision, status, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?::json, ?, ?, ?, ?, ?)`,
		fence, binding, organization, workflow.ID, storedOrNull(definition.Values["policy"]), revision, applied, workflow.Status, stamp, stamp)

	return err
}

// storedOrNull is an `array` cast's column: the value as PHP stores it, or null.
func storedOrNull(value php.Value) any {
	if value == nil {
		return nil
	}

	return php.EncodeStored(value, false)
}

func gpsDashboard(ctx context.Context, organization, actor int64, device gpsTracker, workflow string, parameters map[string]gpsParameter) error {
	source := func(key, label string, precision int64, color string) *php.Object {
		var unit php.Value
		if parameters[key].Unit != nil {
			unit = *parameters[key].Unit
		}

		return object("device_uuid", device.UUID, "parameter_uuid", parameters[key].UUID, "device_name", device.Name,
			"label", label, "unit", unit, "data_type", "number", "format", nil,
			"display_widget", "number", "precision", php.Int(precision), "color", color,
			"base", object("label", "Current", "color", "#64748b"), "thresholds", php.List{})
	}
	uuids := php.List{}
	for _, uuid := range gpsDeviceUUIDs {
		uuids = append(uuids, uuid)
	}
	locationDefaults := object("sources", php.List{}, "workflow_uuid", workflow, "location_device_uuids", uuids, "geofence_uuid", workflow,
		"show_trails", true, "show_labels", true, "trail_window", "24h")
	widgets := php.List{
		object("id", "position", "schema_version", php.Int(2), "type", "status", "title", "Current position",
			"description", "Latest coordinates reported by the simulated tracker.", "config", object("sources", php.List{
				source("location.latitude", "Latitude", 6, "#2563eb"), source("location.longitude", "Longitude", 6, "#16a34a")})),
		object("id", "accuracy", "schema_version", php.Int(2), "type", "status", "title", "GPS accuracy",
			"description", "Reported horizontal accuracy in metres.", "config", object("sources", php.List{source("location.accuracy", "Accuracy", 1, "#d97706")})),
		object("id", "trail", "schema_version", php.Int(2), "type", "timeseries", "title", "Coordinate history",
			"description", "Latitude and longitude over the selected time range.", "config", object("sources", php.List{
				source("location.latitude", "Latitude", 6, "#2563eb"), source("location.longitude", "Longitude", 6, "#16a34a")})),
		object("id", "location", "schema_version", php.Int(2), "type", "location", "title", "GPS map and geofence",
			"description", "Latest accepted fix, movement trail, and fence state.", "config", locationDefaults),
		object("id", "alerts", "schema_version", php.Int(2), "type", "alerts", "title", "Geofence alerts",
			"description", "Active and recent boundary alerts.", "config", object("sources", php.List{}, "workflow_uuid", workflow)),
	}
	cell := func(id string, x, y, w, h int64) *php.Object {
		return object("i", id, "x", php.Int(x), "y", php.Int(y), "w", php.Int(w), "h", php.Int(h))
	}
	layout := php.List{cell("position", 0, 0, 6, 8), cell("accuracy", 6, 0, 6, 8), cell("trail", 0, 8, 12, 12), cell("location", 0, 20, 6, 14), cell("alerts", 6, 20, 6, 14)}
	found, err := db.Select[struct {
		ID       int64  `db:"id"`
		Widgets  string `db:"widgets"`
		Revision int64  `db:"revision"`
	}](ctx, `select id, widgets::text as widgets, revision from public.dashboards where uuid = ?::uuid order by id limit 1`, gpsDashboardUUID)
	if err != nil {
		return err
	}
	stamp := madeAt(ctx)
	if len(found) == 0 {
		defaults := object("range", object("mode", "relative", "preset", "6h"), "timezone", "browser", "refresh", php.Int(5))
		_, err := db.Exec(ctx, `insert into public.dashboards (uuid, organization_id, name, widgets, layouts, defaults, created_by, updated_by, created_at, updated_at)
			values (?, ?, 'GPS and geofence demo', ?::jsonb, ?::jsonb, ?::json, ?, ?, ?, ?)`,
			gpsDashboardUUID, organization, php.EncodeStored(widgets, false), php.EncodeStored(object("lg", layout), false),
			php.EncodeStored(defaults, false), actor, actor, stamp, stamp)

		return err
	}
	stored, _ := php.Decode([]byte(found[0].Widgets))
	merged := mergedLocationWidgets(stored, locationDefaults)
	if php.Identical(merged, stored) {
		return nil
	}
	_, err = db.Exec(ctx, `update public.dashboards set widgets = ?::jsonb, revision = ?, updated_at = ? where id = ?`,
		php.EncodeStored(merged, false), found[0].Revision+1, stamp, found[0].ID)

	return err
}

// mergedLocationWidgets is the seeder's repeat run: a location widget keeps its own
// settings over the defaults, and its devices gain the three trackers. The stored
// widgets are left as they are; the answer is a copy.
func mergedLocationWidgets(stored php.Value, defaults *php.Object) php.Value {
	list, isArray := php.ObjectOf(stored)
	if !isArray {
		return stored
	}
	out := php.List{}
	for _, key := range list.Keys {
		widget, isWidget := php.ObjectOf(list.Values[key])
		id, _ := widget.Get("id")
		kind, _ := widget.Get("type")
		if !isWidget || id != "location" || kind != "location" {
			out = append(out, list.Values[key])

			continue
		}
		config := php.NewObject()
		for _, field := range defaults.Keys {
			config.Set(field, defaults.Values[field])
		}
		if own, has := php.ObjectOf(widget.Values["config"]); has {
			for _, field := range own.Keys {
				config.Set(field, own.Values[field])
			}
		}
		devices := php.List{}
		seen := map[string]bool{}
		current, _ := php.ObjectOf(config.Values["location_device_uuids"])
		var values []php.Value
		if current != nil {
			for _, field := range current.Keys {
				values = append(values, current.Values[field])
			}
		}
		for _, uuid := range gpsDeviceUUIDs {
			values = append(values, uuid)
		}
		for _, value := range values {
			text := fmt.Sprint(value)
			if seen[text] {
				continue
			}
			seen[text] = true
			devices = append(devices, value)
		}
		config.Set("location_device_uuids", devices)
		copied := php.NewObject()
		for _, field := range widget.Keys {
			copied.Set(field, widget.Values[field])
		}
		copied.Set("config", config)
		out = append(out, copied)
	}

	return out
}
