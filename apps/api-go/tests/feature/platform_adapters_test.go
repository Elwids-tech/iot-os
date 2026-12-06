package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// What the platform sees of an organization's adapters (spec 041, T051), replayed
// against what the PHP application answered.
func Test_v1_admin_organization_adapters(t *testing.T) {
	client := tests.New(t)
	zenith := `(select id from public.organizations where slug = 'zenith-depot')`
	exec(t, client, `insert into public.device_adapter_tenants (id, uuid, organization_id, listen_port, runtime_token, ingress_admin_password, private_ranges, created_at, updated_at)
		values (900, '0b0e0000-0000-4000-8000-000000000900', `+zenith+`, 41900, 'recorded', 'recorded', '["10.0.0.0/8","192.0.2.0/24"]', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`)
	exec(t, client, `insert into public.integration_applications (id, uuid, organization_id, name, abilities, device_uuids, created_at, updated_at)
		values (900, '0b0e0000-0000-4000-8000-000000000901', `+zenith+`, 'Recorded stream app', '[]', '[]', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`)
	exec(t, client, `insert into public.integration_stream_sessions (id, integration_application_id, organization_id, opened_at, last_seen_at, closed_at, device_count, last_position)
		values (901, 900, `+zenith+`, '2026-01-02 08:00:00', '2099-01-01 00:00:00', null, 12, '1700000000000-0'),
			(902, 900, `+zenith+`, '2026-01-01 08:00:00', '2099-01-01 00:00:00', null, 0, null),
			(903, 900, `+zenith+`, '2026-01-01 07:00:00', '2099-01-01 00:00:00', '2026-01-03 00:00:00', 3, null),
			(904, 900, `+zenith+`, '2026-01-01 06:00:00', '2026-01-01 06:30:00', null, 1, null)`)

	parts := []string{"building-writes", "adapter-private-ranges", "integration-streams"}
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	for _, part := range parts {
		guest.Replay("platform-adapters." + part + ".guest")
	}
	guest.Replay("platform-adapters.building-writes.update.guest")

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-adapters.login.admin.csrf-cookie")
	asha.Replay("platform-adapters.login.admin")
	for _, part := range parts {
		asha.Replay("platform-adapters." + part + ".admin")
	}
	asha.Replay("platform-adapters.building-writes.update.admin")

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-adapters.login.manager.csrf-cookie")
	mona.Replay("platform-adapters.login.manager")
	tests.Matches(t, "platform-adapters.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, part := range parts {
		for _, suffix := range []string{"", ".none", ".unknown", ".not-a-uuid"} {
			mona.Replay("platform-adapters." + part + suffix)
		}
	}
	for _, name := range []string{
		"platform-adapters.building-writes.update.check.empty", "platform-adapters.building-writes.update.check.text",
		"platform-adapters.building-writes.update.check.null", "platform-adapters.building-writes.update.check.list",
		"platform-adapters.building-writes.update.unknown", "platform-adapters.building-writes.update",
		"platform-adapters.building-writes.update.again", "platform-adapters.building-writes.update.off",
	} {
		mona.Replay(name)
	}
	organizationEffects(t, client, "platform-adapters.effects")

	guest.Replay("platform-adapters.ranges.update.guest")
	asha.Replay("platform-adapters.ranges.update.admin")
	for _, check := range []string{"empty", "null", "text", "items", "keyed", "too-many", "not-a-range", "wide",
		"prefix-text", "two-prefixes", "loopback", "everything", "metadata", "link-local-v6",
		"zone", "leading-zero", "mapped-zero", "mapped", "mapped-hex"} {
		mona.Replay("platform-adapters.ranges.update.check." + check)
	}
	for _, name := range []string{"unknown", "not-a-uuid", "", "same", "none", "none-without-tenant", "full"} {
		if name != "" {
			name = "." + name
		}
		mona.Replay("platform-adapters.ranges.update" + name)
	}
	exec(t, client, `update public.device_adapter_tenants set listen_port = 19500 where id = 900`)
	mona.Replay("platform-adapters.ranges.update.first")
	organizationEffects(t, client, "platform-adapters.ranges.effects")
}
