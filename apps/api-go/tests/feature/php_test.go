package feature_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/domain/authorization"
	"app/support/php"
	"app/tests"
)

// The PHP class names the database stores (support/php, research R12). The table is
// compared with the PHP application's own classes and with what the prepared
// database holds, which the PHP application wrote.

func TestEveryClassInTheTableIsAClassOfThePHPApplication(t *testing.T) {
	for _, class := range php.Classes {
		relative, found := strings.CutPrefix(class, `App\`)
		if !found {
			t.Errorf("%s is not one of the PHP application's classes", class)

			continue
		}
		file := filepath.Join(tests.Root(), "apps", "api", "app", filepath.FromSlash(strings.ReplaceAll(relative, `\`, "/"))+".php")
		if _, err := os.Stat(file); err != nil {
			t.Errorf("the PHP application has no class %s: %v", class, err)
		}
	}
}

// The columns this build reads or writes a class name in. A port that touches another
// adds it here, and the names it meets to the table.
var classColumns = []struct{ table, column string }{
	{"model_has_roles", "model_type"},
	{"model_has_permissions", "model_type"},
}

func TestTheTableHasEveryClassThePreparedDatabaseNames(t *testing.T) {
	client := tests.New(t)

	met := 0
	for _, column := range classColumns {
		names, err := db.Select[string](client.Context(),
			"select distinct "+column.column+" from public."+column.table+" order by 1")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			met++
			if !slices.Contains(php.Classes, name) {
				t.Errorf("%s.%s names %s, which support/php does not have", column.table, column.column, name)
			}
		}
	}
	if met == 0 {
		t.Error("the prepared database names no class at all: the recorded examples should have given people roles")
	}
}

// A permission this build asks for by a name the PHP application never seeded would
// refuse everyone, silently.
func TestEveryPermissionNamedHereIsOneThePHPApplicationSeeds(t *testing.T) {
	client := tests.New(t)

	seeded, err := db.Select[string](client.Context(), "select name from public.permissions where guard_name = 'web'")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range authorization.Names {
		if !slices.Contains(seeded, name) {
			t.Errorf("the prepared database has no permission %q", name)
		}
	}
}
