package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// A place's page shows the dashboards attached to it. Attaching one gives nobody access.
func Test_v1_organizations_entities_dashboards_AttachesListsAndDetaches(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, `insert into public.dashboards (uuid, organization_id, name, access, created_by, archived_at, created_at, updated_at) values
		('00000000-0000-4000-8000-0000000d0001', 1, 'Hall overview', 'organization', null, null, now(), now()),
		('00000000-0000-4000-8000-0000000d0002', 1, 'Managers only', 'restricted', null, null, now(), now()),
		('00000000-0000-4000-8000-0000000d0003', 1, 'Old overview', 'organization', null, now(), now(), now())`)
	const open, restricted, archived = "00000000-0000-4000-8000-0000000d0001", "00000000-0000-4000-8000-0000000d0002", "00000000-0000-4000-8000-0000000d0003"
	manager := signedInPerson(t, client, "admin@example.test")
	viewer := signedInPerson(t, client, "viewer@example.test")
	path := acmeManagedPath + "/entities/" + entityNamed(t, client, "PackagingHall") + "/dashboards"
	names := func(person *tests.Browser) string {
		t.Helper()
		res := person.Send(http.MethodGet, path, nil, nil)
		if res.Status != http.StatusOK {
			t.Fatalf("the list answered %d %s", res.Status, res.Body)
		}
		var list struct{ Data []struct{ Name string } }
		if err := json.Unmarshal([]byte(res.Body), &list); err != nil {
			t.Fatal(err)
		}
		found := []string{}
		for _, dashboard := range list.Data {
			found = append(found, dashboard.Name)
		}

		return strings.Join(found, ", ")
	}
	attach := func(person *tests.Browser, uuids ...string) int {
		t.Helper()

		return person.Send(http.MethodPost, path, map[string]any{"dashboard_uuids": uuids}, nil).Status
	}

	if got := attach(manager, restricted, open); got != http.StatusOK {
		t.Fatalf("attaching answered %d", got)
	}
	// Again changes nothing and records nothing.
	attach(manager, open)
	if got := names(manager); got != "Managers only, Hall overview" {
		t.Errorf("the manager sees %q", got)
	}
	if got := names(viewer); got != "Hall overview" {
		t.Errorf("the viewer sees %q", got)
	}
	if got := attach(viewer, open); got != http.StatusForbidden {
		t.Errorf("a viewer attaching answered %d", got)
	}
	if got := attach(manager, archived); got != http.StatusUnprocessableEntity {
		t.Errorf("attaching an archived dashboard answered %d", got)
	}

	if res := manager.Send(http.MethodGet, acmeManagedPath+"/dashboards/"+open+"/entities", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, `PackagingHall"`) {
		t.Errorf("the dashboard's places answered %d %s", res.Status, res.Body)
	}
	if res := viewer.Send(http.MethodDelete, path+"/"+open, nil, nil); res.Status != http.StatusForbidden {
		t.Errorf("a viewer detaching answered %d", res.Status)
	}
	if res := manager.Send(http.MethodDelete, path+"/"+restricted, nil, nil); res.Status != http.StatusNoContent {
		t.Errorf("detaching answered %d %s", res.Status, res.Body)
	}
	if got := names(manager); got != "Hall overview" {
		t.Errorf("after detaching the manager sees %q", got)
	}
	if got := value[int](t, client, `select count(*) from public.dashboards where uuid::text like '%0000000d0002'`); got != 1 {
		t.Error("detaching deleted the dashboard")
	}
}
