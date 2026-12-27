package storage

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Cleanup finds what has expired by organization and time under the pool's statement
// timeout, so every table it deletes from needs an index that leads with them.
func TestDiagnosticsCleanupIsIndexed(t *testing.T) {
	url := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("Requires isolated Devices database")
	}
	if !strings.Contains(url, "/iot_devices_test?") {
		t.Fatal("Refusing a non-test database")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Pool.Close)
	var found bool
	if err = s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE schemaname='device_runtime' AND tablename='diagnostics'
 AND indexdef LIKE '%(organization_uuid, received_at)')`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("diagnostics has no index on organization_uuid, received_at")
	}
}
