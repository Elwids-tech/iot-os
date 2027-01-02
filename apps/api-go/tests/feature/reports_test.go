package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Management reports (spec 046, contracts/api.md), step 1 without figures. Asha
// (admin@example.test) is Acme Manufacturing's administrator and a moderator at Harbour Shop;
// Vik (viewer@example.test) is a member of Acme, who may open reports and make none. The two
// cold rooms of the threshold tests report; Harbour Shop's room is another organization's.

type reportsTest struct {
	t         *testing.T
	client    *laraveltest.Client
	asha, vik *tests.Browser
	// path is Acme's reports.
	path, harbourPath string
}

func newReports(t *testing.T) *reportsTest {
	t.Helper()

	return newReportsOn(t, tests.New(t))
}

func newReportsOn(t *testing.T, client *laraveltest.Client) *reportsTest {
	t.Helper()
	exec(t, client, thresholdSetup)
	// The second room never had an applied configuration: give it the first one's reading.
	exec(t, client, `update public.devices set lifecycle = 'active', applied_configuration_uuid = last_applied_configuration_uuid where uuid = '`+coldRoomTwo+`'`)
	organization := func(slug string) string {
		return "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug) + "/reports"
	}

	return &reportsTest{t: t, client: client, asha: signedInPerson(t, client, "admin@example.test"), vik: signedInPerson(t, client, "viewer@example.test"),
		path: organization("acme-manufacturing"), harbourPath: organization("harbour-shop")}
}

// vikMay gives Vik permissions at Acme.
func (s *reportsTest) vikMay(permissions ...string) {
	s.t.Helper()
	exec(s.t, s.client, `insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
		select p.id, 'App\Domain\Shared\Models\User', u.id, o.id from public.permissions p, public.users u, public.organizations o
		 where p.name = any(?) and p.guard_name = 'web' and u.email = 'viewer@example.test' and o.slug = 'acme-manufacturing'`, permissions)
}

func (s *reportsTest) send(who *tests.Browser, method, path string, body any, want int) map[string]any {
	s.t.Helper()

	return (&thresholds{t: s.t, client: s.client}).send(who, method, path, body, want)
}

func (s *reportsTest) definition(edit func(map[string]any)) map[string]any {
	room := func(uuid string) any { return map[string]any{"device_uuid": uuid, "parameter_uuid": energy} }
	definition := map[string]any{
		"title": "Cold rooms", "period": map[string]any{"unit": "month"},
		"measures": []any{map[string]any{"id": "energy", "name": "Energy", "readings": []any{room(coldRoomOne), room(coldRoomTwo)}}},
		"pages": []any{
			map[string]any{"id": "total", "component": "figures", "items": []any{map[string]any{"measure": "energy", "figure": "total"}}},
			map[string]any{"id": "days", "component": "trend", "measure": "energy"},
			map[string]any{"id": "alerts", "component": "alerts"},
			map[string]any{"id": "next", "component": "actions"},
		},
	}
	if edit != nil {
		edit(definition)
	}

	return definition
}

func november(definition any) map[string]any {
	return map[string]any{"definition": definition, "starts_on": "2026-11-01", "ends_on": "2026-11-30"}
}

// made is a new report with its draft.
func (s *reportsTest) made(who *tests.Browser, edit func(map[string]any)) (report, draft map[string]any) {
	s.t.Helper()
	data := s.send(who, http.MethodPost, s.path, november(s.definition(edit)), http.StatusCreated)["data"].(map[string]any)

	return data["report"].(map[string]any), data["draft"].(map[string]any)
}

// at is the path of a report.
func (s *reportsTest) at(report map[string]any) string { return s.path + "/" + report["uuid"].(string) }

// saving is a save of the report and its draft as they are, changed by edit.
func saving(report, draft map[string]any, edit func(map[string]any)) map[string]any {
	body := map[string]any{"revision": report["revision"], "definition": report["definition"], "edition_uuid": draft["uuid"], "texts": draft["texts"]}
	if edit != nil {
		edit(body)
	}

	return body
}

// saves is a save that is taken: the report and the draft after it.
func (s *reportsTest) saves(who *tests.Browser, report, draft map[string]any, edit func(map[string]any)) (map[string]any, map[string]any) {
	s.t.Helper()
	data := s.send(who, http.MethodPut, s.at(report), saving(report, draft, edit), http.StatusOK)["data"].(map[string]any)
	after, _ := data["draft"].(map[string]any)

	return data["report"].(map[string]any), after
}

// refused is a request answered 422 for one field.
func (s *reportsTest) refused(method, path string, body any, field string) string {
	s.t.Helper()
	answer := s.send(s.asha, method, path, body, http.StatusUnprocessableEntity)
	messages, found := answer["errors"].(map[string]any)[field]
	if !found {
		s.t.Errorf("%s %s: refused for %v, want %s", method, path, answer["errors"], field)

		return ""
	}

	return messages.([]any)[0].(string)
}

func (s *reportsTest) actions() string {
	s.t.Helper()

	return value[string](s.t, s.client, `select coalesce(string_agg(event, ' ' order by id), '') from public.activity_log where event like 'report.%'`)
}

func Test_v1_reports_are_created_with_a_draft(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	if report["title"] != "Cold rooms" || report["revision"] != 1.0 || report["author"].(map[string]any)["name"] != "Asha Admin" {
		t.Errorf("report: %v", report)
	}
	pages := report["definition"].(map[string]any)["pages"].([]any)
	if len(pages) != 5 || pages[4].(map[string]any)["component"] != "about" {
		t.Errorf("pages: %v", pages)
	}
	if draft["state"] != "draft" || draft["version"] != 1.0 || draft["starts_on"] != "2026-11-01" || draft["ends_on"] != "2026-11-30" || draft["revision"] != 1.0 || len(draft["texts"].(map[string]any)) != 0 {
		t.Errorf("draft: %v", draft)
	}
	opened := s.send(s.asha, http.MethodGet, s.at(report)+"/editions/"+draft["uuid"].(string), nil, http.StatusOK)["data"].(map[string]any)
	if fmt.Sprint(opened) != fmt.Sprint(draft) {
		t.Errorf("opened %v, created %v", opened, draft)
	}
	shown := s.send(s.asha, http.MethodGet, s.at(report), nil, http.StatusOK)["data"].(map[string]any)
	if fmt.Sprint(shown) != fmt.Sprint(report) || len(shown["editions"].([]any)) != 1 {
		t.Errorf("shown %v, created %v", shown, report)
	}
	if got := value[string](t, s.client, `select concat_ws(' ', properties->>'starts_on', properties->>'version', subject_type) from public.activity_log where event = 'report.created'`); !strings.HasPrefix(got, "2026-11-01 1 ") {
		t.Errorf("recorded: %s", got)
	}
}

func Test_v1_reports_refuse_what_they_cannot_show(t *testing.T) {
	s := newReports(t)
	body := november(s.definition(func(d map[string]any) {
		d["measures"].([]any)[0].(map[string]any)["readings"] = []any{map[string]any{"device_uuid": harbourRoom, "parameter_uuid": energy}}
	}))
	if said := s.refused(http.MethodPost, s.path, body, "definition.measures.0.readings.0"); !strings.Contains(said, "a device of this organization") {
		t.Error(said)
	}
	for _, test := range []struct{ first, last, words string }{
		{"2026-11-02", "2026-12-01", "whole month"}, {"2099-01-01", "2099-01-31", "has not begun"}, {"November", "2026-11-30", "Choose a day"},
	} {
		body := november(s.definition(nil))
		body["starts_on"], body["ends_on"] = test.first, test.last
		if said := s.refused(http.MethodPost, s.path, body, "starts_on"); !strings.Contains(said, test.words) {
			t.Errorf("%s: %s", test.first, said)
		}
	}
	s.refused(http.MethodPost, s.path, map[string]any{"starts_on": "2026-11-01", "ends_on": "2026-11-30"}, "definition")
	if made := value[int](t, s.client, `select count(*) from public.reports`); made != 0 {
		t.Errorf("%d reports were made", made)
	}
	// The organization's limit.
	exec(t, s.client, `insert into public.reports (uuid, organization_id, title, definition, created_at, updated_at)
		select gen_random_uuid(), (select id from public.organizations where slug = 'acme-manufacturing'), 'Old ' || n, '{}', now(), now() from generate_series(1, 200) n`)
	if said := s.refused(http.MethodPost, s.path, november(s.definition(nil)), "definition"); !strings.Contains(said, "at most 200 reports") {
		t.Error(said)
	}
}

func Test_v1_reports_save_the_report_and_its_draft_together(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	report, draft = s.saves(s.asha, report, draft, func(body map[string]any) {
		body["definition"].(map[string]any)["title"] = "Cold rooms, monthly"
		body["texts"] = map[string]any{
			"total": map[string]any{"message": map[string]any{"text": "  Energy fell by [[how much?]]\u0007 "}, "body": map[string]any{"text": "One line.\nAnother."}},
			"days":  map[string]any{"marked_day": "2026-11-12"},
			"next": map[string]any{"decision": "Approve a second door curtain.", "actions": []any{
				map[string]any{"id": "a1", "what": "Fit the curtain", "who": "Maintenance", "by_date": "2026-12-15"}}},
		}
	})
	if report["title"] != "Cold rooms, monthly" || report["revision"] != 2.0 || draft["revision"] != 2.0 {
		t.Errorf("saved: %v, %v", report, draft)
	}
	texts, _ := json.Marshal(draft["texts"])
	if want := `{"days":{"body":null,"marked_day":"2026-11-12","message":null},"next":{"actions":[{"by_date":"2026-12-15","id":"a1","note":null,"state":"open","what":"Fit the curtain","who":"Maintenance"}],"body":null,"decision":"Approve a second door curtain.","message":null},"total":{"body":{"based_on":null,"by":"person","text":"One line.\nAnother.","unmatched":[]},"message":{"based_on":null,"by":"person","text":"Energy fell by [[how much?]]","unmatched":[]}}}`; string(texts) != want {
		t.Errorf("texts: %s", texts)
	}
	// Somebody else's save, from what they had read before.
	old := saving(report, draft, func(body map[string]any) { body["revision"] = 1 })
	if answer := s.send(s.asha, http.MethodPut, s.at(report), old, http.StatusConflict); !strings.Contains(answer["message"].(string), "changed by someone else") {
		t.Error(answer)
	}
	// The same again changes nothing.
	if same, _ := s.saves(s.asha, report, draft, nil); same["revision"] != 2.0 {
		t.Errorf("an unchanged save made revision %v", same["revision"])
	}
	// A page that goes takes its texts with it, and the period moves the marked day away.
	report, draft = s.saves(s.asha, report, draft, func(body map[string]any) {
		pages := body["definition"].(map[string]any)["pages"].([]any)
		body["definition"].(map[string]any)["pages"] = pages[1:]
		delete(body, "texts")
		body["starts_on"], body["ends_on"] = "2026-10-01", "2026-10-31"
	})
	if texts := draft["texts"].(map[string]any); len(texts) != 1 || texts["next"] == nil || draft["starts_on"] != "2026-10-01" {
		t.Errorf("draft after its page went: %v", draft)
	}
}

func Test_v1_reports_refuse_a_wrong_save(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	exec(t, s.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, state, content, pdf_path, issued_at, created_at, updated_at)
		select '00000000-0000-4000-8000-000000046e01', id, organization_id, '2026-10-01', '2026-10-31', 'UTC', 'issued', '{}', 'reports/x/report.pdf', now(), now(), now() from public.reports`)
	text := func(page string, value map[string]any) func(map[string]any) {
		return func(body map[string]any) { body["texts"] = map[string]any{page: value} }
	}
	for _, test := range []struct {
		field, words string
		edit         func(map[string]any)
	}{
		{"starts_on", "already has an edition", func(body map[string]any) { body["starts_on"], body["ends_on"] = "2026-10-01", "2026-10-31" }},
		{"starts_on", "whole week", func(body map[string]any) {
			body["definition"].(map[string]any)["period"] = map[string]any{"unit": "week"}
		}},
		{"edition_uuid", "Name the draft", func(body map[string]any) {
			body["definition"].(map[string]any)["period"] = map[string]any{"unit": "week"}
			delete(body, "edition_uuid")
			delete(body, "texts")
		}},
		{"edition_uuid", "belong to", func(body map[string]any) { delete(body, "edition_uuid") }},
		{"edition_uuid", "no such draft", func(body map[string]any) { body["edition_uuid"] = harbourSet }},
		{"texts.gone", "no such page", text("gone", map[string]any{"message": map[string]any{"text": "Hello"}})},
		{"texts.about", "written by the platform", text("about", map[string]any{"message": map[string]any{"text": "Hello"}})},
		{"texts.total.message.text", "160 characters", text("total", map[string]any{"message": map[string]any{"text": strings.Repeat("x", 161)}})},
		{"texts.total.actions", "no such field", text("total", map[string]any{"actions": []any{map[string]any{"id": "a", "what": "b"}}})},
		{"texts.days.marked_day", "day of the period", text("days", map[string]any{"marked_day": "2026-12-01"})},
		{"texts.next.actions.0.by_date", "Choose a day", text("next", map[string]any{"actions": []any{map[string]any{"id": "a", "what": "b", "by_date": "soon"}}})},
		{"texts.alerts.listed.0", "no alert of the report's devices", text("alerts", map[string]any{"listed": []any{harbourSet}})},
	} {
		body := saving(report, draft, nil)
		// Each starts from the report as it is.
		raw, _ := json.Marshal(body)
		body = map[string]any{}
		_ = json.Unmarshal(raw, &body)
		test.edit(body)
		if said := s.refused(http.MethodPut, s.at(report), body, test.field); !strings.Contains(said, test.words) {
			t.Errorf("%s: %q, want %q", test.field, said, test.words)
		}
	}
	// An issued edition does not change, here or in the database.
	s.send(s.asha, http.MethodPut, s.at(report), saving(report, draft, func(body map[string]any) { body["edition_uuid"] = "00000000-0000-4000-8000-000000046e01" }), http.StatusConflict)
	for change, allowed := range map[string]bool{`texts = '{"a":1}'`: false, `content = '{"a":1}'`: false, `state = 'draft', content = null, pdf_path = null, issued_at = null`: false,
		`ends_on = '2026-11-30'`: false, `pdf_sha256 = repeat('a', 64)`: false, `issued_by = null`: true} {
		if failed := failing(t, s.client, `update public.report_editions set `+change+` where state = 'issued'`); failed == allowed {
			t.Errorf("%s on an issued edition: refused %v", change, failed)
		}
	}
	if report := s.send(s.asha, http.MethodGet, s.at(report), nil, http.StatusOK)["data"].(map[string]any); report["revision"] != 1.0 {
		t.Errorf("a refused save made revision %v", report["revision"])
	}
}

// failing is whether the database refuses a statement; what it did is undone.
func failing(t *testing.T, client *laraveltest.Client, statement string) bool {
	t.Helper()
	exec(t, client, `create or replace function pg_temp.tried(statement text) returns boolean language plpgsql as $$
		begin
			execute statement;
			raise exception 'done' using errcode = 'P0099';
		exception when sqlstate 'P0099' then return false; when others then return true;
		end $$`)

	return value[bool](t, client, `select pg_temp.tried(?)`, statement)
}

func Test_v1_reports_keep_a_version_for_every_ten_minutes(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	titled := func(title string) func(map[string]any) {
		return func(body map[string]any) { body["definition"].(map[string]any)["title"] = title }
	}
	versions := func() string {
		return value[string](t, s.client, `select string_agg(revision || ':' || (definition->>'title'), ' ' order by revision) from public.report_revisions`)
	}
	report, draft = s.saves(s.asha, report, draft, titled("B"))
	report, draft = s.saves(s.asha, report, draft, titled("C"))
	if got := versions(); got != "3:C" {
		t.Errorf("within ten minutes: %s", got)
	}
	exec(t, s.client, `update public.report_revisions set created_at = created_at - interval '11 minutes'`)
	report, draft = s.saves(s.asha, report, draft, titled("D"))
	report, draft = s.saves(s.asha, report, draft, titled("E"))
	if got := versions(); got != "3:C 5:E" {
		t.Errorf("after ten minutes: %s", got)
	}
	// Another person between two saves.
	s.vikMay("Report.view", "Report.create", "Report.manage")
	report, draft = s.saves(s.vik, report, draft, titled("F"))
	report, _ = s.saves(s.asha, report, draft, titled("G"))
	if got := versions(); got != "3:C 5:E 6:F 7:G" {
		t.Errorf("with another person: %s", got)
	}
	if got := s.actions(); got != "report.created report.updated report.updated report.updated" {
		t.Errorf("recorded: %s", got)
	}
	// The last fifty stay.
	exec(t, s.client, `insert into public.report_revisions (report_id, revision, definition, created_at)
		select id, n, '{}', now() - interval '1 day' from public.reports, generate_series(8, 70) n`)
	exec(t, s.client, `update public.reports set revision = 70`)
	report["revision"] = 70
	s.saves(s.asha, report, draft, titled("H"))
	if got := value[string](t, s.client, `select count(*) || ' from ' || min(revision) || ' to ' || max(revision) from public.report_revisions`); got != "50 from 22 to 71" {
		t.Errorf("kept %s", got)
	}
}

func Test_v1_reports_belong_to_their_author_and_managers(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	edition := s.at(report) + "/editions/" + draft["uuid"].(string)
	// Vik may open reports, and this one is not shared with anybody.
	if listed := s.send(s.vik, http.MethodGet, s.path, nil, http.StatusOK); len(listed["data"].([]any)) != 0 {
		t.Errorf("Vik sees %v", listed)
	}
	s.send(s.vik, http.MethodPost, s.path, november(s.definition(nil)), http.StatusForbidden)
	s.send(s.vik, http.MethodPost, s.path+"/suggestions", map[string]any{"starter": "empty", "device_uuids": []any{coldRoomOne}}, http.StatusForbidden)
	hidden := func(who *tests.Browser, of string) {
		t.Helper()
		for _, request := range [][2]string{{http.MethodGet, s.at(report)}, {http.MethodPut, s.at(report)}, {http.MethodDelete, s.at(report)}, {http.MethodGet, edition}, {http.MethodDelete, edition}} {
			path := strings.Replace(request[1], s.path, of, 1)
			s.send(who, request[0], path, saving(report, draft, nil), http.StatusNotFound)
		}
	}
	hidden(s.vik, s.path)
	// Through the other organization of the same person.
	hidden(s.asha, s.harbourPath)

	s.vikMay("Report.create")
	hidden(s.vik, s.path)
	own, ownDraft := s.made(s.vik, func(d map[string]any) { d["title"] = "Vik's" })
	if listed := s.send(s.vik, http.MethodGet, s.path, nil, http.StatusOK)["data"].([]any); len(listed) != 1 || listed[0].(map[string]any)["title"] != "Vik's" {
		t.Errorf("Vik sees %v", listed)
	}
	// Without Device.view the rest of the report can be saved, and no reading added.
	exec(t, s.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')
		and role_id in (select r.id from public.roles r join public.organizations o on o.id = r.organization_id where o.slug = 'acme-manufacturing' and r.name = 'member')`)
	exec(t, s.client, `delete from public.model_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	own, ownDraft = s.saves(s.vik, own, ownDraft, func(body map[string]any) { body["definition"].(map[string]any)["title"] = "Vik's own" })
	more := saving(own, ownDraft, func(body map[string]any) {
		measure := body["definition"].(map[string]any)["measures"].([]any)[0].(map[string]any)
		measure["readings"] = append(measure["readings"].([]any)[:1:1], map[string]any{"device_uuid": coldRoomTwo, "parameter_uuid": coldTemperature})
	})
	if answer := s.send(s.vik, http.MethodPut, s.at(own), more, http.StatusUnprocessableEntity); !strings.Contains(answer["message"].(string), "You need to see the organization's devices") {
		t.Error(answer)
	}
	// Asha manages everybody's.
	s.send(s.asha, http.MethodGet, s.at(own), nil, http.StatusOK)
	s.send(s.asha, http.MethodDelete, s.at(own), nil, http.StatusNoContent)
	s.vikMay("Report.manage")
	s.send(s.vik, http.MethodGet, s.at(report), nil, http.StatusOK)
	// An author whose account goes leaves the report behind.
	exec(t, s.client, `update public.reports set created_by = null`)
	if shown := s.send(s.asha, http.MethodGet, s.at(report), nil, http.StatusOK)["data"].(map[string]any); shown["author"] != nil {
		t.Errorf("author %v", shown["author"])
	}
}

func Test_v1_reports_are_listed(t *testing.T) {
	s := newReports(t)
	for i, title := range []string{"Beta", "alpha", "100% steam"} {
		report, _ := s.made(s.asha, func(d map[string]any) { d["title"] = title })
		exec(t, s.client, `update public.reports set updated_at = now() - make_interval(hours => ?) where uuid = ?::uuid`, 3-i, report["uuid"])
	}
	exec(t, s.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, version, state, content, pdf_path, issued_at, created_at, updated_at)
		select gen_random_uuid(), id, organization_id, first::date, last::date, 'UTC', version, 'issued', '{}', 'x', now(), now(), now()
		  from public.reports, (values ('2026-09-01', '2026-09-30', 1), ('2026-10-01', '2026-10-31', 1), ('2026-10-01', '2026-10-31', 2)) as e (first, last, version) where title = 'Beta'`)
	titles := func(query string) string {
		var found []string
		for _, one := range s.send(s.asha, http.MethodGet, s.path+query, nil, http.StatusOK)["data"].([]any) {
			found = append(found, one.(map[string]any)["title"].(string))
		}

		return strings.Join(found, ", ")
	}
	for query, want := range map[string]string{"": "100% steam, alpha, Beta", "?sort=title": "100% steam, alpha, Beta", "?sort=-title": "Beta, alpha, 100% steam", "?sort=updated_at": "Beta, alpha, 100% steam",
		"?search=ALPH": "alpha", "?search=0%25": "100% steam", "?search=%25%25": "", "?per_page=2&page=2": "Beta", "?search=asha&per_page=1": "100% steam"} {
		if got := titles(query); got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
	beta := s.send(s.asha, http.MethodGet, s.path+"?search=beta", nil, http.StatusOK)
	one := beta["data"].([]any)[0].(map[string]any)
	if one["latest_issued"].(map[string]any)["starts_on"] != "2026-10-01" || len(one["drafts"].([]any)) != 1 || beta["meta"].(map[string]any)["total"] != 1.0 {
		t.Errorf("listed: %v", beta)
	}
	shown := s.send(s.asha, http.MethodGet, s.path+"/"+one["uuid"].(string), nil, http.StatusOK)["data"].(map[string]any)["editions"].([]any)
	var editions []string
	for _, edition := range shown {
		e := edition.(map[string]any)
		editions = append(editions, fmt.Sprint(e["starts_on"], " v", e["version"], " ", e["state"], " ", e["replaced"]))
	}
	if want := []string{"2026-11-01 v1 draft false", "2026-10-01 v2 issued false", "2026-10-01 v1 issued true", "2026-09-01 v1 issued false"}; !slices.Equal(editions, want) {
		t.Errorf("editions: %q", editions)
	}
	s.refused(http.MethodGet, s.path+"?sort=owner", nil, "sort")
}

func Test_v1_reports_and_editions_are_deleted(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	edition := s.at(report) + "/editions/" + draft["uuid"].(string)
	if answer := s.send(s.asha, http.MethodDelete, edition, nil, http.StatusConflict); !strings.Contains(answer["message"].(string), "only edition") {
		t.Error(answer)
	}
	exec(t, s.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, state, content, pdf_path, issued_at, created_at, updated_at)
		select gen_random_uuid(), id, organization_id, '2026-10-01', '2026-10-31', 'UTC', 'issued', '{}', 'x', now(), now(), now() from public.reports`)
	// An edition of another report is not this one's.
	other, _ := s.made(s.asha, nil)
	s.send(s.asha, http.MethodGet, s.at(other)+"/editions/"+draft["uuid"].(string), nil, http.StatusNotFound)
	s.send(s.asha, http.MethodDelete, s.at(other)+"/editions/"+draft["uuid"].(string), nil, http.StatusNotFound)
	s.send(s.asha, http.MethodDelete, edition, nil, http.StatusNoContent)
	s.send(s.asha, http.MethodGet, edition, nil, http.StatusNotFound)
	if kept := value[int](t, s.client, `select count(*) from public.report_revisions r where edition_id is null`); kept != 1 {
		t.Errorf("%d versions without their draft", kept)
	}
	s.send(s.asha, http.MethodDelete, s.at(report), nil, http.StatusNoContent)
	s.send(s.asha, http.MethodGet, s.at(report), nil, http.StatusNotFound)
	if left := value[int](t, s.client, `select (select count(*) from public.report_editions) + (select count(*) from public.report_revisions)`); left != 2 {
		t.Errorf("%d rows are left, want the other report's 2", left)
	}
	if got := s.actions(); got != "report.created report.created report.edition.deleted report.deleted" {
		t.Errorf("recorded: %s", got)
	}
}

// The zone is the report's own, else the one its devices share, else the organization's.
func Test_v1_reports_take_the_zone_of_their_devices(t *testing.T) {
	s := newReports(t)
	exec(t, s.client, `update public.organizations set timezone = 'Europe/London' where slug = 'acme-manufacturing'`)
	report, draft := s.made(s.asha, nil)
	if draft["timezone"] != "Europe/London" {
		t.Errorf("the organization's: %v", draft["timezone"])
	}
	place := func(device, name, zone string) {
		exec(t, s.client, `with made as (insert into public.entities (uuid, organization_id, entity_type_id, name, path_name, depth, path, timezone, created_at, updated_at)
			select gen_random_uuid(), o.id, (select id from public.entity_types where organization_id = o.id order by id limit 1), ?, ?, 0, ?, ?, now(), now()
			  from public.organizations o where o.slug = 'acme-manufacturing' returning id),
			closed as (insert into public.entity_closure (ancestor_id, descendant_id, depth) select id, id, 0 from made on conflict do nothing)
			update public.devices set entity_id = (select id from made) where uuid = ?::uuid`, name, name, name, zone, device)
	}
	place(coldRoomOne, "north", "Asia/Colombo")
	title := func(title string) func(map[string]any) {
		return func(body map[string]any) { body["definition"].(map[string]any)["title"] = title }
	}
	if report, draft = s.saves(s.asha, report, draft, title("Two zones")); draft["timezone"] != "Europe/London" {
		t.Errorf("devices of two zones: %v", draft["timezone"])
	}
	place(coldRoomTwo, "south", "Asia/Colombo")
	if report, draft = s.saves(s.asha, report, draft, title("One zone")); draft["timezone"] != "Asia/Colombo" {
		t.Errorf("devices of one zone: %v", draft["timezone"])
	}
	if _, draft = s.saves(s.asha, report, draft, func(body map[string]any) { body["definition"].(map[string]any)["timezone"] = "UTC" }); draft["timezone"] != "UTC" {
		t.Errorf("its own: %v", draft["timezone"])
	}
}

func Test_v1_reports_suggest_a_report_for_devices(t *testing.T) {
	s := newReports(t)
	suggest := func(starter string, more map[string]any) map[string]any {
		t.Helper()
		body := map[string]any{"starter": starter, "device_uuids": []any{coldRoomTwo, coldRoomOne, spareRoom}}
		for key, value := range more {
			body[key] = value
		}

		return s.send(s.asha, http.MethodPost, s.path+"/suggestions", body, http.StatusOK)["data"].(map[string]any)
	}
	components := func(suggestion map[string]any) string {
		var found []string
		for _, page := range suggestion["definition"].(map[string]any)["pages"].([]any) {
			found = append(found, page.(map[string]any)["component"].(string))
		}

		return strings.Join(found, " ")
	}
	exec(t, s.client, `insert into public.threshold_sets (uuid, organization_id, device_profile_id, parameter_uuid, kind, unit, definition, revision, created_at, updated_at)
		select gen_random_uuid(), organization_id, id, '`+coldTemperature+`', 'numeric', '°C',
			'{"ranges":[{"key":"r1","from":null,"label":"Normal","level":"normal","alert":false},{"key":"r2","from":8,"label":"Warm","level":"warning","alert":true}]}', 1, now(), now()
		  from public.device_profiles where uuid = '`+coldProfile+`'`)
	groups := map[string]any{"groups": []any{map[string]any{"name": "North", "device_uuids": []any{coldRoomOne}}, map[string]any{"name": "South", "device_uuids": []any{coldRoomTwo, spareRoom}}}}
	for _, test := range []struct{ starter, pages string }{
		{"management", "figures comparison trend alerts actions about"}, {"maintenance", "alerts trend times times actions about"},
		{"limits", "times alerts about"}, {"empty", "about"},
	} {
		for _, with := range []map[string]any{nil, groups} {
			suggestion := suggest(test.starter, with)
			if got := components(suggestion); got != test.pages {
				t.Errorf("%s: %s, want %s", test.starter, got, test.pages)
			}
			if without := fmt.Sprint(suggestion["left_out"]); without != "["+spareRoom+"]" {
				t.Errorf("left out: %s", without)
			}
			// What is suggested can be saved as it is.
			s.send(s.asha, http.MethodPost, s.path, november(suggestion["definition"]), http.StatusCreated)
		}
	}
	// The groups are compared by their targets, and their lines stand beside each other.
	pages := suggest("management", groups)["definition"].(map[string]any)["pages"].([]any)
	if order := pages[1].(map[string]any)["order_by"]; order != "target" {
		t.Errorf("the groups are ordered by %v", order)
	}
	limits := suggest("limits", nil)["definition"].(map[string]any)["measures"].([]any)[0].(map[string]any)
	if limits["name"] != "Air temperature" || limits["limit"].(map[string]any)["value"] != 8.0 {
		t.Errorf("a limit from the thresholds: %v", limits)
	}
	s.refused(http.MethodPost, s.path+"/suggestions", map[string]any{"starter": "empty", "device_uuids": []any{harbourRoom}}, "device_uuids.0")
	s.refused(http.MethodPost, s.path+"/suggestions", map[string]any{"starter": "empty", "device_uuids": []any{spareRoom}}, "device_uuids")
	s.refused(http.MethodPost, s.path+"/suggestions", map[string]any{"starter": "sales", "device_uuids": []any{coldRoomOne}}, "starter")
	if saved := value[int](t, s.client, `select count(*) from public.reports where title = 'New report'`); saved != 2 {
		t.Errorf("suggestions saved something: %d", saved)
	}
}

func Test_v1_reports_can_be_saved_sixty_times_a_minute(t *testing.T) {
	s := newReports(t)
	defer func(at time.Time) { t.Logf("in %s", time.Since(at)) }(time.Now())
	body := map[string]any{"starter": "wrong"}
	for range 60 {
		s.send(s.asha, http.MethodPost, s.path+"/suggestions", body, http.StatusUnprocessableEntity)
	}
	s.send(s.asha, http.MethodPost, s.path+"/suggestions", body, http.StatusTooManyRequests)
	// Reading goes on.
	s.send(s.asha, http.MethodGet, s.path, nil, http.StatusOK)
}
