// Package tests builds the application for a test, on a database prepared the way the
// stack prepares one: the PHP application's and the runtime's tables, the permission
// rows, the empty schema `api_go`, and the Go application's own role, which every
// test connects as.
//
// The tests need a throwaway PostgreSQL server with TimescaleDB. Point
// API_GO_TEST_DATABASE_URL at it as a superuser, build the template once (and again
// after a new PHP migration), then run the tests:
//
//	export API_GO_TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable
//	../../tooling/api-go/prepare-test-db
//	GOWORK=off go test ./...
//
// Each test package gets its own copy of the template, and each test runs in a
// transaction that is rolled back. NewCommitted is for the tests that have to see
// requests wait for each other.
package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"

	"go.laravel.com/routing"

	"app/bootstrap"
	ported "app/conformance"
	"app/support/conformance"
	"app/tests/template"
)

// AppKey is the application key of the tests, the one the PHP application recorded the
// examples with.
const AppKey = "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

const (
	role         = "iot_api_go"
	rolePassword = "iot_api_go_test_only"
)

// New returns a client for the application on the test database. Each test runs in a
// transaction that is rolled back when it ends.
func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return build(t, nil, nil, with...)
}

// NewWithEnv is New with more environment variables, read as a deployment would set
// them.
func NewWithEnv(t testing.TB, env map[string]string, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return build(t, nil, env, with...)
}

// NewWithRuntime returns a client for an application whose device runtime is a fake
// that answers what the PHP application's fake answered (tests/runtime.go).
func NewWithRuntime(t testing.TB, with ...laraveltest.Option) (*laraveltest.Client, *Runtime) {
	t.Helper()
	runtime := newRuntime(t)

	return build(t, nil, runtimeVariables(runtime), with...), runtime
}

// NewWithRuntimeEnv is NewWithRuntime with more environment variables.
func NewWithRuntimeEnv(t testing.TB, env map[string]string, with ...laraveltest.Option) (*laraveltest.Client, *Runtime) {
	t.Helper()
	runtime := newRuntime(t)
	variables := runtimeVariables(runtime)
	for name, value := range env {
		variables[name] = value
	}

	return build(t, nil, variables, with...), runtime
}

// NewWithProviders is NewWithRuntime whose fake also stands in for the AI providers:
// OpenAI under /openai/v1 and Anthropic under /anthropic/v1.
func NewWithProviders(t testing.TB, env map[string]string, with ...laraveltest.Option) (*laraveltest.Client, *Runtime) {
	t.Helper()
	runtime := newRuntime(t)
	variables := runtimeVariables(runtime)
	variables["OPENAI_URL"] = runtime.URL + "/openai/v1"
	variables["ANTHROPIC_URL"] = runtime.URL + "/anthropic/v1"
	for name, value := range env {
		variables[name] = value
	}

	return build(t, nil, variables, with...), runtime
}

// runtimeVariables point the device runtime, the adapter manager and broker-admin at the
// fake.
func runtimeVariables(runtime *Runtime) map[string]string {
	return map[string]string{"DEVICE_RUNTIME_URL": runtime.URL, "DEVICE_RUNTIME_TOKEN": RuntimeToken,
		"IOT_ADAPTER_MANAGER_URL": runtime.URL, "IOT_ADAPTER_MANAGER_TOKEN": ManagerToken,
		"DEVICE_BROKER_ADMIN_URL": runtime.URL, "DEVICE_BROKER_ADMIN_TOKEN": BrokerAdminToken}
}

// Probe is an application changed for one test of the test tooling itself: routes
// that exist nowhere else, behind a gate list of the test's own.
type Probe struct {
	// Open lists the operations the gate lets through, by operationId; each gets the
	// hash of the committed contract.
	Open []string
	// Routes registers the routes that answer them.
	Routes func(route *routing.Router)
}

// NewProbe returns a client for a probe. Its responses are checked against the
// contract like any other, and are not written to the record: they are evidence of
// nothing.
func NewProbe(t testing.TB, probe Probe, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return build(t, &probe, nil, with...)
}

// localRoots are the folders the tests' `local` disks keep their files in, by test.
var localRoots sync.Map

// LocalDisk is the folder the test's `local` disk keeps its files in, for a fixture
// file the PHP application would have stored there (a brand image).
func LocalDisk(t testing.TB) string {
	t.Helper()
	root, found := localRoots.Load(t)
	if !found {
		t.Fatal("the test has no application with a local disk")
	}

	return root.(string)
}

// build is assemble with each test's work in a transaction that is rolled back.
func build(t testing.TB, probe *Probe, more map[string]string, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return assemble(t, probe, more, append([]laraveltest.Option{laraveltest.RefreshDatabase}, with...)...)
}

func assemble(t testing.TB, probe *Probe, more map[string]string, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	options := bootstrap.Options()
	variables := map[string]string{
		"APP_ENV":   "testing",
		"APP_DEBUG": "true",
		"APP_KEY":   AppKey,
		// The deployment the answers were recorded in.
		"APP_NAME":                         "Laravel",
		"APP_URL":                          "http://localhost",
		"FRONTEND_URL":                     "http://localhost:5173",
		"ADMIN_FRONTEND_URL":               "http://localhost:5174",
		"SANCTUM_STATEFUL_DOMAINS":         "localhost:5173,localhost:5174",
		"CORS_ALLOWED_ORIGINS":             "http://localhost:5173,http://localhost:5174",
		"IOT_ADAPTERS_ENABLED":             "false",
		"IOT_AGENTS_ENABLED":               "false",
		"IOT_PARTNER_CONNECTIONS_ENABLED":  "false",
		"IOT_SIGN_IN_APPLICATIONS_ENABLED": "false",
		"PORTAL_ADDRESSES":                 "off",
		"BCRYPT_ROUNDS":                    "4",
		"DATABASE_URL":                     database(t),
		"CACHE_STORE":                      "memory",
		"MAIL_MAILER":                      "log",
		"OTEL_SDK_DISABLED":                "true",
		"QUEUE_CONNECTION":                 "sync",
		"SESSION_DRIVER":                   "memory",
		// No runtime unless a test brings its fake one: it is "not configured".
		"DEVICE_RUNTIME_TOKEN": "",
	}
	for name, value := range more {
		variables[name] = value
	}
	env := config.NewEnv(variables)
	// The services read Env and the framework reads Config: both from the same variables.
	options.Env = env
	options.Config = config.FromEnv(env)
	// Files a test stores (a ticket's attachments) go to a folder of its own, gone with it.
	if local, isLocal := options.Config.Filesystems.Disks["local"].(config.LocalDisk); isLocal {
		local.Root = t.TempDir()
		options.Config.Filesystems.Disks["local"] = local
		localRoots.Store(t, local.Root)
		t.Cleanup(func() { localRoots.Delete(t) })
	}

	// Outermost, so it sees every response as a client would (tests/conformance.go).
	check := newChecker(t)
	application := options.Middleware
	options.Middleware = func(m *laravel.Middleware, cfg *config.Config) {
		if application != nil {
			application(m, cfg)
		}
		m.Global.Prepend(check)
	}

	if probe != nil {
		list := ported.List{Version: 1, Operations: map[string]ported.Entry{}}
		for _, id := range probe.Open {
			operation, ok := contract().operations[id]
			if !ok {
				t.Fatalf("the contract has no operation %s", id)
			}
			list.Operations[id] = ported.Entry{Contract: operation.hash, PortedIn: "probe"}
		}
		conformance.UseList(&list)
		t.Cleanup(func() { conformance.UseList(nil) })
		check.list, check.silent = &list, true

		bare := options.Routes.Bare
		options.Routes.Bare = func(route *routing.Router, cfg *config.Config) {
			bare(route, cfg)
			probe.Routes(route)
		}
	}

	client := laraveltest.New(t, options, with...)
	// The recorded answers hold times counted from when they were given (a retention
	// date, minutes left on a code), and so do the cast's rows. The application's clock
	// stands at that moment, whatever day the tests run.
	client.TravelTo(RecordedAt(t))

	return client
}

// RecordedAt is when the PHP application's answers were recorded: the time it is for the
// application under test, until a test travels.
func RecordedAt(t testing.TB) time.Time {
	t.Helper()
	database(t)

	return prepared.recordedAt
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
func Root() string { return template.Root() }

var prepared struct {
	sync.Once
	admin, app string
	start      Start
	recordedAt time.Time
	err        error
}

// Start is the PHP application's side of the test database as the template left it,
// for a test that proves this application changed none of it.
type Start struct {
	// PublicTables are the tables of `public`, sorted and joined by spaces.
	PublicTables string
	// Migrations is how many PHP migrations the database has run.
	Migrations int64
}

// AtStart returns the test database's state before any test ran.
func AtStart(t testing.TB) Start {
	t.Helper()
	database(t)

	return prepared.start
}

// database prepares this test binary's database once and returns its URL for the Go
// application's role.
func database(t testing.TB) string {
	t.Helper()

	prepared.Do(func() { prepared.admin, prepared.app, prepared.start, prepared.recordedAt, prepared.err = prepare() })
	if prepared.err != nil {
		t.Fatalf("preparing the test database: %v", prepared.err)
	}

	return prepared.app
}

// Part is the environment variable that names which part of a package a run is, when
// several run at once: each has a database and a conformance record of its own.
const Part = "API_GO_TEST_PART"

func prepare() (admin, app string, start Start, recordedAt time.Time, err error) {
	server := os.Getenv("API_GO_TEST_DATABASE_URL")
	if server == "" {
		return "", "", start, recordedAt, fmt.Errorf("API_GO_TEST_DATABASE_URL is not set; see apps/api-go/tests/tests.go")
	}
	base, err := url.Parse(server)
	if err != nil {
		return "", "", start, recordedAt, err
	}

	// One database per test package (a test runs in its package's folder), so packages
	// can run side by side and a run replaces the database of the one before. Runs of parts
	// of one package at the same time (go test -run) name their part, for one each.
	folder, err := os.Getwd()
	if err != nil {
		return "", "", start, recordedAt, err
	}
	sum := sha256.Sum256([]byte(folder + os.Getenv(Part)))
	name := "api_go_test_" + hex.EncodeToString(sum[:6])

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		return "", "", start, recordedAt, err
	}
	defer conn.Close(ctx)

	// Roles and the template belong to the whole server, so test binaries take turns.
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", template.Lock); err != nil {
		return "", "", start, recordedAt, err
	}
	if err := template.Check(ctx, conn); err != nil {
		return "", "", start, recordedAt, err
	}
	target, err := copyTemplate(ctx, conn, *base, name)
	if err != nil {
		return "", "", start, recordedAt, err
	}
	defer target.Close(ctx)

	if err := target.QueryRow(ctx,
		"select coalesce(string_agg(tablename::text, ' ' order by tablename), '') from pg_tables where schemaname = 'public'").
		Scan(&start.PublicTables); err != nil {
		return "", "", start, recordedAt, err
	}
	if err := target.QueryRow(ctx, "select count(*) from public.migrations").Scan(&start.Migrations); err != nil {
		return "", "", start, recordedAt, err
	}

	if err := target.QueryRow(ctx, "select finished_at from api_go_test.recording").Scan(&recordedAt); err != nil {
		return "", "", start, recordedAt, err
	}

	adminURL := *base
	adminURL.Path = "/" + name
	appURL := adminURL
	appURL.User = url.UserPassword(role, rolePassword)

	return adminURL.String(), appURL.String(), start, recordedAt, nil
}

// copyTemplate makes the database called name from the template, sets the application's
// role up in it, and returns a connection to it as its owner. server holds
// template.Lock.
func copyTemplate(ctx context.Context, server *pgx.Conn, base url.URL, name string) (*pgx.Conn, error) {
	for _, statement := range []string{
		"drop database if exists " + name + " with (force)",
		"create database " + name + " template " + template.Name,
	} {
		if _, err := server.Exec(ctx, statement); err != nil {
			return nil, err
		}
	}

	base.Path = "/" + name
	target, err := pgx.Connect(ctx, base.String())
	if err != nil {
		return nil, err
	}

	// The role's search path is set per database, and a copy does not carry it over.
	sql, err := os.ReadFile(filepath.Join(Root(), "tooling", "api-go", "role.sql"))
	if err == nil {
		_, err = target.Exec(ctx, string(sql))
	}
	if err != nil {
		err = fmt.Errorf("role.sql: %w", err)
	} else {
		_, err = target.Exec(ctx, "alter role "+role+" login password '"+rolePassword+"'")
	}
	if err != nil {
		_ = target.Close(ctx)

		return nil, err
	}

	return target, nil
}

// NewCommitted is NewWithEnv on a database of the test's own, without the transaction
// every other client's work is rolled back in: requests sent at the same time have
// connections of their own, so a test can see one wait for a row another holds. It also
// returns the database's URL as its owner, to hold such a row with.
func NewCommitted(t testing.TB, env map[string]string) (*laraveltest.Client, string) {
	t.Helper()
	database(t)
	ctx := context.Background()
	server := os.Getenv("API_GO_TEST_DATABASE_URL")
	base, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	app, err := url.Parse(prepared.app)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(app.Path, "/") + "_committed"

	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", template.Lock); err != nil {
		t.Fatal(err)
	}
	target, err := copyTemplate(ctx, conn, *base, name)
	if err != nil {
		t.Fatal(err)
	}
	_ = target.Close(ctx)
	// Registered before the application is made, so it runs after the application closes.
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, server)
		if err != nil {
			t.Error(err)

			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, "drop database if exists "+name+" with (force)"); err != nil {
			t.Error(err)
		}
	})

	base.Path, app.Path = "/"+name, "/"+name
	variables := map[string]string{"DATABASE_URL": app.String()}
	maps.Copy(variables, env)

	return assemble(t, nil, variables), base.String()
}
