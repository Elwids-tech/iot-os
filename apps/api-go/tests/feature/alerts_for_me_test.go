package feature_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// A person's own alerts (spec 056): assigned to them or told to them, the number that wait,
// and the alerts that matter most first.

// ownAlert is one of the recorded alerts, by its last two digits.
func ownAlert(number string) string { return "00000000-0000-4000-8000-0000000a00" + number }

// tell puts an alert in a person's bell, in the organization named.
func tell(t *testing.T, client *laraveltest.Client, email, organization, alert string) {
	t.Helper()
	exec(t, client, `insert into public.notifications (id, type, notifiable_type, notifiable_id, data, created_at, updated_at)
		select gen_random_uuid(), 'alert', 'App\Domain\Shared\Models\User', u.id,
			jsonb_build_object('organization_uuid', o.uuid, 'alert_uuid', ?::text, 'transition', 'activated', 'occurred_at', '2026-01-10T08:00:00Z'), now(), now()
		from public.users u, public.organizations o where u.email = ? and o.slug = ?`, alert, email, organization)
}

func Test_alert_index_for_me(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "alerts.api.setup"))
	// The recorded fixtures leave one alert assigned to Vik, cleared and acknowledged.
	const vikID = `(select id from public.users where email = 'viewer@example.test')`
	exec(t, client, `update public.automation_alerts set assigned_to = null`)
	exec(t, client, `delete from public.notifications`)
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)

	vik, asha := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test").AssertOK()
	asha.SignIn("admin@example.test").AssertOK()
	type listed struct {
		Data []struct {
			UUID, Severity string
			Occurrences    int
			Active         int
			Latest         struct{ UUID string }
		}
		Meta struct{ Total int }
	}
	list := func(who *tests.Browser, query string) listed {
		t.Helper()
		response := who.Send(http.MethodGet, path+"/alerts?per_page=100&"+query, nil, nil)
		response.AssertOK()
		var found listed
		if err := json.Unmarshal([]byte(response.Body), &found); err != nil {
			t.Fatal(err)
		}

		return found
	}
	mine := func(who *tests.Browser, query string) string {
		t.Helper()
		found := list(who, strings.TrimSuffix("for=me&"+query, "&"))
		numbers := []string{}
		for _, alert := range found.Data {
			numbers = append(numbers, strings.TrimPrefix(alert.UUID+alert.Latest.UUID, "00000000-0000-4000-8000-0000000a00"))
		}
		if found.Meta.Total != len(numbers) {
			t.Errorf("%q counts %d of %d", query, found.Meta.Total, len(numbers))
		}

		return strings.Join(numbers, " ")
	}
	waiting := func(who *tests.Browser) int {
		t.Helper()
		var found struct{ Data struct{ Waiting int } }
		response := who.Send(http.MethodGet, path+"/alert-notifications/summary", nil, nil)
		response.AssertOK()
		if err := json.Unmarshal([]byte(response.Body), &found); err != nil {
			t.Fatal(err)
		}

		return found.Data.Waiting
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}

	is("told nothing", mine(vik, ""), "")
	if waiting(vik) != 0 {
		t.Error("somebody told nothing has alerts waiting")
	}

	// Told of 1 twice, of 2 (cleared, acknowledged) and 4 (kept aside by a mute); 5 is assigned,
	// 3 both. Asha is told of 6, and the other organization's alert 9 stands in Vik's bell.
	for _, number := range []string{"01", "01", "02", "03", "04"} {
		tell(t, client, "viewer@example.test", "acme-manufacturing", ownAlert(number))
	}
	exec(t, client, `update public.automation_alerts set assigned_to = `+vikID+` where uuid in ('`+ownAlert("03")+`', '`+ownAlert("05")+`')`)
	tell(t, client, "admin@example.test", "acme-manufacturing", ownAlert("06"))
	tell(t, client, "viewer@example.test", "harbour-shop", ownAlert("09"))
	tell(t, client, "viewer@example.test", "acme-manufacturing", ownAlert("09"))
	is("all", mine(vik, ""), "05 03 02 01")
	is("somebody else's", mine(asha, ""), "06")
	is("active", mine(vik, "condition=active"), "05 03 01")
	is("waiting", mine(vik, "condition=active&acknowledged=0"), "05 03 01")
	is("acknowledged", mine(vik, "acknowledged=1"), "02")
	is("cleared", mine(vik, "condition=cleared"), "02")
	is("of a kind", mine(vik, "kind[]=device_offline"), "05")
	is("most severe first", mine(vik, "sort=-severity"), "03 05 02 01")
	is("opened while muted", mine(vik, "muted=1"), "04")
	if got := waiting(vik); got != 3 {
		t.Errorf("%d wait for Vik, want 3", got)
	}

	// By source, the counts cover only the person's own: of one automation's four alerts, two.
	sources := list(vik, "for=me&group=source")
	all := list(vik, "group=source")
	of := func(found listed, latest string) int {
		for _, source := range found.Data {
			if source.Latest.UUID == ownAlert(latest) {
				return source.Occurrences
			}
		}

		return 0
	}
	if of(sources, "02") != 2 || of(all, "12") != 4 {
		t.Errorf("by source the person has %d and the organization %d: %+v", of(sources, "02"), of(all, "12"), sources.Data)
	}

	// Once the bell has let go of an old one, an assignment still makes it theirs.
	exec(t, client, `delete from public.notifications`)
	is("after the bell is pruned", mine(vik, ""), "05 03")
	exec(t, client, `update public.automation_alerts set acknowledged_at = now() where uuid = '`+ownAlert("05")+`'`)
	if got := waiting(vik); got != 1 {
		t.Errorf("%d wait for Vik after one is acknowledged, want 1", got)
	}

	for _, refused := range []string{"for=you", "for=", "for[]=me", "for=1", "sort=severity", "group=source&sort=-severity"} {
		vik.Send(http.MethodGet, path+"/alerts?"+refused, nil, nil).AssertStatus(http.StatusUnprocessableEntity)
	}
}

// Everybody's alerts by severity: critical, warning, information, the newest first in each.
func Test_alert_index_by_severity(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "alerts.api.setup"))
	exec(t, client, `update public.automation_alerts set severity = 'info' where uuid in ('`+ownAlert("11")+`', '`+ownAlert("05")+`')`)
	asha := tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test").AssertOK()
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`) + "/alerts"
	list := func(query url.Values) (order, severities []string) {
		t.Helper()
		response := asha.Send(http.MethodGet, path+"?"+query.Encode(), nil, nil)
		response.AssertOK()
		var found struct {
			Data []struct{ UUID, Severity string }
		}
		if err := json.Unmarshal([]byte(response.Body), &found); err != nil {
			t.Fatal(err)
		}
		for _, alert := range found.Data {
			order, severities = append(order, alert.UUID), append(severities, alert.Severity)
		}

		return order, severities
	}
	newest, _ := list(url.Values{"per_page": {"100"}})
	var order, severities []string
	for page := 1; page == 1 || len(order) == (page-1)*4; page++ {
		more, theirs := list(url.Values{"sort": {"-severity"}, "per_page": {"4"}, "page": {strconv.Itoa(page)}})
		order, severities = append(order, more...), append(severities, theirs...)
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	if len(order) != len(newest) || severities[0] != "critical" || severities[len(severities)-1] != "info" {
		t.Fatalf("listed %v", severities)
	}
	for i := 1; i < len(order); i++ {
		if before, here := rank[severities[i-1]], rank[severities[i]]; before > here || before == here && slices.Index(newest, order[i-1]) > slices.Index(newest, order[i]) {
			t.Errorf("%s %s comes before %s %s", severities[i-1], order[i-1], severities[i], order[i])
		}
	}
	if slices.Sort(order); len(slices.Compact(order)) != len(severities) {
		t.Error("an alert is on two pages")
	}
}

// A super administrator who is not a member is nobody's recipient there: nothing is theirs,
// whatever an old notification says.
func Test_alert_index_for_me_needs_a_member(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "alerts.api.setup"))
	tell(t, client, "chief@example.test", "acme-manufacturing", ownAlert("01"))
	exec(t, client, `update public.automation_alerts set assigned_to = (select id from public.users where email = 'chief@example.test') where uuid = '`+ownAlert("05")+`'`)
	cara := tests.NewBrowser(t, client.Client)
	cara.SignIn("chief@example.test").AssertStatus(http.StatusAccepted)
	cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil)
	path := "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	if total := cara.Send(http.MethodGet, path+"/alerts", nil, nil); !strings.Contains(total.Body, ownAlert("01")) {
		t.Fatalf("a super administrator lists %d %s", total.Status, total.Body)
	}
	if mine := cara.Send(http.MethodGet, path+"/alerts?for=me", nil, nil); mine.Status != http.StatusOK || !strings.Contains(mine.Body, `"data":[]`) {
		t.Errorf("theirs are %d %s", mine.Status, mine.Body)
	}
	if summary := cara.Send(http.MethodGet, path+"/alert-notifications/summary", nil, nil); !strings.Contains(summary.Body, `"waiting":0`) {
		t.Errorf("the summary is %s", summary.Body)
	}
}
