package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// The billing catalog for the platform (spec 041, T078, Part 13a): tax rates, the
// operator's billing settings and plans, each group replayed in the order the PHP
// application was asked, from the template, then the rows it changed compared.

const billingManagerSecret = "GEZDGNBVGY3TQOJQ"

// billingBrowsers are a group's people: nobody, an organization's administrator, and
// Mona, who manages organizations behind her second step. A UUID the PHP application
// made is rewritten to the one this build made in its place, in every browser.
type billingBrowsers struct {
	guest, asha, mona *tests.Browser
	rewrite           map[string]string
}

func (b billingBrowsers) of(name string) *tests.Browser {
	switch {
	case strings.Contains(name, ".guest"):
		return b.guest
	case strings.Contains(name, ".admin"):
		return b.asha
	}

	return b.mona
}

// billingGroup replays a recorded group and compares its effects.
func billingGroup(t *testing.T, group string, setup bool) (*laraveltest.Client, billingBrowsers) {
	t.Helper()
	client := tests.New(t)
	if setup {
		exec(t, client, recordedSQL(t, group+".setup"))
	}
	people := billingBrowsers{guest: tests.NewBrowser(t, client.Client), asha: tests.NewBrowser(t, client.Client),
		mona: tests.NewBrowser(t, client.Client), rewrite: map[string]string{}}
	for _, browser := range []*tests.Browser{people.guest, people.asha, people.mona} {
		browser.Rewrite = people.rewrite
	}
	people.asha.Replay(group + ".login.admin.csrf-cookie")
	people.asha.Replay(group + ".login.admin")
	people.mona.Replay(group + ".login.manager.csrf-cookie")
	people.mona.Replay(group + ".login.manager")
	for _, name := range recordedOrder(t, group+".order") {
		if strings.HasSuffix(name, ".two-step") {
			tests.Matches(t, name, people.mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil))

			continue
		}
		res := people.of(name).Replay(name)
		if res.Status == http.StatusCreated {
			learnMadeUUID(t, name, []byte(res.Body), people.rewrite)
		}
	}
	organizationEffects(t, client, group+".effects")

	return client, people
}

// learnMadeUUID keeps the UUID this build gave a new row in place of the one the PHP
// application gave it.
func learnMadeUUID(t *testing.T, name string, body []byte, rewrite map[string]string) {
	t.Helper()
	var made, recorded struct {
		Data struct {
			UUID string `json:"uuid"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &made); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(tests.Recorded(t, name).Response.Body), &recorded); err != nil {
		t.Fatal(err)
	}
	if made.Data.UUID != "" && recorded.Data.UUID != "" {
		rewrite[recorded.Data.UUID] = made.Data.UUID
	}
}

func Test_v1_admin_billing_tax_rates(t *testing.T) {
	billingGroup(t, "billing-tax", true)
}

func Test_v1_admin_billing_settings(t *testing.T) {
	billingGroup(t, "billing-settings", false)
}

func Test_v1_admin_billing_plans(t *testing.T) {
	billingGroup(t, "billing-plans", true)
}

// A change to a plan that would email an owner waits for the billing emails: the
// whole request is refused and nothing changes.
func Test_v1_admin_billing_plans_update_held(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "billing-plans.setup"))
	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("billing-plans.login.manager.csrf-cookie")
	mona.Replay("billing-plans.login.manager")
	mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, billingManagerSecret, 0)}, nil).AssertStatus(http.StatusOK)

	growth := "/api/v1/admin/billing-plans/0b1a0000-0000-4000-8000-000000009301"
	// Acme Group, on Growth, has an owner: a shorter retention would email her.
	shorter := map[string]any{"devices": 10, "alerts": 500, "retention_days": 100, "branding": 1, "data_points": nil}
	res := mona.Send(http.MethodPatch, growth, map[string]any{"allowances": shorter, "confirm_affected": 1, "confirm_retention": true}, nil)
	res.AssertStatus(http.StatusNotImplemented)
	if !strings.Contains(string(res.Body), `"operation":"v1.admin.billing-plans.update"`) {
		t.Errorf("the refusal names another operation: %s", res.Body)
	}
	// A device limit at what Acme Group already holds would warn its owner too.
	exec(t, client, `update public.devices set limit_place_at = now() where id in (select device.id from public.devices device
		join public.organizations organization on organization.id = device.organization_id
		where organization.billing_account_id = (select billing_account_id from public.billing_plan_assignments where billing_plan_id = 9301 and ended_at is null)
		order by device.id limit 2)`)
	lower := map[string]any{"devices": 2, "alerts": 500, "retention_days": 400, "branding": 1, "data_points": nil}
	mona.Send(http.MethodPatch, growth, map[string]any{"allowances": lower, "confirm_affected": 1}, nil).AssertStatus(http.StatusNotImplemented)

	if floors := value[int](t, client, `select count(*) from public.telemetry_retention_floors`); floors != 0 {
		t.Errorf("%d retention floors were written", floors)
	}
	if allowance := value[int](t, client, `select value from public.billing_plan_allowances where billing_plan_id = 9301 and kind = 'devices'`); allowance != 10 {
		t.Errorf("the device limit is %d", allowance)
	}
}
