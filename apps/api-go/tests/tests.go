// Package tests builds the application for a test, on a database prepared the way the
// stack prepares one: the PHP application's tables in `public`, the empty schema
// `api_go`, and the Go application's own role, which every test connects as.
//
// The tests need PostgreSQL. Point API_GO_TEST_DATABASE_URL at a server, as a role
// that may create databases and roles:
//
//	API_GO_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable go test ./...
package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/internal/buildinfo"
)

const (
	role         = "iot_api_go"
	rolePassword = "iot_api_go_test_only"
)

// New returns a client for the application on the test database. Each test runs in a
// transaction that is rolled back when it ends.
func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	options := bootstrap.Options()
	env := config.NewEnv(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"DATABASE_URL":      database(t),
		"CACHE_STORE":       "memory",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SESSION_DRIVER":    "memory",
	})
	options.Config = config.FromEnv(env)

	with = append([]laraveltest.Option{laraveltest.RefreshDatabase}, with...)

	return laraveltest.New(t, options, with...)
}

// AdminURL is the test database as the role that owns it, for a test that has to
// look at the database from outside the application's role.
func AdminURL(t testing.TB) string {
	t.Helper()
	database(t)

	return prepared.admin
}

// AppURL is the test database as the Go application's own role, for a test that runs
// the built application as a process.
func AppURL(t testing.TB) string {
	t.Helper()

	return database(t)
}

// Root is the repository's root, for reading the shared contracts.
func Root() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

var prepared struct {
	sync.Once
	admin, app string
	err        error
}

// database prepares this test binary's database once and returns its URL for the Go
// application's role.
func database(t testing.TB) string {
	t.Helper()

	prepared.Do(func() { prepared.admin, prepared.app, prepared.err = prepare() })
	if prepared.err != nil {
		t.Fatalf("preparing the test database: %v", prepared.err)
	}

	return prepared.app
}

func prepare() (admin, app string, err error) {
	server := os.Getenv("API_GO_TEST_DATABASE_URL")
	if server == "" {
		return "", "", fmt.Errorf("API_GO_TEST_DATABASE_URL is not set; see apps/api-go/tests/tests.go")
	}
	base, err := url.Parse(server)
	if err != nil {
		return "", "", err
	}

	// One database per test package (a test runs in its package's folder), so packages
	// can run side by side and a run replaces the database of the one before.
	folder, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(folder))
	name := "api_go_test_" + hex.EncodeToString(sum[:6])

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		return "", "", err
	}
	defer conn.Close(ctx)

	// Roles belong to the whole server, so test binaries take turns here.
	if _, err := conn.Exec(ctx, "select pg_advisory_lock(41041)"); err != nil {
		return "", "", err
	}
	for _, statement := range []string{
		"drop database if exists " + name + " with (force)",
		"create database " + name,
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return "", "", err
		}
	}

	adminURL := *base
	adminURL.Path = "/" + name
	target, err := pgx.Connect(ctx, adminURL.String())
	if err != nil {
		return "", "", err
	}
	defer target.Close(ctx)

	for _, file := range []string{
		filepath.Join(Root(), "apps", "api-go", "tests", "testdata", "public.sql"),
		filepath.Join(Root(), "tooling", "api-go", "role.sql"),
	} {
		sql, err := os.ReadFile(file)
		if err != nil {
			return "", "", err
		}
		if _, err := target.Exec(ctx, string(sql)); err != nil {
			return "", "", fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
	}
	// The database looks as if the PHP migrations of this commit had run.
	if _, err := target.Exec(ctx, "insert into public.migrations (migration, batch) values ($1, 1)", buildinfo.Load().Schema); err != nil {
		return "", "", err
	}
	if _, err := target.Exec(ctx, "alter role "+role+" login password '"+rolePassword+"'"); err != nil {
		return "", "", err
	}

	appURL := adminURL
	appURL.User = url.UserPassword(role, rolePassword)

	return adminURL.String(), appURL.String(), nil
}
