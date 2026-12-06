package adapters

import (
	"context"
	"time"

	"go.laravel.com/db"

	"app/domain/audit"
	"app/support/php"
)

// What a tenant runtime reports about an OPC UA connection while collecting (the PHP
// application's ConnectionStatus; spec 038): its state, the points each data source
// reads, the values received, the points the server refuses and a changed server
// certificate.
//
// Every data source reading through a connection reports on its own, about once a
// minute. The connection keeps each one's counts under `status.sources` and shows
// their sum. Values are counted per minute for the last hour; a report repeated within
// the same minute replaces the earlier one.

// sourceStale is how long a data source may be silent and still count towards its
// connection.
const sourceStale = 15 * time.Minute

// problemsKept is how many of a connection's last problems are kept.
const problemsKept = 10

// refusedKept is how many refused points a connection keeps.
const refusedKept = 2000

const certificateChanged = "server_certificate_changed"

type reportedConnection struct {
	ID             int64
	UUID           string
	OrganizationID int64
	Name           string
	State          string
	Status         *string
	Refused        *string
	Pending        *string
	Certificate    *string
}

// connectionReport applies a report about the connection the adapter reads through.
// One about another connection, or from an adapter that reads through none, changes
// nothing.
func (a *reportedAdapter) connectionReport(ctx context.Context, kind string, fields *php.Object, now time.Time) error {
	if a.ConnectionID == nil {
		return nil
	}
	connections, err := db.Select[reportedConnection](ctx, `select id, uuid::text as uuid, organization_id, name, state, status::text as status,
		refused_points::text as refused, pending_server_certificate::text as pending, server_certificate::text as certificate
		from public.adapter_connections where id = ? for update`, *a.ConnectionID)
	if err != nil {
		return err
	}
	if len(connections) == 0 || connections[0].UUID != get(fields, "connection_uuid") {
		return nil
	}
	connection := &connections[0]
	switch kind {
	case "refused_points":
		return connection.refused(ctx, a.UUID, fields, now)
	case "server_certificate":
		return connection.presented(ctx, get(fields, "presented"), now)
	}
	if err := connection.status(ctx, a.UUID, fields, now); err != nil {
		return err
	}

	return a.changeHealth(ctx, now, func(health *php.Object) {
		health.Set("source_connected", get(fields, "state") == "connected")
		health.Set("checked_at", stamp(now))
	})
}

// problem adds a problem at the top of the last ten.
func problem(problems php.Value, at, reason php.Value) php.List {
	newest := php.NewObject()
	newest.Set("at", at)
	newest.Set("reason", reason)
	kept := append(php.List{newest}, list(problems)...)
	if len(kept) > problemsKept {
		kept = kept[:problemsKept]
	}

	return kept
}

// status is one data source's report of the connection's state. A paused connection
// stays paused.
func (c *reportedConnection) status(ctx context.Context, adapter string, event *php.Object, now time.Time) error {
	if c.State == "paused" {
		return nil
	}
	previous := stored(c.Status)
	reason := get(event, "reason")
	problems := php.Value(list(get(previous, "problems")))
	if truthy(reason) && (c.State != get(event, "state") || get(previous, "reason") != reason) {
		problems = problem(problems, get(event, "since"), reason)
	}
	// A certificate that changed stays stopped until a person accepts the new one.
	state, _ := get(event, "state").(string)
	if c.State == "stopped" && get(previous, "reason") == certificateChanged {
		state = "stopped"
	}

	hourAgo := stamp(now.Add(-time.Hour))
	sources := spread(get(previous, "sources"))
	minutes := php.NewObject()
	if mine, reported := php.ObjectOf(get(get(sources, adapter), "minutes")); reported {
		for _, at := range mine.Keys {
			if at > hourAgo {
				minutes.Set(at, mine.Values[at])
			}
		}
	}
	minutes.Set(stamp(now.Truncate(time.Minute)), php.Int(whole(get(event, "values_last_minute"))))
	mine := php.NewObject()
	for _, key := range []string{"points_read", "points_bad", "values_last_minute"} {
		mine.Set(key, php.Int(whole(get(event, key))))
	}
	mine.Set("minutes", minutes)
	mine.Set("checked_at", stamp(now))
	sources.Set(adapter, mine)

	// Only the data sources that still read through this connection and reported
	// lately count.
	reading, err := db.Select[string](ctx, `select uuid::text from public.device_adapters where adapter_connection_id = ?`, c.ID)
	if err != nil {
		return err
	}
	fresh := stamp(now.Add(-sourceStale))
	current := php.NewObject()
	var read, bad, lastMinute, lastHour int64
	for _, uuid := range sources.Keys {
		source := sources.Values[uuid]
		checked, _ := get(source, "checked_at").(string)
		if !contains(reading, uuid) || checked <= fresh {
			continue
		}
		current.Set(uuid, source)
		read += whole(get(source, "points_read"))
		bad += whole(get(source, "points_bad"))
		lastMinute += whole(get(source, "values_last_minute"))
		if counted, isArray := php.ObjectOf(get(source, "minutes")); isArray {
			for _, at := range counted.Keys {
				if at > hourAgo {
					lastHour += whole(counted.Values[at])
				}
			}
		}
	}

	status := php.NewObject()
	status.Set("since", get(event, "since"))
	if state == "stopped" {
		status.Set("reason", or(get(previous, "reason"), reason))
	} else {
		status.Set("reason", reason)
	}
	for _, key := range []string{"message", "fix", "security", "limits", "clock_difference_ms"} {
		status.Set(key, get(event, key))
	}
	status.Set("points_read", php.Int(read))
	status.Set("points_bad", php.Int(bad))
	status.Set("values_last_minute", php.Int(lastMinute))
	status.Set("values_last_hour", php.Int(lastHour))
	status.Set("checked_at", stamp(now))
	status.Set("problems", problems)
	status.Set("sources", php.Array(current))
	// What a person's last test found the write sign-in may do (spec 040): the runtime
	// reads only, so its report says nothing about it and keeps it.
	if write := get(previous, "write"); write != nil {
		status.Set("write", write)
	}
	_, err = db.Exec(ctx, `update public.adapter_connections set state = ?, status = ?::json, updated_at = ? where id = ?`, state, document(status), now, c.ID)

	return err
}

// refused replaces one data source's refused and polled points, keeping when each was
// first seen.
func (c *reportedConnection) refused(ctx context.Context, adapter string, fields *php.Object, now time.Time) error {
	seen := stamp(now)
	first := map[string]php.Value{}
	kept := php.List{}
	point := func(row php.Value) string { return phpString(get(row, "source_id")) + "|" + phpString(get(row, "key")) }
	if c.Refused != nil {
		decoded, _ := php.Decode([]byte(*c.Refused))
		for _, row := range list(decoded) {
			if get(row, "adapter_uuid") == adapter {
				first[point(row)] = get(row, "first_seen")
			} else {
				kept = append(kept, row)
			}
		}
	}
	for _, part := range []struct {
		key    string
		polled bool
	}{{"points", false}, {"polled", true}} {
		for _, given := range list(get(fields, part.key)) {
			row := php.NewObject()
			row.Set("adapter_uuid", adapter)
			for _, key := range []string{"source_id", "key", "reason"} {
				row.Set(key, get(given, key))
			}
			row.Set("polled", part.polled)
			row.Set("first_seen", or(first[point(given)], seen))
			row.Set("last_seen", seen)
			kept = append(kept, row)
		}
	}
	if len(kept) > refusedKept {
		kept = kept[:refusedKept]
	}
	_, err := db.Exec(ctx, `update public.adapter_connections set refused_points = ?::json, updated_at = ? where id = ?`, php.EncodeStored(kept, false), now, c.ID)

	return err
}

// presented is a server certificate other than the one the connection trusts:
// collecting has stopped until a person accepts it. One already waiting, or already
// trusted, changes nothing.
func (c *reportedConnection) presented(ctx context.Context, certificate php.Value, now time.Time) error {
	fingerprint := get(certificate, "fingerprint")
	if get(stored(c.Pending), "fingerprint") == fingerprint || get(stored(c.Certificate), "fingerprint") == fingerprint {
		return nil
	}
	state := c.State
	if state != "paused" {
		state = "stopped"
	}
	status := spread(php.Array(stored(c.Status)))
	status.Set("since", stamp(now))
	status.Set("reason", certificateChanged)
	status.Set("problems", problem(get(status, "problems"), stamp(now), certificateChanged))
	if _, err := db.Exec(ctx, `update public.adapter_connections set pending_server_certificate = ?::json, state = ?, status = ?::json, updated_at = ? where id = ?`,
		php.EncodeStored(certificate, false), state, document(status), now, c.ID); err != nil {
		return err
	}

	return audit.Record(ctx, audit.Entry{
		Action: "device.adapter_connection.server_certificate_changed", Organization: &c.OrganizationID, SubjectUUID: c.UUID,
		Details: map[string]any{"name": c.Name, "fingerprint": fingerprint, "subject": get(certificate, "subject")},
	})
}
