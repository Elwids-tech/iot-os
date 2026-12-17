package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/tests"
)

// What a portal address is given before the app starts (spec 041, Part 13e), replayed
// in the order the PHP application answered it, with addresses on under the recorded
// domain: runtime-config.js, the manifest and the icons, for addresses that serve, have
// moved or do not, and for the platform's own host; and the proxy asking whether a host
// is in use (Part 13g-3).
func Test_v1_portal_bootstrap(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"PORTAL_ADDRESSES": "on", "PORTAL_ADDRESSES_DOMAIN": "portal.example.test",
		"PORTAL_ADDRESSES_TOKEN": "recorded-ask-token-0123456789abcdef", "PLATFORM_URL": "https://platform.example.test"})
	exec(t, client, recordedSQL(t, "bootstrap.setup"))
	// The brand's icon files the PHP application keeps on its disk, kept on this one.
	for _, name := range []string{"bootstrap.file.0", "bootstrap.file.1"} {
		file := tests.Recorded(t, name)
		var encoded string
		if err := json.Unmarshal(file.Request.Body, &encoded); err != nil {
			t.Fatal(err)
		}
		content, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		stored := filepath.Join(tests.LocalDisk(t), filepath.FromSlash(file.Request.Path))
		if err := os.MkdirAll(filepath.Dir(stored), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stored, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	guest := tests.NewBrowser(t, client.Client)
	guest.Clock = func(at time.Time) { client.TravelTo(at) }
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "bootstrap.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 20 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		guest.Replay(name)
	}
}
