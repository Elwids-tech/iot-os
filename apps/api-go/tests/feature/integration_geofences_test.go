package feature_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"app/domain/geospatial"
	"app/support/php"
	"app/tests"
)

// The geofences an application keeps (spec 041, Part 11l): saved and turned on under
// the caller's operation UUID, a workflow per device compiled and deployed, a failed
// device retried, saved again with a device dropped and one added, then read, with the
// runtime faked as the PHP application's was. What the save made has UUIDs of this
// build's own, so later requests and answers that name them name this build's.
func Test_integration_geofences(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "apps.telemetry-setup"))
	exec(t, client, recordedSQL(t, "apps.geofences-setup"))
	// The activation items' ids, which their paths name: the application's role may not
	// move a sequence, so the database's owner does.
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, recordedSQL(t, "apps.geofences-sequence")); err != nil {
		t.Fatal(err)
	}
	owner.Close(ctx)

	made := map[string]string{}
	fencer := tests.NewBrowser(t, client.Client)
	fencer.Runtime, fencer.Rewrite = runtime, made
	replay := func(names ...string) {
		for _, name := range names {
			fencer.Replay("apps.geofences." + name)
		}
	}
	replay("store.invalid", "store.invalid.shape", "store.outside", "store.no-binding", "store.rejected", "store.revision", "store.lacks", "store")

	// The geofence, its assignments and workflows (by device) and its activation's
	// items (by id), as PHP made them and as this build did.
	var stored struct {
		Data struct {
			UUID        string
			Assignments []struct {
				UUID     string
				Workflow string `json:"workflow_uuid"`
				Device   struct{ UUID string }
			}
		}
		Activation struct {
			Items []struct {
				ID        int64
				Operation string `json:"operation_uuid"`
			}
		}
	}
	if err := json.Unmarshal(tests.Recorded(t, "apps.geofences.store").Response.Body, &stored); err != nil {
		t.Fatal(err)
	}
	made[stored.Data.UUID] = value[string](t, client, `select uuid::text from public.geofences where name = 'Yard / é'`)
	for _, assignment := range stored.Data.Assignments {
		made[assignment.UUID] = value[string](t, client, `select a.uuid::text from public.geofence_assignments a
			join public.device_location_bindings b on b.id = a.device_location_binding_id join public.devices d on d.id = b.device_id
			where d.uuid = ? and a.geofence_id = (select id from public.geofences where name = 'Yard / é')`, assignment.Device.UUID)
		made[assignment.Workflow] = value[string](t, client, `select w.uuid::text from public.automation_workflows w
			join public.geofence_assignments a on a.automation_workflow_id = w.id where a.uuid = ?`, made[assignment.UUID])
	}
	for _, item := range stored.Activation.Items {
		made[item.Operation] = value[string](t, client, `select operation_uuid::text from public.geofence_activation_items where id = ?`, item.ID)
	}

	replay("store.again", "store.reused", "store.reused.other-application", "activation.pending")
	exec(t, client, recordedSQL(t, "apps.geofences-applied"))
	replay("activation", "activation.narrow", "activation.unknown", "activation.unknown-fence",
		"retry.succeeded", "retry", "retry.unknown", "retry.not-a-number", "retry.narrow", "retry.lacks",
		"update.narrow", "update.outside", "update.unknown", "update.invalid", "update.stale", "update",
		"index", "index.narrow", "index.reader", "show", "show.dock", "show.dock.narrow", "show.unknown", "show.not-a-uuid", "show.no-token")
	// The map (Part 11m), Pump 01's geofence workflow with an alert open.
	exec(t, client, recordedSQL(t, "apps.geofences-alert"))
	replay("map.invalid", "map.invalid.shape", "map.outside", "map.narrow", "map.lacks", "map", "map.fence", "map.removing", "map.unknown-fence", "map.runtime-500")
	exec(t, client, `delete from public.automation_alerts where uuid = '00000000-0000-4000-8000-0000000abaa9'`)
	// An operation UUID is held to a hash of the request that names the geofence's UUID,
	// which each build made its own: each build's hash is the same request's, and then
	// this build's is put down as PHP's for the rest of what it left to compare.
	var update *php.Object
	if decoded, ok := php.Decode(tests.Recorded(t, "apps.geofences.update").Request.Body); ok {
		update, _ = php.ObjectOf(decoded)
	}
	asked := geospatial.InputOf(update, 1)
	var effects struct {
		Batches []struct {
			UUID string
			Hash string `json:"request_hash"`
		}
	}
	if err := json.Unmarshal(tests.Recorded(t, "apps.geofences-effects").Response.Body, &effects); err != nil {
		t.Fatal(err)
	}
	for _, batch := range effects.Batches {
		if batch.UUID != asked.Operation {
			continue
		}
		if hash := geospatial.RequestHash(&geospatial.Fence{UUID: stored.Data.UUID}, asked); hash != batch.Hash {
			t.Errorf("the update's hash with PHP's geofence is %s, PHP kept %s", hash, batch.Hash)
		}
		kept := value[string](t, client, `select request_hash from public.geofence_activation_batches where uuid = ?`, batch.UUID)
		if hash := geospatial.RequestHash(&geospatial.Fence{UUID: made[stored.Data.UUID]}, asked); hash != kept {
			t.Errorf("the update's hash is %s, this build kept %s", hash, kept)
		}
		exec(t, client, `update public.geofence_activation_batches set request_hash = ? where uuid = ?`, batch.Hash, batch.UUID)
	}
	organizationEffects(t, client, "apps.geofences-effects")
}
