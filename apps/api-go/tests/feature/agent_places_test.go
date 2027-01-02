package feature_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/support/php"
)

// Places and figures by place for agents and the assistant (spec 046 story 8): who may see what,
// what is refused, and a group's figures against a report's.

const (
	plantPlace = "00000000-0000-4000-8000-00000000b1a1"
	hallNorth  = "00000000-0000-4000-8000-00000000b1a2"
	hallSouth  = "00000000-0000-4000-8000-00000000b1a3"
	hallType   = "00000000-0000-4000-8000-00000000b1af"
)

// withPlant puts the two cold rooms into two halls of a plant.
func withPlant(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	exec(t, client, `insert into public.entity_types (uuid, organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices, preset_keys, created_at, updated_at)
		select '`+hallType+`', id, 'hall', 'Hall', false, '["site"]', '[]', true, '[]', now(), now() from public.organizations where slug = 'acme-manufacturing'`)
	for i, one := range [][4]string{{plantPlace, "Riverside", "site", ""}, {hallNorth, "Hall north", "hall", plantPlace}, {hallSouth, "Hall south", "hall", plantPlace}} {
		exec(t, client, `insert into public.entities (id, uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at)
			select ?::bigint, ?::uuid, o.id, (select id from public.entity_types where key = ? and organization_id = o.id), (select id from public.entities where uuid::text = ?), ?, ?, ?, ?, now(), now()
			from public.organizations o where slug = 'acme-manufacturing'`,
			990100+i, one[0], one[2], one[3], one[1], strings.ReplaceAll(one[1], " ", ""), min(i, 1), map[bool]string{true: "Riverside", false: "Riverside/" + strings.ReplaceAll(one[1], " ", "")}[i == 0])
	}
	exec(t, client, `insert into public.entity_closure (ancestor_id, descendant_id, depth) values (990100, 990100, 0), (990101, 990101, 0), (990102, 990102, 0), (990100, 990101, 1), (990100, 990102, 1)`)
	for room, at := range map[string]int{coldRoomOne: 990101, coldRoomTwo: 990102} {
		exec(t, client, `update public.entity_placements set ended_at = now() where ended_at is null and device_id = (select id from public.devices where uuid = ?::uuid)`, room)
		exec(t, client, `insert into public.entity_placements (uuid, organization_id, device_id, entity_id, started_at) select gen_random_uuid(), organization_id, id, ?, '2026-01-01' from public.devices where uuid = ?::uuid`, at, room)
		exec(t, client, `update public.devices set entity_id = ? where uuid = ?::uuid`, at, room)
	}
}

func plantAgent(t *testing.T, email string) (*metering, *drafting) {
	t.Helper()
	keys := oauthKeys(t)
	m := newMetering(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	withPlant(t, m.client)

	return m, newDrafting(t, m.client, keys, email, "read")
}

func inNovember(more map[string]any) map[string]any {
	asked := map[string]any{"within": []any{map[string]any{"entity_uuid": plantPlace}}, "by": "places", "figure": "total", "readings": []any{energy},
		"from": "2026-11-01T00:00:00Z", "to": "2026-12-01T00:00:00Z"}
	for key, value := range more {
		if value == nil {
			delete(asked, key)
		} else {
			asked[key] = value
		}
	}

	return asked
}

func Test_agent_figures_by_place_are_those_of_a_report(t *testing.T) {
	m, agent := plantAgent(t, "admin@example.test")
	october := map[string]any{"compared_from": "2026-10-01T00:00:00Z", "compared_to": "2026-11-01T00:00:00Z"}
	answer := agent.call("group_figures", inNovember(october))
	if answer.failed {
		t.Fatalf("%+v", answer.Error)
	}
	groups := list(t, answer.Data["groups"])
	said := []string{}
	for _, each := range groups {
		one := object(t, each)
		said = append(said, fmt.Sprint(object(t, one["place"])["name"], " ", one["value"], " ", one["compared"], " ", one["share_percent"], "%"))
	}
	if got := strings.Join(said, ", "); got != "Hall north 3000 3410 66.7%, Hall south 1500 1550 33.3%" {
		t.Errorf("the halls used %s", got)
	}
	together := object(t, answer.Data["together"])
	if words := object(t, groups[0])["difference_in_words"]; words != "Hall north used 410 kWh (12%) less than in the period before" {
		t.Errorf("it says %v", words)
	}

	// The same rooms in a report, as two groups and together.
	report, draft := m.made(m.asha, func(definition map[string]any) {
		definition["groups"] = []any{map[string]any{"id": "north", "name": "Hall north", "device_uuids": []any{coldRoomOne}}, map[string]any{"id": "south", "name": "Hall south", "device_uuids": []any{coldRoomTwo}}}
		definition["pages"] = append([]any{map[string]any{"id": "halls", "component": "comparison", "rows": "groups", "combined": true,
			"columns": []any{map[string]any{"measure": "energy", "figure": "total"}}}}, definition["pages"].([]any)...)
	})
	draft = m.opened(m.asha, report, draft)
	total := firstFigure(t, draft, "total")
	if total["value"] != together["value"] || total["compared_value"] != together["compared"] {
		t.Errorf("a report says %v against %v, and the answer %v", total["value"], total["compared_value"], together)
	}
	rows := contentPage(t, draft, "halls")["comparison"].(map[string]any)["rows"].([]any)
	for i, each := range groups {
		if cell := rows[i].(map[string]any)["cells"].([]any)[0].(map[string]any); cell["value"] != object(t, each)["value"] {
			t.Errorf("row %d is %v in a report, and %v here", i, cell["value"], object(t, each)["value"])
		}
	}
}

func Test_agent_looks_through_places_and_readings(t *testing.T) {
	_, agent := plantAgent(t, "admin@example.test")
	places := agent.call("list_places", map[string]any{"entity_uuid": plantPlace})
	halls := list(t, places.Data["places"])
	if places.failed || len(halls) != 2 || object(t, halls[0])["path"] != "Riverside/Hallnorth" || object(t, halls[0])["devices"] != 1.0 || object(t, object(t, halls[0])["type"])["uuid"] != hallType ||
		object(t, places.Data["in"])["devices"] != 2.0 {
		t.Errorf("the plant has %+v", places)
	}
	if found := agent.call("list_places", map[string]any{"search": "SOUTH"}); len(list(t, found.Data["places"])) != 1 || found.Data["devices_without_a_place"] == nil {
		t.Errorf("a search finds %+v", found)
	}
	readings := agent.call("find_readings", map[string]any{"within": []any{map[string]any{"entity_uuid": hallNorth}, map[string]any{"device_uuid": coldRoomTwo}}, "search": "kwh"})
	if listed := list(t, readings.Data["readings"]); readings.failed || len(listed) != 1 || object(t, listed[0])["kind"] != "counter" || object(t, listed[0])["devices"] != 2.0 ||
		object(t, list(t, object(t, listed[0])["for_each_profile"])[0])["parameter_uuid"] != energy {
		t.Errorf("the rooms measure %+v", readings)
	}
	devices := agent.call("find_devices", map[string]any{"entity_uuid": hallNorth})
	if one := object(t, list(t, devices.Data["devices"])[0]); object(t, one["place"])["path"] != "Riverside/Hallnorth" {
		t.Errorf("a room is at %v", one["place"])
	}
}

func Test_agent_figures_of_now_by_place(t *testing.T) {
	m, agent := plantAgent(t, "admin@example.test")
	now := agent.call("group_figures", map[string]any{"within": []any{map[string]any{"entity_uuid": plantPlace}}, "by": "places", "figure": "devices_now"})
	if now.failed || object(t, now.Data["together"])["devices"] != 2.0 || len(list(t, now.Data["groups"])) != 2 {
		t.Errorf("the devices are %+v", now)
	}
	alerts := agent.call("group_figures", inNovember(map[string]any{"figure": "alerts", "readings": nil}))
	if alerts.failed || object(t, alerts.Data["together"])["value"] == nil || alerts.Data["from"] == nil {
		t.Errorf("the alerts are %+v", alerts)
	}
	open := agent.call("group_figures", map[string]any{"by": "tags", "figure": "alerts"})
	if open.failed {
		t.Errorf("the open alerts are %+v", open)
	}

	stamp := m.client.Now().UTC().Format("2006-01-02T15:04:05Z")
	m.runtime.answer = func(path string, q url.Values) (int, any) {
		latest := map[string]any{}
		for i, device := range strings.Split(q.Get("devices"), ",") {
			latest[device] = map[string]any{"data": []any{map[string]any{"parameter_uuid": coldTemperature, "unit": "°C", "value": 4 + i, "quality": "good", "observed_at": stamp}}}
		}

		return http.StatusOK, map[string]any{"data": latest}
	}
	warm := agent.call("group_figures", map[string]any{"within": []any{map[string]any{"entity_uuid": plantPlace}}, "by": "places", "figure": "latest_highest", "readings": []any{coldTemperature}})
	if warm.failed || object(t, warm.Data["together"])["value"] != 5.0 || warm.Data["unit"] != "°C" || warm.Data["from"] != nil || len(list(t, warm.Data["notes"])) != 0 {
		t.Errorf("the latest are %+v", warm)
	}
}

func Test_agent_figures_by_place_are_refused(t *testing.T) {
	m, agent := plantAgent(t, "admin@example.test")
	refused := func(more map[string]any, code, says string) {
		t.Helper()
		answer := agent.call("group_figures", inNovember(more))
		if !answer.failed || answer.Error.Code != code || !strings.Contains(fmt.Sprint(answer.Error), says) {
			t.Errorf("not refused with %q: %+v", says, answer)
		}
	}
	refused(map[string]any{"figure": "average"}, "invalid_input", "is a counter and has no average")
	refused(map[string]any{"figure": "median"}, "invalid_input", "There is no such figure for groups")
	refused(map[string]any{"figure": "cost"}, "invalid_input", "A price goes with the figure cost")
	refused(map[string]any{"price": map[string]any{"amount": 0.2, "currency": "EUR"}}, "invalid_input", "A price goes with the figure cost")
	refused(map[string]any{"figure": "average_above", "limit": 8, "readings": []any{coldTemperature}}, "invalid_input", "is of one device")
	refused(map[string]any{"figure": "total", "limit": 5}, "invalid_input", "A limit is for")
	refused(map[string]any{"figure": "time_above", "readings": []any{coldTemperature}}, "invalid_input", "Say above or below which value")
	refused(map[string]any{"readings": nil}, "invalid_input", "find_readings gives them")
	refused(map[string]any{"readings": []any{hallType}}, "invalid_input", "None of the devices asked about has this reading")
	refused(map[string]any{"from": nil, "to": nil}, "invalid_input", "over a period")
	refused(map[string]any{"to": "2026-10-01T00:00:00Z"}, "invalid_input", "must end after it starts")
	refused(map[string]any{"from": "2030-10-01T00:00:00Z", "to": "2030-11-01T00:00:00Z"}, "invalid_input", "has not begun")
	refused(map[string]any{"figure": "latest_average", "readings": []any{coldTemperature}}, "invalid_input", "has no period")
	refused(map[string]any{"level": plantPlace}, "invalid_input", "no place of this type")
	refused(map[string]any{"by": "named", "within": nil}, "invalid_input", "Name the places or devices")
	refused(map[string]any{"within": []any{map[string]any{}}}, "invalid_input", "Name one place")
	if len(m.runtime.asked) != 0 {
		t.Errorf("the runtime was asked %d times for what is refused", len(m.runtime.asked))
	}
	m.refuses[coldRoomTwo] = func() (int, any) { return http.StatusGatewayTimeout, map[string]any{"message": "too long"} }
	part := agent.call("group_figures", inNovember(nil))
	if part.failed || object(t, part.Data["together"])["value"] != 3000.0 || object(t, list(t, part.Data["not_in_it"])[0])["why"] != "took_too_long" {
		t.Errorf("without one room it is %+v", part)
	}

	// More than one question can have: the halls with their size, and nothing read.
	exec(t, m.client, `insert into public.devices select made.* from public.devices room, generate_series(1, 100) as n,
			lateral jsonb_populate_record(room, jsonb_build_object('id', (select max(id) from public.devices) + n, 'uuid', gen_random_uuid(), 'code', 'room-' || n, 'name', 'Room ' || n)) made
		where room.uuid = '`+coldRoomOne+`'`)
	exec(t, m.client, `insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
		select gen_random_uuid(), d.id, c.device_profile_artifact_id, 1, c.definition_hash, c.definition, now()
		  from public.devices d, public.devices room join public.device_configurations c on c.uuid = coalesce(room.applied_configuration_uuid, room.last_applied_configuration_uuid)
		 where room.uuid = '`+coldRoomOne+`' and d.code like 'room-%' and d.name like 'Room %'`)
	exec(t, m.client, `update public.devices d set applied_configuration_uuid = (select max(uuid::text)::uuid from public.device_configurations where device_id = d.id) where d.code like 'room-%' and d.name like 'Room %'`)
	m.runtime.asked = nil
	many := agent.rawCall("group_figures", inNovember(nil))
	if !strings.Contains(many, `"code":"too_many"`) || !strings.Contains(many, `"asked_for":102`) || !strings.Contains(many, `"name":"Hall north"`) || !strings.Contains(many, `"readings":101`) {
		t.Errorf("too many answers %.600s", many)
	}
	if len(m.runtime.asked) != 0 {
		t.Errorf("the runtime was asked %d times", len(m.runtime.asked))
	}
	// A hundred devices one by one still fit.
	fits := agent.rawCall("group_figures", inNovember(map[string]any{"by": "devices", "within": []any{map[string]any{"entity_uuid": hallNorth}}}))
	if !strings.Contains(fits, `"asked_for":101`) || len(fits) > 60000 {
		t.Errorf("the hall answers %.300s", fits)
	}
}

func Test_agent_places_need_their_permissions(t *testing.T) {
	m, agent := plantAgent(t, "admin@example.test")
	without := func(permission string) {
		exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = '`+permission+`');
			delete from public.model_has_permissions where permission_id in (select id from public.permissions where name = '`+permission+`')`)
	}
	// Another organization's place is not there.
	exec(t, m.client, `insert into public.entities (id, uuid, organization_id, entity_type_id, name, path_name, depth, path, created_at, updated_at)
		select 990200, '00000000-0000-4000-8000-00000000b1ff', o.id, (select min(id) from public.entity_types), 'Quay', 'Quay', 0, 'Quay', now(), now() from public.organizations o where slug = 'harbour-shop'`)
	for tool, arguments := range map[string]map[string]any{"list_places": {"entity_uuid": "00000000-0000-4000-8000-00000000b1ff"},
		"find_readings": {"within": []any{map[string]any{"entity_uuid": "00000000-0000-4000-8000-00000000b1ff"}}}, "group_figures": inNovember(map[string]any{"within": []any{map[string]any{"device_uuid": tillsDevice}}})} {
		if answer := agent.call(tool, arguments); !answer.failed || answer.Error.Code != "not_found" {
			t.Errorf("%s of another organization answers %+v", tool, answer)
		}
	}
	if top := agent.rawCall("list_places", map[string]any{}); strings.Contains(top, "Quay") {
		t.Errorf("the top has %s", top)
	}

	without("Entity.view")
	for tool, arguments := range map[string]map[string]any{"list_places": {}, "find_readings": {"within": []any{map[string]any{"entity_uuid": hallNorth}}}, "group_figures": inNovember(nil)} {
		if answer := agent.call(tool, arguments); !answer.failed || answer.Error.Code != "permission" {
			t.Errorf("%s without the hierarchy answers %+v", tool, answer)
		}
	}
	// The other ways work, and say nothing of places.
	rooms := []any{map[string]any{"device_uuid": coldRoomOne}, map[string]any{"device_uuid": coldRoomTwo}}
	if text := agent.rawCall("group_figures", inNovember(map[string]any{"within": rooms, "by": "devices"})); strings.Contains(text, "Riverside") || !strings.Contains(text, "4500") {
		t.Errorf("by device it answers %s", text)
	}
	if text := agent.rawCall("find_devices", map[string]any{}); strings.Contains(text, "Riverside") {
		t.Errorf("the devices say %s", text)
	}

	without("Device.view")
	for tool, arguments := range map[string]map[string]any{"list_places": {}, "find_readings": {}, "group_figures": inNovember(map[string]any{"within": rooms, "by": "devices"})} {
		if answer := agent.call(tool, arguments); !answer.failed || answer.Error.Code != "permission" {
			t.Errorf("%s without the devices answers %+v", tool, answer)
		}
	}

	exec(t, m.client, `update public.organizations set agent_access_enabled = false`)
	if tools := agent.list(); slices.Contains(tools, "group_figures") {
		t.Errorf("an organization that is switched off offers %v", tools)
	}
}

// The portal reads the groups below an answer again, as the person who looks.
func Test_v1_measurements_groups(t *testing.T) {
	m, _ := plantAgent(t, "admin@example.test")
	path := strings.TrimSuffix(m.path, "/reports") + "/measurements/groups"
	data := object(t, m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"compared_from": "2026-10-01T00:00:00Z", "compared_to": "2026-11-01T00:00:00Z"}), http.StatusOK)["data"])
	if groups := list(t, data["groups"]); len(groups) != 2 || object(t, groups[0])["value"] != 3000.0 || object(t, data["together"])["value"] != 4500.0 || len(list(t, data["readings"])) != 1 {
		t.Errorf("the groups are %+v", data)
	}
	// A group opens to its devices, which add up to it.
	first := object(t, list(t, data["groups"])[0])
	opened := object(t, m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"opened": map[string]any{"entity_uuid": object(t, first["place"])["uuid"]}}), http.StatusOK)["data"])
	sum := 0.0
	for _, one := range list(t, opened["groups"]) {
		if object(t, one)["device"] == nil {
			t.Errorf("an opened group has %+v", one)
		}
		sum += object(t, one)["value"].(float64)
	}
	if len(list(t, opened["groups"])) == 0 || sum != 3000 || object(t, opened["together"])["value"] != 3000.0 {
		t.Errorf("opened, it is %+v", opened)
	}
	m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"opened": map[string]any{}}), http.StatusUnprocessableEntity)
	m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"opened": map[string]any{"entity_uuid": hallType}}), http.StatusNotFound)
	m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"figure": "average"}), http.StatusUnprocessableEntity)
	m.send(m.asha, http.MethodPost, path, inNovember(map[string]any{"within": []any{map[string]any{"entity_uuid": hallType}}}), http.StatusNotFound)
	m.send(m.asha, http.MethodPost, strings.TrimSuffix(m.harbourPath, "/reports")+"/measurements/groups", inNovember(nil), http.StatusNotFound)
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view');
		delete from public.model_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	m.send(m.asha, http.MethodPost, path, inNovember(nil), http.StatusForbidden)
}

// The assistant is told what a tagged place is, answers by place, and says what is where while
// readings may not go to the provider.
func Test_assistant_answers_about_a_tagged_place(t *testing.T) {
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	exec(t, client, `update public.organizations set assistant_readings_enabled = true where slug = 'acme-manufacturing'`)
	admin := signedInPerson(t, client, "admin@example.test")
	meters, talk := moreMeters(t, client, 4), talkTo(t, admin)
	// The profile document holds what the configurations made from it do.
	exec(t, client, `update public.device_profile_artifacts a set definition = (c.definition->>'profile_canonical_json')::jsonb
		from public.device_configurations c, public.devices d where d.uuid = ?::uuid and c.uuid = d.applied_configuration_uuid and a.id = c.device_profile_artifact_id`, meters[0])
	exec(t, client, `insert into public.entities (id, uuid, organization_id, entity_type_id, name, path_name, depth, path, created_at, updated_at)
		select 990100, '`+plantPlace+`', o.id, (select min(id) from public.entity_types where organization_id = o.id), 'Riverside', 'Riverside', 0, 'Riverside', now(), now() from public.organizations o where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.entity_closure (ancestor_id, descendant_id, depth) values (990100, 990100, 0)`)
	exec(t, client, `update public.devices set entity_id = 990100 where uuid = any(?::uuid[])`, meters)
	provider.reading = func(path string, q url.Values) any {
		return metered(strings.TrimPrefix(path, "/internal/measurements/"), q, "kWh", 100+float64(meterNumber(q)), 1)
	}
	place := []any{map[string]any{"entity_uuid": plantPlace}}
	calls := []called{{"find_readings", map[string]any{"within": place, "search": "energy"}},
		{"group_figures", map[string]any{"title": "Energy of Riverside", "draw": "doughnut", "within": place, "by": "devices", "figure": "total", "readings": []any{energyUsed}, "from": "2025-12-22T00:00:00Z", "to": "2025-12-29T00:00:00Z"}}}
	tagged := pageWith(map[string]any{"mentions": []any{named("entity", plantPlace)}})
	reply := ask(t, admin, talk, "What did @Riverside use last week?", tagged)
	left := provider.writes(reply, said{calls: calls, in: 10, out: 5}, said{text: "It used 410 kWh over 4 meters. Meter 4 used the most, 104 kWh. [guide:none]", in: 10, out: 5})
	mentions := fmt.Sprint(object(t, provider.added(0)["on_page"])["mentions"])
	if !strings.Contains(mentions, "path:Riverside") || !strings.Contains(mentions, "devices:4") || !strings.Contains(mentions, "type:map[") {
		t.Errorf("of the place it is told %s", mentions)
	}
	given := provider.results(1)
	if left.Status != "completed" || len(given) != 2 || !strings.Contains(given[0], energyUsed) || !strings.Contains(given[1], `"together":{"devices":4,"value":410`) {
		t.Fatalf("%+v after %q", left, given)
	}
	if _, unconfirmed := viewsIn(t, admin, talk); len(unconfirmed) != 0 {
		t.Errorf("unconfirmed are %q", unconfirmed)
	}
	// The groups are below the answer: what they are of, and no figure.
	views, _ := viewsIn(t, admin, talk)
	if len(views) != 1 || views[0].Kind != "groups" || views[0].Title != "Energy of Riverside" || views[0].Period["to"] != "2025-12-29T00:00:00Z" ||
		views[0].Definition["draw"] != "doughnut" || views[0].Definition["compared"] != nil || !strings.Contains(given[1], `"shown_below_your_answer":[{"kind":"groups"`) {
		t.Errorf("below the answer is %+v", views)
	}
	if kept := value[string](t, client, `select definition::text from public.assistant_views`); strings.Contains(kept, "410") || strings.Contains(kept, "104") {
		t.Errorf("a figure is kept: %s", kept)
	}
	exec(t, client, `update public.entities set archived_at = now() where id = 990100`)
	if views, _ = viewsIn(t, admin, talk); len(views) != 1 || views[0].Definition != nil || views[0].Title == "" {
		t.Errorf("of a place that is gone it shows %+v", views)
	}
	exec(t, client, `update public.entities set archived_at = null where id = 990100`)

	if used := value[string](t, client, `select concat_ws(' ', jsonb_array_length(used), used->0->>'tool', used->0->>'devices_total', used->0->>'from') from public.assistant_runs where id = ?::uuid`, reply.id); used != "1 group_figures 4 2025-12-22T00:00:00.000000Z" {
		t.Errorf("it says it used %q", used)
	}

	exec(t, client, `update public.organizations set assistant_readings_enabled = false`)
	talk = talkTo(t, admin)
	provider.writes(ask(t, admin, talk, "What is in @Riverside?", tagged), said{calls: append(calls, called{"list_places", map[string]any{}}), in: 10, out: 5}, said{text: "Four meters. [guide:none]", in: 10, out: 5})
	given = provider.results(1)
	if len(given) != 3 || !strings.Contains(given[0], energyUsed) || !strings.Contains(given[1], `"code":"readings_off"`) || !strings.Contains(given[2], `"Riverside"`) {
		t.Errorf("without readings the tools answer %q", given)
	}
	for _, answer := range given {
		if _, whole := php.Decode([]byte(answer)); !whole {
			t.Errorf("an answer is cut: %.200s", answer)
		}
	}
}

func Test_agent_figures_of_a_cost_and_of_each_side_of_a_limit(t *testing.T) {
	_, agent := plantAgent(t, "admin@example.test")
	cost := agent.call("group_figures", inNovember(map[string]any{"figure": "cost", "price": map[string]any{"amount": 0.2, "currency": "eur"},
		"compared_from": "2026-10-01T00:00:00Z", "compared_to": "2026-11-01T00:00:00Z"}))
	if cost.failed {
		t.Fatalf("%+v", cost.Error)
	}
	north, together := object(t, list(t, cost.Data["groups"])[0]), object(t, cost.Data["together"])
	if cost.Data["unit"] != "EUR" || north["value"] != 600.0 || together["value"] != 900.0 || north["difference_in_words"] != "Hall north: 82 EUR (12%) less than in the period before" {
		t.Errorf("the cost is %v of %v", north, together)
	}
	above := agent.call("group_figures", inNovember(map[string]any{"by": "devices", "figure": "average_above", "limit": 8, "readings": []any{coldTemperature}}))
	if above.failed {
		t.Fatalf("%+v", above.Error)
	}
	if one := object(t, list(t, above.Data["groups"])[0]); above.Data["unit"] != "°C" || one["value"] != 8.5 || above.Data["together"] != nil {
		t.Errorf("above the limit it was %v, together %v", one, above.Data["together"])
	}
}
