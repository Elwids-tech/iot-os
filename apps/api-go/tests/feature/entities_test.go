package feature_test

import (
	"strings"
	"testing"

	"app/tests"
)

// Reading the hierarchy (spec 041, T055): a level of the tree, archived or not, a
// search by name or path, one entity with its breadcrumb, effective time zone and the
// rules it breaks, and a path name suggested from a display name; replayed against
// what the PHP application answered. Another organization's entity is not found.
func Test_v1_entities_read(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "entities.setup"))

	open := func() *tests.Browser { return tests.NewBrowser(t, client.Client) }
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
		browser.Replay(name)
	}
	t.Logf("%d recorded requests replayed", len(order))
}
