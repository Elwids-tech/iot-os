package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"app/tests"
)

// Dashboards saved from the conversation (spec 045 US5): the platform builds the document,
// what only the person sees is saved at once, and what others see waits for them.

const (
	temperature = "00000000-0000-4000-8000-0000000db1a1"
	pressure    = "00000000-0000-4000-8000-0000000db1a2"
	runningNow  = "00000000-0000-4000-8000-0000000db1a3"
	energyUsed  = "00000000-0000-4000-8000-0000000db1a6"
	remark      = "00000000-0000-4000-8000-0000000db1a9"
)

// drafter is a person who asks the assistant for dashboards in one conversation.
type drafter struct {
	t        *testing.T
	client   *laraveltest.Client
	provider *scripted
	browser  *tests.Browser
	talk     string
	// page is what the page shows when they write.
	page map[string]any
	// reply is the latest reply's id.
	reply string
}

func dashboardTalk(t *testing.T) *drafter {
	t.Helper()
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	browser := signedInPerson(t, client, "admin@example.test")

	return &drafter{t: t, client: client, provider: provider, browser: browser, talk: talkTo(t, browser)}
}

type toolSaid struct {
	Error, Code string
	Details     map[string][]string
	Data        struct {
		Saved, Created    bool
		NeedsConfirmation bool `json:"needs_confirmation"`
		GivenToEditor     bool `json:"given_to_editor"`
		Replaced          bool `json:"replaced_a_change_still_waiting"`
		MayEdit           bool `json:"may_edit"`
		Dashboard         struct {
			UUID, Name string
			Revision   int
		}
		Others struct {
			Everyone bool `json:"everyone_in_the_organization"`
			People   int
			Roles    int
		} `json:"others_who_can_open_it"`
		LeftOut []string `json:"left_out"`
		Changes []struct{ Change, ID, Type, Title string }
		Panels  []struct {
			ID, Type, Title string
			Readings        []map[string]any
		}
		Revision   int
		Dashboards []struct{ UUID, Name string }
	}
}

// calls has the assistant call one tool in a reply of its own, and is what it was answered.
func (d *drafter) calls(name string, with map[string]any) toolSaid {
	d.t.Helper()
	sent := map[string]any{}
	if d.page != nil {
		sent = pageWith(d.page)
	}
	reply := ask(d.t, d.browser, d.talk, "Please", sent)
	left := d.provider.writes(reply, said{calls: []called{{name, with}}, in: 10, out: 5}, said{text: "Done. [guide:none]", in: 10, out: 5})
	if left.Status != "completed" || left.Kind != "general" {
		d.t.Fatalf("%s: the reply is %+v", name, left)
	}
	d.reply = reply.id
	results := d.provider.results(1)
	var got toolSaid
	if err := json.Unmarshal([]byte(results[len(results)-1]), &got); err != nil {
		d.t.Fatalf("%v: %s", err, results[len(results)-1])
	}

	return got
}

func (d *drafter) saves(with map[string]any) toolSaid {
	d.t.Helper()
	if _, given := with["left_out"]; !given {
		with["left_out"] = []any{}
	}

	return d.calls("save_dashboard", with)
}

func panelOf(title string, more map[string]any, parameters ...string) map[string]any {
	panel := map[string]any{"title": title}
	var readings []any
	for _, parameter := range parameters {
		readings = append(readings, map[string]any{"device_uuid": boardMeter, "parameter_uuid": parameter})
	}
	if readings != nil {
		panel["readings"] = readings
	}
	for name, value := range more {
		panel[name] = value
	}

	return panel
}

type keptChange struct {
	ID          string
	Section     string
	Status      string
	Revision    *int   `json:"draft_revision"`
	ContentHash string `json:"content_hash"`
	SubjectID   string `json:"subject_id"`
	Changes     struct {
		Dashboard struct{ UUID, Name string }
		Panels    []struct{ Change, Title, Type string }
		LeftOut   []string `json:"left_out"`
		Audience  *struct {
			Everyone      bool
			People, Roles []string
		}
		Widgets []map[string]any
	}
	Result map[string]any
}

type dashboardTalkShown struct {
	Subjects []struct {
		ID, Kind string
		Target   *struct{ UUID, Name string }
		Allowed  bool
	}
	Proposals []keptChange
	Runs      []struct {
		FeatureRequest map[string]string `json:"feature_request"`
	}
}

func (d *drafter) shown() dashboardTalkShown {
	d.t.Helper()
	res := d.browser.Send(http.MethodGet, acmeTalks+"/"+d.talk, nil, nil)
	answers(d.t, res, http.StatusOK)
	var got struct{ Data dashboardTalkShown }
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		// A proposal held back has an empty list for its changes.
		d.t.Fatalf("%v: %s", err, res.Body)
	}

	return got.Data
}

func (d *drafter) latest() keptChange {
	d.t.Helper()
	proposals := d.shown().Proposals
	if len(proposals) == 0 {
		d.t.Fatal("nothing is proposed")
	}

	return proposals[len(proposals)-1]
}

func (d *drafter) decides(proposal keptChange, decision string) *webtest.Response {
	d.t.Helper()
	asks++

	return d.browser.Send(http.MethodPost, acmeTalks+"/"+d.talk+"/proposals/"+proposal.ID+"/decision",
		map[string]any{"decision": decision, "content_hash": proposal.ContentHash, "request_id": "a5c0ffee-0000-4000-8000-00000000d" + string(rune('a'+asks%6)) + "00"}, nil)
}

func (d *drafter) dashboard(uuid, column string) string {
	d.t.Helper()

	return value[string](d.t, d.client, `select (`+column+`)::text from public.dashboards d where d.uuid = ?::uuid`, uuid)
}

func Test_assistant_saves_a_private_dashboard(t *testing.T) {
	d := dashboardTalk(t)
	made := d.saves(map[string]any{"name": "Pump room", "left_out": []any{"The 23 % difference between the days"},
		"panels": []any{panelOf("Pressure and what it was", map[string]any{"type": "timeseries"}, pressure), panelOf("Energy by day", map[string]any{"bucket": "1d"}, energyUsed), panelOf("Is it on?", nil, runningNow)}})
	if !made.Data.Saved || !made.Data.Created || made.Data.Dashboard.Revision != 1 || len(made.Data.LeftOut) != 1 || len(made.Data.Changes) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	uuid := made.Data.Dashboard.UUID
	if access := d.dashboard(uuid, `d.access || ' ' || (select count(*) from public.dashboard_shares s where s.dashboard_id = d.id) || ' ' || (select email from public.users where id = d.created_by)`); access != "restricted 0 admin@example.test" {
		t.Errorf("it is %s", access)
	}
	if origin := d.dashboard(uuid, `(select string_agg(revision || ' ' || origin, ',' order by revision) from public.dashboard_revisions r where r.dashboard_id = d.id)`); origin != "1 assistant" {
		t.Errorf("its versions are %s", origin)
	}
	// The kinds are the ones Add panel suggests, and the settings the platform's.
	if panels := d.dashboard(uuid, `select string_agg((w->>'type') || ' ' || coalesce(w->'config'->>'bucket', '-') || ' ' || (w->'config'->'sources'->0->>'color'), ', ' order by at) from jsonb_array_elements(d.widgets) with ordinality x(w, at)`); panels != "timeseries - #3987e5, consumption 1d #3987e5, status - #3987e5" {
		t.Errorf("its panels are %s", panels)
	}
	if places := d.dashboard(uuid, `select string_agg((l->>'x') || ':' || (l->>'y'), ' ' order by at) from jsonb_array_elements(d.layouts->'lg') with ordinality x(l, at)`); places != "0:0 6:0 0:12" {
		t.Errorf("its panels are at %s", places)
	}
	// Without a period it opens as the portal's own do, and with one on that.
	if opens := d.dashboard(uuid, `d.defaults->'range'->>'preset'`); opens != "6h" {
		t.Errorf("it opens on %s", opens)
	}
	event := d.provider.events(d.reply, "dashboard")
	if !strings.Contains(event, uuid) || !strings.Contains(event, `"created": true`) && !strings.Contains(event, `"created":true`) {
		t.Errorf("the portal was told %s", event)
	}
	shown := d.shown()
	kept := shown.Proposals[0]
	if len(shown.Proposals) != 1 || kept.Section != "dashboard_change" || kept.Status != "applied" || kept.Result["dashboard_uuid"] != uuid || kept.Result["created"] != true ||
		kept.Changes.LeftOut[0] != "The 23 % difference between the days" || len(kept.Changes.Panels) != 3 {
		t.Errorf("the conversation keeps %+v", kept)
	}
	if len(shown.Subjects) != 2 || shown.Subjects[1].Kind != "dashboard" || shown.Subjects[1].Target.UUID != uuid || shown.Subjects[1].ID != kept.SubjectID {
		t.Errorf("the conversation works on %+v", shown.Subjects)
	}
	if work, _ := json.Marshal(d.provider.added(0)["work"]); strings.Contains(string(work), uuid) {
		t.Errorf("the first message was told %s", work)
	}

	// A change to it is saved too, and what it does not name stays.
	read := d.calls("get_dashboard", map[string]any{"dashboard_uuid": uuid})
	if work, _ := json.Marshal(d.provider.added(0)["work"]); !strings.Contains(string(work), `"last_change":"saved"`) || !strings.Contains(string(work), uuid) {
		t.Errorf("the next message was told %s", work)
	}
	if !read.Data.MayEdit || read.Data.Others.Everyone || read.Data.Others.People != 0 || len(read.Data.Panels) != 3 || read.Data.Panels[0].Readings[0]["reading"] != "Pressure" {
		t.Fatalf("it reads as %+v", read)
	}
	exec(t, d.client, `update public.dashboards set widgets = jsonb_set(widgets, '{0,config,sources,0,color}', '"#123456"') where uuid = ?::uuid`, uuid)
	changed := d.saves(map[string]any{"dashboard_uuid": uuid, "revision": 1, "remove_panels": []any{read.Data.Panels[2].ID},
		"panels": []any{panelOf("Pressure now", map[string]any{"panel_id": read.Data.Panels[0].ID, "type": "gauge"}), panelOf("Remarks", nil, remark)}})
	if !changed.Data.Saved || changed.Data.Created || changed.Data.Dashboard.Revision != 2 || len(changed.Data.Changes) != 3 {
		t.Fatalf("the change answered %+v", changed)
	}
	if panels := d.dashboard(uuid, `select string_agg((w->>'type') || ' ' || (w->>'title') || ' ' || (w->'config'->'sources'->0->>'color'), ', ' order by at) from jsonb_array_elements(d.widgets) with ordinality x(w, at)`); panels != "gauge Pressure now #123456, consumption Energy by day #3987e5, table Remarks #3987e5" {
		t.Errorf("its panels are %s", panels)
	}
	if access := d.dashboard(uuid, `d.access`); access != "restricted" {
		t.Errorf("the change made it %s", access)
	}
	// The change is undone as any version is.
	answers(t, d.browser.Send(http.MethodPost, strings.TrimSuffix(acmeTalks, "/assistant/conversations")+"/dashboards/"+uuid+"/revisions/1/restore", map[string]any{"revision": 2}, nil), http.StatusOK)

	// Someone saved meanwhile.
	late := d.saves(map[string]any{"dashboard_uuid": uuid, "revision": 2, "name": "Late"})
	if late.Code != "conflict" || !strings.Contains(late.Error, "revision 3") || d.dashboard(uuid, `d.name`) != "Pump room" {
		t.Errorf("a late change answered %+v", late)
	}

	week := d.saves(map[string]any{"name": "Last week", "period": "7d", "panels": []any{panelOf("Pressure over time", map[string]any{"type": "timeseries"}, pressure)}})
	if opens := d.dashboard(week.Data.Dashboard.UUID, `(d.defaults->'range'->>'preset') || ' ' || (d.defaults->>'timezone')`); opens != "7d browser" {
		t.Errorf("the one with a period opens on %s", opens)
	}
	if refused := d.saves(map[string]any{"dashboard_uuid": week.Data.Dashboard.UUID, "revision": 1, "period": "30d"}); refused.Code != "invalid_input" || len(refused.Details["period"]) != 1 {
		t.Errorf("another period for a saved one answered %+v", refused)
	}
}

func Test_assistant_refuses_a_dashboard_that_misleads(t *testing.T) {
	d := dashboardTalk(t)
	before := value[int](t, d.client, `select count(*)::int from public.dashboards`)
	for name, one := range map[string]struct {
		with  map[string]any
		field string
	}{
		"nothing said of what is left out": {map[string]any{"name": "A", "panels": []any{panelOf("P", nil, pressure)}, "left_out": nil}, "left_out"},
		"a kind that cannot show it":       {map[string]any{"name": "A", "panels": []any{panelOf("P", map[string]any{"type": "state_history"}, pressure)}}, "panels.0.type"},
		"two units on one chart":           {map[string]any{"name": "A", "panels": []any{panelOf("P", map[string]any{"type": "timeseries"}, pressure, temperature)}}, "panels.0.type"},
		"a figure in a title":              {map[string]any{"name": "A", "panels": []any{panelOf("Pressure above 8 kPa", nil, pressure)}}, "panels.0.title"},
		"a figure in the name":             {map[string]any{"name": "Saves 23 %", "panels": []any{panelOf("P", nil, pressure)}}, "name"},
		"a device of someone else's":       {map[string]any{"name": "A", "panels": []any{map[string]any{"title": "P", "readings": []any{map[string]any{"device_uuid": harbourMtr, "parameter_uuid": pressure}}}}}, "panels.0.readings.0"},
		"a panel without readings":         {map[string]any{"name": "A", "panels": []any{panelOf("P", nil)}}, "panels.0.readings"},
		"nothing at all":                   {map[string]any{"name": "A"}, "panels"},
		"a panel there is not":             {map[string]any{"name": "A", "panels": []any{panelOf("P", map[string]any{"panel_id": "nope"}, pressure)}}, "panels.0.panel_id"},
		"no name":                          {map[string]any{"panels": []any{panelOf("P", nil, pressure)}}, "name"},
	} {
		answer := d.saves(one.with)
		if answer.Code != "invalid_input" || len(answer.Details[one.field]) == 0 {
			t.Errorf("%s answered %+v", name, answer)
		}
	}
	if after := value[int](t, d.client, `select count(*)::int from public.dashboards`); after != before {
		t.Errorf("%d dashboards were made", after-before)
	}
	if kept := d.shown().Proposals; len(kept) != 0 {
		t.Errorf("the conversation keeps %+v", kept)
	}
}

func Test_assistant_asks_before_it_changes_what_others_see(t *testing.T) {
	d := dashboardTalk(t)
	name := d.dashboard(board, `d.name`)
	revision := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	change := func(title string) toolSaid {
		return d.saves(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": []any{panelOf(title, nil, energyUsed)}})
	}
	asked := change("Energy")
	if asked.Data.Saved || !asked.Data.NeedsConfirmation || !asked.Data.Others.Everyone || asked.Data.Replaced {
		t.Fatalf("it answered %+v", asked)
	}
	if now := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board); now != revision {
		t.Fatalf("it is saved before anyone confirmed: version %d", now)
	}
	if asked = change("Energy used"); !asked.Data.Replaced {
		t.Errorf("the second change answered %+v", asked)
	}
	shown := d.shown()
	first, second := shown.Proposals[0], shown.Proposals[1]
	if len(shown.Proposals) != 2 || first.Status != "superseded" || second.Status != "pending" || second.Changes.Audience == nil || !second.Changes.Audience.Everyone || *second.Revision != revision {
		t.Fatalf("the conversation keeps %+v", shown.Proposals)
	}
	answers(t, d.decides(first, "approve"), http.StatusConflict)
	stale := second
	stale.ContentHash = first.ContentHash
	answers(t, d.decides(stale, "approve"), http.StatusConflict)

	for range 2 {
		// The same decision twice saves once.
		res := d.decides(second, "approve")
		answers(t, res, http.StatusOK)
		if !strings.Contains(res.Body, `"dashboard_uuid":"`+board+`"`) || !strings.Contains(res.Body, `"run":null`) {
			t.Errorf("the decision answered %s", res.Body)
		}
	}
	if saved := d.dashboard(board, `d.revision || ' ' || d.access || ' ' || d.name || ' ' || (select origin from public.dashboard_revisions r where r.dashboard_id = d.id order by revision desc limit 1) || ' ' || jsonb_array_length(d.widgets)`); saved != string(rune('0'+revision+1))+" organization "+name+" assistant 2" {
		t.Errorf("it is %s", saved)
	}
	revision++

	// Dismissed, it is not saved, and the next message says so.
	change("Not this")
	answers(t, d.decides(d.latest(), "reject"), http.StatusOK)
	d.calls("list_dashboards", map[string]any{"search": name})
	if work, _ := json.Marshal(d.provider.added(0)["work"]); !strings.Contains(string(work), "dismissed by the person") {
		t.Errorf("the next message was told %s", work)
	}

	// The dashboard moved on, or others can open it than the person was told of.
	for _, moves := range []string{`update public.dashboards set revision = revision + 1 where uuid = ?::uuid`, `update public.dashboards set access = 'restricted' where uuid = ?::uuid`} {
		change("Energy again")
		waiting := d.latest()
		exec(t, d.client, moves, board)
		answers(t, d.decides(waiting, "approve"), http.StatusConflict)
		if now := d.latest(); now.ID != waiting.ID || now.Status != "superseded" {
			t.Errorf("after %s the change is %+v", moves, now)
		}
		exec(t, d.client, `update public.dashboards set access = 'organization' where uuid = ?::uuid`, board)
		revision = value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	}

	// Shared with one person and one role, it names both to the person and counts them for
	// the provider.
	exec(t, d.client, `update public.dashboards set access = 'restricted', created_by = (select id from public.users where email = 'admin@example.test') where uuid = ?::uuid`, board)
	exec(t, d.client, `delete from public.dashboard_shares where dashboard_id = (select id from public.dashboards where uuid = ?::uuid)`, board)
	exec(t, d.client, `insert into public.dashboard_shares (dashboard_id, user_id, role_id, level, created_at, updated_at)
		select d.id, u.id, null, 'view', now(), now() from public.dashboards d, public.users u where d.uuid = ?::uuid and u.email = 'viewer@example.test'`, board)
	exec(t, d.client, `insert into public.dashboard_shares (dashboard_id, user_id, role_id, level, created_at, updated_at)
		select d.id, null, r.id, 'view', now(), now() from public.dashboards d join public.roles r on r.organization_id = d.organization_id and r.name = 'moderator' where d.uuid = ?::uuid`, board)
	asked = change("Shared energy")
	who := value[string](t, d.client, `select name from public.users where email = 'viewer@example.test'`)
	if asked.Data.Others.People != 1 || asked.Data.Others.Roles != 1 || strings.Contains(d.provider.raw[1], who) {
		t.Errorf("it answered %+v", asked)
	}
	if audience := d.latest().Changes.Audience; audience.Everyone || len(audience.People) != 1 || audience.People[0] != who || len(audience.Roles) != 1 {
		t.Errorf("the person is told %+v", audience)
	}
}

func Test_assistant_gives_panels_to_the_open_editor(t *testing.T) {
	d := dashboardTalk(t)
	revision := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	d.page = map[string]any{"item": named("dashboard", board), "editing": true}
	given := d.saves(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": []any{panelOf("Energy", nil, energyUsed)}})
	if !given.Data.GivenToEditor || given.Data.Saved || given.Data.NeedsConfirmation {
		t.Fatalf("it answered %+v", given)
	}
	waiting := d.latest()
	if waiting.Section != "dashboard_panels" || waiting.Status != "pending" || len(waiting.Changes.Widgets) != 1 {
		t.Fatalf("it is given as %+v", waiting)
	}
	res := d.decides(waiting, "approve")
	answers(t, res, http.StatusOK)
	var taken struct {
		Data struct {
			Result struct{ Panels []map[string]any }
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &taken); err != nil || len(taken.Data.Result.Panels) != 1 || taken.Data.Result.Panels[0]["type"] != "consumption" || taken.Data.Result.Panels[0]["id"] == "" {
		t.Errorf("the editor is given %s", res.Body)
	}
	if now := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board); now != revision {
		t.Errorf("version %d is saved", now)
	}
	if refused := d.saves(map[string]any{"dashboard_uuid": board, "revision": revision, "name": "Other", "panels": []any{panelOf("Energy", nil, energyUsed)}}); refused.Code != "conflict" {
		t.Errorf("a new name answered %+v", refused)
	}
	// Another dashboard than the one being edited is saved as ever.
	if made := d.saves(map[string]any{"name": "Beside", "panels": []any{panelOf("Energy", nil, energyUsed)}}); !made.Data.Saved {
		t.Errorf("a new one answered %+v", made)
	}
}

func Test_assistant_saves_only_what_the_person_may(t *testing.T) {
	d := dashboardTalk(t)
	revision := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	d.browser = signedInPerson(t, d.client, "viewer@example.test")
	d.talk = talkTo(t, d.browser)
	panels := []any{panelOf("Energy", nil, energyUsed)}
	if made := d.saves(map[string]any{"name": "Mine", "panels": panels}); made.Code != "permission" {
		t.Errorf("without leave to create it answered %+v", made)
	}
	if read := d.calls("get_dashboard", map[string]any{"dashboard_uuid": board}); read.Data.MayEdit || read.Data.Revision != revision {
		t.Errorf("it reads as %+v", read)
	}
	if changed := d.saves(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": panels}); changed.Code != "permission" {
		t.Errorf("a change answered %+v", changed)
	}

	// A private copy instead, once they may create one.
	exec(t, d.client, `insert into public.role_has_permissions (permission_id, role_id)
		select p.id, r.id from public.permissions p, public.roles r where p.name = 'Dashboard.create' and p.guard_name = r.guard_name and r.name = 'member'
			and r.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	copied := d.saves(map[string]any{"copy_of": board, "name": "My board", "panels": panels})
	if !copied.Data.Saved || !copied.Data.Created {
		t.Fatalf("a copy answered %+v", copied)
	}
	uuid := copied.Data.Dashboard.UUID
	if is := d.dashboard(uuid, `d.access || ' ' || jsonb_array_length(d.widgets) || ' ' || jsonb_array_length(d.layouts->'lg') || ' ' || (select count(*) from public.dashboard_shares s where s.dashboard_id = d.id)`); is != "restricted 2 2 0" {
		t.Errorf("the copy is %s", is)
	}

	// Closed to them later, the conversation keeps its place and says nothing of it.
	exec(t, d.client, `update public.dashboards set created_by = (select id from public.users where email = 'admin@example.test') where uuid = ?::uuid`, uuid)
	res := d.browser.Send(http.MethodGet, acmeTalks+"/"+d.talk, nil, nil)
	answers(t, res, http.StatusOK)
	if !strings.Contains(res.Body, `"kind":"dashboard","target":null,"removed":false,"allowed":false`) || strings.Contains(res.Body, uuid) {
		t.Errorf("the conversation shows %s", res.Body)
	}
	d.calls("list_dashboards", map[string]any{})
	if work, _ := json.Marshal(d.provider.added(0)["work"]); strings.Contains(string(work), uuid) {
		t.Errorf("the provider is told %s", work)
	}
}

func Test_assistant_counts_what_no_panel_does(t *testing.T) {
	d := dashboardTalk(t)
	unmet := map[string]any{"category": "ranking", "title": "Rank the meters", "body": "I want the ten that use most."}
	d.calls("record_unmet", unmet)
	d.calls("record_unmet", unmet)
	reply := ask(t, d.browser, d.talk, "Again, twice", nil)
	d.provider.writes(reply, said{calls: []called{{"record_unmet", unmet}, {"record_unmet", unmet}}, in: 10, out: 5}, said{text: "Noted. [guide:none]", in: 10, out: 5})
	if refused := d.calls("record_unmet", map[string]any{"category": "wishes", "title": "A", "body": "B"}); refused.Code != "invalid_input" {
		t.Errorf("another category answered %+v", refused)
	}
	if counted := value[string](t, d.client, `select string_agg(category || ' ' || count, ',') from public.assistant_unmet_requests`); counted != "ranking 3" {
		t.Errorf("it is counted as %s", counted)
	}
	if runs := d.shown().Runs; runs[0].FeatureRequest["title"] != "Rank the meters" || runs[0].FeatureRequest["category"] != "ranking" || runs[3].FeatureRequest != nil {
		t.Errorf("the person is offered %+v", runs)
	}
}
