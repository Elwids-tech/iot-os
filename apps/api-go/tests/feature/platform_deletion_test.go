package feature_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/tests"
)

// Deleting an organization, for the platform (spec 041, T051), replayed against what
// the PHP application answered.
func Test_v1_admin_organization_deletion(t *testing.T) {
	client := tests.New(t)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "platform-deletion.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("platform-deletion.show.guest")
	guest.Replay("platform-deletion.destroy.guest")

	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("platform-deletion.login.admin.csrf-cookie")
	asha.Replay("platform-deletion.login.admin")
	asha.Replay("platform-deletion.show.admin")
	asha.Replay("platform-deletion.destroy.admin")

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("platform-deletion.login.manager.csrf-cookie")
	mona.Replay("platform-deletion.login.manager")
	tests.Matches(t, "platform-deletion.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	for _, name := range []string{"unknown", "not-a-uuid", "acme", "harbour", "beacon", "doomed"} {
		mona.Replay("platform-deletion.show." + name)
	}
	mona.Replay("platform-deletion.destroy.unknown")
	for _, check := range []string{"empty", "null", "blank", "number", "list", "other", "case"} {
		mona.Replay("platform-deletion.destroy.check." + check)
	}
	for _, name := range []string{"blocked", "", "again"} {
		if name != "" {
			name = "." + name
		}
		mona.Replay("platform-deletion.destroy" + name)
	}
	organizationEffects(t, client, "platform-deletion.effects")
}

// Threshold sets need nothing from an organization's deletion (spec 048): each belongs
// to a device profile, which keeps the organization until it is deleted, and goes with
// its profile, an override with its device too.
func Test_threshold_sets_go_with_their_profile_and_device(t *testing.T) {
	s := newThresholds(t)
	s.save(s.warmRanges(0, nil))
	s.save(s.warmRanges(0, func(body map[string]any) { body["device"] = coldRoomTwo }))
	count := func() int { return value[int](t, s.client, `select count(*) from public.threshold_sets`) }

	exec(t, s.client, `delete from public.device_configurations where device_id = (select id from public.devices where uuid = ?::uuid)`, coldRoomTwo)
	exec(t, s.client, `delete from public.devices where uuid = ?::uuid`, coldRoomTwo)
	if left := count(); left != 2 {
		t.Errorf("%d sets after the device, want the profile's and Harbour Shop's", left)
	}
	// Its versions, which keep a profile themselves, first.
	exec(t, s.client, `delete from public.device_configurations where device_id = (select id from public.devices where uuid = ?::uuid)`, harbourRoom)
	exec(t, s.client, `delete from public.device_profile_artifacts where device_profile_id = (select id from public.device_profiles where uuid = ?::uuid)`, harbourProfile)
	exec(t, s.client, `delete from public.device_profiles where uuid = ?::uuid`, harbourProfile)
	if left := count(); left != 1 {
		t.Errorf("%d sets after the profile, want the other profile's", left)
	}
}
