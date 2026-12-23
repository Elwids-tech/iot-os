package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"app/domain/audit"
	"app/support/php"
	"app/tests"
)

// The activity log outlives what it is about: a deleted person's events stay, by id, and
// a deleted subject keeps the name it had.
func Test_v1_admin_activity_KeepsEventsOfTheDeleted(t *testing.T) {
	client := tests.New(t)
	exec(t, client, `insert into public.users (id, name, email, password, created_at, updated_at) values (9907, 'Leaver', 'leaver@example.test', 'x', now(), now())`)
	leaver, organization := int64(9907), int64(1)
	if err := audit.Record(client.Context(), audit.Entry{Action: "site.deleted", Organization: &organization, Actor: &leaver,
		Subject: &audit.Subject{Type: php.User, ID: 9908, Name: "Old shed"}}); err != nil {
		t.Fatal(err)
	}
	exec(t, client, `delete from public.users where id = 9907`)
	res := signedInPerson(t, client, "manager@example.test").Send(http.MethodGet, "/api/v1/admin/activity", nil, nil)
	answers(t, res, http.StatusOK)
	_, event, found := strings.Cut(res.Body, `"action":"site.deleted"`)
	if !found || !strings.Contains(event, `"actor":{"id":9907,"name":null,"email":null}`) || !strings.Contains(event, `"name":"Old shed"`) {
		t.Errorf("the deleted person's event is missing: %s", res.Body)
	}
}

// With device adapters off, organizations say so and their adapters answer 404.
func Test_v1_organizations_device_adapters_AreOffByTheDeployment(t *testing.T) {
	const acme = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	for _, on := range []string{"false", "true"} {
		client := tests.NewWithEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": on})
		browser := signedInPerson(t, client, "admin@example.test")
		answers(t, browser.Send(http.MethodGet, acme+"/context", nil, nil), http.StatusOK, `"device_adapters":`+on)
		want := map[string]int{"false": http.StatusNotFound, "true": http.StatusOK}[on]
		if res := browser.Send(http.MethodGet, acme+"/device-adapters", nil, nil); res.Status != want {
			t.Errorf("adapters %s: answered %d: %s", on, res.Status, res.Body)
		}
	}
}
