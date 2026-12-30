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

// Dashboards drafted in the conversation (spec 045 US5, ADR-069): the platform builds the
// document and checks it as a save is, and nothing is saved before the person says so.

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
	// reply is the latest reply's id, and says what the person writes, or "Please".
	reply, says string
}

func dashboardTalk(t *testing.T) *drafter {
	t.Helper()
	client, provider := scriptedTalks(t, nil)
	exec(t, client, recordedSQL(t, "boards.setup"))
	browser := signedInPerson(t, client, "admin@example.test")

	return &drafter{t: t, client: client, provider: provider, browser: browser, talk: talkTo(t, browser)}
}

type shownPanel struct {
	ID, Type, Title, Description, Text string
	Readings                           []map[string]any
	Settings                           map[string]any
	Place                              struct{ X, Y, Width, Height int }
	AutomationUUID                     string `json:"automation_uuid"`
	Devices                            []any
}

type toolSaid struct {
	Error, Code string
	Details     map[string][]string
	Data        struct {
		Saved, Discarded bool
		DraftWaits       bool `json:"draft_waits"`
		GivenToEditor    bool `json:"given_to_editor"`
		MayEdit          bool `json:"may_edit"`
		Dashboard        struct {
			UUID, Name string
			Revision   int
		}
		Others struct {
			Everyone bool `json:"everyone_in_the_organization"`
			People   int
			Roles    int
		} `json:"others_who_can_open_it"`
		LeftOut []string `json:"left_out"`
		Changes []struct {
			Change, ID, Type, Title string
			What                    []string
		}
		AlsoChanged  []string                      `json:"also_changed"`
		OwnRanges    []string                      `json:"ranges_the_person_did_not_give"`
		OutsideScale []string                      `json:"ranges_outside_the_scale"`
		NotChanged   []struct{ Title, Why string } `json:"not_changed"`
		Panels       []shownPanel
		OpensWith    struct{ Range struct{ Preset string } } `json:"opens_with"`
		Items        []struct{ UUID, Name string }
		Revision     int
		Dashboards   []struct {
			UUID, Name string
			Places     []string
		}
		AskAboutLinks bool                          `json:"ask_about_links"`
		Linked        []struct{ UUID, Name string } `json:"linked_dashboards"`
	}
}

// calls has the assistant call one tool in a reply of its own, and is what it was answered.
func (d *drafter) calls(name string, with map[string]any) toolSaid {
	d.t.Helper()
	sent := map[string]any{}
	if d.page != nil {
		sent = pageWith(d.page)
	}
	says := "Please"
	if d.says != "" {
		says = d.says
	}
	reply := ask(d.t, d.browser, d.talk, says, sent)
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

func (d *drafter) drafts(with map[string]any) toolSaid {
	d.t.Helper()
	if _, given := with["left_out"]; !given {
		with["left_out"] = []any{}
	}

	return d.calls("draft_dashboard", with)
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
		Panels    []struct {
			Change, Title, Type string
			What                []string
		}
		Other    []string
		Document map[string]any
		Removed  []string
		Before   []map[string]any
		LeftOut  []string `json:"left_out"`
		Audience *struct {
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

// saved presses Save on the draft that waits, and is the dashboard's uuid.
func (d *drafter) saved() string {
	d.t.Helper()
	res := d.decides(d.latest(), "approve")
	answers(d.t, res, http.StatusOK)
	var got struct {
		Data struct {
			Result struct {
				UUID string `json:"dashboard_uuid"`
			}
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil || got.Data.Result.UUID == "" {
		d.t.Fatalf("saving answered %s", res.Body)
	}

	return got.Data.Result.UUID
}

func (d *drafter) boards() int {
	return value[int](d.t, d.client, `select count(*)::int from public.dashboards`)
}

func (d *drafter) dashboard(uuid, column string) string {
	d.t.Helper()

	return value[string](d.t, d.client, `select (`+column+`)::text from public.dashboards d where d.uuid = ?::uuid`, uuid)
}

func Test_assistant_drafts_a_dashboard(t *testing.T) {
	d := dashboardTalk(t)
	before := d.boards()
	made := d.drafts(map[string]any{"name": "Pump room", "left_out": []any{"The 23 % difference between the days"},
		"panels": []any{panelOf("Pressure and what it was", map[string]any{"type": "timeseries"}, pressure), panelOf("Energy by day", map[string]any{"settings": map[string]any{"bucket": "1d"}}, energyUsed), panelOf("Is it on?", nil, runningNow)}})
	if made.Data.Saved || !made.Data.DraftWaits || len(made.Data.LeftOut) != 1 || len(made.Data.Changes) != 3 || len(made.Data.Panels) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	draft := made.Data.Dashboard.UUID
	if d.boards() != before {
		t.Fatal("it is saved before anyone said so")
	}
	shown := d.shown()
	kept := shown.Proposals[0]
	if len(shown.Proposals) != 1 || kept.Section != "dashboard_change" || kept.Status != "pending" || kept.SubjectID != draft || kept.Changes.Dashboard.UUID != "" ||
		kept.Changes.LeftOut[0] != "The 23 % difference between the days" || len(kept.Changes.Panels) != 3 || len(kept.Changes.Document["widgets"].([]any)) != 3 || kept.Changes.Document["layouts"] == nil {
		t.Errorf("the conversation keeps %+v", kept)
	}
	if work, _ := json.Marshal(d.provider.added(0)["work"]); strings.Contains(string(work), draft) {
		t.Errorf("the first message was told %s", work)
	}

	// The next change goes onto the draft, by the id it has, and what it does not name stays.
	read := d.calls("get_dashboard", map[string]any{"dashboard_uuid": draft})
	if work, _ := json.Marshal(d.provider.added(0)["work"]); !strings.Contains(string(work), "a draft that waits") || !strings.Contains(string(work), draft) || !strings.Contains(string(work), `"name":"Pump room"`) {
		t.Errorf("the next message was told %s", work)
	}
	if !read.Data.MayEdit || !read.Data.DraftWaits || len(read.Data.Panels) != 3 || read.Data.Panels[0].Readings[0]["reading"] != "Pressure" || read.Data.Panels[1].Settings["bucket"] != "1d" {
		t.Fatalf("it reads as %+v", read)
	}
	next := d.drafts(map[string]any{"dashboard_uuid": draft, "period": "7d", "panels": []any{map[string]any{"panel_id": read.Data.Panels[2].ID, "title": "On or off"}}})
	if next.Data.Dashboard.UUID != draft || len(next.Data.Changes) != 1 || strings.Join(next.Data.Changes[0].What, ",") != "title" || strings.Join(next.Data.AlsoChanged, ",") != "period" {
		t.Fatalf("the next change answered %+v", next)
	}
	shown = d.shown()
	if len(shown.Proposals) != 2 || shown.Proposals[0].Status != "superseded" || shown.Proposals[0].Changes.Document != nil || shown.Proposals[1].Status != "pending" || len(shown.Proposals[1].Changes.Panels) != 3 {
		t.Fatalf("the conversation keeps %+v", shown.Proposals)
	}
	if same := d.drafts(map[string]any{"dashboard_uuid": draft, "period": "7d"}); same.Code != "conflict" || !strings.Contains(same.Error, "Nothing changes") {
		t.Errorf("the same again answered %+v", same)
	}

	// Discarded, it can be taken up again; saved, it is the person's alone.
	answers(t, d.decides(d.latest(), "reject"), http.StatusOK)
	d.drafts(map[string]any{"dashboard_uuid": draft, "name": "The pump room"})
	uuid := d.saved()
	if access := d.dashboard(uuid, `d.name || ' ' || d.access || ' ' || (select count(*) from public.dashboard_shares s where s.dashboard_id = d.id) || ' ' || (select email from public.users where id = d.created_by)`); access != "The pump room restricted 0 admin@example.test" {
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
	if opens := d.dashboard(uuid, `(d.defaults->'range'->>'preset') || ' ' || (d.defaults->>'timezone')`); opens != "7d browser" {
		t.Errorf("it opens on %s", opens)
	}
	shown = d.shown()
	if kept = shown.Proposals[len(shown.Proposals)-1]; kept.Status != "applied" || kept.Result["dashboard_uuid"] != uuid || kept.Result["created"] != true {
		t.Errorf("the conversation keeps %+v", kept)
	}
	if len(shown.Subjects) != 2 || shown.Subjects[1].Kind != "dashboard" || shown.Subjects[1].Target.UUID != uuid || shown.Subjects[1].ID != draft {
		t.Errorf("the conversation works on %+v", shown.Subjects)
	}

	// A change to the saved one is a draft too. It keeps the colours someone gave.
	exec(t, d.client, `update public.dashboards set widgets = jsonb_set(widgets, '{0,config,sources,0,color}', '"#123456"') where uuid = ?::uuid`, uuid)
	if early := d.drafts(map[string]any{"dashboard_uuid": uuid, "name": "Unread"}); early.Code != "invalid_input" || len(early.Details["revision"]) != 1 {
		t.Errorf("a change without a revision answered %+v", early)
	}
	changed := d.drafts(map[string]any{"dashboard_uuid": uuid, "revision": 1, "remove_panels": []any{read.Data.Panels[2].ID},
		"panels": []any{panelOf("Pressure now", map[string]any{"panel_id": read.Data.Panels[0].ID, "type": "gauge"}), panelOf("Remarks", nil, remark)}})
	if !changed.Data.DraftWaits || changed.Data.Dashboard.UUID != uuid || len(changed.Data.Changes) != 3 {
		t.Fatalf("the change answered %+v", changed)
	}
	// It goes on from its draft, for which no revision is needed.
	d.drafts(map[string]any{"dashboard_uuid": uuid, "tags": []any{"pumps"}, "folder": "Ground floor"})
	if kept = d.latest(); len(kept.Changes.Panels) != 3 || strings.Join(kept.Changes.Other, ",") != "folder,tags" || *kept.Revision != 1 {
		t.Errorf("the whole draft is %+v", kept)
	}
	d.saved()
	if panels := d.dashboard(uuid, `select string_agg((w->>'type') || ' ' || (w->>'title') || ' ' || (w->'config'->'sources'->0->>'color'), ', ' order by at) from jsonb_array_elements(d.widgets) with ordinality x(w, at)`); panels != "gauge Pressure now #123456, consumption Energy by day #3987e5, table Remarks #3987e5" {
		t.Errorf("its panels are %s", panels)
	}
	if access := d.dashboard(uuid, `d.access || ' ' || d.revision || ' ' || d.folder`); access != "restricted 2 Ground floor" {
		t.Errorf("the change made it %s", access)
	}
	// The change is undone as any version is.
	answers(t, d.browser.Send(http.MethodPost, strings.TrimSuffix(acmeTalks, "/assistant/conversations")+"/dashboards/"+uuid+"/revisions/1/restore", map[string]any{"revision": 2}, nil), http.StatusOK)
	// Someone saved meanwhile.
	late := d.drafts(map[string]any{"dashboard_uuid": uuid, "revision": 2, "name": "Late"})
	if late.Code != "conflict" || !strings.Contains(late.Error, "revision 3") || d.dashboard(uuid, `d.name`) != "The pump room" {
		t.Errorf("a late change answered %+v", late)
	}
	// Changed there and back, nothing waits to be saved.
	d.drafts(map[string]any{"dashboard_uuid": uuid, "revision": 3, "name": "Other"})
	if back := d.drafts(map[string]any{"dashboard_uuid": uuid, "name": "The pump room"}); back.Data.DraftWaits || back.Error != "" || d.latest().Status != "superseded" {
		t.Errorf("changed back it answered %+v", back)
	}
}

func Test_assistant_saves_a_draft_when_told_to(t *testing.T) {
	d := dashboardTalk(t)
	before := d.boards()
	panels := []any{panelOf("Pressure", nil, pressure)}
	reply := ask(t, d.browser, d.talk, "Make me one", nil)
	d.provider.writes(reply, said{calls: []called{{"draft_dashboard", map[string]any{"name": "Told", "panels": panels, "left_out": []any{}}}}, in: 10, out: 5},
		said{text: "A draft. [guide:none]", in: 10, out: 5})
	draft := d.latest().SubjectID
	saved := d.calls("decide_draft", map[string]any{"dashboard_uuid": draft, "decision": "save"})
	if !saved.Data.Saved || saved.Data.Dashboard.Revision != 1 || d.boards() != before+1 {
		t.Fatalf("saving answered %+v", saved)
	}
	uuid := saved.Data.Dashboard.UUID
	if event := d.provider.events(d.reply, "dashboard"); !strings.Contains(event, uuid) {
		t.Errorf("the portal was told %s", event)
	}
	if again := d.calls("decide_draft", map[string]any{"dashboard_uuid": uuid, "decision": "save"}); again.Code != "conflict" {
		t.Errorf("saving twice answered %+v", again)
	}
	// A draft made in the same reply is one the person has not seen.
	reply = ask(t, d.browser, d.talk, "Rename it and save", nil)
	d.provider.writes(reply, said{calls: []called{{"draft_dashboard", map[string]any{"dashboard_uuid": uuid, "revision": 1, "name": "Renamed"}}}, in: 10, out: 5},
		said{calls: []called{{"decide_draft", map[string]any{"dashboard_uuid": uuid, "decision": "save"}}}, in: 10, out: 5}, said{text: "A draft. [guide:none]", in: 10, out: 5})
	if d.dashboard(uuid, `d.name`) != "Told" || d.latest().Status != "pending" {
		t.Errorf("a draft nobody saw is saved")
	}
	if gone := d.calls("decide_draft", map[string]any{"dashboard_uuid": uuid, "decision": "discard"}); !gone.Data.Discarded || d.latest().Status != "dismissed" || d.dashboard(uuid, `d.name`) != "Told" {
		t.Errorf("discarding answered %+v", gone)
	}
	// What others can open takes the button.
	revision := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "name": "For all"})
	if shared := d.calls("decide_draft", map[string]any{"dashboard_uuid": board, "decision": "save"}); shared.Code != "conflict" || !strings.Contains(shared.Error, "Others can open") || d.latest().Status != "pending" {
		t.Errorf("saving a shared one answered %+v", shared)
	}
}

func ranged(ranges ...any) map[string]any {
	return map[string]any{"ranges": append([]any{}, ranges...)}
}

func band(from any, label, colour string) map[string]any {
	one := map[string]any{"label": label, "color": colour}
	if from != nil {
		one["from"] = from
	}

	return one
}

func Test_assistant_sets_everything_a_panel_has(t *testing.T) {
	d := dashboardTalk(t)
	d.says = "Colour them, critical above 80"
	comfort := ranged(band(nil, "Low", "warning"), band(40, "Good", "good"), band(80, "High", "critical"))
	made := d.drafts(map[string]any{"name": "All of it", "panels": []any{
		panelOf("Gauge", map[string]any{"type": "gauge", "settings": map[string]any{"min": 0, "max": 70, "range_labels": true}, "reading_settings": []any{comfort}}, pressure),
		panelOf("Number", map[string]any{"type": "status", "settings": map[string]any{"value_size": "xl", "color_mode": "background", "trend": false},
			"reading_settings": []any{map[string]any{"label": "Room", "decimals": 1, "color": "#ABCDEF", "ranges": comfort["ranges"]}}}, temperature),
		panelOf("Line", map[string]any{"type": "timeseries", "settings": map[string]any{"alert_limits": true}, "reading_settings": []any{comfort}}, pressure),
		panelOf("Rows", map[string]any{"type": "table", "reading_settings": []any{map[string]any{"parameter_uuid": pressure, "ranges": comfort["ranges"]}, map[string]any{"decimals": 2}}}, pressure, remark),
		panelOf("States", map[string]any{"type": "state_history", "reading_settings": []any{map[string]any{"state_colors": []any{map[string]any{"state": "on", "color": "good"}, map[string]any{"state": "off", "color": "critical"}}}}}, runningNow),
		map[string]any{"title": "Read me", "text": "Call the plumber.", "place": map[string]any{"x": 0, "y": 0, "width": 12, "height": 3}},
		map[string]any{"title": "Online?", "type": "device_health", "devices": []any{boardMeter}},
		map[string]any{"title": "Where", "type": "location", "devices": []any{boardMeter}, "settings": map[string]any{"show_trails": true, "trail_window": "24h"}},
	}})
	if made.Error != "" || len(made.Data.Panels) != 8 {
		t.Fatalf("it answered %+v", made)
	}
	gauge, number, rows, states, text := made.Data.Panels[0], made.Data.Panels[1], made.Data.Panels[3], made.Data.Panels[4], made.Data.Panels[5]
	if ranges, _ := json.Marshal(gauge.Readings[0]["ranges"]); string(ranges) != `[{"color":"warning","label":"Low"},{"color":"good","from":40,"label":"Good"},{"color":"critical","from":80,"label":"High"}]` {
		t.Errorf("the gauge has %s", ranges)
	}
	if number.Readings[0]["reading"] != "Room" || number.Readings[0]["color"] != "#abcdef" || number.Settings["value_size"] != "xl" || number.Settings["trend"] != false {
		t.Errorf("the number is %+v", number)
	}
	if rows.Readings[0]["ranges"] == nil || rows.Readings[1]["ranges"] != nil || rows.Readings[1]["decimals"] != nil {
		t.Errorf("the rows are %+v", rows)
	}
	if states.Readings[0]["state_colors"] == nil || text.Text != "Call the plumber." || text.Place.Width != 12 || text.Place.Y != 0 || gauge.Place.Y != 3 {
		t.Errorf("the others are %+v, %+v and %+v", states, text, gauge.Place)
	}
	// 40 is the assistant's own, 80 the person's; the gauge ends before it.
	if strings.Join(made.Data.OwnRanges, ",") != "Gauge,Number,Line,Rows" || strings.Join(made.Data.OutsideScale, ",") != "Gauge" {
		t.Errorf("it is told of %v and %v", made.Data.OwnRanges, made.Data.OutsideScale)
	}

	draft := made.Data.Dashboard.UUID
	ids := func(panels ...shownPanel) (list []any) {
		for _, one := range panels {
			list = append(list, one.ID)
		}

		return list
	}
	several := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_ids": ids(gauge, number, text), "reading_settings": []any{ranged(band(nil, "Fine", "good"), band(80, "High", "critical"))}}}})
	if len(several.Data.Changes) != 2 || strings.Join(several.Data.Changes[0].What, ",") != "ranges" || len(several.Data.NotChanged) != 1 || several.Data.NotChanged[0].Title != "Read me" || several.Data.OwnRanges != nil {
		t.Errorf("several at once answered %+v", several)
	}
	cleared := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": gauge.ID, "settings": map[string]any{"max": 100, "range_labels": false}, "reading_settings": []any{ranged()}}}})
	if len(cleared.Data.Changes) != 1 || strings.Join(cleared.Data.Changes[0].What, ",") != "range_labels,ranges,scale" || cleared.Data.Panels[0].Readings[0]["ranges"] != nil {
		t.Errorf("without ranges it is %+v", cleared)
	}
	for name, one := range map[string]struct {
		panel map[string]any
		field string
	}{
		"a setting of another kind":       {map[string]any{"panel_id": gauge.ID, "settings": map[string]any{"trend": true}}, "panels.0.settings.trend"},
		"a setting there is not":          {map[string]any{"panel_id": gauge.ID, "settings": map[string]any{"needle": "red"}}, "panels.0.settings.needle"},
		"ranges for a state":              {map[string]any{"panel_id": states.ID, "reading_settings": []any{comfort}}, "panels.0.reading_settings.0.ranges"},
		"a colour there is not":           {map[string]any{"panel_id": gauge.ID, "reading_settings": []any{map[string]any{"color": "mauve"}}}, "panels.0.reading_settings.0.color"},
		"a state there is not":            {map[string]any{"panel_id": states.ID, "reading_settings": []any{map[string]any{"state_colors": []any{map[string]any{"state": "half", "color": "good"}}}}}, "panels.0.reading_settings.0.state_colors"},
		"a reading it does not show":      {map[string]any{"panel_id": gauge.ID, "reading_settings": []any{map[string]any{"parameter_uuid": temperature, "decimals": 1}}}, "panels.0.reading_settings.0"},
		"readings for a text":             {panelOf("", map[string]any{"panel_id": text.ID}, pressure), "panels.0.readings"},
		"a place past the edge":           {map[string]any{"panel_id": gauge.ID, "place": map[string]any{"x": 8, "width": 6}}, "panels.0.place"},
		"a figure nobody gave, in a text": {map[string]any{"panel_id": text.ID, "text": "It is 21.5 °C now."}, "panels.0.text"},
		"ranges out of order or twice":    {map[string]any{"panel_id": gauge.ID, "reading_settings": []any{ranged(band(nil, "A", "good"), band(nil, "B", "critical"))}}, "panels.0.reading_settings.0.ranges"},
	} {
		if one.panel["title"] == "" {
			delete(one.panel, "title")
		}
		if refused := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{one.panel}}); refused.Code != "invalid_input" || len(refused.Details[one.field]) == 0 {
			t.Errorf("%s answered %+v", name, refused)
		}
	}
	// It is a dashboard the portal can save as it is.
	uuid := d.saved()
	if panels := d.dashboard(uuid, `jsonb_array_length(d.widgets) || ' ' || jsonb_array_length(d.layouts->'lg')`); panels != "8 8" {
		t.Errorf("it is saved with %s panels", panels)
	}
}

// What many meters used goes in one panel, and their bars add up (the assistant stopped at
// four counters).
func Test_assistant_adds_up_many_counters(t *testing.T) {
	d := dashboardTalk(t)
	meters := moreMeters(t, d.client, 31)
	used := func(meters []string) (readings []any) {
		for _, meter := range meters {
			readings = append(readings, map[string]any{"device_uuid": meter, "parameter_uuid": energyUsed})
		}

		return readings
	}
	made := d.drafts(map[string]any{"name": "Energy", "panels": []any{
		map[string]any{"title": "All meters", "type": "consumption", "readings": used(meters[:30]), "settings": map[string]any{"period": "today"}},
		map[string]any{"title": "Four meters", "type": "consumption", "readings": used(meters[:4])},
		map[string]any{"title": "Whatever fits", "readings": used(meters[:12])},
	}})
	if made.Error != "" || len(made.Data.Panels) != 3 {
		t.Fatalf("it answered %+v", made)
	}
	all, four, fits := made.Data.Panels[0], made.Data.Panels[1], made.Data.Panels[2]
	if len(all.Readings) != 30 || all.Settings["stacked"] != true || all.Settings["period"] != "today" {
		t.Errorf("thirty meters are %d readings with %+v", len(all.Readings), all.Settings)
	}
	if four.Settings["stacked"] != false {
		t.Errorf("four meters are drawn with %+v", four.Settings)
	}
	if fits.Type != "consumption" || fits.Settings["stacked"] != true {
		t.Errorf("twelve counters fit %s with %+v", fits.Type, fits.Settings)
	}

	draft := made.Data.Dashboard.UUID
	// More meters on a panel that compared a few make it add them up, unless told otherwise.
	more := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": four.ID, "readings": used(meters[:8])}}})
	if len(more.Data.Changes) != 1 || strings.Join(more.Data.Changes[0].What, ",") != "readings,stacked" {
		t.Errorf("eight meters answered %+v", more)
	}
	apart := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": four.ID, "settings": map[string]any{"stacked": false}}}})
	if len(apart.Data.Changes) != 1 || strings.Join(apart.Data.Changes[0].What, ",") != "stacked" {
		t.Errorf("side by side answered %+v", apart)
	}
	still := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": four.ID, "readings": used(meters[:9])}}})
	if len(still.Data.Changes) != 1 || strings.Join(still.Data.Changes[0].What, ",") != "readings" {
		t.Errorf("a ninth meter answered %+v", still)
	}
	many := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"title": "Too many", "type": "consumption", "readings": used(meters)}}})
	if many.Code != "invalid_input" {
		t.Errorf("31 meters answered %+v", many)
	}
	if stacked := d.dashboard(d.saved(), `d.widgets->0->'config'->>'stacked' || ' ' || coalesce(d.widgets->1->'config'->>'stacked', 'none')`); stacked != "true none" {
		t.Errorf("it is saved stacked %s", stacked)
	}
}

func Test_assistant_finds_items_by_name(t *testing.T) {
	d := dashboardTalk(t)
	for _, kind := range []string{"automation", "place", "profile", "data_source", "gateway", "geofence"} {
		if found := d.calls("find_items", map[string]any{"kind": kind}); found.Error != "" {
			t.Errorf("%s answered %+v", kind, found)
		}
	}
	if none := d.calls("find_items", map[string]any{"kind": "profile", "search": "%nothing_"}); len(none.Data.Items) != 0 {
		t.Errorf("a search for what is not there answered %+v", none)
	}
	if refused := d.calls("find_items", map[string]any{"kind": "person"}); refused.Code != "invalid_input" {
		t.Errorf("another kind answered %+v", refused)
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
		answer := d.drafts(one.with)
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
		return d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": []any{panelOf(title, nil, energyUsed)}})
	}
	asked := change("Energy")
	if asked.Data.Saved || !asked.Data.DraftWaits || !asked.Data.Others.Everyone {
		t.Fatalf("it answered %+v", asked)
	}
	if now := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board); now != revision {
		t.Fatalf("it is saved before anyone confirmed: version %d", now)
	}
	discard := func() { answers(t, d.decides(d.latest(), "reject"), http.StatusOK) }
	discard()
	change("Energy used")
	shown := d.shown()
	first, second := shown.Proposals[0], shown.Proposals[1]
	if len(shown.Proposals) != 2 || first.Status != "dismissed" || second.Status != "pending" || second.Changes.Audience == nil || !second.Changes.Audience.Everyone || *second.Revision != revision {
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
	if work, _ := json.Marshal(d.provider.added(0)["work"]); !strings.Contains(string(work), "discarded by the person") {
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
	given := d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": []any{panelOf("Energy", nil, energyUsed)}})
	if !given.Data.GivenToEditor || given.Data.Saved || given.Data.DraftWaits {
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
	if refused := d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "name": "Other", "panels": []any{panelOf("Energy", nil, energyUsed)}}); refused.Code != "conflict" {
		t.Errorf("a new name answered %+v", refused)
	}
	// Panels of the editor are changed and removed there too, with what they were.
	read := d.calls("get_dashboard", map[string]any{"dashboard_uuid": board})
	edited := d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": []any{map[string]any{"panel_id": read.Data.Panels[0].ID, "title": "Another title"}}})
	if waiting = d.latest(); !edited.Data.GivenToEditor || len(waiting.Changes.Widgets) != 1 || len(waiting.Changes.Before) != 1 || waiting.Changes.Before[0]["title"] == "Another title" {
		t.Errorf("a panel there is changed as %+v, %+v", edited, waiting)
	}
	d.drafts(map[string]any{"dashboard_uuid": board, "remove_panels": []any{read.Data.Panels[0].ID}})
	if waiting = d.latest(); len(waiting.Changes.Removed) != 1 || len(waiting.Changes.Widgets) != 0 {
		t.Errorf("a panel there is removed as %+v", waiting)
	}
	// Another dashboard than the one being edited is drafted as ever.
	if made := d.drafts(map[string]any{"name": "Beside", "panels": []any{panelOf("Energy", nil, energyUsed)}}); !made.Data.DraftWaits {
		t.Errorf("a new one answered %+v", made)
	}
}

func Test_assistant_drafts_only_what_the_person_may(t *testing.T) {
	d := dashboardTalk(t)
	revision := value[int](t, d.client, `select revision::int from public.dashboards where uuid = ?::uuid`, board)
	d.browser = signedInPerson(t, d.client, "viewer@example.test")
	d.talk = talkTo(t, d.browser)
	panels := []any{panelOf("Energy", nil, energyUsed)}
	if made := d.drafts(map[string]any{"name": "Mine", "panels": panels}); made.Code != "permission" {
		t.Errorf("without leave to create it answered %+v", made)
	}
	if read := d.calls("get_dashboard", map[string]any{"dashboard_uuid": board}); read.Data.MayEdit || read.Data.Revision != revision {
		t.Errorf("it reads as %+v", read)
	}
	if changed := d.drafts(map[string]any{"dashboard_uuid": board, "revision": revision, "panels": panels}); changed.Code != "permission" {
		t.Errorf("a change answered %+v", changed)
	}

	// A private copy instead, once they may create one.
	exec(t, d.client, `insert into public.role_has_permissions (permission_id, role_id)
		select p.id, r.id from public.permissions p, public.roles r where p.name = 'Dashboard.create' and p.guard_name = r.guard_name and r.name = 'member'
			and r.organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	copied := d.drafts(map[string]any{"copy_of": board, "name": "My board", "panels": panels})
	if !copied.Data.DraftWaits {
		t.Fatalf("a copy answered %+v", copied)
	}
	uuid := d.saved()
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

func Test_assistant_is_told_the_new_name_of_a_tool(t *testing.T) {
	d := dashboardTalk(t)
	reply := ask(t, d.browser, d.talk, "Again", nil)
	left := d.provider.writes(reply, said{calls: []called{{"save_dashboard", map[string]any{"name": "A"}}}, in: 10, out: 5}, said{text: "I see. [guide:none]", in: 10, out: 5})
	if results := d.provider.results(1); left.Status != "completed" || !strings.Contains(results[len(results)-1], "Use draft_dashboard") {
		t.Errorf("the old name answered %+v, %v", left, results)
	}
}
