package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/sparkplug"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
)

// Retention cleanup can take minutes for each organization; the rest of maintenance
// (command expiry, offline detection, heartbeat, state refresh) must not wait for it.
func TestMaintenanceGoesOnDuringRetentionCleanup(t *testing.T) {
	database := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if database == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(database, "/iot_devices_test?") {
		t.Fatal("Refusing non-test database")
	}
	ctx, cancel := context.WithCancel(context.Background())
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Pool.Close()
	cleaning := make(chan struct{}, 1)
	// Cleanup starts by reading the state, which never answers here.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaning <- struct{}{}
		<-ctx.Done()
	}))
	defer control.Close()
	defer cancel()
	a := &Application{Store: store, Engine: sparkplug.NewEngine(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ctx: ctx,
		Control: &ControlClient{URL: control.URL, Client: control.Client()}, pending: map[string]*pendingCommand{}, rebirthPending: map[string]rebirthRequest{}}
	var started time.Time
	if err = store.Pool.QueryRow(ctx, "SELECT now()").Scan(&started); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { a.maintenance(ctx); close(finished) }()
	defer func() { cancel(); <-finished }()
	select {
	case <-cleaning:
	case <-time.After(15 * time.Second):
		t.Fatal("cleanup did not start")
	}
	// The heartbeat goes out on every second tick.
	const heartbeats = "FROM device_runtime.outbox WHERE event->>'type'='runtime.heartbeat.v1' AND created_at>=$1"
	defer func() { _, _ = store.Pool.Exec(context.Background(), "DELETE "+heartbeats, started) }()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		var count int
		if err = store.Pool.QueryRow(ctx, "SELECT count(*) "+heartbeats, started).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no heartbeat while cleanup was running")
		}
	}
}
