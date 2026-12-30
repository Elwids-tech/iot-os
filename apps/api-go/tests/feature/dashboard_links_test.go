package feature_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"app/tests"
)

const (
	linkedOpen   = "00000000-0000-4000-8000-0000000d0011"
	linkedClosed = "00000000-0000-4000-8000-0000000d0012"
	linkedHall   = "00000000-0000-4000-8000-0000000d0013"
)

// linkable adds dashboards to link to: one for everyone, one nobody shares, and one shown on
// the packaging hall.
const linkable = `insert into public.dashboards (uuid, organization_id, name, access, created_by, created_at, updated_at) values
	('` + linkedOpen + `', 1, 'Energy overview', 'organization', null, now(), now()),
	('` + linkedClosed + `', 1, 'Board room', 'restricted', null, now(), now()),
	('` + linkedHall + `', 1, 'Line speeds', 'organization', null, now(), now())`

// Every kind of panel keeps links to dashboards of the organization, each once.
func Test_v1_organizations_dashboards_KeepsLinks(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, linkable)
	manager := signedInPerson(t, client, "admin@example.test")
	path := acmeManagedPath + "/dashboards"
	document := func(links []any) map[string]any {
		board := noteDocument()
		board["widgets"].([]any)[0].(map[string]any)["config"].(map[string]any)["dashboard_links"] = links
		board["name"] = "Start"
		board["defaults"] = map[string]any{"range": map[string]any{"mode": "relative", "preset": "6h"}, "timezone": "browser", "refresh": 5}

		return board
	}
	type board struct {
		Data struct {
			UUID    string
			Widgets []struct {
				Config struct {
					Links []string `json:"dashboard_links"`
				}
			}
		}
	}
	saved := func(links ...any) []string {
		t.Helper()
		res := manager.Send(http.MethodPost, path, document(links), nil)
		if res.Status >= 300 {
			t.Fatalf("saving answered %d %s", res.Status, res.Body)
		}
		var got board
		if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
			t.Fatal(err)
		}

		return got.Data.Widgets[0].Config.Links
	}
	// One that is gone would keep whoever edits the panel next from saving.
	const gone = "00000000-0000-4000-8000-0000000dffff"
	if got := saved(linkedOpen, strings.ToUpper(linkedOpen), gone, linkedHall); !slices.Equal(got, []string{linkedOpen, linkedHall}) {
		t.Errorf("it keeps %v", got)
	}
	if got := saved(gone); got != nil {
		t.Errorf("a panel without links keeps %v", got)
	}
	for _, wrong := range [][]any{{"not a uuid"}, slices.Repeat([]any{linkedOpen}, 11)} {
		if res := manager.Send(http.MethodPost, path, document(wrong), nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("links %v answered %d", wrong, res.Status)
		}
	}
}

// A dashboard is found by the places that show it, by those who can open it.
func Test_v1_organizations_dashboard_places_NamesWhatThePersonCanOpen(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, linkable)
	manager, viewer := signedInPerson(t, client, "admin@example.test"), signedInPerson(t, client, "viewer@example.test")
	place := acmeManagedPath + "/entities/" + entityNamed(t, client, "PackagingHall") + "/dashboards"
	if res := manager.Send(http.MethodPost, place, map[string]any{"dashboard_uuids": []any{linkedClosed, linkedHall}}, nil); res.Status != http.StatusOK {
		t.Fatalf("attaching answered %d %s", res.Status, res.Body)
	}
	for person, want := range map[*tests.Browser]string{manager: linkedClosed + " " + linkedHall, viewer: linkedHall} {
		res := person.Send(http.MethodGet, acmeManagedPath+"/dashboard-places", nil, nil)
		var got struct {
			Data []struct {
				Dashboard  string `json:"dashboard_uuid"`
				Name, Path string
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &got); err != nil || res.Status != http.StatusOK {
			t.Fatalf("it answered %d %s", res.Status, res.Body)
		}
		var found []string
		for _, one := range got.Data {
			found = append(found, one.Dashboard)
			if !strings.HasSuffix(one.Path, "PackagingHall") {
				t.Errorf("a place is %+v", one)
			}
		}
		if strings.Join(found, " ") != want {
			t.Errorf("a person finds %v, not %s", found, want)
		}
	}
}

// The assistant links panels to other dashboards, and asks about links with a new one.
func Test_assistant_links_dashboards(t *testing.T) {
	d := dashboardTalk(t)
	exec(t, d.client, linkable)
	exec(t, d.client, `insert into public.entity_dashboards (entity_id, dashboard_id, created_at)
		select e.id, d.id, now() from public.entities e, public.dashboards d where e.organization_id = 1 and e.archived_at is null and d.uuid = '`+linkedHall+`' order by e.id limit 1`)
	links := func(panel map[string]any, uuids ...any) map[string]any {
		panel["links"] = uuids

		return panel
	}
	made := d.drafts(map[string]any{"name": "Pump room", "panels": []any{panelOf("Pressure", nil, pressure)}})
	if !made.Data.AskAboutLinks || made.Data.Linked != nil {
		t.Fatalf("a new draft answered %+v", made.Data)
	}
	draft, panel := made.Data.Dashboard.UUID, made.Data.Panels[0].ID

	// Found by its place, whatever it is called.
	path := value[string](t, d.client, `select e.name from public.entities e join public.entity_dashboards a on a.entity_id = e.id limit 1`)
	if found := d.calls("list_dashboards", map[string]any{"search": path}); len(found.Data.Dashboards) != 1 || found.Data.Dashboards[0].UUID != linkedHall || len(found.Data.Dashboards[0].Places) != 1 {
		t.Fatalf("searching the place %q found %+v", path, found.Data.Dashboards)
	}
	linked := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{links(map[string]any{"panel_id": panel}, linkedHall, linkedOpen)}})
	if linked.Data.AskAboutLinks || len(linked.Data.Linked) != 2 || len(linked.Data.Changes) != 1 || strings.Join(linked.Data.Changes[0].What, ",") != "links" {
		t.Fatalf("linking answered %+v", linked)
	}
	// They stay when the panel becomes another kind.
	if other := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{map[string]any{"panel_id": panel, "type": "gauge"}}}); len(other.Data.Linked) != 2 {
		t.Fatalf("another kind of panel answered %+v", other)
	}
	if none := d.drafts(map[string]any{"dashboard_uuid": draft, "panels": []any{links(map[string]any{"panel_id": panel}, "00000000-0000-4000-8000-0000000dffff")}}); none.Code != "invalid_input" {
		t.Errorf("a link to nothing answered %+v", none)
	}
	uuid := d.saved()
	if kept := d.dashboard(uuid, `(d.widgets->0->'config'->'dashboard_links')::text`); kept != `["`+linkedHall+`", "`+linkedOpen+`"]` {
		t.Errorf("it keeps %s", kept)
	}
	if self := d.drafts(map[string]any{"dashboard_uuid": uuid, "revision": 1, "panels": []any{links(map[string]any{"panel_id": panel}, uuid)}}); self.Code != "invalid_input" {
		t.Errorf("a link to itself answered %+v", self)
	}
	if removed := d.drafts(map[string]any{"dashboard_uuid": uuid, "revision": 1, "panels": []any{map[string]any{"panel_id": panel, "links": []any{}}}}); removed.Data.Linked != nil || removed.Error != "" {
		t.Errorf("taking the links away answered %+v", removed)
	}
}

// An agent outside the portal links only what the person can open.
func Test_agent_save_dashboard_links(t *testing.T) {
	client, keys := setupDrafting(t)
	exec(t, client, linkable)
	d := newDrafting(t, client, keys, "admin@example.test", "draft")
	save := func(uuid string) toolAnswer {
		document := noteDocument()
		document["widgets"].([]any)[0].(map[string]any)["config"].(map[string]any)["dashboard_links"] = []any{uuid}

		return d.call("save_dashboard", map[string]any{"name": "Hall note", "document": document})
	}
	if got := save(linkedOpen); got.failed {
		t.Errorf("a link answered %+v", got)
	}
	if got := save("00000000-0000-4000-8000-0000000dffff"); got.Error.Code != "invalid_input" {
		t.Errorf("a link to nothing answered %+v", got)
	}
}
