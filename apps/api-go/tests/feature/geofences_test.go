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

// The portal's geofences, location bindings and map (spec 041, T056): listed, read,
// saved and turned on, a failed device retried, saved again; a device's location
// binding made and saved again; the map; replayed against what the PHP application
// answered, with the runtime faked on both sides. What a save made has UUIDs of this
// build's own, so later requests and answers that name them name this build's.
func Test_v1_geofences(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, recordedSQL(t, "fences.sequence")); err != nil {
		t.Fatal(err)
	}
	owner.Close(ctx)
	exec(t, client, recordedSQL(t, "fences.setup"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime, browser.Rewrite = runtime, made

		return browser
	}
	guest := open()
	guest.Replay("fences.csrf-cookie")
	guest.Replay("fences.index.guest")
	nora := open()
	for _, name := range []string{"login.nobody.csrf-cookie", "login.nobody", "index.nobody"} {
		nora.Replay("fences." + name)
	}
	vik := open()
	for _, name := range []string{"login.viewer.csrf-cookie", "login.viewer", "index.viewer", "store.viewer", "bindings.viewer", "binding.viewer"} {
		vik.Replay("fences." + name)
	}
	asha := open()
	replay := func(names ...string) {
		for _, name := range names {
			asha.Replay("fences." + name)
		}
	}
	replay("login.admin.csrf-cookie", "login.admin",
		"index.search", "index.zero", "index.page", "index.invalid", "show", "show.elsewhere", "show.unknown", "show.not-a-uuid",
		"events", "events.page", "events.invalid", "events.elsewhere",
		"store.invalid", "store.invalid.shape", "store.no-binding", "store.rejected", "store.revision", "store")

	// The geofence, its assignments and workflows (by device) and its activation's
	// items, as PHP made them and as this build did.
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
	if err := json.Unmarshal(tests.Recorded(t, "fences.store").Response.Body, &stored); err != nil {
		t.Fatal(err)
	}
	made[stored.Data.UUID] = value[string](t, client, `select uuid::text from public.geofences where name = 'Lot / é'`)
	for _, assignment := range stored.Data.Assignments {
		made[assignment.UUID] = value[string](t, client, `select a.uuid::text from public.geofence_assignments a
			join public.device_location_bindings b on b.id = a.device_location_binding_id join public.devices d on d.id = b.device_id
			where d.uuid = ? and a.geofence_id = (select id from public.geofences where name = 'Lot / é')`, assignment.Device.UUID)
		made[assignment.Workflow] = value[string](t, client, `select w.uuid::text from public.automation_workflows w
			join public.geofence_assignments a on a.automation_workflow_id = w.id where a.uuid = ?`, made[assignment.UUID])
	}
	for _, item := range stored.Activation.Items {
		made[item.Operation] = value[string](t, client, `select operation_uuid::text from public.geofence_activation_items where id = ?`, item.ID)
	}

	replay("store.again", "store.reused", "activation.pending")
	exec(t, client, recordedSQL(t, "fences.applied"))
	replay("activation", "activation.other-fence", "activation.unknown")
	vik.Replay("fences.retry.viewer")
	replay("retry.succeeded", "retry", "retry.unknown", "retry.not-a-number",
		"update.elsewhere", "update.invalid", "update.stale", "update", "index",
		"bindings", "binding.invalid", "binding.invalid.shape", "binding.elsewhere", "binding.unknown-configuration", "binding.old-configuration",
		"binding.foreign-parameter", "binding.stale", "binding.created", "binding.saved",
		"map.invalid", "map.unknown", "map", "map.fence")

	// An operation UUID is held to a hash of the request that names the geofence's own
	// UUID, which each build made its own: each build's hash is the same request's, and
	// then this build's is put down as PHP's for the rest of what it left to compare.
	var update *php.Object
	if decoded, ok := php.Decode(tests.Recorded(t, "fences.update").Request.Body); ok {
		update, _ = php.ObjectOf(decoded)
	}
	asked := geospatial.InputOf(update, 1)
	var effects struct {
		Batches []struct {
			UUID string
			Hash string `json:"request_hash"`
		}
	}
	if err := json.Unmarshal(tests.Recorded(t, "fences.effects").Response.Body, &effects); err != nil {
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
	organizationEffects(t, client, "fences.effects")
}
