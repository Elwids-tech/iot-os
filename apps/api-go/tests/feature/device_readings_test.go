package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"app/tests"
)

// The one reading that stands for a device in a list (spec 056, research R7). The recorded
// alerts 1, 11 and 12 are of an automation that watches the pressure of Pump 01, 3 of one
// that watches Pump 02 and Meter 03, and 5 is an offline alert of Pump 01.

const (
	mainTemperature = "00000000-0000-4000-8000-0000000d0001"
	mainPressure    = "00000000-0000-4000-8000-0000000d0002"
	mainRoute       = "00000000-0000-4000-8000-0000000d0003"
)

func Test_deviceReading_index(t *testing.T) {
	// What the runtime holds, by device; in the order of the parameters' UUIDs, as it answers.
	held := map[string][]string{}
	status, requests, asked := http.StatusOK, 0, ""
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		asked = r.URL.Query().Get("devices")
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK || r.URL.Path != "/internal/measurements/latest-batch" {
			w.WriteHeader(max(status, http.StatusBadRequest))
			fmt.Fprint(w, `{"message":"no"}`)

			return
		}
		devices := []string{}
		for _, device := range strings.Split(asked, ",") {
			devices = append(devices, fmt.Sprintf(`"%s":{"data":[%s],"presence":"online"}`, device, strings.Join(held[device], ",")))
		}
		fmt.Fprintf(w, `{"data":{%s}}`, strings.Join(devices, ","))
	}))
	t.Cleanup(runtime.Close)
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, strings.NewReplacer("00000000-0000-4000-8000-0000000a0p01", mainTemperature).Replace(recordedSQL(t, "alerts.api.setup")))
	device := func(name string) string {
		return value[string](t, client, `select uuid::text from public.devices where name = ?`, name)
	}
	pump, other, meter := device("Pump 01"), device("Pump 02"), device("Meter 03")
	// Pressure comes first in the profile and last in the runtime's order; a route has no one value.
	exec(t, client, `update public.device_profile_artifacts set definition = jsonb_build_object('parameters', jsonb_build_array(
		jsonb_build_object('uuid', '`+mainRoute+`', 'key', 'route', 'data_type', 'array'),
		jsonb_build_object('uuid', '`+mainPressure+`', 'key', 'pressure', 'data_type', 'number', 'display', jsonb_build_object('precision', 2)),
		jsonb_build_object('uuid', '`+mainTemperature+`', 'key', 'temperature', 'data_type', 'number')))`)
	exec(t, client, `insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
		select d.uuid, d.id, c.device_profile_artifact_id, 100, 'main', c.definition, now() from public.devices d, public.device_configurations c
		where d.uuid in (?, ?, ?) and c.uuid = '00000000-0000-4000-8000-0000000a0c01'`, pump, other, meter)
	exec(t, client, `update public.devices set applied_configuration_uuid = uuid, last_applied_configuration_uuid = uuid where uuid in (?, ?, ?)`, pump, other, meter)
	exec(t, client, `update public.automation_alerts set cleared_at = now() where kind = 'workflow'`)

	reading := func(parameter, key, rest string) string {
		return fmt.Sprintf(`{"parameter_uuid":"%s","key":"%s","label":"The %s","data_type":"number","unit":"bar","adapter_revision_uuid":"00000000-0000-4000-8000-0000000d0099",
			"diagnostic":"somebody else's","observed_at":"2026-01-10T08:20:00Z","received_at":"2026-01-10T08:20:01Z",%s}`, parameter, key, key, rest)
	}
	temperature := reading(mainTemperature, "temperature", `"value":21.5,"quality":"good"`)
	pressure := reading(mainPressure, "pressure", `"value":8.4,"quality":"good"`)
	route := reading(mainRoute, "route", `"value":[1,2],"quality":"good"`)
	held[pump], held[meter] = []string{temperature, pressure, route}, []string{temperature, route}

	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/device-readings"
	query := func(devices ...string) string { return "?" + url.Values{"devices[]": devices}.Encode() }
	guest, vik, nora := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test").AssertOK()
	nora.SignIn("nobody@example.test").AssertOK()
	guest.Send(http.MethodGet, path+query(pump), nil, nil).AssertStatus(http.StatusUnauthorized)
	nora.Send(http.MethodGet, path+query(pump), nil, nil).AssertStatus(http.StatusForbidden)
	vik.Send(http.MethodGet, strings.Replace(path, "/device-readings", "0/device-readings", 1)+query(pump), nil, nil).AssertStatus(http.StatusNotFound)
	tooMany := []string{}
	for i := range 101 {
		tooMany = append(tooMany, fmt.Sprintf("00000000-0000-4000-8000-%012d", i))
	}
	for _, refused := range []string{"", query(), query("one"), "?devices=" + pump, query(pump, pump), query(tooMany...)} {
		vik.Send(http.MethodGet, path+refused, nil, nil).AssertStatus(http.StatusUnprocessableEntity)
	}
	if requests != 0 {
		t.Errorf("a refused request asked the runtime %d times", requests)
	}

	type row struct {
		DeviceUUID string `json:"device_uuid"`
		Reading    map[string]any
		Alert      *struct{ UUID, Severity string }
	}
	read := func(devices ...string) (map[string]row, bool, string) {
		t.Helper()
		response := vik.Send(http.MethodGet, path+query(devices...), nil, nil)
		response.AssertOK()
		var answer struct {
			Data []row
			Meta struct {
				Available bool `json:"readings_available"`
			}
		}
		if err := json.Unmarshal([]byte(response.Body), &answer); err != nil {
			t.Fatal(err)
		}
		rows := map[string]row{}
		for _, one := range answer.Data {
			rows[one.DeviceUUID] = one
		}

		return rows, answer.Meta.Available, response.Body
	}
	is := func(what string, got row, key, alert string) {
		t.Helper()
		shown, by := "", ""
		if got.Reading != nil {
			shown = fmt.Sprint(got.Reading["key"])
		}
		if got.Alert != nil {
			by = got.Alert.UUID
		}
		if shown != key || by != alert {
			t.Errorf("%s: it shows %q because of %q, want %q because of %q", what, shown, by, key, alert)
		}
	}
	first := func(what, key, alert string) row {
		t.Helper()
		rows, _, _ := read(pump)
		is(what, rows[pump], key, alert)

		return rows[pump]
	}

	// A page of devices, one request: the profile's first that was reported, whatever its UUID.
	foreign := value[string](t, client, `select d.uuid::text from public.devices d join public.organizations o on o.id = d.organization_id where o.slug = 'harbour-shop' limit 1`)
	rows, available, body := read(pump, other, meter, foreign, "00000000-0000-4000-8000-00000000ffff")
	if len(rows) != 3 || !available || requests != 1 || strings.Contains(asked, foreign) {
		t.Errorf("it answers %d devices after %d requests, available %t", len(rows), requests, available)
	}
	is("the profile's first", rows[pump], "pressure", "")
	is("the first it reported", rows[meter], "temperature", "")
	is("never reported", rows[other], "", "")
	if got := fmt.Sprint(rows[pump].Reading); got != "map[data_type:number key:pressure label:The pressure observed_at:2026-01-10T08:20:00Z parameter_uuid:"+mainPressure+
		" precision:2 quality:good received_at:2026-01-10T08:20:01Z source_bad:false uncertain:false unit:bar value:8.4]" {
		t.Errorf("the reading is %s", got)
	}
	if rows[meter].Reading["precision"] != nil {
		t.Errorf("a profile that says no decimals gives %v", rows[meter].Reading["precision"])
	}
	// Nothing of the pipe a device is hosted on reaches the page (spec 031).
	if strings.Contains(body, "adapter_revision") || strings.Contains(body, "somebody else") {
		t.Errorf("the answer says more than the reading: %s", body)
	}

	// An open alert decides, until it clears; one raised while muted does not.
	open := func(alert, severity string) {
		t.Helper()
		exec(t, client, `update public.automation_alerts set cleared_at = null, severity = ? where uuid = ?`, severity, alert)
	}
	first("an offline alert watches nothing", "pressure", "")
	open(ownAlertNumbered("01"), "warning")
	first("an alert", "temperature", ownAlertNumbered("01"))
	exec(t, client, `update public.automation_alerts set acknowledged_at = now() where uuid = ?`, ownAlertNumbered("01"))
	first("an acknowledged alert", "temperature", ownAlertNumbered("01"))
	open(ownAlertNumbered("12"), "warning")
	first("the newest of two", "temperature", ownAlertNumbered("12"))
	open(ownAlertNumbered("01"), "critical")
	if got := first("the most severe of two", "temperature", ownAlertNumbered("01")); got.Alert != nil && got.Alert.Severity != "critical" {
		t.Errorf("its severity is %s", got.Alert.Severity)
	}
	// Muted from its automation (spec 047), until the mute ends.
	mute := func(since, until string) {
		t.Helper()
		exec(t, client, `update public.automation_workflows set alerts_muted_at = `+since+`, alerts_muted_until = `+until+`
			where id = (select automation_workflow_id from public.automation_alerts where uuid = ?)`, ownAlertNumbered("01"))
	}
	mute("now()", "null")
	first("a muted automation", "pressure", "")
	mute("now()", "now() + interval '1 hour'")
	first("an automation muted for an hour", "pressure", "")
	mute("now() - interval '2 hours'", "now() - interval '1 hour'")
	first("a mute that has ended", "temperature", ownAlertNumbered("01"))
	mute("null", "null")
	// Nothing clears the alert of an automation that was switched off or replaced.
	stop := func(reason string) {
		t.Helper()
		exec(t, client, `update public.automation_deployments set stopped_reason = `+reason+`
			where id = (select automation_deployment_id from public.automation_alerts where uuid = ?)`, ownAlertNumbered("01"))
	}
	stop("'superseded'")
	first("a stopped execution", "pressure", "")
	stop("null")
	first("the execution again", "temperature", ownAlertNumbered("01"))
	held[pump] = []string{pressure}
	first("an alert on a reading that is gone", "pressure", "")
	rows, _, _ = read(meter)
	is("another device's alert", rows[meter], "temperature", "")
	exec(t, client, `update public.automation_alerts set cleared_at = now() where kind = 'workflow'`)

	// A source without a valid value still has a first reading, and says so.
	for rest, want := range map[string]string{
		`"value":8.4,"quality":"stale"`:                     "pressure 8.4 stale false false",
		`"value":8.4,"quality":"stale","uncertain":true`:    "pressure 8.4 stale true false",
		`"value":8.4,"quality":"invalid","source_bad":true`: "pressure <nil> invalid false true",
		`"value":8.4,"quality":"inactive"`:                  "pressure 8.4 inactive false false",
		`"value":"open","quality":"good"`:                   "pressure open good false false",
		`"value":false,"quality":"good"`:                    "pressure false good false false",
		`"value":{"latitude":1},"quality":"good"`:           "temperature 21.5 good false false",
		// Never a valid value, and not because its source says so: the next one says more.
		`"value":null,"quality":"invalid"`:                                        "temperature 21.5 good false false",
		`"value":"AAEC","quality":"good","data_type":"bytes"`:                     "temperature 21.5 good false false",
		`"value":"2026-01-10T08:00:00Z","quality":"good","data_type":"timestamp"`: "temperature 21.5 good false false",
	} {
		held[pump] = []string{temperature, reading(mainPressure, "pressure", rest)}
		rows, _, _ := read(pump)
		r := rows[pump].Reading
		if got := fmt.Sprintf("%v %v %v %v %v", r["key"], r["value"], r["quality"], r["uncertain"], r["source_bad"]); got != want {
			t.Errorf("%s reads as %s, want %s", rest, got, want)
		}
	}

	held[pump] = []string{reading(mainPressure, "pressure", `"value":null,"quality":"invalid"`), route}
	if got := first("no valid value at all", "pressure", ""); got.Reading != nil && (got.Reading["value"] != nil || got.Reading["quality"] != "invalid") {
		t.Errorf("it reads as %v", got.Reading)
	}

	// Deactivated, it runs no configuration: the profile it last ran still orders its readings.
	held[pump] = []string{temperature, pressure}
	exec(t, client, `update public.devices set applied_configuration_uuid = null where uuid = ?`, pump)
	first("a deactivated device", "pressure", "")
	exec(t, client, `update public.devices set last_applied_configuration_uuid = null where uuid = ?`, pump)
	first("one that reported under a profile nobody knows", "temperature", "")

	// Not to be read now is not "never reported".
	for _, status = range []int{http.StatusServiceUnavailable, http.StatusNotFound, http.StatusUnprocessableEntity} {
		rows, available, _ := read(pump, other)
		if available || len(rows) != 2 || rows[pump].Reading != nil || rows[pump].Alert != nil {
			t.Errorf("a runtime answering %d: %+v, available %t", status, rows, available)
		}
	}
	status = http.StatusOK
	requests = 0
	if rows, available, _ := read(foreign); len(rows) != 0 || !available || requests != 0 {
		t.Errorf("another organization's device alone: %v, available %t, %d requests", rows, available, requests)
	}
}

// ownAlertNumbered is one of the recorded alerts, by its last two digits.
func ownAlertNumbered(number string) string { return "00000000-0000-4000-8000-0000000a00" + number }
