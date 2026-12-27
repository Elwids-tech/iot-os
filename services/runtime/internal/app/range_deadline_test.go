package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
)

// A read over a range may run for longer than the server's write timeout allows any
// other answer (storage gives it 25 s), and must still be delivered.
func TestRangeReadsOutliveTheServersWriteTimeout(t *testing.T) {
	database := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(database, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	ctx := context.Background()
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Pool.Close()
	a := &Application{Store: store, Engine: sparkplug.NewEngine(), Control: &ControlClient{Token: "range-test-token"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	server := httptest.NewUnstartedServer(a.Handler())
	server.Config.ReadTimeout, server.Config.WriteTimeout = 100*time.Millisecond, 100*time.Millisecond
	server.Start()
	defer server.Close()
	// A reused connection that is cut off makes the client send a GET again.
	client := server.Client()
	client.Transport.(*http.Transport).DisableKeepAlives = true

	org, device, parameter := storage.UUID(), storage.UUID(), storage.UUID()
	now := time.Now().UTC()
	from, to := now.Add(-time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)
	query := url.Values{"organization_uuid": {org}, "device_uuid": {device}, "parameter_uuid": {parameter}, "from": {from}, "to": {to},
		"retention_days": {"30"}, "bucket": {"1h"}, "timezone": {"UTC"}}.Encode()
	for _, route := range []struct{ method, path, body string }{
		{"GET", "/internal/measurements/history?" + query, ""},
		{"GET", "/internal/measurements/state-history?" + query, ""},
		{"GET", "/internal/measurements/increase?" + query, ""},
		{"GET", "/internal/measurements/summary?" + query, ""},
		{"POST", "/internal/measurements/states", `{"organization_uuid":"` + org + `","from":"` + from + `","to":"` + to + `","retention_days":30,"max_points":100,"series":[{"device_uuid":"` + device + `","parameter_uuid":"` + parameter + `"}]}`},
	} {
		// Hold the readings so that the query takes three write timeouts.
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, "LOCK TABLE device_runtime.observations IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatal(err)
		}
		release := time.AfterFunc(300*time.Millisecond, func() { _ = tx.Rollback(ctx) })
		request, _ := http.NewRequest(route.method, server.URL+route.path, strings.NewReader(route.body))
		request.Header.Set("Authorization", "Bearer range-test-token")
		response, err := client.Do(request)
		if release.Stop() {
			_ = tx.Rollback(ctx)
		}
		if err != nil {
			t.Errorf("%s: %v", strings.Split(route.path, "?")[0], err)
			continue
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != 200 || err != nil {
			t.Errorf("%s answered %d %v: %s", strings.Split(route.path, "?")[0], response.StatusCode, err, body)
		}
	}
}

// A page of records cut off at its statement limit says so, as the other reads over a
// range do: a shorter range answers it, and trying again later does not.
func TestARecordsPageCutOffAtItsStatementLimitAsksForAShorterRange(t *testing.T) {
	database := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(database, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	ctx := context.Background()
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Pool.Close()
	config, err := pgxpool.ParseConfig(database)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["statement_timeout"] = "100"
	impatient, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer impatient.Close()
	a := &Application{Store: &storage.Store{Pool: impatient}, Control: &ControlClient{Token: "range-test-token"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	// Hold the readings so that the query cannot finish.
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "LOCK TABLE device_runtime.observations IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	query := url.Values{"organization_uuid": {storage.UUID()}, "device_uuid": {storage.UUID()}, "parameter_uuid": {storage.UUID()},
		"from": {now.Add(-time.Hour).Format(time.RFC3339)}, "to": {now.Format(time.RFC3339)}, "retention_days": {"30"}}
	response := httptest.NewRecorder()
	a.historyRecordsHTTP(response, httptest.NewRequest(http.MethodGet, "/internal/measurements/records?"+query.Encode(), nil))
	if response.Code != http.StatusGatewayTimeout || !strings.Contains(response.Body.String(), rangeTooSlow) {
		t.Fatalf("answered %d: %s", response.Code, response.Body.String())
	}
}
