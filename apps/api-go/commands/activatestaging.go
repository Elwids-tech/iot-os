package commands

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"

	"app/domain/devices"
	"app/domain/geospatial"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The GPS use-case fixture's UUIDs (GpsUseCaseSeeder): its three trackers and its
// geofence, which is also the first tracker's workflow.
var (
	gpsDeviceUUIDs  = []string{fixtureUUID(100), fixtureUUID(110), fixtureUUID(120)}
	gpsWorkflowUUID = fixtureUUID(200)
)

// fixtureUUID is GpsUseCaseSeeder::fixtureUuid.
func fixtureUUID(number int) string {
	return fmt.Sprintf("30000000-0000-4000-8000-%012d", number)
}

// acknowledged is how long the command waits for the runtime, as PHP's 90 seconds;
// tests shorten it.
var acknowledged = 90 * time.Second

// ActivateStaging is `deployment:activate-staging`: the simulator's meter and RGB light
// made devices of Acme Manufacturing and activated, the GPS trackers resumed and the GPS
// geofence activated, each once and only while untouched, then waited on until the
// runtime confirms them. A repeat run leaves what testers changed.
type ActivateStaging struct{}

func (*ActivateStaging) Name() string { return "deployment:activate-staging" }
func (*ActivateStaging) Description() string {
	return "Activate untouched staging fixtures and wait for runtime acknowledgements"
}

func (*ActivateStaging) Run(ctx context.Context, c *console.Console) error {
	if !stagingAllowed(ctx) {
		return refuse(c, "Requires explicitly enabled staging.")
	}

	return commandError(activateStaging(ctx, c))
}

// commandError is how an artisan command shows an abort: its message.
func commandError(err error) error {
	if answer := input.AnswerOf(err); answer != nil {
		decoded, _ := php.Decode(answer.Body)
		body, _ := php.ObjectOf(decoded)
		message, _ := body.Get("message")

		return errors.New(rules.String(message))
	}

	return err
}

type stagingOrganization struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
}

func activateStaging(ctx context.Context, c *console.Console) error {
	organizations, err := db.Select[stagingOrganization](ctx, `select id, uuid::text as uuid from public.organizations
		where slug = 'acme-manufacturing' and deleted_at is null order by id limit 1`)
	if err != nil {
		return err
	}
	if len(organizations) == 0 {
		return errors.New("No query results for model [" + php.Organization + "].")
	}
	organization := organizations[0]
	actor, err := superAdministrator(ctx)
	if err != nil {
		return err
	}
	for _, simulated := range []struct{ source, profile string }{{"meter", "three-phase-energy-meter"}, {"rgb-light", "rgb-light"}} {
		device, err := stagingDevice(ctx, organization.ID, `code = ?`, "staging-"+simulated.source)
		if err != nil {
			return err
		}
		if device == nil {
			if device, err = makeStagingDevice(ctx, organization.ID, actor, simulated.source, simulated.profile); err != nil {
				return err
			}
		}
		if device.Generation == 0 && device.DraftRevision == 2 {
			if err := devices.Activate(ctx, device.ID, device.DraftRevision, actor); err != nil {
				return err
			}
		}
		if err := waitForDevice(ctx, device.ID); err != nil {
			return err
		}
	}
	for _, uuid := range gpsDeviceUUIDs {
		device, err := stagingDevice(ctx, organization.ID, `uuid = ?::uuid`, uuid)
		if err != nil {
			return err
		}
		if device == nil {
			return errors.New("No query results for model [" + php.Device + "].")
		}
		if device.Generation == 0 && device.DraftRevision == 1 {
			if err := devices.RequestLifecycle(ctx, device.ID, actor, str.UUID(), "active", 0); err != nil {
				return err
			}
		}
		if err := waitForDevice(ctx, device.ID); err != nil {
			return err
		}
	}
	if err := activateGPSGeofence(ctx, geospatial.Organization{ID: organization.ID, UUID: organization.UUID}, actor); err != nil {
		return err
	}
	c.Line("Simulator devices confirmed active. Existing tester changes preserved.")

	return nil
}

// superAdministrator is `User::where('is_super_admin', true)->firstOrFail()`.
func superAdministrator(ctx context.Context) (int64, error) {
	found, err := db.Select[int64](ctx, `select id from public.users where is_super_admin order by id limit 1`)
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, errors.New("No query results for model [" + php.User + "].")
	}

	return found[0], nil
}

type stagedDevice struct {
	ID            int64   `db:"id"`
	Generation    int64   `db:"deployment_generation"`
	DraftRevision int64   `db:"draft_revision"`
	Applied       *string `db:"applied_configuration_uuid"`
	Status        string  `db:"deployment_status"`
	Lifecycle     string  `db:"lifecycle"`
}

func stagingDevice(ctx context.Context, organization int64, where string, value any) (*stagedDevice, error) {
	found, err := db.Select[stagedDevice](ctx, `select id, deployment_generation, draft_revision, applied_configuration_uuid::text as applied_configuration_uuid,
		deployment_status, lifecycle from public.devices where organization_id = ? and `+where+` order by id limit 1`, organization, value)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

var metricNameNoise = regexp.MustCompile(`[\s._-]`)

// normalizedMetric is the command's name comparison: lower case, without white space,
// dots, underscores or hyphens.
func normalizedMetric(value string) string {
	return metricNameNoise.ReplaceAllString(strings.ToLower(value), "")
}

// makeStagingDevice is the device for a simulated source: its profile's state parameters
// mapped to the source's metrics by name, saved as the device's draft.
func makeStagingDevice(ctx context.Context, organization, actor int64, source, profile string) (*stagedDevice, error) {
	candidates, err := db.Select[struct {
		UUID          string  `db:"uuid"`
		Presence      string  `db:"presence"`
		BirthRevision *int64  `db:"birth_revision"`
		Metrics       *string `db:"metrics"`
	}](ctx, `select c.uuid::text as uuid, c.presence, c.birth_revision, c.metrics::text as metrics from public.device_discovery_candidates c
		where c.organization_id = ? and c.source_device_id = ?
		  and exists (select 1 from public.sparkplug_gateways g where g.id = c.sparkplug_gateway_id and g.edge_node_id = 'simulator-edge')
		order by c.id limit 1`, organization, source)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, errors.New("No query results for model [App\\Domain\\Devices\\Models\\DiscoveryCandidate].")
	}
	candidate := candidates[0]
	if candidate.Presence != "online" {
		return nil, errors.New("Wait for simulator birth before activation.")
	}
	artifacts, err := db.Select[struct {
		UUID       string `db:"uuid"`
		Definition string `db:"definition"`
	}](ctx, `select a.uuid::text as uuid, a.definition::text as definition from public.device_profiles p
		join public.device_profile_artifacts a on a.device_profile_id = p.id and a.status = 'active'
		where p.organization_id = ? and p.code = ? and p.deleted_at is null order by p.id, a.id limit 1`, organization, "simulator-"+profile)
	if err != nil {
		return nil, err
	}
	if len(artifacts) == 0 {
		return nil, errors.New("No query results for model [App\\Domain\\DeviceProfiles\\Models\\DeviceProfileArtifact].")
	}
	artifact := artifacts[0]
	var metrics []map[string]any
	if candidate.Metrics != nil {
		decoded, _ := php.Decode([]byte(*candidate.Metrics))
		list, _ := php.ObjectOf(decoded)
		for _, key := range list.Keys {
			metric, _ := php.ObjectOf(list.Values[key])
			name, _ := metric.Get("name")
			metrics = append(metrics, map[string]any{"name": rules.String(name)})
		}
	}
	decoded, _ := php.Decode([]byte(artifact.Definition))
	definition, _ := php.ObjectOf(decoded)
	parameterList, _ := definition.Get("parameters")
	parameters, _ := php.ObjectOf(parameterList)
	mappings := php.List{}
	for _, key := range parameters.Keys {
		parameter, _ := php.ObjectOf(parameters.Values[key])
		reports, _ := parameter.Get("reports_state")
		kind, _ := parameter.Get("kind")
		if !rules.Truthy(reports) || rules.String(kind) == "derived" {
			continue
		}
		label, _ := parameter.Get("label")
		code, _ := parameter.Get("key")
		var matched *string
		for _, metric := range metrics {
			name := metric["name"].(string)
			if normalized := normalizedMetric(name); normalized == normalizedMetric(rules.String(label)) || normalized == normalizedMetric(rules.String(code)) {
				matched = &name

				break
			}
		}
		if matched == nil {
			return nil, errors.New("Simulator mapping is incomplete.")
		}
		uuid, _ := parameter.Get("uuid")
		commands, _ := parameter.Get("accepts_command")
		mapping := php.NewObject()
		mapping.Set("parameter_uuid", uuid)
		mapping.Set("metric", *matched)
		if rules.Truthy(commands) {
			mapping.Set("command_metric", *matched)
		} else {
			mapping.Set("command_metric", nil)
		}
		mappings = append(mappings, mapping)
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	device, err := db.SelectOne[int64](ctx, `insert into public.devices (uuid, organization_id, code, name, created_by, updated_by, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?) returning id`, str.UUID(), organization, "staging-"+source, "Staging "+source, actor, actor, now, now)
	if err != nil {
		return nil, err
	}
	draft := php.NewObject()
	draft.Set("artifact_uuid", artifact.UUID)
	draft.Set("candidate_uuid", candidate.UUID)
	if candidate.BirthRevision != nil {
		draft.Set("birth_revision", php.Int(*candidate.BirthRevision))
	} else {
		draft.Set("birth_revision", nil)
	}
	draft.Set("mappings", mappings)
	made, err := stagingDevice(ctx, organization, `id = ?`, device)
	if err != nil {
		return nil, err
	}
	if err := devices.SaveDraft(ctx, device, made.DraftRevision, actor, draft); err != nil {
		return nil, err
	}

	return stagingDevice(ctx, organization, `id = ?`, device)
}

// waitForDevice is the command's waitFor: until the runtime confirms the device active,
// while its deployment is pending, for at most 90 seconds.
func waitForDevice(ctx context.Context, device int64) error {
	deadline := time.Now().Add(acknowledged)
	for {
		found, err := db.Select[stagedDevice](ctx, `select id, deployment_generation, draft_revision, applied_configuration_uuid::text as applied_configuration_uuid,
			deployment_status, lifecycle from public.devices where id = ?`, device)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return errors.New("No query results for model [" + php.Device + "].")
		}
		row := found[0]
		if row.Applied != nil && row.Status == "applied" && row.Lifecycle == "active" {
			return nil
		}
		if row.Status != "pending" || !sleepUntil(ctx, deadline) {
			return errors.New("Device is not confirmed active; inspect its operation before retrying.")
		}
	}
}

// sleepUntil waits a second, as PHP's `sleep(1)`, and says whether the deadline is
// still ahead.
func sleepUntil(ctx context.Context, deadline time.Time) bool {
	wait := time.Second
	if acknowledged < 10*time.Second {
		wait = acknowledged / 10
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
	}

	return time.Now().Before(deadline)
}

// activateGPSGeofence activates the GPS fixture's geofence once, while it is at its
// first revision and was never activated, and waits for the runtime's acknowledgement.
func activateGPSGeofence(ctx context.Context, organization geospatial.Organization, actor int64) error {
	fence, err := geospatial.FenceOf(ctx, organization.ID, gpsWorkflowUUID)
	if err != nil {
		return err
	}
	if fence == nil {
		return errors.New("No query results for model [App\\Domain\\Geospatial\\Models\\Geofence].")
	}
	// Never publish tester edits on a repeat bootstrap.
	activated, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.geofence_activation_batches where geofence_id = ?)`, fence.ID)
	if err != nil {
		return err
	}
	if fence.Revision != 1 || activated {
		return nil
	}
	view, err := geospatial.View(ctx, fence)
	if err != nil {
		return err
	}
	geometry, _ := php.Decode([]byte(fence.Geometry))
	in := geospatial.Input{Operation: str.UUID(), Expected: 1, Name: fence.Name, Geometry: geometry}
	listed, _ := view.Get("assignments")
	assignments, _ := php.ObjectOf(listed)
	for _, key := range assignments.Keys {
		assignment, _ := php.ObjectOf(assignments.Values[key])
		deviceValue, _ := assignment.Get("device")
		device, _ := php.ObjectOf(deviceValue)
		uuid, _ := device.Get("uuid")
		policyValue, _ := assignment.Get("policy")
		policy, _ := php.ObjectOf(policyValue)
		in.Assignments = append(in.Assignments, geospatial.Assignment{Device: rules.String(uuid), Policy: policy})
	}
	result, err := geospatial.SaveAndActivate(ctx, organization, fence, in, &actor, nil)
	if err != nil {
		return err
	}
	activationValue, _ := result.Get("activation")
	activation, _ := php.ObjectOf(activationValue)
	batchUUID, _ := activation.Get("uuid")
	deadline := time.Now().Add(acknowledged)
	status := ""
	for {
		batch, err := geospatial.BatchOf(ctx, fence.ID, rules.String(batchUUID))
		if err != nil {
			return err
		}
		if batch == nil {
			return errors.New("No query results for model [App\\Domain\\Geospatial\\Models\\GeofenceActivationBatch].")
		}
		viewed, err := batch.View(ctx)
		if err != nil {
			return err
		}
		statusValue, _ := viewed.Get("status")
		if status = rules.String(statusValue); status == "succeeded" {
			return nil
		}
		if status != "pending" {
			return errors.New("Geofence activation failed; inspect the operation.")
		}
		if !sleepUntil(ctx, deadline) {
			return errors.New("Geofence acknowledgement timed out.")
		}
	}
}
