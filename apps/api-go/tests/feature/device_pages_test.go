package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// A device's own page and its edits (spec 041, T058, Part D1): showing a device in
// detail, registering one, editing it and its place, archiving it, and one of its
// lifecycle operations, replayed in the order the PHP application was asked
// (tooling/api-go/record/devices-1-pages.php). A device registered here gets a UUID of
// its own, which stands in for PHP's from then on; what the requests left behind is
// compared at the end.
func Test_device_show_store_update_archive_operation(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "device-pages.setup"))
	exec(t, client, recordedSQL(t, "commands.setup"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made

		return browser
	}
	guest, asha, vik, nora := open(), open(), open(), open()
	guest.Replay("device-pages.csrf-cookie")
	asha.Replay("device-pages.login.admin.csrf-cookie")
	asha.Replay("device-pages.login.admin")
	vik.Replay("device-pages.login.viewer.csrf-cookie")
	vik.Replay("device-pages.login.viewer")
	nora.Replay("device-pages.login.nobody.csrf-cookie")
	nora.Replay("device-pages.login.nobody")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "device-pages.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		browser := asha
		switch {
		case strings.HasSuffix(name, ".guest"):
			browser = guest
		case strings.HasSuffix(name, ".viewer") || strings.Contains(name, ".beacon."):
			browser = vik
		case strings.HasSuffix(name, ".no-permission"):
			browser = nora
		}
		res := browser.Replay(name)
		// The UUID this build gave a new device stands in for PHP's from here on.
		var got, recorded struct {
			Data struct {
				UUID string `json:"uuid"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &got)
		json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded)
		if res.Status == 201 && got.Data.UUID != "" && recorded.Data.UUID != "" && got.Data.UUID != recorded.Data.UUID {
			made[recorded.Data.UUID] = got.Data.UUID
		}
	}

	organizationEffects(t, client, "device-pages.effects")
}
