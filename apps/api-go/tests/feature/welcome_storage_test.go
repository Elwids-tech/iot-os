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

// The last routes outside the contract (spec 041, Part 13g-5), replayed in the order the
// PHP application answered them: the welcome page, and the local disk's signed URLs,
// served and uploaded to, refused when the signature is missing, wrong, for another
// path or expired, or when the path climbs out of the disk. Production's refusal is
// replayed under production.
func Test_welcome_and_local_storage(t *testing.T) {
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "storage.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 20 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	replay := func(t *testing.T, env map[string]string, names []string) {
		client := tests.NewWithEnv(t, env)
		// The files the PHP application kept on its disk, kept on this one.
		for _, name := range []string{"storage.file.0", "storage.file.1", "storage.file.2"} {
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
		guest.Address = "203.0.113.71"
		guest.Clock = func(at time.Time) { client.TravelTo(at) }
		for _, name := range names {
			guest.Replay(name)
		}
	}
	last := len(order) - 1
	if order[last] != "storage.production" {
		t.Fatalf("the last request recorded is %s, not storage.production", order[last])
	}
	t.Run("local", func(t *testing.T) { replay(t, map[string]string{}, order[:last]) })
	t.Run("production", func(t *testing.T) { replay(t, map[string]string{"APP_ENV": "production"}, order[last:]) })
}
