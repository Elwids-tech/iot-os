package feature_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/support/php"
	"app/tests"
)

// A device's configuration and lifecycle (spec 041, T058, Part D2): saving its draft,
// what its profile suggests mapping, checking it with the runtime, activating it or
// rolling it back, deactivating it, and stopping or resuming it, replayed in the order
// the PHP application was asked (tooling/api-go/record/devices-2-config.php). The SQL
// steps between requests run at the same places; what the requests left behind is
// compared at the end.
func Test_device_configuration_and_lifecycle(t *testing.T) {
	client, runtime := tests.NewWithRuntime(t)
	exec(t, client, recordedSQL(t, "device-config.setup"))

	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime = runtime

		return browser
	}
	guest, asha, vik := open(), open(), open()
	guest.Replay("device-config.csrf-cookie")
	asha.Replay("device-config.login.admin.csrf-cookie")
	asha.Replay("device-config.login.admin")
	vik.Replay("device-config.login.viewer.csrf-cookie")
	vik.Replay("device-config.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "device-config.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		switch {
		case strings.HasSuffix(name, ".sql"):
			exec(t, client, recordedSQL(t, name))
		case strings.HasSuffix(name, ".guest"):
			guest.Replay(name)
		case strings.HasSuffix(name, ".viewer"):
			vik.Replay(name)
		default:
			asha.Replay(name)
		}
	}

	organizationEffects(t, client, "device-config.effects")

	// Every configuration made here names its hash as PHP takes it: the sha256 of the
	// definition's canonical JSON.
	made, err := db.Select[struct {
		Hash       string
		Definition string
	}](client.Context(), `select c.definition_hash as hash, c.definition::text as definition from public.device_configurations c
		join public.devices d on d.id = c.device_id where d.code like 'cfg-%' and c.uuid::text not like '00000000-0000-4000-8000-0000000d2%'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(made) == 0 {
		t.Fatal("no configuration was made")
	}
	for _, row := range made {
		definition, _ := php.Decode([]byte(row.Definition))
		sum := sha256.Sum256([]byte(php.EncodeCanonical(definition)))
		if hex.EncodeToString(sum[:]) != row.Hash {
			t.Errorf("a configuration's hash is not its canonical JSON's: %s", row.Definition)
		}
	}
}

// CanonicalJson::encode, as the PHP application wrote it for a document with the cases
// that differ from plain JSON.
func Test_canonical_json_is_php_s(t *testing.T) {
	example := tests.Recorded(t, "device-config.canonical")
	var input, want string
	if err := json.Unmarshal(example.Request.Body, &input); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(example.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	decoded, ok := php.Decode([]byte(input))
	if !ok {
		t.Fatal("the recorded document is not JSON")
	}
	if got := php.EncodeCanonical(decoded); got != want {
		t.Errorf("canonical JSON:\n got %s\nwant %s", got, want)
	}
}
