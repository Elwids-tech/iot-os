package feature_test

import (
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/tests"
)

// The API and its workers share one cache table but not one `APP_NAME`: the workers'
// containers set none. What either keeps, a lock or a batch's results, is under the same
// key whatever the name is.
func Test_cache_keys_do_not_follow_the_application_name(t *testing.T) {
	for _, name := range []string{"", "IoT OS API"} {
		client := tests.NewWithEnv(t, map[string]string{"APP_NAME": name, "CACHE_STORE": "database"})
		exec(t, client, `delete from api_go.cache`)
		browser := tests.NewBrowser(t, client.Client)
		// A sign-in attempt is counted in the cache.
		browser.Send("GET", "/sanctum/csrf-cookie", nil, nil)
		browser.Send("POST", "/api/v1/auth/login", map[string]any{"email": "nobody@example.test", "password": "wrong"}, nil)
		keys, err := db.Select[string](client.Context(), `select key from api_go.cache`)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) == 0 {
			t.Fatalf("APP_NAME %q: the attempt left nothing in the cache", name)
		}
		for _, key := range keys {
			if !strings.HasPrefix(key, "api_") {
				t.Errorf("APP_NAME %q: the key %s does not start with api_", name, key)
			}
		}
	}
}
