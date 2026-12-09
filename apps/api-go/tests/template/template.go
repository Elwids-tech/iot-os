// Package template is the database every test database is copied from: one the PHP
// migrations, the runtime's migrations and the permission seeders prepared, exactly
// as a stack's database is prepared (spec 041, FR-019, research R8).
//
// tooling/api-go/prepare-test-db builds it. A test package then gets its own copy with
// CREATE DATABASE ... TEMPLATE, which takes well under a second.
package template

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Name is the template database's name on the test server.
const Name = "api_go_template"

// Lock is the advisory lock test binaries and the preparation take turns under: roles
// and the template belong to the whole server.
const Lock = 41041

// Root is the repository's root.
func Root() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..")
}

// sources are what the template is built from, relative to the repository's root. A
// change to any file under them makes the template stale. The PHP application's code
// is among them because the template holds what it answers (the recorded examples).
var sources = []string{
	"apps/api/app",
	"apps/api/bootstrap/app.php",
	"apps/api/composer.lock",
	"apps/api/config",
	"apps/api/database/migrations",
	"apps/api/database/seeders",
	"apps/api/routes",
	"tooling/api-go/record-examples.php",
	"tooling/api-go/record-examples-geospatial.php",
	"tooling/api-go/record-examples-entities.php",
	"tooling/api-go/record",
	"services/runtime/internal/storage/schema.sql",
	"tooling/api-go/role.sql",
}

// Fingerprint names the sources' content. The template carries the fingerprint it
// was built from as its comment.
func Fingerprint() (string, error) {
	sum := sha256.New()
	for _, source := range sources {
		var files []string
		err := filepath.WalkDir(filepath.Join(Root(), source), func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				files = append(files, path)
			}

			return err
		})
		if err != nil {
			return "", err
		}
		slices.Sort(files)
		for _, file := range files {
			content, err := os.ReadFile(file)
			if err != nil {
				return "", err
			}
			relative, _ := filepath.Rel(Root(), file)
			fmt.Fprintf(sum, "%s\x00%d\x00", filepath.ToSlash(relative), len(content))
			sum.Write(content)
		}
	}

	return hex.EncodeToString(sum.Sum(nil)), nil
}

// ErrMissing and ErrStale say why a test cannot use the template; both are fixed by
// running tooling/api-go/prepare-test-db.
var (
	ErrMissing = errors.New("the test server has no template database: run tooling/api-go/prepare-test-db")
	ErrStale   = errors.New("the template database was built from another PHP application than this checkout has (its code, migrations or seeders changed): run tooling/api-go/prepare-test-db")
)

// Built returns the fingerprint the template on the server was built from, and
// whether there is a template at all.
func Built(ctx context.Context, conn *pgx.Conn) (fingerprint string, exists bool, err error) {
	var comment *string
	err = conn.QueryRow(ctx,
		"select shobj_description(oid, 'pg_database') from pg_database where datname = $1", Name).Scan(&comment)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if comment != nil {
		fingerprint = strings.TrimPrefix(*comment, "sources:")
	}

	return fingerprint, true, nil
}

// Check returns nil when the server's template was built from this checkout.
func Check(ctx context.Context, conn *pgx.Conn) error {
	want, err := Fingerprint()
	if err != nil {
		return err
	}
	built, exists, err := Built(ctx, conn)
	switch {
	case err != nil:
		return err
	case !exists:
		return ErrMissing
	case built != want:
		return ErrStale
	}

	return nil
}
