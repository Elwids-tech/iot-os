package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"app/tests"
)

// What the rows of an alert list say about a value (spec 056). The recorded alerts: 1 is one
// comparison of one reading of Pump 01 held for 30 s, 3 watches two readings over a window,
// 4 has no steps to read, 5 is an offline alert and 9 is another organization's.

// newestReadings is a runtime that answers every device with one list of readings, or with
// the status it is told to.
type newestReadings struct {
	status   atomic.Int64
	requests atomic.Int64
	asked    atomic.Value
	readings map[string]string
}

func (n *newestReadings) serve(t *testing.T) map[string]string {
	t.Helper()
	n.status.Store(http.StatusOK)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.requests.Add(1)
		n.asked.Store(r.URL.Query().Get("devices"))
		w.Header().Set("Content-Type", "application/json")
		if status := int(n.status.Load()); status != http.StatusOK || r.URL.Path != "/internal/measurements/latest-batch" {
			w.WriteHeader(max(status, http.StatusBadRequest))
			fmt.Fprint(w, `{"message":"no"}`)

			return
		}
		devices := []string{}
		for _, device := range strings.Split(r.URL.Query().Get("devices"), ",") {
			devices = append(devices, fmt.Sprintf(`"%s":{"data":[%s],"presence":"online"}`, device, n.readings[device]))
		}
		fmt.Fprintf(w, `{"data":{%s}}`, strings.Join(devices, ","))
	}))
	t.Cleanup(server.Close)

	return map[string]string{"DEVICE_RUNTIME_URL": server.URL, "DEVICE_RUNTIME_TOKEN": tests.RuntimeToken}
}

const watchedPressure = "00000000-0000-4000-8000-0000000a0101"

type alertReadingsAnswer struct {
	Data []struct {
		AlertUUID string `json:"alert_uuid"`
		Watched   *struct {
			DeviceUUID       string `json:"device_uuid"`
			ParameterUUID    string `json:"parameter_uuid"`
			Name, Unit       *string
			Precision        *int
			Limit            map[string]any
			SustainedSeconds *int `json:"sustained_seconds"`
		}
		Reading map[string]any
	}
	Meta struct {
		Available bool `json:"readings_available"`
	}
}

func Test_alertReading_index(t *testing.T) {
	runtime := &newestReadings{}
	client := tests.NewWithEnv(t, runtime.serve(t))
	// The recorded parameters carry no UUIDs of the contract's form, and a comparison PHP wrote.
	setup := strings.NewReplacer("00000000-0000-4000-8000-0000000a0p01", watchedPressure, "00000000-0000-4000-8000-0000000a0p02", "00000000-0000-4000-8000-0000000a0102",
		"00000000-0000-4000-8000-0000000a0p03", "00000000-0000-4000-8000-0000000a0103", "00000000-0000-4000-8000-0000000a0p04", "00000000-0000-4000-8000-0000000a0104",
		`'operator', '>'`, `'operator', 'gt'`, `"label":"Pressure"`, `"label":"Pressure","display":{"precision":1}`).Replace(recordedSQL(t, "alerts.api.setup"))
	exec(t, client, setup)
	pump := value[string](t, client, `select uuid::text from public.devices where name = 'Pump 01'`)
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/alert-readings"
	query := func(alerts ...string) string { return "?" + url.Values{"alerts[]": alerts}.Encode() }

	guest, vik, nora := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test").AssertOK()
	nora.SignIn("nobody@example.test").AssertOK()
	guest.Send(http.MethodGet, path+query(ownAlert("01")), nil, nil).AssertStatus(http.StatusUnauthorized)
	nora.Send(http.MethodGet, path+query(ownAlert("01")), nil, nil).AssertStatus(http.StatusForbidden)
	vik.Send(http.MethodGet, strings.Replace(path, "/alert-readings", "0/alert-readings", 1)+query(ownAlert("01")), nil, nil).AssertStatus(http.StatusNotFound)
	tooMany := []string{}
	for i := range 101 {
		tooMany = append(tooMany, fmt.Sprintf("00000000-0000-4000-8000-%012d", i))
	}
	for _, refused := range []string{"", query(), query("one"), "?alerts=" + ownAlert("01"), query(ownAlert("01"), ownAlert("01")), query(tooMany...)} {
		vik.Send(http.MethodGet, path+refused, nil, nil).AssertStatus(http.StatusUnprocessableEntity)
	}

	read := func(alerts ...string) alertReadingsAnswer {
		t.Helper()
		response := vik.Send(http.MethodGet, path+query(alerts...), nil, nil)
		response.AssertOK()
		var answer alertReadingsAnswer
		if err := json.Unmarshal([]byte(response.Body), &answer); err != nil {
			t.Fatal(err)
		}

		return answer
	}
	reading := func(rest string) string {
		return `{"parameter_uuid":"00000000-0000-4000-8000-0000000a0102","value":1,"quality":"good","observed_at":"2026-01-10T08:00:00Z","received_at":"2026-01-10T08:00:00Z"},
			{"parameter_uuid":"` + watchedPressure + `","observed_at":"2026-01-10T08:20:00Z","received_at":"2026-01-10T08:20:01Z",` + rest + `}`
	}
	runtime.readings = map[string]string{pump: reading(`"value":8.4,"quality":"good"`)}

	// A page of them: one request for the one device whose value can be held against a limit.
	answer := read(ownAlert("01"), ownAlert("03"), ownAlert("04"), ownAlert("05"), ownAlert("09"), "00000000-0000-4000-8000-00000000ffff")
	if !answer.Meta.Available || len(answer.Data) != 4 || runtime.requests.Load() != 1 || runtime.asked.Load() != pump {
		t.Fatalf("it answers %+v after %d requests for %v", answer, runtime.requests.Load(), runtime.asked.Load())
	}
	by := map[string]int{}
	for i, row := range answer.Data {
		by[row.AlertUUID] = i
	}
	one := answer.Data[by[ownAlert("01")]]
	if w := one.Watched; w == nil || w.DeviceUUID != pump || w.ParameterUUID != watchedPressure || *w.Name != "Pressure" || *w.Unit != "bar" || *w.Precision != 1 ||
		fmt.Sprint(w.Limit) != "map[kind:compare operator:gt value:7.5]" || *w.SustainedSeconds != 30 {
		t.Errorf("one comparison watches %+v", one.Watched)
	}
	if fmt.Sprint(one.Reading) != "map[observed_at:2026-01-10T08:20:00Z quality:good received_at:2026-01-10T08:20:01Z source_bad:false uncertain:false value:8.4]" {
		t.Errorf("its reading is %v", one.Reading)
	}
	several := answer.Data[by[ownAlert("03")]]
	if several.Watched == nil || several.Watched.Limit != nil || several.Watched.SustainedSeconds != nil || several.Reading != nil || several.Watched.Unit != nil {
		t.Errorf("two readings over a window: %+v %v", several.Watched, several.Reading)
	}
	for _, number := range []string{"04", "05"} {
		if row := answer.Data[by[ownAlert(number)]]; row.Watched != nil || row.Reading != nil {
			t.Errorf("alert %s watches %+v", number, row.Watched)
		}
	}

	// How far to trust it, in the words the runtime and the source gave.
	for rest, want := range map[string]string{
		`"value":8.4,"quality":"stale"`:                     "8.4 stale false false",
		`"value":8.4,"quality":"stale","uncertain":true`:    "8.4 stale true false",
		`"value":8.4,"quality":"uncertain"`:                 "8.4 uncertain true false",
		`"value":8.4,"quality":"invalid","source_bad":true`: "<nil> invalid false true",
		`"value":null,"quality":"invalid"`:                  "<nil> invalid false false",
		`"value":{"latitude":1},"quality":"good"`:           "<nil> good false false",
		`"value":false,"quality":"inactive"`:                "false inactive false false",
	} {
		runtime.readings[pump] = reading(rest)
		r := read(ownAlert("01")).Data[0].Reading
		if got := fmt.Sprintf("%v %v %v %v", r["value"], r["quality"], r["uncertain"], r["source_bad"]); got != want {
			t.Errorf("%s reads as %s, want %s", rest, got, want)
		}
	}

	// Never reported is not the same as not to be read now.
	runtime.readings[pump] = ""
	if answer := read(ownAlert("01")); answer.Data[0].Reading != nil || answer.Data[0].Watched == nil || !answer.Meta.Available {
		t.Errorf("a silent device: %+v", answer)
	}
	for _, status := range []int64{http.StatusServiceUnavailable, http.StatusNotFound, http.StatusUnprocessableEntity} {
		runtime.status.Store(status)
		if answer := read(ownAlert("01")); answer.Data[0].Reading != nil || answer.Data[0].Watched == nil || answer.Meta.Available {
			t.Errorf("a runtime answering %d: %+v", status, answer)
		}
	}
	// Nothing to ask it for is no failure of the runtime's.
	if answer := read(ownAlert("05")); !answer.Meta.Available || len(answer.Data) != 1 {
		t.Errorf("an offline alert alone: %+v", answer)
	}
	runtime.status.Store(http.StatusOK)

	// A reading that moves between two values has both limits; a window has none to hold a value against.
	runtime.readings[pump] = reading(`"value":8.4,"quality":"good"`)
	change := func(from, to string) {
		t.Helper()
		exec(t, client, `update public.automation_deployments set definition = replace(definition::text, ?, ?)::json where uuid = '00000000-0000-4000-8000-0000000a0d01'`, from, to)
	}
	change(`compare.v1`, `hysteresis.v1`)
	change(`"operator"`, `"activate_above" : 9, "clear_below" : "7.25", "operator"`)
	if row := read(ownAlert("01")).Data[0]; fmt.Sprint(row.Watched.Limit) != "map[activate_above:9 clear_below:7.25 kind:hysteresis]" || row.Reading == nil {
		t.Errorf("a hysteresis watches %+v, %v", row.Watched, row.Reading)
	}
	change(`sustained.v1`, `window.v1`)
	if row := read(ownAlert("01")).Data[0]; row.Watched == nil || row.Watched.Limit != nil || row.Reading != nil {
		t.Errorf("a window watches %+v, %v", row.Watched, row.Reading)
	}
	change(`window.v1`, `sustained.v1`)

	// A device that is another organization's now is named no more, and the runtime, which
	// refuses a request that names one, is not asked for it.
	exec(t, client, `update public.devices set organization_id = (select id from public.organizations where slug = 'harbour-shop'), site_id = null, entity_id = null where uuid = ?`, pump)
	before := runtime.requests.Load()
	if answer := read(ownAlert("01")); answer.Data[0].Watched.Name != nil || answer.Data[0].Reading != nil || !answer.Meta.Available || runtime.requests.Load() != before {
		t.Errorf("a device of another organization: %+v", answer)
	}
}
