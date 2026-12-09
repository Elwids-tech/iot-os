package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests"
)

// The hierarchy's types (spec 041, T055): listed with the Site type made on first use,
// made with their rules, changed (the Site type keeps its fixed rules) and deleted
// when nothing uses or names them; replayed against what the PHP application answered.
// A type a request made has a UUID of this build's own, so later requests that name it
// name this build's.
func Test_v1_entity_types(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "types.setup"))
	exec(t, client, recordedSQL(t, "types.line"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made

		return browser
	}
	guest, nora, vik, asha := open(), open(), open(), open()
	order := recordedOrder(t, "types.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		browser := asha
		switch {
		case name == "types.csrf-cookie" || strings.HasSuffix(name, ".guest"):
			browser = guest
		case strings.Contains(name, ".nobody"):
			browser = nora
		case strings.Contains(name, ".viewer"):
			browser = vik
		}
		browser.Replay(name)
		switch name {
		case "types.store":
			made[entityTypeMade(t, name)] = value[string](t, client, `select uuid::text from public.entity_types where key = 'bay'`)
		case "types.store.self":
			made[entityTypeMade(t, name)] = value[string](t, client, `select uuid::text from public.entity_types where key = 'zone'`)
		}
	}
	t.Logf("%d recorded requests replayed", len(order))
	organizationEffects(t, client, "types.effects")
}

// entityTypeMade is the UUID PHP gave the type a recorded request made.
func entityTypeMade(t *testing.T, name string) string {
	var answer struct{ Data struct{ UUID string } }
	if err := json.Unmarshal(tests.Recorded(t, name).Response.Body, &answer); err != nil {
		t.Fatal(err)
	}

	return answer.Data.UUID
}
