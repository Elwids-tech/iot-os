package storage

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// BenchmarkSummaryOfAMonth summarizes thirty days of one-second readings, 2.6 million,
// split at a limit (spec 045, research R3). Chunks older than two days are compressed,
// as in production. Run it with DEVICE_TEST_DATABASE_URL and
// -bench=SummaryOfAMonth -benchtime=3x -run=^$; storing the readings takes about a
// minute. A range read is stopped at 25 seconds.
func BenchmarkSummaryOfAMonth(b *testing.B) {
	databaseURL := os.Getenv("DEVICE_TEST_DATABASE_URL")
	if databaseURL == "" || !strings.Contains(databaseURL, "/iot_devices_test?") {
		b.Skip("Requires isolated Devices database")
	}
	ctx := b.Context()
	store, err := Open(ctx, databaseURL)
	if err != nil {
		b.Fatal(err)
	}
	organization, device, configuration, parameter := UUID(), UUID(), UUID(), UUID()
	b.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), "DELETE FROM device_runtime.observations WHERE organization_uuid=$1", organization)
		store.Pool.Close()
	})
	to := time.Now().UTC().Truncate(time.Hour)
	from := to.AddDate(0, 0, -30)
	connection, err := store.Pool.Acquire(ctx)
	if err != nil {
		b.Fatal(err)
	}
	defer connection.Release()
	if _, err = connection.Exec(ctx, "SET statement_timeout=0"); err != nil {
		b.Fatal(err)
	}
	for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
		if _, err = connection.Exec(ctx, `INSERT INTO device_runtime.observations(event_uuid,organization_uuid,device_uuid,configuration_uuid,parameter_uuid,received_at,observed_at,reading)
          SELECT gen_random_uuid(),$1,$2,$3,$4::uuid,at,at,jsonb_build_object('parameter_uuid',$4::uuid::text,'data_type','number','unit','kW','quality','good',
            'value',round((8+6*sin(extract(epoch FROM at)/900))::numeric,3),'timestamp_source','source')
          FROM generate_series($5::timestamptz,$5::timestamptz+interval '1 day'-interval '1 second','1 second') at`, organization, device, configuration, parameter, day); err != nil {
			b.Fatal(err)
		}
		// Each day is compressed as soon as it is old enough, so the test needs little disk.
		if _, err = connection.Exec(ctx, "SELECT compress_chunk(c,if_not_compressed=>true) FROM show_chunks('device_runtime.observations',older_than=>LEAST($1::timestamptz,now()-interval '2 days')) c", day.AddDate(0, 0, 1)); err != nil {
			b.Fatal(err)
		}
	}
	if _, err = connection.Exec(ctx, "RESET statement_timeout"); err != nil {
		b.Fatal(err)
	}
	connection.Release()
	limit := 8.0
	b.ResetTimer()
	for b.Loop() {
		summary, err := store.Summary(ctx, organization, device, parameter, from, to, &limit)
		if err != nil {
			b.Fatal(err)
		}
		if summary.Count != 30*86400 {
			b.Fatalf("summarized %d readings", summary.Count)
		}
	}
}
