package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// An organization's settings (spec 041, Part 13b), replayed in the order the PHP
// application answered them, each at the time it was answered: groupings across the
// tree, the organization's own logos, the brand images anyone may fetch, and its
// required two-step sign-in. What the requests left is compared at the end.
func Test_v1_organizations_settings(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "org-settings.setup"))
	// The brand image the PHP application keeps on its disk, kept on this one.
	asset := tests.Recorded(t, "org-settings.asset-file")
	var encoded string
	if err := json.Unmarshal(asset.Request.Body, &encoded); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(tests.LocalDisk(t), filepath.FromSlash(asset.Request.Path))
	if err := os.MkdirAll(filepath.Dir(stored), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stored, content, 0o600); err != nil {
		t.Fatal(err)
	}

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		if login != "" {
			browser.Replay(login + ".csrf-cookie")
			browser.Replay(login)
		}

		return browser
	}
	vik, nora, asha, guest := open("org-settings.login.viewer"), open("org-settings.login.nobody"), open("org-settings.login"), open("")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "org-settings.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 50 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		step := strings.TrimPrefix(name, "org-settings.")
		switch {
		case tests.Recorded(t, name).Request.Method == "SQL":
			exec(t, client, recordedSQL(t, name))
		case strings.Contains(step, "viewer"):
			vik.Replay(name)
		case strings.Contains(step, "outsider"):
			nora.Replay(name)
		case strings.HasPrefix(step, "asset"):
			guest.Replay(name)
		default:
			asha.Replay(name)
		}
	}
	organizationEffects(t, client, "org-settings.effects")
}
