package feature_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/support/platformsettings"
	"app/tests"
)

// Product analytics in the API (spec 055, US2): whose activity is recorded, what is taken in
// and what is sent. PostHog is always a fake here.

const (
	acmeOrganization = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc"
	acmeActivity     = acmeOrganization + "/activity"
	acmeAnalytics    = acmeOrganization + "/product-analytics"
	myAnalytics      = "/api/v1/me/product-analytics"
	myNotice         = myAnalytics + "/notice"
	aVisit           = "019b7a52-3c1e-7d0a-9b1f-2f6f0d9e4a11"
	aBoard           = "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c"
	postHog          = "https://eu.i.posthog.com/i/v1/analytics/events"
)

// withoutToken sends a change without the page's anti-forgery token.
func withoutToken(t *testing.T, browser *tests.Browser, method, path string, body any) {
	t.Helper()
	browser.SendToken = false
	answers(t, browser.Send(method, path, body, nil), 419)
	browser.SendToken = true
}

// signedOut has a page's token, and no session of a person.
func signedOut(t *testing.T, client *laraveltest.Client) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, client.Client)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusUnauthorized)

	return browser
}

// recording is a deployment that records, with Acme included and everybody told, and what it
// sends caught.
func recording(t *testing.T, env map[string]string) (*laraveltest.Client, *httpclienttest.Fake) {
	t.Helper()

	return recordingWith(t, env, httpclienttest.JSON(map[string]any{"status": 1}))
}

func recordingWith(t *testing.T, env map[string]string, answer httpclienttest.Answer) (*laraveltest.Client, *httpclienttest.Fake) {
	t.Helper()
	client := tests.NewWithEnv(t, env)
	exec(t, client, `insert into public.platform_settings (key, value, revision, updated_at) values
		('product_analytics', 'true', 1, now()), ('product_analytics_key', '"`+projectKey+`"', 1, now()),
		('privacy_notice_url', '"https://www.example.com/privacy"', 1, now())`)
	platformsettings.Forget(client.Context())
	exec(t, client, `update public.organizations set product_analytics = true where slug = 'acme-manufacturing'`)
	exec(t, client, `update public.users set product_analytics_notice_seen_at = now()`)

	return client, httpclienttest.New(client).Respond("*", answer).PreventStrayRequests()
}

func did(name string, details map[string]any) map[string]any {
	return map[string]any{"id": "019b7a52-3c20-7a11-8c55-0a4b6f1d2e33", "name": name, "ago": 4200, "can_manage": true, "details": details}
}

func closedEditor() map[string]any {
	return did("panel_editor_closed", map[string]any{"dashboard": aBoard, "panel_type": "timeseries", "is_new": true, "result": "cancelled"})
}

func visit(activities ...map[string]any) map[string]any {
	return map[string]any{"session": aVisit, "app": map[string]any{"version": "a1b2c3d", "device": "desktop", "installed": false}, "activities": activities}
}

// takes sends a batch and says how much of it was accepted.
func takes(t *testing.T, browser *tests.Browser, path string, batch map[string]any, accepted, dropped int) {
	t.Helper()
	res := browser.Send(http.MethodPost, path, batch, nil)
	if want := fmt.Sprintf(`{"accepted":%d,"dropped":%d}`, accepted, dropped); res.Status != http.StatusAccepted || res.Body != want {
		t.Errorf("the batch answers %d %s, not %s", res.Status, res.Body, want)
	}
}

func Test_v1_organizations_activity_store_sends_what_the_contract_says(t *testing.T) {
	client, posthog := recording(t, nil)
	at := time.Date(2026, 12, 30, 10, 15, 0, 0, time.UTC)
	client.TravelTo(at)
	vik := signedInPerson(t, client, "viewer@example.test")
	// Who and where come from the session, whatever the page says beside its activity.
	batch := visit(closedEditor(), did("alerts_viewed", map[string]any{"grouping": "grouped", "filters": []string{"search"}}))
	batch["organization"], batch["distinct_id"] = "another", "user:1"
	batch["activities"].([]map[string]any)[0]["user_id"] = 1
	takes(t, vik, acmeActivity, batch, 2, 0)

	sent := posthog.Sent()
	if len(sent) != 1 {
		t.Fatalf("%d requests were sent", len(sent))
	}
	if got := sent[0]; got.Method != http.MethodPost || got.URL != postHog || !got.HasHeader("Authorization", "Bearer "+projectKey) || !got.HasHeader("Content-Type", "application/json") {
		t.Errorf("sent %s %s %v", got.Method, got.URL, got.Header)
	}
	got, err := sent[0].JSON[map[string]any]()
	if err != nil {
		t.Fatal(err)
	}
	common := map[string]any{"organization": "5e4df502-c1d7-437b-a9a5-0a82240b21dc", "can_manage": true, "device": "desktop", "installed": false,
		"app_version": "a1b2c3d", "$geoip_disable": true}
	event := func(name string, properties map[string]any) any {
		maps.Copy(properties, common)

		return map[string]any{"event": name, "uuid": "019b7a52-3c20-7a11-8c55-0a4b6f1d2e33", "distinct_id": "user:2", "timestamp": "2026-12-30T10:14:55.800Z",
			"session_id": aVisit, "options": map[string]any{"process_person_profile": true}, "properties": properties}
	}
	want := map[string]any{"created_at": "2026-12-30T10:15:00.000Z", "batch": []any{
		event("panel_editor_closed", map[string]any{"module": "dashboards", "dashboard": aBoard, "panel_type": "timeseries", "is_new": true, "result": "cancelled"}),
		event("alerts_viewed", map[string]any{"module": "alerts", "grouping": "grouped", "filters": []string{"search"}}),
	}}
	if text(t, got) != text(t, want) {
		t.Errorf("sent %s\nnot  %s", text(t, got), text(t, want))
	}
}

func text(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(encoded)
}

func Test_v1_organizations_activity_store_sends_to_the_region_or_the_server_named(t *testing.T) {
	for want, env := range map[string]map[string]string{
		"https://us.i.posthog.com": nil, "http://receiver.example.test:8900": {"IOT_PRODUCT_ANALYTICS_HOST": "http://receiver.example.test:8900/"},
	} {
		t.Run(want, func(t *testing.T) {
			client, posthog := recording(t, env)
			exec(t, client, `insert into public.platform_settings (key, value, revision, updated_at) values ('product_analytics_region', '"us"', 1, now())`)
			platformsettings.Forget(client.Context())
			takes(t, signedInPerson(t, client, "viewer@example.test"), acmeActivity, visit(closedEditor()), 1, 0)
			if sent := posthog.Sent(); len(sent) != 1 || sent[0].URL != want+"/i/v1/analytics/events" {
				t.Errorf("%d requests: %+v", len(sent), sent)
			}
		})
	}
}

// One attempt: whatever PostHog says, the page's answer is the same and nothing is tried again.
func Test_v1_organizations_activity_store_tries_once(t *testing.T) {
	for why, answer := range map[string]httpclienttest.Answer{
		"refused": httpclienttest.Status(http.StatusUnauthorized), "broken": httpclienttest.Status(http.StatusServiceUnavailable), "no answer": httpclienttest.FailedConnection(),
		"sent elsewhere": httpclienttest.Status(http.StatusTemporaryRedirect).WithHeader("Location", "https://elsewhere.example.test/"),
	} {
		t.Run(why, func(t *testing.T) {
			client, posthog := recordingWith(t, nil, answer)
			takes(t, signedInPerson(t, client, "viewer@example.test"), acmeActivity, visit(closedEditor()), 1, 0)
			posthog.AssertSentCount(1)
		})
	}
}

func Test_v1_organizations_activity_store_drops_only_what_the_list_does_not_allow(t *testing.T) {
	client, posthog := recording(t, nil)
	vik := signedInPerson(t, client, "viewer@example.test")
	comment := did("alert_commented", map[string]any{"alert": aBoard, "comment": "Call Mona"})
	takes(t, vik, acmeActivity, visit(comment, closedEditor(), did("dashboard_deleted", map[string]any{})), 1, 2)
	sent := posthog.Sent()
	if len(sent) != 1 {
		t.Fatalf("%d requests were sent", len(sent))
	}
	if body := string(sent[0].Body); strings.Contains(body, "Mona") || strings.Contains(body, "dashboard_deleted") {
		t.Errorf("sent %s", body)
	}
	// Nothing left, nothing sent.
	takes(t, vik, acmeActivity, visit(comment), 0, 1)
	posthog.AssertSentCount(1)
}

// The rule (data-model.md): each case refuses alone, with the answer of all the others.
func Test_v1_organizations_activity_store_records_only_where_the_rule_holds(t *testing.T) {
	const (
		neverChose = `update public.organizations set product_analytics = null where slug = 'acme-manufacturing'`
		unbranded  = `update public.billing_accounts set branded_at = null`
	)
	for _, each := range []struct {
		why      string
		change   []string
		recorded bool
	}{
		{"chose to be included, own brand", nil, true},
		{"chose to be included, no brand", []string{unbranded}, true},
		{"never chose, own brand", []string{neverChose}, false},
		{"never chose, no brand", []string{neverChose, unbranded}, true},
		{"excluded, own brand", []string{`update public.organizations set product_analytics = false`}, false},
		{"excluded, no brand", []string{`update public.organizations set product_analytics = false`, unbranded}, false},
		{"opted out", []string{`update public.users set product_analytics_opted_out_at = now() where email = 'viewer@example.test'`}, false},
		{"not told yet", []string{`update public.users set product_analytics_notice_seen_at = null where email = 'viewer@example.test'`}, false},
		{"switched off", []string{`update public.platform_settings set value = 'false' where key = 'product_analytics'`}, false},
		{"no key", []string{`update public.platform_settings set value = '""' where key = 'product_analytics_key'`}, false},
		{"no privacy notice", []string{`delete from public.platform_settings where key = 'privacy_notice_url'`}, false},
	} {
		t.Run(each.why, func(t *testing.T) {
			client, posthog := recording(t, nil)
			vik := signedInPerson(t, client, "viewer@example.test")
			// Each choice counts from the next batch on.
			takes(t, vik, acmeActivity, visit(closedEditor()), 1, 0)
			for _, change := range each.change {
				exec(t, client, change)
			}
			platformsettings.Forget(client.Context())
			if each.recorded {
				takes(t, vik, acmeActivity, visit(closedEditor()), 1, 0)
				posthog.AssertSentCount(2)

				return
			}
			takes(t, vik, acmeActivity, visit(closedEditor()), 0, 1)
			posthog.AssertSentCount(1)
		})
	}
}

// A super administrator is staff, also in an organization they are a member of.
func Test_v1_organizations_activity_store_records_no_super_administrator(t *testing.T) {
	client, posthog := recording(t, nil)
	exec(t, client, `insert into public.organization_user (organization_id, user_id) select o.id, u.id from public.organizations o, public.users u
		where o.slug = 'acme-manufacturing' and u.email = 'chief@example.test'`)
	takes(t, signedInPerson(t, client, "chief@example.test"), acmeActivity, visit(closedEditor()), 0, 1)
	posthog.AssertNothingSent()
}

// Somebody acting as a person does not leave a trace as that person, nor choose for them.
func Test_v1_organizations_activity_store_records_nobody_acting_as_somebody(t *testing.T) {
	client, posthog := recording(t, nil)
	cara := signedInPerson(t, client, "chief@example.test")
	person := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	answers(t, cara.Send(http.MethodPost, "/api/v1/admin/users/"+person+"/impersonation", map[string]any{}, nil), http.StatusNoContent)
	if mine := analyticsOf(t, cara); mine != nil {
		t.Errorf("acting as somebody, /me says %+v", mine)
	}
	takes(t, cara, acmeActivity, visit(closedEditor()), 0, 1)
	posthog.AssertNothingSent()
	answers(t, cara.Send(http.MethodPut, myAnalytics, map[string]any{"included": false}, nil), http.StatusNotFound)
	answers(t, cara.Send(http.MethodPost, myNotice, nil, nil), http.StatusNotFound)
	if out := count(t, client, "users", "product_analytics_opted_out_at is not null"); out != 0 {
		t.Errorf("%d people were opted out by somebody else", out)
	}
}

func Test_v1_organizations_activity_store_refuses(t *testing.T) {
	client, posthog := recording(t, nil)
	answers(t, signedOut(t, client).Send(http.MethodPost, acmeActivity, visit(closedEditor()), nil), http.StatusUnauthorized)
	outsider := signedInPerson(t, client, "nobody@example.test")
	answers(t, outsider.Send(http.MethodPost, acmeActivity, visit(closedEditor()), nil), http.StatusForbidden)
	answers(t, outsider.Send(http.MethodPost, strings.Replace(acmeActivity, "5e4df502", "5e4df503", 1), visit(closedEditor()), nil), http.StatusNotFound)

	vik := signedInPerson(t, client, "viewer@example.test")
	withoutToken(t, vik, http.MethodPost, acmeActivity, visit(closedEditor()))
	changed := func(change func(batch, app, activity map[string]any)) map[string]any {
		activity := closedEditor()
		batch := visit(activity)
		change(batch, batch["app"].(map[string]any), activity)

		return batch
	}
	for field, batch := range map[string]map[string]any{
		"session":                 changed(func(b, _, _ map[string]any) { b["session"] = "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c" }),
		"app":                     changed(func(b, _, _ map[string]any) { delete(b, "app") }),
		"app.version":             changed(func(_, a, _ map[string]any) { a["version"] = "Boiler room" }),
		"app.device":              changed(func(_, a, _ map[string]any) { a["device"] = "fridge" }),
		"app.installed":           changed(func(_, a, _ map[string]any) { a["installed"] = "perhaps" }),
		"activities":              changed(func(b, _, _ map[string]any) { b["activities"] = []any{} }),
		"activities.0.id":         changed(func(_, _, a map[string]any) { a["id"] = "1" }),
		"activities.0.name":       changed(func(_, _, a map[string]any) { a["name"] = 7 }),
		"activities.0.ago":        changed(func(_, _, a map[string]any) { a["ago"] = 3600001 }),
		"activities.0.can_manage": changed(func(_, _, a map[string]any) { delete(a, "can_manage") }),
		"activities.0.details":    changed(func(_, _, a map[string]any) { a["details"] = "none" }),
	} {
		res := vik.Send(http.MethodPost, acmeActivity, batch, nil)
		if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"`+field+`"`) {
			t.Errorf("%s: %d %s", field, res.Status, res.Body)
		}
	}
	client.TravelTo(client.Now().Add(2 * time.Minute))
	many := make([]map[string]any, 51)
	for i := range many {
		many[i] = closedEditor()
	}
	answers(t, vik.Send(http.MethodPost, acmeActivity, visit(many...), nil), http.StatusUnprocessableEntity)
	takes(t, vik, acmeActivity, visit(many[:50]...), 50, 0)
	large := visit(closedEditor())
	large["padding"] = strings.Repeat("x", 64<<10)
	answers(t, vik.Send(http.MethodPost, acmeActivity, large, nil), http.StatusRequestEntityTooLarge)
	posthog.AssertSentCount(1)
}

// Thirty batches a minute, counted apart from the person's other work.
func Test_v1_organizations_activity_store_has_a_limit_of_its_own(t *testing.T) {
	client, posthog := recording(t, nil)
	vik := signedInPerson(t, client, "viewer@example.test")
	for range 30 {
		takes(t, vik, acmeActivity, visit(closedEditor()), 1, 0)
	}
	answers(t, vik.Send(http.MethodPost, acmeActivity, visit(closedEditor()), nil), http.StatusTooManyRequests)
	posthog.AssertSentCount(30)
	// The counter that comparing readings and other work share is untouched.
	if res := vik.Send(http.MethodPost, acmeOrganization+"/measurements/comparison", map[string]any{}, nil); res.Status == http.StatusTooManyRequests {
		t.Error("sending activity used up another limit")
	}
}

type personalAnalytics struct {
	Included         bool   `json:"included"`
	NoticeSeen       bool   `json:"notice_seen"`
	PrivacyNoticeURL string `json:"privacy_notice_url"`
}

func analyticsOf(t *testing.T, browser *tests.Browser) *personalAnalytics {
	t.Helper()
	res := browser.Send(http.MethodGet, "/api/v1/me", nil, nil)
	if !strings.Contains(res.Body, `"product_analytics":`) {
		t.Fatalf("/me does not say: %d %s", res.Status, res.Body)
	}

	return dataOf[struct {
		ProductAnalytics *personalAnalytics `json:"product_analytics"`
	}](t, res).ProductAnalytics
}

// featureOf is what each organization of a person says of itself.
func featureOf(t *testing.T, browser *tests.Browser) map[string]bool {
	t.Helper()
	said := map[string]bool{}
	for _, organization := range dataOf[struct {
		Organizations []struct {
			Slug         string
			Capabilities struct {
				Features struct {
					ProductAnalytics bool `json:"product_analytics"`
				}
			}
		}
	}](t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil)).Organizations {
		said[organization.Slug] = organization.Capabilities.Features.ProductAnalytics
	}

	return said
}

func Test_v1_me_says_whether_a_person_is_included(t *testing.T) {
	client, _ := recording(t, nil)
	exec(t, client, `update public.users set product_analytics_notice_seen_at = null`)
	asha := signedInPerson(t, client, "admin@example.test")
	if mine := analyticsOf(t, asha); mine == nil || *mine != (personalAnalytics{Included: true, PrivacyNoticeURL: "https://www.example.com/privacy"}) {
		t.Errorf("at first: %+v", mine)
	}
	// Harbour Shop never chose, and its billing account has a brand.
	if said := featureOf(t, asha); !maps.Equal(said, map[string]bool{"acme-manufacturing": true, "harbour-shop": false}) {
		t.Errorf("the organizations say %v", said)
	}
	if mine := analyticsOf(t, signedInPerson(t, client, "chief@example.test")); mine != nil {
		t.Errorf("a super administrator is told %+v", mine)
	}

	exec(t, client, `update public.platform_settings set value = 'false' where key = 'product_analytics'`)
	platformsettings.Forget(client.Context())
	if mine := analyticsOf(t, asha); mine != nil {
		t.Errorf("with the switch off: %+v", mine)
	}
	if said := featureOf(t, asha); said["acme-manufacturing"] || said["harbour-shop"] {
		t.Errorf("with the switch off the organizations say %v", said)
	}
	answers(t, asha.Send(http.MethodPut, myAnalytics, map[string]any{"included": false}, nil), http.StatusNotFound)
	answers(t, asha.Send(http.MethodPost, myNotice, nil, nil), http.StatusNotFound)
}

func Test_v1_me_product_analytics_update_is_the_persons_alone(t *testing.T) {
	client, _ := recording(t, nil)
	asha := signedInPerson(t, client, "admin@example.test")
	before := count(t, client, "activity_log", "true")
	for _, included := range []bool{false, false, true} {
		res := asha.Send(http.MethodPut, myAnalytics, map[string]any{"included": included}, nil)
		if got := dataOf[personalAnalytics](t, res); res.Status != http.StatusOK || got.Included != included || !got.NoticeSeen {
			t.Errorf("included %v answers %d %s", included, res.Status, res.Body)
		}
		if mine := analyticsOf(t, asha); mine.Included != included {
			t.Errorf("/me says %+v after %v", mine, included)
		}
		if out := count(t, client, "users", "product_analytics_opted_out_at is not null"); (out == 1) == included {
			t.Errorf("%d people are out after %v", out, included)
		}
	}
	if after := count(t, client, "activity_log", "true"); after != before {
		t.Errorf("the activity log says what a person chose: %d entries more", after-before)
	}
	answers(t, asha.Send(http.MethodPut, myAnalytics, map[string]any{"included": "perhaps"}, nil), http.StatusUnprocessableEntity)
	answers(t, asha.Send(http.MethodPut, myAnalytics, map[string]any{}, nil), http.StatusUnprocessableEntity)
	withoutToken(t, asha, http.MethodPut, myAnalytics, map[string]any{"included": true})
	answers(t, signedOut(t, client).Send(http.MethodPut, myAnalytics, map[string]any{"included": true}, nil), http.StatusUnauthorized)
}

func Test_v1_me_product_analytics_notice_is_noted_once(t *testing.T) {
	client, _ := recording(t, nil)
	exec(t, client, `update public.users set product_analytics_notice_seen_at = null`)
	asha := signedInPerson(t, client, "admin@example.test")
	first := client.Now()
	answers(t, asha.Send(http.MethodPost, myNotice, nil, nil), http.StatusNoContent)
	client.TravelTo(first.Add(time.Hour))
	answers(t, asha.Send(http.MethodPost, myNotice, nil, nil), http.StatusNoContent)
	if seen := value[time.Time](t, client, `select product_analytics_notice_seen_at from public.users where email = 'admin@example.test'`); seen.Sub(first).Abs() > time.Second {
		t.Errorf("seen at %s, not %s", seen, first)
	}
	if others := count(t, client, "users", "product_analytics_notice_seen_at is not null"); others != 1 || !analyticsOf(t, asha).NoticeSeen {
		t.Errorf("%d people saw it", others)
	}
	withoutToken(t, asha, http.MethodPost, myNotice, nil)
	answers(t, signedOut(t, client).Send(http.MethodPost, myNotice, nil, nil), http.StatusUnauthorized)
}

type organizationAnalytics struct {
	Included bool `json:"included"`
	Chosen   bool `json:"chosen"`
	OwnBrand bool `json:"own_brand"`
}

func Test_v1_organizations_product_analytics_is_chosen_by_its_administrators(t *testing.T) {
	client, _ := recording(t, nil)
	exec(t, client, `update public.organizations set product_analytics = null`)
	asha := signedInPerson(t, client, "admin@example.test")
	is := func(want organizationAnalytics) {
		t.Helper()
		if got := dataOf[organizationAnalytics](t, asha.Send(http.MethodGet, acmeAnalytics, nil, nil)); got != want {
			t.Errorf("the organization says %+v, not %+v", got, want)
		}
	}
	choose := func(included bool) {
		t.Helper()
		res := asha.Send(http.MethodPut, acmeAnalytics, map[string]any{"included": included}, nil)
		if got := dataOf[organizationAnalytics](t, res); res.Status != http.StatusOK || got.Included != included || !got.Chosen {
			t.Errorf("choosing %v answers %d %s", included, res.Status, res.Body)
		}
	}
	is(organizationAnalytics{OwnBrand: true})
	exec(t, client, `update public.billing_accounts set branded_at = null`)
	is(organizationAnalytics{Included: true})

	choose(false)
	choose(false)
	is(organizationAnalytics{Chosen: true})
	choose(true)
	is(organizationAnalytics{Included: true, Chosen: true})
	changes := value[string](t, client, `select string_agg(concat_ws(' ', attribute_changes::jsonb #>> '{old,product_analytics}', attribute_changes::jsonb #>> '{attributes,product_analytics}'), ', ' order by id)
		from public.activity_log where event = 'organization.product_analytics_changed' and causer_id = (select id from public.users where email = 'admin@example.test')`)
	if changes != "true false, false true" {
		t.Errorf("the activity log says %q", changes)
	}
	answers(t, superIn(t, client).Send(http.MethodGet, "/api/v1/admin/activity", nil, nil), http.StatusOK, "changed whether use of the portal is recorded for")

	answers(t, asha.Send(http.MethodPut, acmeAnalytics, map[string]any{"included": nil}, nil), http.StatusUnprocessableEntity)
	withoutToken(t, asha, http.MethodPut, acmeAnalytics, map[string]any{"included": true})
	exec(t, client, `update public.platform_settings set value = 'false' where key = 'product_analytics'`)
	platformsettings.Forget(client.Context())
	answers(t, asha.Send(http.MethodGet, acmeAnalytics, nil, nil), http.StatusNotFound)
	answers(t, asha.Send(http.MethodPut, acmeAnalytics, map[string]any{"included": false}, nil), http.StatusNotFound)
}

func Test_v1_organizations_product_analytics_refuses_everybody_else(t *testing.T) {
	client, _ := recording(t, nil)
	for who, status := range map[string]int{"viewer@example.test": http.StatusForbidden, "nobody@example.test": http.StatusNotFound, "": http.StatusUnauthorized} {
		browser := tests.NewBrowser(t, client.Client)
		if who != "" {
			browser = signedInPerson(t, client, who)
		}
		answers(t, browser.Send(http.MethodGet, acmeAnalytics, nil, nil), status)
		answers(t, browser.Send(http.MethodPut, acmeAnalytics, map[string]any{"included": false}, nil), status)
	}
	if chosen := value[bool](t, client, `select product_analytics from public.organizations where slug = 'acme-manufacturing'`); !chosen {
		t.Error("somebody without the permission changed it")
	}
}

// Tokens of agents and applications reach none of it.
func Test_v1_product_analytics_takes_a_browser_session_only(t *testing.T) {
	client, keys := outsideSetup(t)
	agent := newDrafting(t, client, keys, sharedOperator, "draft")
	for path, method := range map[string]string{acmeActivity: http.MethodPost, acmeAnalytics: http.MethodPut, myAnalytics: http.MethodPut, myNotice: http.MethodPost} {
		for _, bearer := range []string{agent.bearer, "97001|an-application-secret"} {
			res := tests.NewBrowser(t, client.Client).Send(method, path, map[string]any{"included": false}, map[string]string{"Authorization": "Bearer " + bearer})
			if res.Status != http.StatusUnauthorized {
				t.Errorf("%s %s with a token answers %d %s", method, path, res.Status, res.Body)
			}
		}
	}
}

// An account counts as branded from its first brand or address on, also after it is gone.
func Test_v1_billing_accounts_remember_their_first_brand_or_address(t *testing.T) {
	for first, path := range map[string]string{"brand": "/brand", "name": "/addresses/name", "domain": "/addresses/domain"} {
		t.Run(first, func(t *testing.T) {
			client := addressClient(t, nil)
			asha := signedInPerson(t, client, "admin@example.test")
			exec(t, client, `delete from public.portal_addresses where billing_account_id = 1`)
			exec(t, client, `delete from public.brands where billing_account_id = 1`)
			exec(t, client, `update public.billing_accounts set branded_at = null`)
			branded := func() *time.Time {
				return value[*time.Time](t, client, `select branded_at from public.billing_accounts where id = 1`)
			}
			body := map[string]any{"brand": map[string]any{"product_name": "Example Portal", "short_name": "Example", "support_url": nil, "revision": 0},
				"name": map[string]any{"name": "example-portal"}, "domain": map[string]any{"host": "portal.example.org"}}[first]
			if res := asha.Send(http.MethodPut, acmeGroup+path, body, nil); res.Status > 299 {
				t.Fatalf("%s answers %d %s", path, res.Status, res.Body)
			}
			at := branded()
			if at == nil || at.Sub(client.Now()).Abs() > time.Second {
				t.Fatalf("branded at %v", at)
			}
			if others := count(t, client, "billing_accounts", "branded_at is not null"); others != 1 {
				t.Errorf("%d accounts are branded", others)
			}
			client.TravelTo(client.Now().Add(time.Hour))
			if first != "brand" {
				address := value[string](t, client, `select uuid::text from public.portal_addresses where billing_account_id = 1`)
				if res := asha.Send(http.MethodDelete, acmeGroup+"/addresses/"+address, nil, nil); res.Status > 299 {
					t.Fatalf("releasing answers %d %s", res.Status, res.Body)
				}
				if res := asha.Send(http.MethodPut, acmeGroup+path, body, nil); res.Status > 299 {
					t.Fatalf("claiming again answers %d %s", res.Status, res.Body)
				}
			}
			if after := branded(); after == nil || !after.Equal(*at) {
				t.Errorf("branded at %v after more changes, not %v", after, at)
			}
		})
	}
}
