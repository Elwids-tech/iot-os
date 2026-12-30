package feature_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"app/domain/entities"
	"app/tests"
)

// A place takes an icon from the set and a color of its own, and gives them back.
func Test_v1_organizations_entities_TakeAnIconAndAColor(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "apps.setup"))
	manager := signedInPerson(t, client, "admin@example.test")
	path := acmeManagedPath + "/entities/" + entityNamed(t, client, "PackagingHall")
	look := func() string {
		t.Helper()

		return value[string](t, client, `select coalesce(icon, '-') || ' ' || coalesce(color, '-') from public.entities where path_name = 'PackagingHall'`)
	}

	res := manager.Send(http.MethodPatch, path, map[string]any{"icon": "snowflake", "color": "#378ADD"}, nil)
	if res.Status != http.StatusOK || !strings.Contains(res.Body, `"icon":"snowflake","color":"#378add"`) {
		t.Fatalf("the change answered %d %s", res.Status, res.Body)
	}
	if got := look(); got != "snowflake #378add" {
		t.Errorf("stored %q", got)
	}
	// A change of something else keeps them, and the tree lists them.
	manager.Send(http.MethodPatch, path, map[string]any{"description": "Cold store"}, nil)
	if res := manager.Send(http.MethodGet, acmeManagedPath+"/entities/search?q=PackagingHall", nil, nil); !strings.Contains(res.Body, `"icon":"snowflake"`) {
		t.Errorf("the search answered %s", res.Body)
	}

	for field, wrong := range map[string]any{"icon": "unicorn", "color": "red"} {
		if res := manager.Send(http.MethodPatch, path, map[string]any{field: wrong}, nil); res.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s %v answered %d", field, wrong, res.Status)
		}
	}
	if res := manager.Send(http.MethodPatch, path, map[string]any{"icon": nil, "color": nil}, nil); res.Status != http.StatusOK || look() != "- -" {
		t.Errorf("clearing answered %d and left %q", res.Status, look())
	}
}

// The contract lists the icons the API accepts, which the portal's client is typed by.
func Test_entityIconsMatchTheContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(tests.Root(), "contracts", "openapi", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Components struct {
			Schemas struct {
				EntityIcon struct{ Enum []string }
			}
		}
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(contract.Components.Schemas.EntityIcon.Enum, entities.Icons) {
		t.Fatalf("the contract lists %v, the API %v", contract.Components.Schemas.EntityIcon.Enum, entities.Icons)
	}
}
