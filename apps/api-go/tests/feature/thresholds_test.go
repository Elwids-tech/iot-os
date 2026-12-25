package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Parameter thresholds (spec 048, contracts/api.md). Asha (admin@example.test) is Acme
// Manufacturing's administrator and only a moderator at Harbour Shop; Vik
// (viewer@example.test) is a member of Acme; nobody@example.test is in Harbour Shop with
// no role. Acme's "Cold room sensor" profile has two rooms running it, one "Spare room"
// that never ran a configuration, and Harbour Shop has a profile of its own with a set.

const (
	coldProfile     = "00000000-0000-4000-8000-000000048a01"
	otherProfile    = "00000000-0000-4000-8000-000000048a02"
	harbourProfile  = "00000000-0000-4000-8000-000000048a03"
	coldTemperature = "00000000-0000-4000-8000-000000048b01"
	door            = "00000000-0000-4000-8000-000000048b02"
	mode            = "00000000-0000-4000-8000-000000048b03"
	energy          = "00000000-0000-4000-8000-000000048b04"
	note            = "00000000-0000-4000-8000-000000048b05"
	harbourReading  = "00000000-0000-4000-8000-000000048b06"
	coldRoomOne     = "00000000-0000-4000-8000-000000048d01"
	coldRoomTwo     = "00000000-0000-4000-8000-000000048d02"
	spareRoom       = "00000000-0000-4000-8000-000000048d03"
	harbourRoom     = "00000000-0000-4000-8000-000000048d04"
	harbourSet      = "00000000-0000-4000-8000-000000048e01"
)

const thresholdSetup = `do $$
declare
	acme bigint := (select id from public.organizations where slug = 'acme-manufacturing');
	harbour bigint := (select id from public.organizations where slug = 'harbour-shop');
	cold bigint; other bigint; theirs bigint; artifact bigint; their_artifact bigint; room bigint;
	parameters text := '['
		'{"uuid":"` + coldTemperature + `","key":"temperature","label":"Air temperature","kind":"measurement","data_type":"number","unit":"°C"},'
		'{"uuid":"` + door + `","key":"door","label":"Door","kind":"state","data_type":"boolean","unit":null},'
		'{"uuid":"` + mode + `","key":"mode","label":"Mode","kind":"state","data_type":"enum","unit":null},'
		'{"uuid":"` + energy + `","key":"energy","label":"Energy","kind":"counter","data_type":"number","unit":"kWh"},'
		'{"uuid":"` + note + `","key":"note","label":"Note","kind":"state","data_type":"string","unit":null}]';
begin
	insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at)
		values ('` + coldProfile + `', acme, 'cold-room', 'Cold room sensor', now(), now()) returning id into cold;
	insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at)
		values ('` + otherProfile + `', acme, 'other', 'Other sensor', now(), now()) returning id into other;
	insert into public.device_profiles (uuid, organization_id, code, name, created_at, updated_at)
		values ('` + harbourProfile + `', harbour, 'theirs', 'Harbour sensor', now(), now()) returning id into theirs;
	insert into public.profile_parameters (uuid, device_profile_id, key, label, kind, data_type, unit, validation_logic, sort_order) values
		('` + coldTemperature + `', cold, 'temperature', 'Air temperature', 'measurement', 'number', '°C', null, 1),
		('` + door + `', cold, 'door', 'Door', 'state', 'boolean', null, null, 2),
		('` + mode + `', cold, 'mode', 'Mode', 'state', 'enum', null, '{"rule":{"in":[{"var":"value"},["auto","manual","fault"]]}}', 3),
		('` + energy + `', cold, 'energy', 'Energy', 'counter', 'number', 'kWh', null, 4),
		('` + note + `', cold, 'note', 'Note', 'state', 'string', null, null, 5),
		('` + harbourReading + `', theirs, 'temperature', 'Temperature', 'measurement', 'number', '°C', null, 1);
	insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at)
		values (gen_random_uuid(), cold, 1, repeat('a', 64), jsonb_build_object('parameters', parameters::jsonb), now()) returning id into artifact;
	insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at)
		values (gen_random_uuid(), theirs, 1, repeat('b', 64), '{"parameters":[]}', now()) returning id into their_artifact;
	insert into public.devices (uuid, organization_id, code, name, lifecycle, applied_configuration_uuid, last_applied_configuration_uuid, created_at, updated_at) values
		('` + coldRoomOne + `', acme, 'cold-1', 'Cold room 1', 'active', '00000000-0000-4000-8000-000000048c01', '00000000-0000-4000-8000-000000048c01', now(), now()),
		('` + coldRoomTwo + `', acme, 'cold-2', 'Cold room 2', 'deactivated', null, '00000000-0000-4000-8000-000000048c02', now(), now()),
		('` + spareRoom + `', acme, 'spare', 'Spare room', 'registered', null, null, now(), now()),
		('` + harbourRoom + `', harbour, 'harbour-room', 'Harbour room', 'active', null, '00000000-0000-4000-8000-000000048c04', now(), now());
	insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
		select c.uuid, d.id, case when d.organization_id = acme then artifact else their_artifact end, 1, repeat('c', 64),
			jsonb_build_object('profile_canonical_json', jsonb_build_object('parameters', parameters::jsonb)::text), now()
		  from (values ('00000000-0000-4000-8000-000000048c01'::uuid, '` + coldRoomOne + `'::uuid),
			('00000000-0000-4000-8000-000000048c02', '` + coldRoomTwo + `'),
			('00000000-0000-4000-8000-000000048c04', '` + harbourRoom + `')) as c (uuid, device)
		  join public.devices d on d.uuid = c.device;
	insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, kind, unit, definition, revision, created_at, updated_at)
		values ('` + harbourSet + `', harbour, theirs, '` + harbourReading + `', 'numeric', '°C', '{"ranges":[{"key":"r1","from":null,"label":"Normal","level":"normal","alert":false}]}', 1, now(), now());
end $$`

type thresholds struct {
	t      *testing.T
	client *laraveltest.Client
	asha   *tests.Browser
	// path is Acme's thresholds.
	path, harbourPath string
	ashaID, vikID     int64
}

func newThresholds(t *testing.T) *thresholds {
	t.Helper()
	client := tests.New(t)
	exec(t, client, thresholdSetup)
	organization := func(slug string) string {
		return "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug) + "/thresholds"
	}
	person := func(email string) int64 {
		return value[int64](t, client, `select id from public.users where email = ?`, email)
	}

	return &thresholds{t: t, client: client, asha: signedInPerson(t, client, "admin@example.test"), path: organization("acme-manufacturing"),
		harbourPath: organization("harbour-shop"), ashaID: person("admin@example.test"), vikID: person("viewer@example.test")}
}

// warmRanges is a save of the profile's temperature thresholds, changed by edit.
func (s *thresholds) warmRanges(revision int, edit func(map[string]any)) map[string]any {
	body := map[string]any{"profile": coldProfile, "parameter": coldTemperature, "revision": revision, "recipients": []int64{s.ashaID}, "definition": map[string]any{
		"ranges": []any{
			map[string]any{"key": "r1", "from": nil, "label": "Normal", "level": "normal", "alert": false},
			map[string]any{"key": "r2", "from": 5, "label": "Warm", "level": "warning", "alert": true},
			map[string]any{"key": "r3", "from": 8, "label": "Too warm", "level": "critical", "alert": true},
		}, "hold_seconds": 300, "margin": 0.5}}
	if edit != nil {
		edit(body)
	}

	return body
}

// send makes one request and gives its decoded body, failing on another status.
func (s *thresholds) send(who *tests.Browser, method, path string, body any, want int) map[string]any {
	s.t.Helper()
	res := who.Send(method, path, body, nil)
	if res.Status != want {
		s.t.Fatalf("%s %s %v answered %d, want %d: %s", method, path, body, res.Status, want, res.Body)
	}
	decoded := map[string]any{}
	if res.Body != "" {
		if err := json.Unmarshal([]byte(res.Body), &decoded); err != nil {
			s.t.Fatalf("not JSON: %s", res.Body)
		}
	}

	return decoded
}

func (s *thresholds) save(body map[string]any) map[string]any {
	s.t.Helper()

	return object(s.t, s.send(s.asha, http.MethodPut, s.path, body, http.StatusOK)["data"])
}

// listed is the sets a list answers, as "profile|device parameter" text.
func (s *thresholds) listed(who *tests.Browser, path string) []map[string]any {
	s.t.Helper()
	found := []map[string]any{}
	for _, one := range list(s.t, s.send(who, http.MethodGet, path, nil, http.StatusOK)["data"]) {
		found = append(found, object(s.t, one))
	}

	return found
}

// applying is what applies to the devices, one "device reading source" line for each.
func (s *thresholds) applying(devices ...string) []string {
	s.t.Helper()
	lines := []string{}
	for _, one := range list(s.t, s.send(s.asha, http.MethodGet, s.path+"/effective?devices="+strings.Join(devices, ","), nil, http.StatusOK)["data"]) {
		device := object(s.t, one)
		applied := list(s.t, device["thresholds"])
		if len(applied) == 0 {
			lines = append(lines, fmt.Sprintf("%s nothing", device["device_uuid"]))
		}
		for _, two := range applied {
			set := object(s.t, two)
			line := fmt.Sprintf("%s %s %s", device["device_uuid"], set["parameter_key"], set["source"])
			if set["unit_changed"] == true {
				line += " unit-changed"
			}
			lines = append(lines, line)
		}
	}

	return lines
}

func refusedOn(t *testing.T, answer map[string]any, field string) {
	t.Helper()
	errors, _ := answer["errors"].(map[string]any)
	if _, found := errors[field]; !found {
		t.Errorf("want it refused on %s: %v", field, answer)
	}
}

func Test_threshold_save(t *testing.T) {
	s := newThresholds(t)

	set := s.save(s.warmRanges(0, nil))
	if set["revision"] != float64(1) || set["kind"] != "numeric" || set["unit"] != "°C" || set["device_uuid"] != nil || set["notify_on_clear"] != true ||
		set["parameter_key"] != "temperature" || set["unit_changed"] != false || set["parameter_removed"] != false {
		t.Errorf("saved %v", set)
	}
	definition := object(t, set["definition"])
	if len(list(t, definition["ranges"])) != 3 || definition["hold_seconds"] != float64(300) || definition["margin"] != 0.5 {
		t.Errorf("the definition is %v", definition)
	}
	if recipients := list(t, set["recipients"]); len(recipients) != 1 || object(t, recipients[0])["name"] == "" {
		t.Errorf("recipients %v", recipients)
	}
	if object(t, set["updated_by"])["user_id"] != float64(s.ashaID) {
		t.Errorf("updated by %v", set["updated_by"])
	}

	// A save from another revision than the stored one is refused, a new set's too.
	for _, revision := range []int{0, 2} {
		s.send(s.asha, http.MethodPut, s.path, s.warmRanges(revision, nil), http.StatusConflict)
	}
	s.send(s.asha, http.MethodPut, s.path, s.warmRanges(1, func(body map[string]any) { body["parameter"] = door; body["definition"] = doorOpen() }), http.StatusConflict)
	changed := s.save(s.warmRanges(1, func(body map[string]any) {
		body["notify_on_clear"] = false
		body["recipients"] = []int64{}
	}))
	if changed["revision"] != float64(2) || changed["uuid"] != set["uuid"] || changed["notify_on_clear"] != false || len(list(t, changed["recipients"])) != 0 {
		t.Errorf("replaced %v", changed)
	}

	// Each kind of reading takes its own definition.
	if values := s.save(s.warmRanges(0, func(body map[string]any) { body["parameter"], body["definition"] = door, doorOpen() })); values["kind"] != "values" || values["unit"] != nil {
		t.Errorf("a door's set %v", values)
	}
	if values := s.save(s.warmRanges(0, func(body map[string]any) {
		body["parameter"] = mode
		body["definition"] = map[string]any{"values": []any{map[string]any{"value": "fault", "label": "Fault", "level": "critical", "alert": true}}}
	})); values["kind"] != "values" {
		t.Errorf("a mode's set %v", values)
	}
	if counter := s.save(s.warmRanges(0, func(body map[string]any) { body["parameter"], body["definition"] = energy, dailyUse(1) })); counter["kind"] != "counter" ||
		object(t, counter["definition"])["hold_seconds"] != nil {
		t.Errorf("a counter's set %v", counter)
	}

	// An override belongs to a device of the profile, with revisions of its own.
	override := s.save(s.warmRanges(0, func(body map[string]any) { body["device"] = coldRoomTwo }))
	if override["device_uuid"] != coldRoomTwo || override["revision"] != float64(1) || override["uuid"] == set["uuid"] {
		t.Errorf("an override %v", override)
	}

	for name, test := range map[string]struct {
		edit  func(map[string]any)
		field string
	}{
		"no profile":                     {func(b map[string]any) { delete(b, "profile") }, "profile"},
		"no revision":                    {func(b map[string]any) { delete(b, "revision") }, "revision"},
		"no recipients field":            {func(b map[string]any) { delete(b, "recipients") }, "recipients"},
		"an unknown reading":             {func(b map[string]any) { b["parameter"] = harbourReading }, "parameter"},
		"a text reading":                 {func(b map[string]any) { b["parameter"] = note }, "parameter"},
		"a broken definition":            {func(b map[string]any) { b["definition"] = map[string]any{"ranges": []any{}} }, "definition.ranges"},
		"a value the mode cannot be":     {func(b map[string]any) { b["parameter"], b["definition"] = mode, doorOpen() }, "definition.values.0.value"},
		"a period longer than retention": {func(b map[string]any) { b["parameter"], b["definition"] = energy, everyThirteenMonths() }, "definition.limits.0.period"},
		"a device of no profile":         {func(b map[string]any) { b["device"] = spareRoom }, "device"},
		"a device of another profile":    {func(b map[string]any) { b["profile"], b["device"] = otherProfile, coldRoomOne }, "parameter"},
		"an unverified member":           {func(b map[string]any) { b["recipients"] = []int64{s.vikID} }, "recipients.0"},
		"somebody outside":               {func(b map[string]any) { b["recipients"] = []int64{s.ashaID, 99999} }, "recipients.1"},
		"the same person twice":          {func(b map[string]any) { b["recipients"] = []int64{s.ashaID, s.ashaID} }, "recipients.0"},
		"twenty-one recipients":          {func(b map[string]any) { b["recipients"] = slices.Repeat([]int64{1}, 21) }, "recipients"},
	} {
		t.Run(name, func(t *testing.T) {
			refusedOn(t, s.send(s.asha, http.MethodPut, s.path, s.warmRanges(2, test.edit), http.StatusUnprocessableEntity), test.field)
		})
	}

	// Another organization's profile and device are not found, through Acme's path too.
	s.send(s.asha, http.MethodPut, s.path, s.warmRanges(0, func(b map[string]any) { b["profile"] = harbourProfile }), http.StatusNotFound)
	s.send(s.asha, http.MethodPut, s.path, s.warmRanges(0, func(b map[string]any) { b["device"] = harbourRoom }), http.StatusNotFound)
	// Asha may not manage thresholds at Harbour Shop, nor Vik at Acme; a guest is not signed in.
	s.send(s.asha, http.MethodPut, s.harbourPath, s.warmRanges(0, nil), http.StatusForbidden)
	vik := signedInPerson(t, s.client, "viewer@example.test")
	s.send(vik, http.MethodPut, s.path, s.warmRanges(2, nil), http.StatusForbidden)
	guest := tests.NewBrowser(t, s.client.Client)
	s.send(guest, http.MethodPut, s.path, s.warmRanges(0, nil), 419)
	guest.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)
	s.send(guest, http.MethodPut, s.path, s.warmRanges(0, nil), http.StatusUnauthorized)

	// The activity log says who set what, and for a change only what changed (FR-011).
	log := value[string](t, s.client, `select string_agg(event || ' ' || subject_name || ' ' || (properties ->> 'parameter_key') || ' '
			|| coalesce((select string_agg(k, ',' order by k) from jsonb_object_keys(attribute_changes -> 'attributes') k), ''), E'\n' order by id)
		from public.activity_log where event like '%thresholds%' and properties ->> 'parameter_key' = 'temperature' and causer_id = ?`, s.ashaID)
	want := "device_profile.thresholds.saved Cold room sensor temperature definition,notify_on_clear,recipients,unit\n" +
		"device_profile.thresholds.saved Cold room sensor temperature notify_on_clear,recipients\n" +
		"device.thresholds.saved Cold room 2 temperature definition,notify_on_clear,recipients,unit"
	if log != want {
		t.Errorf("the activity log holds\n%s", log)
	}
}

func doorOpen() map[string]any {
	return map[string]any{"values": []any{map[string]any{"value": "true", "label": "Open", "level": "critical", "alert": true}}, "hold_seconds": 300}
}

func dailyUse(every int) map[string]any {
	return map[string]any{"limits": []any{map[string]any{"label": "High use", "level": "warning", "amount": 40, "alert": true,
		"period": map[string]any{"unit": "day", "every": every, "anchor": "2026-01-05T00:00"}}}}
}

// everyThirteenMonths is up to 403 days, past the 400 readings are kept unless set.
func everyThirteenMonths() map[string]any {
	use := dailyUse(13)
	object := use["limits"].([]any)[0].(map[string]any)
	object["period"].(map[string]any)["unit"] = "month"

	return use
}

func Test_threshold_index(t *testing.T) {
	s := newThresholds(t)
	s.save(s.warmRanges(0, func(body map[string]any) { body["device"] = coldRoomTwo }))
	s.save(s.warmRanges(0, func(body map[string]any) { body["parameter"], body["definition"] = door, doorOpen() }))
	s.save(s.warmRanges(0, nil))
	summary := func(sets []map[string]any) string {
		lines := []string{}
		for _, set := range sets {
			lines = append(lines, fmt.Sprintf("%s %v", set["parameter_key"], set["device_uuid"]))
		}

		return strings.Join(lines, ", ")
	}

	// Each profile's set comes before its devices' overrides; another organization's are not there.
	if got, want := summary(s.listed(s.asha, s.path)), "temperature <nil>, temperature "+coldRoomTwo+", door <nil>"; got != want {
		t.Errorf("the list holds %s, want %s", got, want)
	}
	if got := summary(s.listed(s.asha, s.path+"?profile="+otherProfile)); got != "" {
		t.Errorf("another profile holds %s", got)
	}
	if got, want := summary(s.listed(s.asha, s.path+"?device="+coldRoomTwo)), "temperature "+coldRoomTwo; got != want {
		t.Errorf("the device holds %s", got)
	}
	if got := len(s.listed(s.asha, s.harbourPath)); got != 1 {
		t.Errorf("Harbour Shop has %d sets", got)
	}
	vik := signedInPerson(t, s.client, "viewer@example.test")
	if got := len(s.listed(vik, s.path+"?profile="+coldProfile)); got != 3 {
		t.Errorf("a viewer sees %d sets", got)
	}

	// The unit of a draft reading changes, then the reading goes (spec edge cases).
	exec(t, s.client, `update public.profile_parameters set unit = '°F' where uuid = ?::uuid`, coldTemperature)
	exec(t, s.client, `delete from public.profile_parameters where uuid = ?::uuid`, door)
	for _, set := range s.listed(s.asha, s.path) {
		if set["parameter_uuid"] == coldTemperature && (set["unit_changed"] != true || set["unit"] != "°C") {
			t.Errorf("another unit: %v", set)
		}
		if set["parameter_uuid"] == door && (set["parameter_removed"] != true || set["parameter_key"] != nil) {
			t.Errorf("a removed reading: %v", set)
		}
	}
	// Saving again confirms the values in the new unit.
	if set := s.save(s.warmRanges(1, nil)); set["unit"] != "°F" || set["unit_changed"] != false {
		t.Errorf("confirmed %v", set)
	}

	// A recipient who leaves is no longer named.
	exec(t, s.client, `delete from public.organization_user where user_id = ? and organization_id = (select id from public.organizations where slug = 'harbour-shop')`, s.ashaID)
	exec(t, s.client, `update public.threshold_sets set recipients = to_jsonb(array[?::bigint, 99999]) where uuid = ?::uuid`, s.ashaID, s.listed(s.asha, s.path)[0]["uuid"])
	if recipients := list(t, s.listed(s.asha, s.path)[0]["recipients"]); len(recipients) != 1 {
		t.Errorf("recipients %v", recipients)
	}

	s.send(s.asha, http.MethodGet, s.path+"?profile="+harbourProfile, nil, http.StatusNotFound)
	s.send(s.asha, http.MethodGet, s.path+"?device="+harbourRoom, nil, http.StatusNotFound)
	refusedOn(t, s.send(s.asha, http.MethodGet, s.path+"?profile=cold", nil, http.StatusUnprocessableEntity), "profile")
	// No role, so no Device.view.
	s.send(signedInPerson(t, s.client, "nobody@example.test"), http.MethodGet, s.harbourPath, nil, http.StatusForbidden)
	s.send(tests.NewBrowser(t, s.client.Client), http.MethodGet, s.path, nil, http.StatusUnauthorized)
}

func Test_threshold_effective(t *testing.T) {
	s := newThresholds(t)
	s.save(s.warmRanges(0, nil))
	s.save(s.warmRanges(0, func(body map[string]any) { body["parameter"], body["definition"] = door, doorOpen() }))
	s.save(s.warmRanges(0, func(body map[string]any) { body["device"] = coldRoomTwo }))

	// The override stands for its reading only; a device that never ran a profile has none.
	got := s.applying(coldRoomTwo, coldRoomOne, spareRoom)
	want := []string{coldRoomTwo + " temperature device", coldRoomTwo + " door profile", coldRoomOne + " temperature profile", coldRoomOne + " door profile",
		spareRoom + " nothing"}
	if !slices.Equal(got, want) {
		t.Errorf("applying\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The override keeps its own values when the profile's change (FR-001).
	s.save(s.warmRanges(1, func(body map[string]any) {
		object(t, list(t, body["definition"].(map[string]any)["ranges"])[1])["from"] = 6
	}))
	from := func(device string) any {
		answer := s.send(s.asha, http.MethodGet, s.path+"/effective?devices="+device, nil, http.StatusOK)
		applied := object(t, list(t, object(t, list(t, answer["data"])[0])["thresholds"])[0])

		return object(t, list(t, object(t, applied["definition"])["ranges"])[1])["from"]
	}
	if from(coldRoomOne) != float64(6) || from(coldRoomTwo) != float64(5) {
		t.Errorf("the profile's warning is at %v, the override's at %v", from(coldRoomOne), from(coldRoomTwo))
	}

	// What the device runs decides: a reading it no longer has is not listed, and another
	// unit is said.
	exec(t, s.client, `update public.device_configurations set definition = jsonb_build_object('profile_canonical_json',
		'{"parameters":[{"uuid":"`+coldTemperature+`","key":"temperature","label":"Air temperature","kind":"measurement","data_type":"number","unit":"°F"}]}')
		where uuid = '00000000-0000-4000-8000-000000048c01'`)
	if got, want := s.applying(coldRoomOne), []string{coldRoomOne + " temperature profile unit-changed"}; !slices.Equal(got, want) {
		t.Errorf("after the change: %v", got)
	}

	ids := make([]string, 101)
	for i := range ids {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	refusedOn(t, s.send(s.asha, http.MethodGet, s.path+"/effective?devices="+strings.Join(ids, ","), nil, http.StatusUnprocessableEntity), "devices")
	for _, query := range []string{"", "?devices=", "?devices=cold"} {
		refusedOn(t, s.send(s.asha, http.MethodGet, s.path+"/effective"+query, nil, http.StatusUnprocessableEntity), "devices")
	}
	// A hundred unknown ones are asked for, not refused for their number.
	s.send(s.asha, http.MethodGet, s.path+"/effective?devices="+strings.Join(ids[:100], ","), nil, http.StatusNotFound)
	s.send(s.asha, http.MethodGet, s.path+"/effective?devices="+coldRoomOne+","+harbourRoom, nil, http.StatusNotFound)
	s.send(signedInPerson(t, s.client, "nobody@example.test"), http.MethodGet, s.harbourPath+"/effective?devices="+harbourRoom, nil, http.StatusForbidden)
}

func Test_threshold_destroy(t *testing.T) {
	s := newThresholds(t)
	profileSet := s.save(s.warmRanges(0, nil))["uuid"].(string)
	override := s.save(s.warmRanges(0, func(body map[string]any) { body["device"] = coldRoomTwo }))["uuid"].(string)

	s.send(signedInPerson(t, s.client, "viewer@example.test"), http.MethodDelete, s.path+"/"+override, nil, http.StatusForbidden)
	s.send(s.asha, http.MethodDelete, s.path+"/"+harbourSet, nil, http.StatusNotFound)
	s.send(s.asha, http.MethodDelete, s.path+"/00000000-0000-4000-8000-000000000000", nil, http.StatusNotFound)
	s.send(s.asha, http.MethodDelete, s.harbourPath+"/"+harbourSet, nil, http.StatusForbidden)

	// Without its override the device follows the profile again.
	s.send(s.asha, http.MethodDelete, s.path+"/"+override, nil, http.StatusNoContent)
	if got, want := s.applying(coldRoomTwo), []string{coldRoomTwo + " temperature profile"}; !slices.Equal(got, want) {
		t.Errorf("after the override: %v", got)
	}
	s.send(s.asha, http.MethodDelete, s.path+"/"+profileSet, nil, http.StatusNoContent)
	s.send(s.asha, http.MethodDelete, s.path+"/"+profileSet, nil, http.StatusNotFound)
	if got, want := s.applying(coldRoomTwo), []string{coldRoomTwo + " nothing"}; !slices.Equal(got, want) {
		t.Errorf("after both: %v", got)
	}
	log := value[string](t, s.client, `select string_agg(event || ' ' || subject_name || ' ' || (properties ->> 'parameter_key'), E'\n' order by id)
		from public.activity_log where event like '%thresholds.deleted'`)
	if log != "device.thresholds.deleted Cold room 2 temperature\ndevice_profile.thresholds.deleted Cold room sensor temperature" {
		t.Errorf("the activity log holds\n%s", log)
	}
	if left := value[int](t, s.client, `select count(*) from public.threshold_sets where uuid = ?::uuid`, harbourSet); left != 1 {
		t.Errorf("Harbour Shop's set is gone")
	}
}
