package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Many devices placed, moved or taken out of the hierarchy at once: reviewed first, then
// all of them or none.

type placementChange struct {
	Data struct {
		Entity                            *struct{ Path string }
		Placed, Moved, Removed, Unchanged int
		ChangingSite                      int `json:"devices_changing_site"`
		ChangingTimezone                  int `json:"devices_changing_timezone"`
		Timezone                          string
		Renamed                           []struct{ Name, Example string }
		Refused                           []struct{ Name, Reason string }
		Applications                      []struct {
			Name         string
			Gains, Loses int
		}
	}
}

func placeMany(t *testing.T, person *tests.Browser, path string, entity any, devices ...string) (int, placementChange, string) {
	t.Helper()
	res := person.Send(http.MethodPost, acmeManagedPath+"/device-placements"+path, map[string]any{"entity_uuid": entity, "device_uuids": devices}, nil)
	var change placementChange
	_ = json.Unmarshal([]byte(res.Body), &change)

	return res.Status, change, res.Body
}

// anchorsPlaced gives the recorded devices the placement behind the place they have.
const anchorsPlaced = `insert into public.entity_placements (uuid, organization_id, device_id, entity_id) select gen_random_uuid(), organization_id, id, entity_id
	from public.devices where organization_id = 1 and entity_id is not null and lifecycle <> 'archived' order by id`

func Test_v1_organizations_devicePlacements_PlacesMovesAndTakesOut(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	exec(t, client, anchorsPlaced)
	manager := signedInPerson(t, client, "admin@example.test")
	hall, annex := entityNamed(t, client, "PackagingHall"), entityNamed(t, client, "Annex")
	valve, fan, pump, meter := deviceCoded(t, client, "valve-05"), deviceCoded(t, client, "fan-06"), deviceCoded(t, client, "pump-02"), deviceCoded(t, client, "meter-03")
	places := func() string {
		t.Helper()

		return value[string](t, client, `select string_agg(d.code || '=' || coalesce(e.path, '-') || '/' || coalesce(s.path, '-'), ' ' order by d.code) from public.devices d
			left join public.entities e on e.id = d.entity_id left join public.entities s on s.id = d.site_id
			where d.organization_id = 1 and d.code in ('valve-05', 'fan-06', 'pump-02', 'meter-03')`)
	}
	before := places()

	status, review, body := placeMany(t, manager, "/review", annex, valve, fan, pump, meter)
	if status != http.StatusOK {
		t.Fatalf("the review answered %d %s", status, body)
	}
	got := review.Data
	if got.Entity == nil || got.Entity.Path != "Annex" || got.Placed != 2 || got.Moved != 1 || got.Unchanged != 1 || got.Removed != 0 {
		t.Errorf("the review says %s", body)
	}
	// The unplaced ones were in the organization's zone, UTC, as the annex is; the pump leaves Toronto's.
	if got.ChangingSite != 3 || got.ChangingTimezone != 1 || got.Timezone != "UTC" {
		t.Errorf("the review's sites and zones: %s", body)
	}
	if len(got.Applications) != 1 || got.Applications[0].Loses != 1 || got.Applications[0].Gains != 0 {
		t.Errorf("the review's applications: %s", body)
	}
	if now := places(); now != before {
		t.Errorf("a review changed %s to %s", before, now)
	}

	if status, change, body := placeMany(t, manager, "", annex, valve, fan, pump, meter); status != http.StatusOK || change.Data.Placed != 2 || change.Data.Moved != 1 {
		t.Fatalf("the change answered %d %s", status, body)
	}
	if now := places(); now != "fan-06=Annex/Annex meter-03=Annex/Annex pump-02=Annex/Annex valve-05=Annex/Annex" {
		t.Errorf("the devices are at %s", now)
	}
	history := value[string](t, client, `select string_agg(e.path || ':' || coalesce(p.end_reason, 'open'), ' ' order by p.id) from public.entity_placements p
		join public.entities e on e.id = p.entity_id where p.device_id = 2`)
	if history != "PackagingHall:moved Annex:open" {
		t.Errorf("the pump's history is %s", history)
	}
	if logged := value[int64](t, client, `select count(*) from public.activity_log where event = 'device.placed'`); logged != 3 {
		t.Errorf("%d placements were logged", logged)
	}

	// Asked again, nothing changes.
	if status, change, body := placeMany(t, manager, "", annex, valve, fan); status != http.StatusOK || change.Data.Unchanged != 2 {
		t.Errorf("the same change again answered %d %s", status, body)
	}
	if rows := value[int64](t, client, `select count(*) from public.entity_placements where device_id in (5, 6)`); rows != 2 {
		t.Errorf("the same change again left %d placements", rows)
	}

	// Taken out, the site goes too; one that was nowhere stays so.
	lost := deviceCoded(t, client, "lost-15")
	if status, change, body := placeMany(t, manager, "", nil, valve, pump, lost); status != http.StatusOK || change.Data.Removed != 2 || change.Data.Unchanged != 1 || change.Data.Entity != nil {
		t.Fatalf("taking out answered %d %s", status, body)
	}
	if now := places(); now != "fan-06=Annex/Annex meter-03=Annex/Annex pump-02=-/- valve-05=-/-" {
		t.Errorf("the devices are at %s", now)
	}
	if logged := value[int64](t, client, `select count(*) from public.activity_log where event = 'device.unplaced'`); logged != 2 {
		t.Errorf("%d devices taken out were logged", logged)
	}
	if status, change, body := placeMany(t, manager, "/review", hall, valve); status != http.StatusOK || len(change.Data.Applications) != 1 || change.Data.Applications[0].Gains != 1 {
		t.Errorf("the hall's application: %d %s", status, body)
	}
}

// Devices with the same readings go to one place under their own names; the one whose
// names nothing contests keeps them.
func Test_v1_organizations_devicePlacements_NamesContestedPoints(t *testing.T) {
	client := tests.New(t)
	client.Freeze()
	manager := signedInPerson(t, client, "admin@example.test")
	annex := entityNamed(t, client, "Annex")
	at := time.Now().UTC()
	valve, fan, ahu, vav := deviceCoded(t, client, "valve-05"), deviceCoded(t, client, "fan-06"), deviceCoded(t, client, "ahu-12"), deviceCoded(t, client, "vav-11")
	configured(t, client, valve, at, "energy", "temperature")
	configured(t, client, fan, at, "energy")
	configured(t, client, ahu, at, "pressure")
	configured(t, client, vav, at, "energy")
	// Two devices of one name: the second goes by its code.
	exec(t, client, `update public.devices set name = 'Fan 06' where code = 'vav-11'`)

	status, change, body := placeMany(t, manager, "", annex, valve, fan, ahu, vav)
	if status != http.StatusOK || change.Data.Placed != 4 {
		t.Fatalf("the change answered %d %s", status, body)
	}
	var renamed []string
	for _, one := range change.Data.Renamed {
		renamed = append(renamed, one.Name+"="+one.Example)
	}
	if got := strings.Join(renamed, " "); got != "Valve 05=Valve05.energy Fan 06=Fan06.energy Fan 06=vav-11.energy" {
		t.Errorf("the renamed are %s", got)
	}
	res := manager.Send(http.MethodGet, acmeManagedPath+"/entities/"+annex+"/points", nil, nil)
	var points struct {
		Data []struct {
			Path, State string
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &points); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, point := range points.Data {
		found[point.Path] = point.State
	}
	for _, path := range []string{"Annex/Valve05.energy", "Annex/Valve05.temperature", "Annex/Fan06.energy", "Annex/vav-11.energy", "Annex/pressure"} {
		if found[path] != "placed" {
			t.Errorf("%s is %q among %v", path, found[path], found)
		}
	}

	// A device that arrives later leaves the names there alone, and a moved one takes its own along.
	exec(t, client, `update public.devices set name = 'Late' where code = 'odd-13'`)
	odd := deviceCoded(t, client, "odd-13")
	configured(t, client, odd, at, "pressure")
	if status, change, body := placeMany(t, manager, "", annex, odd); status != http.StatusOK || len(change.Data.Renamed) != 1 || change.Data.Renamed[0].Example != "Late.pressure" {
		t.Errorf("a late device answered %d %s", status, body)
	}
	hall := entityNamed(t, client, "PackagingHall")
	if status, change, body := placeMany(t, manager, "", hall, valve); status != http.StatusOK || len(change.Data.Renamed) != 0 {
		t.Errorf("a move with its own names answered %d %s", status, body)
	}
	if names := value[string](t, client, `select leaf_names::text from public.entity_placements where device_id = 5 and ended_at is null`); !strings.Contains(names, "Valve05.temperature") {
		t.Errorf("the moved valve's names are %s", names)
	}
}

func Test_v1_organizations_devicePlacements_RefusesTheWholeChange(t *testing.T) {
	client := tests.New(t)
	manager := signedInPerson(t, client, "admin@example.test")
	annex, valve, old := entityNamed(t, client, "Annex"), deviceCoded(t, client, "valve-05"), deviceCoded(t, client, "old-07")
	placements := func() int64 {
		return value[int64](t, client, `select count(*) from public.entity_placements`)
	}
	before := placements()

	if status, change, body := placeMany(t, manager, "/review", annex, valve, old); status != http.StatusOK || change.Data.Placed != 1 ||
		len(change.Data.Refused) != 1 || change.Data.Refused[0].Reason != "Archived devices are read-only." {
		t.Errorf("the review of an archived device answered %d %s", status, body)
	}
	foreign := value[string](t, client, `select uuid::text from public.devices where organization_id = 2 order by id limit 1`)
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	exec(t, client, `update public.entity_types set accepts_devices = false where organization_id = 1 and key = 'site'`)
	if status, _, body := placeMany(t, manager, "", annex, valve); status != http.StatusUnprocessableEntity || !strings.Contains(body, "Devices cannot be placed on a Site.") {
		t.Errorf("a place that takes no devices answered %d %s", status, body)
	}
	exec(t, client, `update public.entity_types set accepts_devices = true where organization_id = 1 and key = 'site'`)
	for name, refused := range map[string]struct {
		entity  any
		devices []string
		says    string
	}{
		"an archived device":            {annex, []string{valve, old}, "Old 07: Archived devices are read-only."},
		"another organization's device": {annex, []string{valve, foreign}, "Choose devices of this organization."},
		"an unknown place":              {foreign, []string{valve}, "Choose a place in this organization."},
		"no device":                     {annex, []string{}, "device_uuids"},
		"a device twice":                {annex, []string{valve, valve}, "device_uuids.1"},
		"too many":                      {annex, many, "Place at most 500 devices at a time."},
	} {
		if status, _, body := placeMany(t, manager, "", refused.entity, refused.devices...); status != http.StatusUnprocessableEntity || !strings.Contains(body, refused.says) {
			t.Errorf("%s answered %d %s", name, status, body)
		}
	}
	if status, _, body := placeMany(t, manager, "/review", foreign, valve); status != http.StatusUnprocessableEntity {
		t.Errorf("the review of an unknown place answered %d %s", status, body)
	}
	if after := placements(); after != before {
		t.Errorf("the refused changes left %d placements, there were %d", after, before)
	}

	viewer := signedInPerson(t, client, "viewer@example.test")
	guest := tests.NewBrowser(t, client.Client)
	for _, path := range []string{"", "/review"} {
		if status, _, body := placeMany(t, viewer, path, annex, valve); status != http.StatusForbidden {
			t.Errorf("a viewer's change%s answered %d %s", path, status, body)
		}
		if status, _, body := placeMany(t, guest, path, annex, valve); status != http.StatusUnauthorized && status != 419 {
			t.Errorf("a guest's change%s answered %d %s", path, status, body)
		}
	}
}

// The list tells the devices with a place from those without.
func Test_v1_organizations_devices_FiltersByPlaced(t *testing.T) {
	client := tests.New(t)
	viewer := signedInPerson(t, client, "viewer@example.test")
	list := func(query string) (int, string) {
		t.Helper()
		res := viewer.Send(http.MethodGet, acmeManagedPath+"/devices?lifecycle=current&per_page=100&"+query, nil, nil)
		var body struct{ Data []struct{ Code string } }
		_ = json.Unmarshal([]byte(res.Body), &body)
		var codes []string
		for _, device := range body.Data {
			codes = append(codes, device.Code)
		}

		return res.Status, strings.Join(codes, " ")
	}
	if status, codes := list("placed=1"); status != http.StatusOK || codes != "meter-03 pump-01 pump-02" {
		t.Errorf("the placed answered %d %s", status, codes)
	}
	if status, codes := list("placed=0"); status != http.StatusOK || strings.Contains(codes, "pump-01") || !strings.Contains(codes, "valve-05") {
		t.Errorf("the unplaced answered %d %s", status, codes)
	}
	if status, _ := list("placed=maybe"); status != http.StatusUnprocessableEntity {
		t.Errorf("another word answered %d", status)
	}
}
