package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
	"github.com/jackc/pgx/v5"
)

// thresholdNamespace derives threshold transition event ids (UUID v5).
const thresholdNamespace = "9c6f1a52-7b0e-4d3a-8a51-2f4be6d09c17"

// ThresholdEventUUID is the id of one change of one alert, so that the control plane
// applies it once.
func ThresholdEventUUID(device, parameter, condition string, episode int64, sequence int) string {
	return UUIDv5(thresholdNamespace, fmt.Sprintf("%s#%s#%s#%d#%d", device, parameter, condition, episode, sequence))
}

// ThresholdDocuments are the documents in effect.
func (s *Store) ThresholdDocuments(ctx context.Context) ([]thresholds.Document, error) {
	rows, err := s.Pool.Query(ctx, `SELECT document FROM device_runtime.device_thresholds`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	documents := []thresholds.Document{}
	for rows.Next() {
		var raw []byte
		var document thresholds.Document
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = Decode(raw, &document); err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	return documents, rows.Err()
}

type trackKey struct{ parameter, condition string }

type storedTrack struct {
	thresholds.Track
	organization, set string
}

// ThresholdResult says what became of a document.
type ThresholdResult struct {
	Watch   *thresholds.Watch // now in force, nil when the document was not taken
	Refused string            // why it could not be taken
}

// ApplyThresholds takes a device's document: it stores it, judges open alerts again and
// answers, in one transaction. A revision not higher than the one held is ignored, and a
// document that cannot be read leaves the previous one in force; answer says whether those
// two are answered too, as a control message is and a state snapshot is not.
func (s *Store) ApplyThresholds(ctx context.Context, document thresholds.Document, now time.Time, window time.Duration, answer bool) (ThresholdResult, error) {
	now = now.UTC().Truncate(time.Microsecond)
	result := ThresholdResult{}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	// The first document of a device has no row to lock, so lock the device instead.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,48))`, document.DeviceUUID); err != nil {
		return result, err
	}
	var revision int64
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT revision,document FROM device_runtime.device_thresholds WHERE device_uuid=$1`, document.DeviceUUID).Scan(&revision, &raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	applied := map[string]any{"organization_uuid": document.OrganizationUUID, "device_uuid": document.DeviceUUID, "revision": document.Revision}
	if err == nil && document.Revision <= revision {
		if answer {
			if err = event(ctx, tx, "device.thresholds.applied.v1", applied); err != nil {
				return result, err
			}
		}
		return result, tx.Commit(ctx)
	}
	var previous thresholds.Watch
	if len(raw) > 0 {
		var held thresholds.Document
		if err = Decode(raw, &held); err != nil {
			return result, err
		}
		if previous, err = thresholds.Prepare(held); err != nil {
			return result, err
		}
	}
	watch, refused := thresholds.Prepare(document)
	if refused != nil {
		result.Refused = refused.Error()
		if answer {
			applied["error"] = result.Refused
			if err = event(ctx, tx, "device.thresholds.applied.v1", applied); err != nil {
				return result, err
			}
		}
		return result, tx.Commit(ctx)
	}
	tracks, err := tracks(ctx, tx, `device_uuid=$1`, document.DeviceUUID)
	if err != nil {
		return result, err
	}
	latest, err := latestForThresholds(ctx, tx, document.OrganizationUUID, document.DeviceUUID)
	if err != nil {
		return result, err
	}
	keys := map[trackKey]bool{}
	for parameter, rule := range watch.Rules {
		for _, condition := range rule.Conditions() {
			keys[trackKey{parameter, condition}] = true
		}
	}
	for key := range tracks {
		keys[key] = true
	}
	for key := range keys {
		rule := watch.Rules[key.parameter]
		track, held := tracks[key]
		if !held {
			// Episodes are numbered from the time the condition was first watched, so that a
			// runtime that lost its state never numbers an alert as an earlier one was.
			track = storedTrack{Track: thresholds.Track{Condition: key.condition, Episode: now.Unix()}}
		}
		// A device that changed organizations starts again: its alerts belong to the one it left.
		moved := held && track.organization != document.OrganizationUUID
		if moved {
			track.Level, track.Up, track.Down = thresholds.Normal, [2]time.Time{}, [2]time.Time{}
		}
		set := watch.Set(key.parameter)
		if set == "" {
			set = track.set
		}
		track.organization, track.set = document.OrganizationUUID, set
		var changes []thresholds.Transition
		if !held || moved || !reflect.DeepEqual(previous.Rules[key.parameter], rule) {
			if reading, ok := latest[key.parameter]; ok && reading.Quality == "good" && !reading.Historical && reading.ObservedAt.Truncate(time.Microsecond).After(track.LastObserved) {
				track.LastObserved, track.LastValue = reading.ObservedAt.UTC().Truncate(time.Microsecond), reading.Value
			}
			changes = track.Change(rule, now, window)
		}
		if err = saveTrack(ctx, tx, document.DeviceUUID, key.parameter, track, track.Due(rule, window)); err != nil {
			return result, err
		}
		if err = transitions(ctx, tx, document.DeviceUUID, key.parameter, track, changes); err != nil {
			return result, err
		}
	}
	stored, err := json.Marshal(document)
	if err != nil {
		return result, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO device_runtime.device_thresholds(device_uuid,organization_uuid,revision,document) VALUES($1,$2,$3,$4)
 ON CONFLICT(device_uuid) DO UPDATE SET organization_uuid=excluded.organization_uuid,revision=excluded.revision,document=excluded.document,updated_at=now()`,
		document.DeviceUUID, document.OrganizationUUID, document.Revision, stored); err != nil {
		return result, err
	}
	if err = event(ctx, tx, "device.thresholds.applied.v1", applied); err != nil {
		return result, err
	}
	if err = tx.Commit(ctx); err != nil {
		return result, err
	}
	result.Watch = &watch
	return result, nil
}

// latestForThresholds are the latest readings of the device's applied configuration.
func latestForThresholds(ctx context.Context, tx pgx.Tx, organization, device string) (map[string]devices.Reading, error) {
	rows, err := tx.Query(ctx, `SELECT l.parameter_uuid::text,l.reading FROM device_runtime.latest l
 JOIN device_runtime.devices d ON d.device_uuid=l.device_uuid AND l.configuration_uuid=(d.definition->>'configuration_uuid')::uuid
 WHERE l.organization_uuid=$1 AND l.device_uuid=$2`, organization, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	latest := map[string]devices.Reading{}
	for rows.Next() {
		var parameter string
		var raw []byte
		var reading devices.Reading
		if err = rows.Scan(&parameter, &raw); err != nil {
			return nil, err
		}
		if err = Decode(raw, &reading); err != nil {
			return nil, err
		}
		latest[parameter] = reading
	}
	return latest, rows.Err()
}

func tracks(ctx context.Context, tx pgx.Tx, where string, args ...any) (map[trackKey]storedTrack, error) {
	rows, err := tx.Query(ctx, `SELECT parameter_uuid::text,condition,organization_uuid::text,set_uuid::text,level,episode,sequence,
 up_warning,up_critical,down_warning,down_critical,last_observed_at,last_value FROM device_runtime.threshold_states WHERE `+where+` FOR UPDATE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[trackKey]storedTrack{}
	for rows.Next() {
		var key trackKey
		var track storedTrack
		var level int
		var times [5]*time.Time
		var value []byte
		if err = rows.Scan(&key.parameter, &key.condition, &track.organization, &track.set, &level, &track.Episode, &track.Sequence,
			&times[0], &times[1], &times[2], &times[3], &times[4], &value); err != nil {
			return nil, err
		}
		track.Condition, track.Level = key.condition, thresholds.Level(level)
		for i, target := range []*time.Time{&track.Up[0], &track.Up[1], &track.Down[0], &track.Down[1], &track.LastObserved} {
			if times[i] != nil {
				*target = times[i].UTC()
			}
		}
		if len(value) > 0 {
			if err = Decode(value, &track.LastValue); err != nil {
				return nil, err
			}
		}
		found[key] = track
	}
	return found, rows.Err()
}

func instant(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func saveTrack(ctx context.Context, tx pgx.Tx, device, parameter string, track storedTrack, due time.Time) error {
	var value []byte
	if track.LastValue != nil {
		var err error
		if value, err = json.Marshal(track.LastValue); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO device_runtime.threshold_states(device_uuid,parameter_uuid,condition,organization_uuid,set_uuid,level,episode,sequence,
 up_warning,up_critical,down_warning,down_critical,last_observed_at,last_value,due_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
 ON CONFLICT(device_uuid,parameter_uuid,condition) DO UPDATE SET organization_uuid=excluded.organization_uuid,set_uuid=excluded.set_uuid,level=excluded.level,
 episode=excluded.episode,sequence=excluded.sequence,up_warning=excluded.up_warning,up_critical=excluded.up_critical,down_warning=excluded.down_warning,
 down_critical=excluded.down_critical,last_observed_at=excluded.last_observed_at,last_value=excluded.last_value,due_at=excluded.due_at`,
		device, parameter, track.Condition, track.organization, track.set, int(track.Level), track.Episode, track.Sequence,
		instant(track.Up[0]), instant(track.Up[1]), instant(track.Down[0]), instant(track.Down[1]), instant(track.LastObserved), value, instant(due))
	return err
}

// transitions writes each change to the outbox, in the transaction that stores the state.
// Each is stamped on its own, so that the changes of one alert are published in order.
func transitions(ctx context.Context, tx pgx.Tx, device, parameter string, track storedTrack, changes []thresholds.Transition) error {
	for _, change := range changes {
		payload := map[string]any{"organization_uuid": track.organization, "device_uuid": device, "set_uuid": track.set, "parameter_uuid": parameter,
			"condition": change.Condition, "episode": change.Episode, "sequence": change.Sequence, "transition": change.Type,
			"level": change.Level, "value": change.Value, "observed_at": change.At.UTC()}
		if change.Reason != "" {
			payload["reason"] = change.Reason
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		id := ThresholdEventUUID(device, parameter, change.Condition, change.Episode, change.Sequence)
		data, err := json.Marshal(devices.Event{UUID: id, Type: "threshold.transition.v1", Payload: raw})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO device_runtime.outbox(uuid,event,created_at) VALUES($1,$2,clock_timestamp()) ON CONFLICT DO NOTHING`, id, data); err != nil {
			return err
		}
	}
	return nil
}

// EvaluateThresholds judges a device's readings, in the order given, against its watch.
// The state each leaves and the changes it makes are stored together.
func (s *Store) EvaluateThresholds(ctx context.Context, watch thresholds.Watch, readings []devices.CommittedReading, window time.Duration) error {
	device, organization := watch.Document.DeviceUUID, watch.Document.OrganizationUUID
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	held, err := tracks(ctx, tx, `device_uuid=$1`, device)
	if err != nil {
		return err
	}
	for _, r := range readings {
		rule, watched := watch.Rules[r.ParameterUUID]
		if !watched {
			continue
		}
		reading := thresholds.Reading{Value: r.Value, At: r.ObservedAt.UTC().Truncate(time.Microsecond), Quality: r.Quality, Historical: r.Historical}
		for _, condition := range rule.Conditions() {
			key := trackKey{r.ParameterUUID, condition}
			track, ok := held[key]
			if !ok {
				track = storedTrack{Track: thresholds.Track{Condition: condition, Episode: time.Now().Unix()}, organization: organization, set: watch.Set(r.ParameterUUID)}
			}
			before := track.Track
			changes := track.Read(rule, reading, window)
			if reflect.DeepEqual(before, track.Track) {
				continue
			}
			held[key] = track
			if err = saveTrack(ctx, tx, device, r.ParameterUUID, track, track.Due(rule, window)); err != nil {
				return err
			}
			if err = transitions(ctx, tx, device, r.ParameterUUID, track, changes); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// DueThresholds are devices with a hold that has completed by now.
func (s *Store) DueThresholds(ctx context.Context, now time.Time, limit int) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT device_uuid::text FROM device_runtime.threshold_states WHERE due_at<=$1 LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// TickThresholds makes the changes of one device whose holds completed with no new reading.
func (s *Store) TickThresholds(ctx context.Context, watch thresholds.Watch, now time.Time, window time.Duration) error {
	device := watch.Document.DeviceUUID
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	due, err := tracks(ctx, tx, `device_uuid=$1 AND due_at<=$2`, device, now)
	if err != nil {
		return err
	}
	for key, track := range due {
		rule := watch.Rules[key.parameter]
		changes := track.Advance(rule, now, window)
		if err = saveTrack(ctx, tx, device, key.parameter, track, track.Due(rule, window)); err != nil {
			return err
		}
		if err = transitions(ctx, tx, device, key.parameter, track, changes); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
