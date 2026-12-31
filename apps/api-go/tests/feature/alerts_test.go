package feature_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/queuetest"

	"app/domain/devices"
	"app/tests"
)

// An organization's alerts (spec 041, T068): the inbox with each filter and by source,
// one alert with its trigger, acknowledging, assigning, comments and an alert's
// notifications, replayed against what the PHP application answered.
func Test_v1_alerts(t *testing.T) {
	client := tests.New(t)
	// The queue holds what a request queues, as PHP's waits for its worker.
	jobs := queuetest.New(client)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "alerts.api.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("alerts.csrf-cookie")
	guest.Replay("alerts.index.guest")

	nora := tests.NewBrowser(t, client.Client)
	nora.Replay("alerts.login.nobody.csrf-cookie")
	nora.Replay("alerts.login.nobody")
	nora.Replay("alerts.index.nobody")

	vik := tests.NewBrowser(t, client.Client)
	vik.Replay("alerts.login.viewer.csrf-cookie")
	vik.Replay("alerts.login.viewer")
	for _, name := range []string{"index.viewer", "show.viewer", "comments.viewer", "acknowledge.viewer", "deliveries.viewer"} {
		vik.Replay("alerts." + name)
	}

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("alerts.login.admin.csrf-cookie")
	asha.Replay("alerts.login.admin")
	for _, name := range []string{"all", "page", "far", "active", "cleared", "unacknowledged", "device", "device.listed", "device.bound", "entity",
		"entity.unknown", "workflow", "assignee", "kinds", "muted", "unmuted", "sources", "sources.page", "sources.connectivity"} {
		asha.Replay("alerts.index." + name)
	}
	for _, name := range []string{"condition", "acknowledged", "kind", "kinds", "per-page", "page", "device", "assignee", "group"} {
		asha.Replay("alerts.index.check." + name)
	}
	asha.Replay("alerts.index.harbour")
	for _, name := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "10", "elsewhere", "unknown", "not-a-uuid"} {
		asha.Replay("alerts.show." + name)
	}
	for _, name := range []string{"comments.admin", "comments.far", "comments.check", "comment.check.empty", "comment.check.text", "comment.check.long",
		"comment.new", "comment.again", "comment.changed", "comment.theirs", "deliveries.admin", "deliveries.none",
		"retry.check.empty", "retry.check.negative", "retry.check.text", "retry.failed", "retry.again", "retry.stale", "retry.sent", "retry.unknown", "retry.not-a-uuid",
		"assign.check.missing", "assign.check.text", "assign.check.stranger", "assign.viewer", "assign.nobody", "assign.again",
		"acknowledge.one", "acknowledge.again", "acknowledge.offline", "acknowledge.elsewhere"} {
		asha.Replay("alerts." + name)
	}
	for _, name := range []string{"empty", "both", "no-device", "rows", "none", "text"} {
		asha.Replay("alerts.acknowledge-many.check." + name)
	}
	for _, name := range []string{"acknowledge-many.elsewhere", "acknowledge-many.listed", "acknowledge-many.source", "acknowledge-many.listed-source", "index.after"} {
		asha.Replay("alerts." + name)
	}
	organizationEffects(t, client, "alerts.api.effects")

	// The retried email waits on the queue at its next generation; nothing else was queued.
	queued := jobs.Pushed[devices.DeliverAlertEmail]()
	if len(queued) != 1 || queued[0].Job != (devices.DeliverAlertEmail{Delivery: "00000000-0000-4000-8000-0000000a0b01", Generation: 1}) {
		t.Errorf("the retried email was queued as %+v", queued)
	}
	if pushes := jobs.Pushed[devices.DeliverAlertPush](); len(pushes) != 0 {
		t.Errorf("a push was queued: %+v", pushes)
	}
}

// The list finds an alert by what its row says, sorts by when alerts were raised, and says
// where each device stands.
func Test_v1_alerts_search_sort_and_place(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "alerts.api.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)
	exec(t, client, `update public.devices set entity_id = null where name in ('Pump 01', 'Meter 04')`)
	exec(t, client, `update public.devices set entity_id = (select id from public.entities
		where organization_id = devices.organization_id order by id limit 1) where name = 'Pump 02'`)
	place := value[string](t, client, `select e.path from public.entities e join public.devices d on d.entity_id = e.id where d.name = 'Pump 02'`)

	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test").AssertOK()
	path := strings.Split(tests.Recorded(t, "alerts.index.all").Request.Path, "?")[0]

	text := func(value *string) string {
		if value == nil {
			return ""
		}

		return *value
	}
	type listed struct {
		Data []struct {
			UUID, Kind   string
			ActivatedAt  string  `json:"activated_at"`
			WorkflowName *string `json:"workflow_name"`
			DeviceName   *string `json:"device_name"`
			Occurrences  int
			Place        *struct{ UUID, Name, Path string }
		}
		Meta struct{ Total int }
	}
	list := func(query url.Values) listed {
		t.Helper()
		response := asha.Send(http.MethodGet, path+"?"+query.Encode(), nil, nil)
		var found listed
		response.AssertOK()
		if err := json.Unmarshal([]byte(response.Body), &found); err != nil {
			t.Fatal(err)
		}

		return found
	}

	everything := list(url.Values{"per_page": {"100"}})
	oldest := list(url.Values{"per_page": {"100"}, "sort": {"activated"}})
	newest := list(url.Values{"per_page": {"100"}, "sort": {"-activated"}})
	last := len(everything.Data) - 1
	// Those raised in a time, whose end is not in it.
	times := []string{}
	for _, one := range everything.Data {
		times = append(times, one.ActivatedAt)
	}
	first, latest := slices.Min(times), slices.Max(times)
	raised := list(url.Values{"per_page": {"100"}, "raised_from": {first}, "raised_to": {latest}})
	if len(raised.Data) == 0 || len(raised.Data) >= len(everything.Data) || raised.Meta.Total != len(raised.Data) {
		t.Errorf("from %s to %s it lists %d of %d", first, latest, len(raised.Data), len(everything.Data))
	}
	if last < 1 || oldest.Data[0].UUID != everything.Data[last].UUID || newest.Data[0].UUID != everything.Data[0].UUID {
		t.Errorf("sort=activated does not turn the list around")
	}
	sources := list(url.Values{"group": {"source"}, "sort": {"activated"}})
	again := list(url.Values{"group": {"source"}})
	if sources.Meta.Total != again.Meta.Total || sources.Data[0].Kind != again.Data[len(again.Data)-1].Kind {
		t.Errorf("sort=activated does not turn the sources around")
	}

	// By automation, device, kind and place, in any case; the automation's words match as written.
	for search, want := range map[string]func(name, device, kind, at string) bool{
		"PUMP PRESSURE":   func(name, _, _, _ string) bool { return name == "Pump pressure" },
		"two read":        func(name, _, _, _ string) bool { return name == "Two readings" },
		"meter 04":        func(_, device, _, _ string) bool { return device == "Meter 04" },
		"gateway offline": func(_, _, kind, _ string) bool { return kind == "gateway_offline" },
		place:             func(_, _, _, at string) bool { return at == place },
	} {
		found := list(url.Values{"search": {search}, "per_page": {"100"}})
		if found.Meta.Total == 0 {
			t.Errorf("%q finds nothing", search)
		}
		matched := 0
		for _, alert := range everything.Data {
			at := ""
			if alert.Place != nil {
				at = alert.Place.Path
			}
			if want(text(alert.WorkflowName), text(alert.DeviceName), alert.Kind, at) {
				matched++
			}
		}
		if found.Meta.Total < matched || matched == 0 {
			t.Errorf("%q finds %d alerts, at least %d expected", search, found.Meta.Total, matched)
		}
	}
	// A wildcard is a character like any other, and another organization's alert stays out.
	for _, search := range []string{"%", "_", `\`, "no such alert"} {
		if found := list(url.Values{"search": {search}}); found.Meta.Total != 0 {
			t.Errorf("%q finds %d alerts", search, found.Meta.Total)
		}
	}
	for _, alert := range everything.Data {
		placed := text(alert.DeviceName) == "Pump 02"
		if alert.Kind == "workflow" && (alert.Place != nil) != placed {
			t.Errorf("the alert of %s has the place %+v", text(alert.DeviceName), alert.Place)
		}
	}

	asha.Send(http.MethodGet, path+"?sort=severity", nil, nil).AssertStatus(http.StatusUnprocessableEntity)
	asha.Send(http.MethodGet, path+"?search="+strings.Repeat("a", 256), nil, nil).AssertStatus(http.StatusUnprocessableEntity)
}
