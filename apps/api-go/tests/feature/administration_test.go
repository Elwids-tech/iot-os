package feature_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// An organization's context, administration overview and name (spec 041, T051),
// replayed against what the PHP application answered, in the order it answered: the
// rename shows in the answers after it.

const managerSecret = "GEZDGNBVGY3TQOJQ"

func organizationEffects(t *testing.T, client *laraveltest.Client, name string) {
	t.Helper()
	effects := tests.Recorded(t, name)
	var query string
	if err := json.Unmarshal(effects.Request.Body, &query); err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(effects.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(value[string](t, client, query)), &got); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(got, want) {
		return
	}
	// Each part that differs, as JSON.
	gotParts, isMap := got.(map[string]any)
	wantParts, alsoMap := want.(map[string]any)
	if !isMap || !alsoMap {
		t.Errorf("%s: this build left %v\nPHP left %v", name, got, want)

		return
	}
	for key := range wantParts {
		if !reflect.DeepEqual(gotParts[key], wantParts[key]) {
			this, _ := json.Marshal(gotParts[key])
			php, _ := json.Marshal(wantParts[key])
			t.Errorf("%s: %s differs\nthis build: %s\nPHP:        %s", name, key, this, php)
		}
	}
	for key := range gotParts {
		if _, known := wantParts[key]; !known {
			t.Errorf("%s: this build left %s, which PHP did not", name, key)
		}
	}
}

func Test_v1_organizations_context_administration_and_name(t *testing.T) {
	client := tests.New(t)
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("organization.context.guest")
	guest.Replay("organization.administration.guest")
	guest.Replay("organization.name.guest")

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("organization.login.admin.csrf-cookie")
	admin.Replay("organization.login.admin")
	for _, name := range []string{
		"organization.context", "organization.context.logo", "organization.context.other", "organization.context.unknown",
		"organization.context.not-a-uuid", "organization.administration", "organization.administration.moderator",
		"organization.administration.other", "organization.administration.unknown", "organization.administration.not-a-uuid",
		"organization.name.check.empty", "organization.name.check.blank", "organization.name.check.number",
		"organization.name.check.list", "organization.name.check.long", "organization.name.same", "organization.name",
		"organization.name.other", "organization.name.moderator", "organization.name.unknown", "organization.name.method",
	} {
		admin.Replay(name)
	}

	viewer := tests.NewBrowser(t, client.Client)
	viewer.Replay("organization.login.viewer.csrf-cookie")
	viewer.Replay("organization.login.viewer")
	viewer.Replay("organization.context.viewer")
	viewer.Replay("organization.administration.member")
	viewer.Replay("organization.name.member")

	required := tests.NewBrowser(t, client.Client)
	required.Replay("organization.login.required.csrf-cookie")
	required.Replay("organization.login.required")
	required.Replay("organization.context.two-step-owed")
	required.Replay("organization.administration.two-step-owed")

	manager := tests.NewBrowser(t, client.Client)
	manager.Replay("organization.login.manager.csrf-cookie")
	manager.Replay("organization.login.manager")
	tests.Matches(t, "organization.login.manager.two-step", manager.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	manager.Replay("organization.context.manager")
	manager.Replay("organization.administration.manager")
	manager.Replay("organization.name.manager")
	organizationEffects(t, client, "organization.name.effects")
}

func Test_v1_organizations_context_LinksToTheAccountsMainAddress(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"PORTAL_ADDRESSES": "on", "PORTAL_ADDRESSES_DOMAIN": "portal.example.test"})
	// Where the recorded answers stood: Acme renamed, a custom domain beside its name.
	exec(t, client, `update public.organizations set name = 'Acme Works' where slug = 'acme-manufacturing'`)
	exec(t, client, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, created_at, updated_at)
		select gen_random_uuid(), billing_account_id, 'domain', 'monitor.example.test', 'active', now(), now()
		from public.organizations where slug = 'acme-manufacturing'`)

	admin := tests.NewBrowser(t, client.Client)
	admin.Replay("organization.login.addresses.csrf-cookie")
	admin.Replay("organization.login.addresses")
	// Without the custom domain allowance, the name.
	admin.Replay("organization.context.address")
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
		select billing_account_id, 'custom_domain', 1, 'test', (select id from public.users where email = 'super@example.test'), now(), now()
		from public.organizations where slug = 'acme-manufacturing'`)
	admin.Replay("organization.context.domain")
	admin.Replay("organization.context.plain")
}
