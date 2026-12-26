package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
)

const (
	// maxStateReadings is how many readings one board has.
	maxStateReadings = 30
	// stateReaders is how many of them are read at a time, by all boards together. The
	// connection pool can be as small as four, and ingestion shares it.
	stateReaders = 2
)

var stateTurns = make(chan struct{}, stateReaders)

type stateRunsRequest struct {
	Organization  string `json:"organization_uuid"`
	From          string `json:"from"`
	To            string `json:"to"`
	RetentionDays int    `json:"retention_days"`
	MaxPoints     int    `json:"max_points"`
	Series        []struct {
		Device    string `json:"device_uuid"`
		Parameter string `json:"parameter_uuid"`
		// SeenAt is when the device was last heard from, by any reading or heartbeat.
		SeenAt *time.Time `json:"seen_at"`
	} `json:"series"`
}

type stateRunAnswer struct {
	storage.StateRun
	Device    string `json:"device_uuid"`
	Parameter string `json:"parameter_uuid"`
	Presence  string `json:"presence"`
}

// stateRunsHTTP answers the states of up to 30 readings of one organization over a period,
// each with the state it is in at the end and since when (spec 051). While the period
// reaches now, a reading is known only if the latest read trusts it (latestReadings).
func (a *Application) stateRunsHTTP(w http.ResponseWriter, r *http.Request) {
	var body stateRunsRequest
	refuse := func() { respond(w, 422, map[string]string{"message": "invalid states request"}) }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body) != nil {
		refuse()
		return
	}
	from, to, rangeError := historyWindow(url.Values{"from": {body.From}, "to": {body.To}, "retention_days": {strconv.Itoa(body.RetentionDays)}})
	if rangeError != nil || body.Organization == "" || len(body.Series) < 1 || len(body.Series) > maxStateReadings || body.MaxPoints < 10 || body.MaxPoints > 500 {
		refuse()
		return
	}
	now := time.Now().UTC()
	live := !to.Before(now.Add(-time.Minute))
	ids, states := []string{}, map[string]latestState{}
	for _, one := range body.Series {
		if !uuidShape.MatchString(one.Device) || !uuidShape.MatchString(one.Parameter) {
			refuse()
			return
		}
		if _, seen := states[one.Device]; seen {
			continue
		}
		state := a.latestState(one.Device)
		if state.exists && state.definition.OrganizationUUID != body.Organization {
			respond(w, 404, map[string]string{"message": "device not found"})
			return
		}
		states[one.Device] = state
		ids = append(ids, one.Device)
	}
	carried, err := a.Store.LatestBatch(r.Context(), body.Organization, ids)
	if err != nil {
		respond(w, 503, map[string]string{"message": "measurement storage is unavailable"})
		return
	}
	latest, online, fresh := map[string][]devices.Reading{}, map[string]bool{}, map[string]time.Duration{}
	for _, id := range ids {
		state := states[id]
		if !state.exists {
			continue
		}
		_, _, online[id] = a.Engine.Snapshot(state.definition.Source)
		profile, e := devices.ParseProfile(state.definition)
		if e == nil {
			latest[id], e = latestReadings(state, online[id], carried[id])
		}
		if e != nil {
			respond(w, 503, map[string]string{"message": "profile unavailable"})
			return
		}
		for _, p := range profile.Parameters {
			if p.Reporting != nil && p.Reporting.StaleAfterSeconds > 0 {
				fresh[id+p.UUID] = time.Duration(p.Reporting.StaleAfterSeconds) * time.Second
			}
		}
	}

	answers, failures := make([]stateRunAnswer, len(body.Series)), make([]error, len(body.Series))
	var reads sync.WaitGroup
	for i, one := range body.Series {
		ask := storage.StateAsk{Organization: body.Organization, Device: one.Device, Parameter: one.Parameter, Fresh: fresh[one.Device+one.Parameter]}
		presence := "unknown"
		if states[one.Device].exists {
			presence = presenceWord(online[one.Device])
		}
		if live {
			ask.Current = trusted(latest[one.Device], one.Parameter)
			ask.Quiet = quietFrom(ask.Fresh, online[one.Device], one.SeenAt)
		}
		reads.Go(func() {
			select {
			case stateTurns <- struct{}{}:
				defer func() { <-stateTurns }()
			case <-r.Context().Done():
				failures[i] = r.Context().Err()
				return
			}
			answers[i] = stateRunAnswer{Device: one.Device, Parameter: one.Parameter, Presence: presence}
			if !to.After(from) {
				answers[i].Durations, answers[i].Timeline = []storage.StateDuration{}, []storage.StateSegment{}
				return
			}
			answers[i].StateRun, failures[i] = a.Store.StateRun(r.Context(), ask, from, to, body.MaxPoints)
		})
	}
	reads.Wait()
	for _, err := range failures {
		if err == nil {
			continue
		}
		a.Logger.Warn("states query failed", "error", err)
		if storage.IsQueryTimeout(err) {
			respond(w, 504, map[string]string{"message": rangeTooSlow})
			return
		}
		respond(w, 503, map[string]string{"message": "states are unavailable"})
		return
	}
	respond(w, 200, map[string]any{"data": map[string]any{"from": from, "to": to, "live": live, "series": answers}})
}

// trusted is whether the platform shows this reading as current.
func trusted(readings []devices.Reading, parameter string) bool {
	for _, reading := range readings {
		if reading.ParameterUUID == parameter {
			return reading.Quality == "good"
		}
	}
	return false
}

// quietFrom is from when a reading that is too old now is not trusted: after its freshness
// interval, or when its device was last heard from, if that came first. A device that
// reports only changes was still in its last state while it was heard from.
func quietFrom(fresh time.Duration, online bool, seen *time.Time) func(time.Time) time.Time {
	return func(last time.Time) time.Time {
		if online || seen == nil || seen.Before(last) {
			return last.Add(fresh)
		}
		if fresh > 0 && last.Add(fresh).Before(*seen) {
			return last.Add(fresh)
		}
		return *seen
	}
}
