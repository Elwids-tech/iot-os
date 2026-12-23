package feature_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The hierarchy where the recorded answers (entities*_test.go, placements_test.go) have no case.

func entityNamed(t *testing.T, client *laraveltest.Client, path string) string {
	t.Helper()

	return value[string](t, client, `select uuid::text from public.entities where organization_id = 1 and path = ?`, path)
}

func deviceCoded(t *testing.T, client *laraveltest.Client, code string) string {
	t.Helper()

	return value[string](t, client, `select uuid::text from public.devices where organization_id = 1 and code = ?`, code)
}

// A branch is at most twelve levels deep, counting what a moved entity brings along.
func Test_v1_organizations_entities_DepthIsLimited(t *testing.T) {
	client := tests.New(t)
	manager := signedInPerson(t, client, "admin@example.test")
	send := func(path string, body map[string]any) (int, string, string) {
		t.Helper()
		res := manager.Send(http.MethodPost, acmeManagedPath+path, body, nil)
		var made struct{ Data struct{ UUID string } }
		_ = json.Unmarshal([]byte(res.Body), &made)

		return res.Status, made.Data.UUID, res.Body
	}
	if status, _, body := send("/entity-types", map[string]any{"key": "box", "name": "Box", "top_level": true, "parent_type_keys": []string{"box"}}); status != http.StatusCreated {
		t.Fatalf("the type answered %d %s", status, body)
	}
	box := func(name string, parent any) (int, string, string) {
		return send("/entities", map[string]any{"type_key": "box", "name": name, "parent_uuid": parent})
	}
	var levels []string
	var parent any
	for level := 1; level <= 12; level++ {
		status, uuid, body := box("Box "+strconv.Itoa(level), parent)
		if status != http.StatusCreated {
			t.Fatalf("level %d answered %d %s", level, status, body)
		}
		levels = append(levels, uuid)
		parent = uuid
	}
	const tooDeep = `"parent_uuid":["A branch can be at most 12 levels deep."]`
	if status, _, body := box("Too deep", parent); status != http.StatusUnprocessableEntity || !strings.Contains(body, tooDeep) {
		t.Errorf("a thirteenth level answered %d %s", status, body)
	}
	_, top, _ := box("Other", nil)
	_, child, _ := box("Child", top)
	// Under the eleventh level there is room for the top, not for its child too.
	if status, _, body := send("/entities/"+top+"/move", map[string]any{"parent_uuid": levels[10]}); status != http.StatusUnprocessableEntity || !strings.Contains(body, tooDeep) {
		t.Errorf("a move past the last level answered %d %s", status, body)
	}
	if status, _, body := send("/entities/"+top+"/move", map[string]any{"parent_uuid": levels[9]}); status != http.StatusOK {
		t.Errorf("a move to the last levels answered %d %s", status, body)
	}
	if depth := value[int64](t, client, `select depth from public.entities where uuid = ?::uuid`, child); depth != 11 {
		t.Errorf("the child is at depth %d", depth)
	}
}

// configured gives the device a new applied configuration whose profile has the parameters.
func configured(t *testing.T, client *laraveltest.Client, device string, at time.Time, keys ...string) {
	t.Helper()
	parameters := []map[string]any{}
	for _, key := range keys {
		parameters = append(parameters, map[string]any{"uuid": pointParameter(device, key), "key": key, "label": strings.ToUpper(key), "data_type": "number", "kind": "measured", "reports_state": true})
	}
	profile, err := json.Marshal(map[string]any{"parameters": parameters})
	if err != nil {
		t.Fatal(err)
	}
	definition, err := json.Marshal(map[string]any{"device_uuid": device, "profile_canonical_json": string(profile), "mappings": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `with made as (insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_by, created_at)
			select gen_random_uuid(), d.id, (select min(id) from public.device_profile_artifacts),
				(select coalesce(max(revision), 0) + 1 from public.device_configurations where device_id = d.id), repeat('d', 64), ?::json, 1, ?
			from public.devices d where d.uuid = ?::uuid returning uuid, device_id)
		update public.devices d set applied_configuration_uuid = made.uuid from made where d.id = made.device_id`, string(definition), at, device)
}

// pointParameter is one device's parameter of a name.
func pointParameter(device, key string) string {
	return device[:24] + map[string]string{"energy": "0000000fe001", "pressure": "0000000fe002", "temperature": "0000000fe003"}[key]
}

// A point whose name another already has, or whose parameter its device's configuration no
// longer has, is shown as such; nothing is refused or removed.
func Test_v1_organizations_entities_points_SaysWhatIsWrong(t *testing.T) {
	client := tests.New(t)
	client.Freeze()
	manager := signedInPerson(t, client, "admin@example.test")
	hall := entityNamed(t, client, "PackagingHall")
	first, second, meter := deviceCoded(t, client, "pump-01"), deviceCoded(t, client, "pump-02"), deviceCoded(t, client, "meter-04")
	put := func(path string, body map[string]any) {
		t.Helper()
		if res := manager.Send(http.MethodPut, acmeManagedPath+path, body, nil); res.Status != http.StatusOK {
			t.Fatalf("%s answered %d %s", path, res.Status, res.Body)
		}
	}
	states := func() string {
		t.Helper()
		res := manager.Send(http.MethodGet, acmeManagedPath+"/entities/"+hall+"/points", nil, nil)
		var body struct {
			Data []struct {
				State     string
				Device    struct{ UUID string }
				Parameter struct{ Key string }
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil || res.Status != http.StatusOK {
			t.Fatalf("the points answered %d %s", res.Status, res.Body)
		}
		found := []string{}
		for _, one := range body.Data {
			found = append(found, map[string]string{first: "first", second: "second", meter: "meter"}[one.Device.UUID]+" "+one.Parameter.Key+" "+one.State)
		}

		return value[string](t, client, `select string_agg(one, ', ' order by one) from unnest(string_to_array(?, '|')) one`, strings.Join(found, "|"))
	}
	earlier := client.Now().UTC().Add(-48 * time.Hour)
	configured(t, client, first, earlier, "temperature")
	configured(t, client, second, earlier, "pressure")
	configured(t, client, meter, earlier, "energy")
	exec(t, client, `update public.devices set entity_id = null, site_id = null where uuid in (?::uuid, ?::uuid)`, first, second)
	put("/devices/"+first+"/placement", map[string]any{"entity_uuid": hall})
	put("/devices/"+second+"/placement", map[string]any{"entity_uuid": hall})
	put("/devices/"+meter+"/parameters/"+pointParameter(meter, "energy")+"/placement", map[string]any{"entity_uuid": hall})
	if got := states(); got != "first temperature placed, meter energy placed, second pressure placed" {
		t.Fatalf("the points are %s", got)
	}

	// The first device's profile gains a parameter of a name in use: the point that was there
	// keeps it. The meter's loses the one placed.
	configured(t, client, first, client.Now().UTC().Add(time.Minute), "temperature", "pressure")
	configured(t, client, meter, client.Now().UTC().Add(time.Minute), "temperature")
	if got := states(); got != "first pressure name_clash, first temperature placed, meter energy not_in_configuration, second pressure placed" {
		t.Errorf("the points are %s", got)
	}
}

// An archived device's placements end; it keeps its last place, and the applications that
// follow that place keep its history.
func Test_v1_organizations_devices_archive_EndsItsPlacements(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, recordedSQL(t, "placements.setup"))
	manager := signedInPerson(t, client, "admin@example.test")
	hall, annex, device := entityNamed(t, client, "PackagingHall"), entityNamed(t, client, "Annex"), deviceCoded(t, client, "gauge-987")
	if res := manager.Send(http.MethodPut, acmeManagedPath+"/devices/"+device+"/placement", map[string]any{"entity_uuid": hall}, nil); res.Status != http.StatusOK {
		t.Fatalf("the placement answered %d %s", res.Status, res.Body)
	}
	exec(t, client, `insert into public.parameter_placements (uuid, organization_id, device_id, parameter_uuid, parameter_key, entity_id, leaf_name, started_at)
		select gen_random_uuid(), 1, id, '00000000-0000-4000-8000-0000000fe001', 'energy', (select id from public.entities where uuid = ?::uuid), 'energy', now()
		from public.devices where uuid = ?::uuid`, annex, device)
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/entities/"+hall+"/archive", nil, nil); res.Status != http.StatusUnprocessableEntity {
		t.Errorf("a place with devices was archived: %d %s", res.Status, res.Body)
	}
	revision := value[int64](t, client, `select draft_revision from public.devices where uuid = ?::uuid`, device)
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/devices/"+device+"/archive", map[string]any{"draft_revision": revision}, nil); res.Status != http.StatusOK {
		t.Fatalf("the device answered %d %s", res.Status, res.Body)
	}
	kept := value[string](t, client, `select d.lifecycle || ' ' || e.path || ' ' || (select string_agg(end_reason, ',') from public.entity_placements where device_id = d.id)
		|| ' ' || (select string_agg(end_reason, ',') from public.parameter_placements where device_id = d.id)
		from public.devices d join public.entities e on e.id = d.entity_id where d.uuid = ?::uuid`, device)
	if kept != "archived PackagingHall device_archived device_archived" {
		t.Errorf("the archived device is %q", kept)
	}
	if status, _, text := asApplication(tests.NewBrowser(t, client.Client), hallScopeToken, "/devices/"+device); status != http.StatusOK {
		t.Errorf("the application that follows the hall got %d %s", status, text)
	}
}

// A deleted site takes its devices' place with it, and its name is free again.
func Test_v1_organizations_sites_destroy_UnplacesItsDevices(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "placements.setup"))
	manager := signedInPerson(t, client, "admin@example.test")
	made := manager.Send(http.MethodPost, acmeManagedPath+"/sites", map[string]any{"name": "Riverside plant", "timezone": "UTC"}, nil)
	var site struct{ Data struct{ UUID string } }
	if err := json.Unmarshal([]byte(made.Body), &site); err != nil || made.Status != http.StatusCreated {
		t.Fatalf("the site answered %d %s", made.Status, made.Body)
	}
	device := deviceCoded(t, client, "gauge-987")
	if res := manager.Send(http.MethodPut, acmeManagedPath+"/devices/"+device+"/placement", map[string]any{"entity_uuid": site.Data.UUID}, nil); res.Status != http.StatusOK {
		t.Fatalf("the placement answered %d %s", res.Status, res.Body)
	}
	if res := manager.Send(http.MethodDelete, acmeManagedPath+"/sites/"+site.Data.UUID, nil, nil); res.Status != http.StatusNoContent {
		t.Fatalf("the deletion answered %d %s", res.Status, res.Body)
	}
	left := value[string](t, client, `select (d.site_id is null)::text || ' ' || (d.entity_id is null)::text || ' ' || (select string_agg(end_reason, ',') from public.entity_placements where device_id = d.id)
		from public.devices d where d.uuid = ?::uuid`, device)
	if left != "true true entity_archived" {
		t.Errorf("the device is %q", left)
	}
	if logged := value[string](t, client, `select string_agg(event, ',') from public.activity_log where event in ('site.deleted', 'entity.archived')`); logged != "site.deleted" {
		t.Errorf("the activity says %q", logged)
	}
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/sites", map[string]any{"name": "Riverside plant", "timezone": "UTC"}, nil); res.Status != http.StatusCreated {
		t.Errorf("the name again answered %d %s", res.Status, res.Body)
	}
}

// An organization is deleted with its whole hierarchy: types, a branch, and history.
func Test_v1_admin_organizations_destroy_TakesTheHierarchy(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	exec(t, client, `insert into public.entity_types (id, uuid, organization_id, key, name, top_level, accepts_devices, carries_timezone, carries_location, parent_type_keys, member_type_keys, preset_keys, created_at, updated_at)
		select 950001, gen_random_uuid(), 950, key, name, top_level, accepts_devices, carries_timezone, carries_location, parent_type_keys, member_type_keys, preset_keys, now(), now()
		from public.entity_types where organization_id = 1 and key = 'site'`)
	exec(t, client, `insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, path, depth, timezone, created_at, updated_at) values
		(950011, gen_random_uuid(), 950, 950001, null, 'Works', 'Works', 'Works', 0, 'UTC', now(), now()),
		(950012, gen_random_uuid(), 950, 950001, 950011, 'Hall', 'Hall', 'Works/Hall', 1, 'UTC', now(), now()),
		(950013, gen_random_uuid(), 950, 950001, 950012, 'Line', 'Line', 'Works/Hall/Line', 2, 'UTC', now(), now())`)
	exec(t, client, `insert into public.entity_closure (ancestor_id, descendant_id, depth) values
		(950011, 950011, 0), (950012, 950012, 0), (950013, 950013, 0), (950011, 950012, 1), (950012, 950013, 1), (950011, 950013, 2)`)
	exec(t, client, `insert into public.entity_changes (organization_id, entity_id, kind, new_path_name, user_id, changed_at) values (950, 950013, 'created', 'Line', 1, now())`)
	kept := value[string](t, client, `select (select count(*) from public.entities where organization_id <> 950) || '/' || (select count(*) from public.entity_types where organization_id <> 950)`)

	staff := signedInPerson(t, client, "manager@example.test")
	staff.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil)
	if res := staff.Send(http.MethodDelete, "/api/v1/admin/organizations/0d0e0000-0000-4000-8000-000000000950", map[string]any{"slug": "doomed-works"}, nil); res.Status != http.StatusNoContent {
		t.Fatalf("the deletion answered %d %s", res.Status, res.Body)
	}
	left := value[int64](t, client, `select (select count(*) from public.organizations where id = 950) + (select count(*) from public.entities where organization_id = 950)
		+ (select count(*) from public.entity_types where organization_id = 950) + (select count(*) from public.entity_changes where organization_id = 950)
		+ (select count(*) from public.entity_closure where descendant_id between 950011 and 950013)`)
	if left != 0 {
		t.Errorf("%d rows of the organization are left", left)
	}
	if now := value[string](t, client, `select (select count(*) from public.entities) || '/' || (select count(*) from public.entity_types)`); now != kept {
		t.Errorf("the other organizations have %s entities and types, had %s", now, kept)
	}
}
