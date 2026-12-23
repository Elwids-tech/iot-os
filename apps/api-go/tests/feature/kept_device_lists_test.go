package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// A device whose adapter restarts or is paused, or whose changed birth waits for a
// review, is unknown and never offline (spec 018 D3, ADR-025).
func Test_device_unknown_to_the_runtime_is_never_listed_offline(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"DEVICE_RUNTIME_TOKEN": tests.RuntimeToken})
	exec(t, client, recordedSQL(t, "commands.setup"))
	exec(t, client, `update public.devices set lifecycle = 'active', deployment_generation = 1 where uuid in (?::uuid, ?::uuid)`, keptPlain, keptCollected)
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	asha, runtime := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	asha.SignIn("admin@example.test")
	const restarting, paused = "Adapter restarting; waiting for it to reconnect.", "Adapter paused; offline alerts resume when it is resumed."
	const review = "A source birth changed approved metrics. Review and activate a configuration to restore controls."
	const offlineAlerts = `select count(*) from public.automation_alerts where kind <> 'workflow'`
	before := value[int64](t, client, offlineAlerts)
	for n, one := range [][3]string{{keptCollected, keptCollectedConfiguration, restarting}, {keptPlain, keptPlainConfiguration, review}} {
		if res := runtime.Send(http.MethodPost, "/api/internal/devices/events", map[string]any{"uuid": fmt.Sprintf("00000000-0000-4000-8000-aaaab%07d", n), "type": "device.presence.v1",
			"payload": map[string]any{"organization_uuid": acme, "device_uuid": one[0], "configuration_uuid": one[1], "generation": 1, "presence": "unknown", "diagnostic": one[2]}}, asRuntime); res.Status != http.StatusOK {
			t.Fatalf("the presence answered %d %s", res.Status, res.Body)
		}
	}
	list := func(query string) map[string]string {
		t.Helper()
		res := asha.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/devices?per_page=100"+query, nil, nil)
		var page struct {
			Data []struct {
				UUID         string  `json:"uuid"`
				Presence     string  `json:"presence"`
				Diagnostic   *string `json:"diagnostic"`
				OfflineAlert any     `json:"offline_alert"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(res.Body), &page); err != nil || res.Status != http.StatusOK {
			t.Fatalf("the list answered %d %s", res.Status, res.Body)
		}
		found := map[string]string{}
		for _, row := range page.Data {
			why := ""
			if row.Diagnostic != nil {
				why = *row.Diagnostic
			}
			found[row.UUID] = fmt.Sprintf("%s %v %s", row.Presence, row.OfflineAlert, why)
		}

		return found
	}
	for _, adapter := range []struct{ status, diagnostic string }{{"running", restarting}, {"paused", paused}} {
		exec(t, client, `update public.device_adapters set status = ? where uuid = '00000000-0000-4000-8000-0000000c0f01'`, adapter.status)
		found := list("")
		if got := found[keptCollected]; got != "unknown <nil> "+adapter.diagnostic {
			t.Errorf("a device whose adapter is %s is %s", adapter.status, got)
		}
		if got := found[keptPlain]; got != "unknown <nil> "+review {
			t.Errorf("a device in review is %s", got)
		}
		offline := list("&status[]=offline&status[]=offline_alert")
		if offline[keptCollected] != "" || offline[keptPlain] != "" {
			t.Errorf("with the adapter %s, the offline devices are %v", adapter.status, offline)
		}
	}
	if alerts := value[int64](t, client, offlineAlerts); alerts != before {
		t.Errorf("%d offline alerts were made", alerts-before)
	}
}

// A profile's device count is for those who may see devices.
func Test_profile_list_counts_devices_only_for_those_who_see_devices(t *testing.T) {
	client := tests.New(t)
	acme := value[string](t, client, `select uuid::text from public.organizations where slug = 'acme-manufacturing'`)
	list := func(want bool, situation string) {
		t.Helper()
		vik := tests.NewBrowser(t, client.Client)
		vik.SignIn("viewer@example.test")
		res := vik.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/device-profiles?per_page=100", nil, nil)
		if res.Status != http.StatusOK || !strings.Contains(res.Body, `"uuid"`) || strings.Contains(res.Body, `"devices_count"`) != want {
			t.Errorf("%s, the profiles answer %d %s", situation, res.Status, res.Body)
		}
	}
	list(true, "seeing devices")
	exec(t, client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')
		and role_id in (select id from public.roles where name = 'member' and organization_id = (select id from public.organizations where slug = 'acme-manufacturing'))`)
	list(false, "without seeing devices")
}
