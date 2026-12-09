package feature_test

import (
	"strings"
	"testing"

	"app/tests"
)

// The hierarchy's entities (spec 041, T055): a level of the tree, archived or not, a
// search by name or path, one entity with its breadcrumb, effective time zone and the
// rules it breaks, and a path name suggested from a display name; entities made,
// changed (renaming the branch, retyped), archived out of a scope and a group,
// restored and deleted, each with its rules. Replayed against what the PHP application
// answered, and the tree, its history and the activity log each build left compared.
// Another organization's entity is not found.
func Test_v1_entities(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "entities.setup"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Rewrite = made

		return browser
	}
	guest, nora, vik, asha := open(), open(), open(), open()
	order := recordedOrder(t, "entities.order")
	if len(order) == 0 {
		t.Fatal("no recorded request to replay")
	}
	for _, name := range order {
		browser := asha
		switch {
		case name == "entities.csrf-cookie" || strings.HasSuffix(name, ".guest"):
			browser = guest
		case strings.Contains(name, ".nobody"):
			browser = nora
		case strings.Contains(name, ".viewer"):
			browser = vik
		}
		if name == "entities.store.viewer" {
			// The writes' fixtures come after the reads, as they were recorded.
			exec(t, client, recordedSQL(t, "entities.writes.setup"))
		}
		browser.Replay(name)
		// An entity a request made has a UUID of this build's own.
		if called, ok := map[string]string{"entities.store": "Area 2", "entities.store.site": "Yard B", "entities.store.bin": "Bin 1", "entities.store.reused": "Area 9",
			"entities.sites.store": "Depot", "entities.sites.store.again": "Depot!"}[name]; ok {
			made[entityTypeMade(t, name)] = value[string](t, client, `select uuid::text from public.entities where name = '`+called+`'`)
		}
	}
	t.Logf("%d recorded requests replayed", len(order))
	organizationEffects(t, client, "entities.effects")
}
