package reports

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/domain/devices"
)

// The documents in contracts/reports/v1/fixtures, which the drawings are tested with: the pages
// in the portal, the PDF and the slides. They are what the platform makes of a small world of
// machines, so none can hold what it would not write. UPDATE_CONTRACTS=1 writes them again.

const fixtures = "../../../../contracts/reports/v1"

// machine is a device of that world with one reading.
type machine struct {
	uuid, name, reading, kind, unit string
	// at is the value of a number or whether a state is on, and a day's use of a counter by its
	// hours. NaN is silence.
	at func(t time.Time) float64
	// gone is a reading without a single value.
	gone bool
}

// world answers what a document asks of its machines.
type world struct {
	t        *testing.T
	machines map[string]machine
}

func (w *world) add(prefix string, n int, name, reading, kind, unit string, at func(t time.Time) float64) string {
	uuid := fmt.Sprintf("00000000-0000-4000-8000-%s%08d", prefix, n)
	w.machines[uuid] = machine{uuid: uuid, name: name, reading: reading, kind: kind, unit: unit, at: at}

	return uuid
}

// every five minutes there is a value.
const pace = 5 * time.Minute

func (w *world) answer(q devices.Question) *devices.PeriodReading {
	m := w.machines[q.Device]
	zone, _ := time.LoadLocation(q.Timezone)
	about := made{"device_uuid": m.uuid, "device": m.name, "reading": m.reading, "kind": m.kind, "own_timezone": q.Timezone, "from": q.From, "until": q.Until, "started_at": q.From}
	if m.unit != "" {
		about["unit"] = m.unit
	}
	switch {
	case m.kind == kindCounter:
		w.counter(m, q, zone, about)
	case m.kind == kindState:
		w.state(m, q, zone, about)
	case q.Detail == devices.LineDetail:
		about["points"] = w.line(m, q, zone)
	default:
		w.number(m, q, zone, about)
	}

	return answerFrom(w.t, about)
}

func moments(q devices.Question, zone *time.Location) func(yield func(time.Time) bool) {
	return func(yield func(time.Time) bool) {
		for at := q.From; at.Before(q.Until); at = at.Add(pace) {
			if !yield(at.In(zone)) {
				return
			}
		}
	}
}

func covered(count int, q devices.Question) float64 {
	return roundTo(100*float64(count)*float64(pace)/float64(q.Until.Sub(q.From)), 1)
}

func (w *world) counter(m machine, q devices.Question, zone *time.Location, about made) {
	starts := devices.BucketStarts(q.Bucket, q.From, q.Until, zone)
	uses, here := make([]float64, len(starts)), make([]bool, len(starts))
	count, waiting, bucket := 0, 0.0, 0
	numbers := made{}
	for at := range moments(q, zone) {
		for bucket < len(starts)-1 && !at.Before(starts[bucket+1]) {
			bucket++
		}
		used := m.at(at)
		if m.gone || math.IsNaN(used) {
			// It goes on counting while nobody hears of it.
			waiting += m.at(at.AddDate(0, 0, -7))

			continue
		}
		if count == 0 {
			numbers["first_at"] = at
		}
		numbers["last_at"] = at
		count++
		uses[bucket] += used + waiting
		here[bucket], waiting = true, 0
	}
	numbers["count"], numbers["held_ms"] = count, count*int(pace.Milliseconds())
	buckets := []made{}
	for i, at := range starts {
		if here[i] {
			buckets = append(buckets, made{"at": at, "increase": roundTo(uses[i], 1), "partial": at.Before(q.From)})
		}
	}
	about["numbers"], about["bucket"], about["buckets"], about["covered"] = numbers, q.Bucket, buckets, covered(count, q)
}

func (w *world) number(m machine, q devices.Question, zone *time.Location, about made) {
	count, sum, lowest, highest, crossed := 0, 0.0, math.Inf(1), math.Inf(-1), 0
	counts, sums, was := [2]int{}, [2]float64{}, -1
	numbers := made{}
	for at := range moments(q, zone) {
		value := m.at(at)
		if m.gone || math.IsNaN(value) {
			continue
		}
		if count == 0 {
			numbers["first_at"] = at
		}
		numbers["last_at"] = at
		count++
		sum += value
		lowest, highest = min(lowest, value), max(highest, value)
		if q.Limit != nil {
			side := 0
			if value >= *q.Limit {
				side = 1
			}
			if side == 1 && was == 0 {
				crossed++
			}
			counts[side]++
			sums[side] += value
			was = side
		}
	}
	held := func(count int) int { return count * int(pace.Milliseconds()) }
	numbers["count"] = count
	if count > 0 {
		numbers["sum"], numbers["min"], numbers["max"], numbers["held_ms"], numbers["held_sum"] = sum, lowest, highest, held(count), sum*pace.Seconds()
		if q.Limit != nil {
			numbers["limit"] = made{"below": made{"count": counts[0], "sum": sums[0], "held_ms": held(counts[0])}, "above": made{"count": counts[1], "sum": sums[1], "held_ms": held(counts[1])}, "crossed_up": crossed}
		}
	}
	about["numbers"], about["covered"] = numbers, covered(count, q)
}

// line are the points of a number, two hours each.
func (w *world) line(m machine, q devices.Question, zone *time.Location) []made {
	points, step := []made{}, 2*time.Hour
	silent := false
	for from := q.From; from.Before(q.Until); from = from.Add(step) {
		count, sum, lowest, highest := 0, 0.0, math.Inf(1), math.Inf(-1)
		for at := from; at.Before(from.Add(step)) && at.Before(q.Until); at = at.Add(pace) {
			if value := m.at(at.In(zone)); !m.gone && !math.IsNaN(value) {
				count++
				sum += value
				lowest, highest = min(lowest, value), max(highest, value)
			}
		}
		switch {
		case count > 0:
			points = append(points, made{"at": from, "value": roundTo(sum/float64(count), 2), "lowest": roundTo(lowest, 2), "highest": roundTo(highest, 2)})
			silent = false
		case !silent && len(points) > 0:
			points = append(points, made{"at": from})
			silent = true
		}
	}

	return points
}

func (w *world) state(m machine, q devices.Question, zone *time.Location, about made) {
	seconds, spans, changes := map[string]float64{}, []made{}, 0
	labels := map[string]string{"true": "Runs", "false": "Stands"}
	was, known := "none", ""
	for at := range moments(q, zone) {
		value := m.at(at)
		state := ""
		if !m.gone && !math.IsNaN(value) {
			state = fmt.Sprint(value > 0)
		}
		until := at.Add(pace)
		if until.After(q.Until) {
			until = q.Until
		}
		seconds[state] += until.Sub(at).Seconds()
		if state != was {
			one := made{"known": state != "", "from": at, "to": until}
			if state != "" {
				one["state"], one["label"] = state, labels[state]
				if known != "" && known != state {
					changes++
				}
				known = state
			}
			spans, was = append(spans, one), state

			continue
		}
		spans[len(spans)-1]["to"] = until
	}
	states := []made{}
	for _, state := range []string{"true", "false", ""} {
		if seconds[state] > 0 {
			states = append(states, made{"state": state, "label": labels[state], "known": state != "", "seconds": seconds[state]})
		}
	}
	about["states"], about["changes"], about["covered"] = states, changes, roundTo(100*(seconds["true"]+seconds["false"])/q.Until.Sub(q.From).Seconds(), 1)
	if q.Detail == devices.SpansDetail {
		about["spans"] = spans
	}
}

// swing is a value that goes up and down once a day around another.
func swing(at time.Time, middle, most float64) float64 {
	return middle + most*math.Sin(2*math.Pi*(float64(at.Hour())+float64(at.Minute())/60-9)/24)
}

func onDay(at time.Time, month time.Month, first, last int) bool {
	return at.Month() == month && at.Day() >= first && at.Day() <= last
}

func readingsFor(uuids []string) []any {
	all := make([]any, len(uuids))
	for i, uuid := range uuids {
		all[i] = reading(uuid, "00000000-0000-4000-8000-00000000f001")
	}

	return all
}

func groupFor(id, name string, uuids ...string) map[string]any {
	return map[string]any{"id": id, "name": name, "device_uuids": uuids}
}

func measureFor(id, name string, uuids []string, more map[string]any) map[string]any {
	one := map[string]any{"id": id, "name": name, "readings": readingsFor(uuids)}
	for key, value := range more {
		one[key] = value
	}

	return one
}

func targetWith(measure, figure string, group any, value any, better string) map[string]any {
	return map[string]any{"measure": measure, "figure": figure, "group": group, "value": value, "better": better, "for": "month"}
}

func figureFor(measure, figure string, of any) map[string]any {
	return map[string]any{"measure": measure, "figure": figure, "of": of}
}

func typed(text string) *Text { return &Text{Text: text, By: "person"} }

// scene is a report of the world, for one period.
type scene struct {
	definition  map[string]any
	unit        string
	first, last string
	texts       Texts
	logo        bool
	alerts      func(at frame) *alertsRead
}

func (w *world) document(s scene) *Content {
	w.t.Helper()
	if s.unit == "day" {
		// Daily reports come with the schedule; their documents are drawn before.
		s.definition["period"] = map[string]any{"unit": "week"}
	}
	definition := parsed(w.t, s.definition)
	if s.unit != "" {
		definition.Period.Unit = s.unit
	}
	zone, err := time.LoadLocation(*definition.Timezone)
	if err != nil {
		w.t.Fatal(err)
	}
	first, _ := dayOf(s.first)
	last, _ := dayOf(s.last)
	at := frameOf(definition, span{first, last}, zone, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	names := map[string]string{}
	for uuid, one := range w.machines {
		names[uuid] = one.name
	}
	answers := map[string]*devices.PeriodReading{}
	alerts := &alertsRead{Compared: []alertSet{}}
	if s.alerts != nil {
		alerts = s.alerts(at)
	}
	for {
		c := &composer{definition: definition, texts: s.texts, at: at, organization: "Example Foods", logo: s.logo, names: names, answers: answers, alerts: alerts}
		content := c.compose()
		left := c.missing()
		if len(left) == 0 {
			return content
		}
		for _, q := range left {
			answers[q.Key()] = w.answer(q)
		}
	}
}

func newWorld(t *testing.T) *world { return &world{t: t, machines: map[string]machine{}} }

func alertOf(n int, name, severity string, at time.Time, hours float64, active bool) keptAlert {
	return keptAlert{UUID: fmt.Sprintf("00000000-0000-4000-8000-0000a1e2%04d", n), Name: name, Severity: severity, StartedAt: at.UTC(), Seconds: hours * 3600, ActiveAtEnd: active}
}

// managementMonth has every component: 24 meters in five groups with targets and a price, months
// of 30 and 31 days, a day marked in a trend, and what is to be done.
func managementMonth(t *testing.T) *Content {
	w := newWorld(t)
	groups, targets, all := []any{}, []any{}, []string{}
	named := map[string][]string{}
	for i, one := range []struct {
		id, name, machine string
		daily             []float64
		before, target    float64
	}{
		{"g1", "Cold storage", "Chiller", []float64{420, 390, 350, 310}, 1.09, 45000},
		{"g2", "Production", "Line", []float64{310, 280, 270, 240, 220, 180}, 1.05, 46000},
		{"g3", "Compressed air", "Compressor", []float64{240, 300}, 0.96, 16000},
		{"g4", "Packing", "Packer", []float64{95, 90, 85, 80, 70, 60}, 1.12, 15000},
		{"g5", "Offices", "Floor", []float64{45, 42, 40, 38, 30, 25}, 1.02, 7000},
	} {
		uuids := []string{}
		for j, use := range one.daily {
			uuids = append(uuids, w.add(fmt.Sprintf("00%02d", i+1), j+1, fmt.Sprintf("%s %d", one.machine, j+1), "Energy", kindCounter, "kWh", func(at time.Time) float64 {
				use := use
				if at.Month() == time.October {
					use *= one.before
				}
				if at.Weekday() == time.Sunday && one.name != "Cold storage" {
					use *= 0.6
				}
				if one.name == "Compressed air" && j == 1 && onDay(at, time.November, 12, 30) {
					use += 140
				}

				return swing(at, use, use/3) / 288
			}))
		}
		named[one.id] = uuids
		all = append(all, uuids...)
		groups = append(groups, groupFor(one.id, one.name, uuids...))
		targets = append(targets, targetWith("energy", "total", one.id, one.target, "lower"))
	}
	stores := []string{}
	for i, warm := range []float64{0.5, 0} {
		stores = append(stores, w.add("0009", i+1, fmt.Sprintf("Store %d", i+1), "Temperature", kindNumber, "°C", func(at time.Time) float64 {
			value := swing(at, -21, 0.8)
			if warm > 0 && (onDay(at, time.November, 12, 12) || onDay(at, time.October, 7, 9)) && at.Hour() >= 9 && at.Hour() < 11 {
				value += 5
			}

			return value
		}))
	}
	compressor := named["g3"][1]
	targets = append(targets, targetWith("energy", "total", nil, 137500, "lower"), targetWith("cold", "time_above", nil, nil, "lower"))
	start := time.Date(2026, 11, 12, 8, 4, 0, 0, time.UTC)

	return w.document(scene{logo: true, first: "2026-11-01", last: "2026-11-30", definition: map[string]any{
		"title": "Operations review", "timezone": "Europe/London", "period": map[string]any{"unit": "month"},
		"measures": []any{measureFor("energy", "Energy", all, map[string]any{"price": map[string]any{"amount": 0.2, "currency": "EUR"}}),
			measureFor("cold", "Cold storage", stores, map[string]any{"limit": map[string]any{"value": -18, "set_by": "person"}})},
		"groups": groups, "targets": targets,
		"pages": []any{
			map[string]any{"id": "p1", "component": "figures", "items": []any{figureFor("energy", "total", nil), figureFor("energy", "cost", nil), figureFor("energy", "total", map[string]any{"group": "g3"}), figureFor("cold", "time_above", nil)}},
			map[string]any{"id": "p2", "component": "comparison", "rows": "groups", "order_by": "target", "combined": true, "print_devices": true,
				"columns": []any{map[string]any{"measure": "energy", "figure": "total"}, map[string]any{"measure": "energy", "figure": "cost"}}},
			map[string]any{"id": "p3", "component": "trend", "measure": "energy", "series": []any{map[string]any{"group": "g3"}}},
			map[string]any{"id": "p4", "component": "times", "measure": "cold", "figure": "time_above", "rows": "devices"},
			map[string]any{"id": "p5", "component": "alerts", "show": "groups"},
			map[string]any{"id": "p6", "component": "text"},
			map[string]any{"id": "p7", "component": "actions"},
		}},
		texts: Texts{
			"p1": {Message: typed("Energy fell, and compressed air is the problem")},
			"p2": {Message: typed("Compressed air is the one area far over its target")},
			"p3": {Message: typed("Compressor 2 has used more every day since 12 November"), Body: typed("A survey on 24 November found two leaks."), MarkedDay: new("2026-11-12")},
			"p6": {Message: typed("What we changed in November"), Body: typed("The chillers run at night, when power is cheaper.\n\nThe lights in the offices follow the people in them.")},
			"p7": {Message: typed("Two repairs are under way, and we need one decision"), Decision: new("Approve a second air dryer."), Actions: []Action{
				{ID: "a1", What: "Repair two air leaks on line 1", Who: new("A. Example"), ByDate: new("2026-12-09"), State: "open", Note: new("Booked")},
				{ID: "a2", What: "Replace the door seal of store 1", Who: new("B. Example"), ByDate: new("2026-12-04"), State: "open"},
				{ID: "a3", What: "Check the meter of packer 6", State: "done"}}},
		},
		alerts: func(frame) *alertsRead {
			return &alertsRead{Current: []alertSet{
				{Devices: named["g1"][:1], Count: 8, Muted: 1, Longest: new(alertOf(1, "Chiller 1 offline", "critical", start.AddDate(0, 0, 2), 16, false))},
				{Devices: []string{compressor}, Count: 6, Longest: new(alertOf(2, "Pressure too low, Compressor 2", "warning", start, 5.5, false))}},
				Compared: []alertSet{{Devices: named["g1"][:1], Count: 15}, {Devices: []string{compressor}, Count: 7}}}
		},
	})
}

// coldChainMonth has five stores of two makes above a limit: one without readings, one with a gap.
func coldChainMonth(t *testing.T) *Content {
	w, stores := newWorld(t), []string{}
	for i := range 5 {
		label := "Temperature"
		if i >= 3 {
			label = "Air temp."
		}
		stores = append(stores, w.add("0011", i+1, fmt.Sprintf("Store %d", i+1), label, kindNumber, "°C", func(at time.Time) float64 {
			value := swing(at, -21.5+float64(i)*0.4, 0.7)
			switch {
			case i == 0 && onDay(at, time.November, 12, 12) && at.Hour() >= 9 && (at.Hour() < 11 || at.Hour() == 11 && at.Minute() < 10):
				return -16.4
			case i == 0 && onDay(at, time.October, 5, 6) && at.Hour() >= 12 && at.Hour() < 15:
				return -15.2
			case i == 1 && onDay(at, time.November, 20, 21) && at.Hour() >= 14 && at.Hour() < 15:
				return -17.1
			case i == 2 && at.Month() == time.November && (at.Day() >= 5 && at.Day() < 10):
				return math.NaN()
			}

			return value
		}))
	}
	gone := w.machines[stores[4]]
	gone.gone = true
	w.machines[stores[4]] = gone
	cold := func(figure string, of any) map[string]any { return figureFor("cold", figure, of) }

	return w.document(scene{first: "2026-11-01", last: "2026-11-30", logo: true, definition: map[string]any{
		"title": "Cold stores", "subtitle": "Temperature against the limit", "timezone": "Europe/London", "period": map[string]any{"unit": "month"},
		"measures": []any{measureFor("cold", "Temperature", stores, map[string]any{"limit": map[string]any{"value": -18, "set_by": "person"}})},
		"targets":  []any{targetWith("cold", "time_above", nil, nil, "lower"), targetWith("cold", "highest", nil, nil, "lower")},
		"pages": []any{
			map[string]any{"id": "p1", "component": "figures", "items": []any{cold("time_above", nil), cold("times_above", nil), cold("highest", map[string]any{"device": stores[2]}), cold("average", nil)}},
			map[string]any{"id": "p2", "component": "times", "measure": "cold", "figure": "time_above", "rows": "devices", "when": false},
			map[string]any{"id": "p3", "component": "times", "measure": "cold", "figure": "time_above", "rows": "devices", "of": map[string]any{"device": stores[0]}, "when": true},
			map[string]any{"id": "p4", "component": "trend", "measure": "cold", "series": []any{map[string]any{"device": stores[2]}}},
		}},
		texts: Texts{"p3": {Body: typed("The door stood open during a delivery on 12 November.")}},
	})
}

// maintenanceWeek is the week the clocks go back: alerts by group, a compressor that was silent for
// some hours, and a meter that was offline for two days.
func maintenanceWeek(t *testing.T) *Content {
	w := newWorld(t)
	compressors, meters := []string{}, []string{}
	for i := range 3 {
		compressors = append(compressors, w.add("0021", i+1, fmt.Sprintf("Compressor %d", i+1), "Running", kindState, "", func(at time.Time) float64 {
			if i == 1 && onDay(at, time.October, 21, 21) && at.Hour() >= 6 && at.Hour() < 18 {
				return math.NaN()
			}
			if at.Weekday() != time.Sunday && at.Hour() >= 6+i && at.Hour() < 20-2*i {
				return 1
			}

			return 0
		}))
		meters = append(meters, w.add("0022", i+1, fmt.Sprintf("Compressor %d", i+4), "Energy", kindCounter, "kWh", func(at time.Time) float64 {
			if i == 2 && onDay(at, time.October, 22, 23) {
				return math.NaN()
			}

			return swing(at, 200+40*float64(i), 60) / 288
		}))
	}
	start := time.Date(2026, 10, 20, 9, 30, 0, 0, time.UTC)

	return w.document(scene{first: "2026-10-19", last: "2026-10-25", definition: map[string]any{
		"title": "Maintenance, week 43", "timezone": "Europe/London", "period": map[string]any{"unit": "week"},
		"measures": []any{measureFor("running", "Running", compressors, nil), measureFor("energy", "Energy", meters, nil)},
		"groups":   []any{groupFor("g1", "North hall", compressors...), groupFor("g2", "South hall", meters...)},
		"pages": []any{
			map[string]any{"id": "p1", "component": "alerts", "show": "groups"},
			map[string]any{"id": "p2", "component": "alerts", "show": "list", "most": 3},
			map[string]any{"id": "p3", "component": "times", "measure": "running", "figure": "time_in:true", "rows": "devices", "when": true},
			map[string]any{"id": "p4", "component": "trend", "measure": "energy", "series": []any{map[string]any{"device": meters[2]}}, "compared": true},
			map[string]any{"id": "p5", "component": "comparison", "rows": "groups", "columns": []any{map[string]any{"measure": "running", "figure": "share:time_in:true"}, map[string]any{"measure": "energy", "figure": "total"}}},
		}},
		alerts: func(at frame) *alertsRead {
			top := []keptAlert{alertOf(1, "Compressor 6 offline", "critical", start.AddDate(0, 0, 2), 48, false), alertOf(2, "Oil too warm, Compressor 2", "critical", start, 2.25, false),
				alertOf(3, "Pressure too low, Compressor 1", "warning", start.AddDate(0, 0, 4), 27.5, true), alertOf(4, "Filter due, Compressor 3", "info", start, 0.5, false)}

			return &alertsRead{Current: []alertSet{{Devices: meters[2:], Count: 1, Top: top[:1], Longest: &top[0]}, {Devices: compressors, Count: 6, Muted: 2, Top: top[1:], Longest: &top[2]}},
				Compared: []alertSet{{Devices: compressors, Count: 9}}}
		},
	})
}

// sharesMonth is the production of eleven machines, one of which reported nothing.
func sharesMonth(t *testing.T) *Content {
	w, machines := newWorld(t), []string{}
	for i, metres := range []float64{9200, 8100, 7600, 6900, 6100, 5200, 4300, 2600, 1500, 900, 1} {
		machines = append(machines, w.add("0031", i+1, fmt.Sprintf("Stenter %d", i+1), "Length", kindCounter, "m", func(at time.Time) float64 {
			if at.Weekday() == time.Sunday {
				return 0
			}

			return metres / 288
		}))
	}
	gone := w.machines[machines[10]]
	gone.gone = true
	w.machines[machines[10]] = gone
	shares := func(id, draw string) map[string]any {
		return map[string]any{"id": id, "component": "comparison", "draw": draw, "rows": "devices", "combined": true, "columns": []any{map[string]any{"measure": "length", "figure": "total"}}}
	}

	return w.document(scene{first: "2026-11-01", last: "2026-11-30", logo: true, definition: map[string]any{"title": "Production", "timezone": "Asia/Colombo", "period": map[string]any{"unit": "month"},
		"measures": []any{measureFor("length", "Fabric", machines, nil)}, "pages": []any{shares("p1", "doughnut"), shares("p2", "pie")}}})
}

// quarterAgainstLastYear is a quarter beside the same one a year earlier.
func quarterAgainstLastYear(t *testing.T) *Content {
	w := newWorld(t)
	meter := w.add("0061", 1, "Line 1", "Energy", kindCounter, "kWh", func(at time.Time) float64 { return swing(at, 300-float64(at.Year()-2025)*30, 180) / 288 })
	other := w.add("0061", 2, "Line 2", "Energy", kindCounter, "kWh", func(at time.Time) float64 { return swing(at, 200, 120) / 288 })

	return w.document(scene{unit: "quarter", first: "2026-07-01", last: "2026-09-30", definition: map[string]any{"title": "Energy of the quarter", "timezone": "Europe/London", "period": map[string]any{"unit": "quarter", "comparison": "year_before"},
		"measures": []any{measureFor("energy", "Energy", []string{meter, other}, nil)},
		"targets":  []any{map[string]any{"measure": "energy", "figure": "total", "group": nil, "value": 46000, "better": "lower", "for": "quarter"}},
		"pages": []any{map[string]any{"id": "p1", "component": "figures", "items": []any{figureFor("energy", "total", nil), figureFor("energy", "per_day", nil)}},
			map[string]any{"id": "p2", "component": "trend", "measure": "energy", "bucket": "1w", "compared": true}}}})
}

// oneDay is the Sunday the clocks go forward, of 23 hours, beside the Sunday before.
func oneDay(t *testing.T) *Content {
	w := newWorld(t)
	meter := w.add("0041", 1, "Bakery", "Energy", kindCounter, "kWh", func(at time.Time) float64 { return swing(at, 300, 180) / 288 })

	return w.document(scene{unit: "day", first: "2026-03-29", last: "2026-03-29", definition: map[string]any{"title": "Yesterday", "timezone": "Europe/London",
		"measures": []any{measureFor("energy", "Energy", []string{meter}, nil)},
		"targets":  []any{map[string]any{"measure": "energy", "figure": "total", "group": nil, "value": nil, "better": "lower", "for": "week"}},
		"pages": []any{map[string]any{"id": "p1", "component": "figures", "items": []any{figureFor("energy", "total", nil), figureFor("energy", "highest_bucket", nil)}},
			map[string]any{"id": "p2", "component": "trend", "measure": "energy", "bucket": "1h", "compared": true}}}})
}

// noReadings is a report of devices that reported nothing.
func noReadings(t *testing.T) *Content {
	w := newWorld(t)
	silent := func(time.Time) float64 { return math.NaN() }
	meter := w.add("0051", 1, "Line 1", "Energy", kindCounter, "kWh", silent)
	other := w.add("0051", 2, "Line 2", "Energy", kindCounter, "kWh", silent)
	store := w.add("0051", 3, "Store 1", "Temperature", kindNumber, "°C", silent)
	limit := map[string]any{"limit": map[string]any{"value": -18, "set_by": "person"}}

	return w.document(scene{first: "2026-11-01", last: "2026-11-30", definition: map[string]any{"title": "Nothing yet", "timezone": "UTC", "period": map[string]any{"unit": "month"},
		"measures": []any{measureFor("energy", "Energy", []string{meter, other}, nil), measureFor("cold", "Temperature", []string{store}, limit)},
		"pages": []any{map[string]any{"id": "p1", "component": "figures", "items": []any{figureFor("energy", "total", nil), figureFor("cold", "time_above", nil), figureFor("cold", "average", nil)}},
			map[string]any{"id": "p2", "component": "comparison", "rows": "devices", "combined": true, "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}},
			map[string]any{"id": "p3", "component": "comparison", "draw": "doughnut", "rows": "devices", "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}},
			map[string]any{"id": "p4", "component": "trend", "measure": "energy"}, map[string]any{"id": "p5", "component": "trend", "measure": "cold"},
			map[string]any{"id": "p6", "component": "times", "measure": "cold", "figure": "time_above", "rows": "devices", "when": true},
			map[string]any{"id": "p7", "component": "alerts"}, map[string]any{"id": "p8", "component": "actions"}}}})
}

// long is as much as a report may hold: twenty pages, long names and thirty rows.
func long(t *testing.T) *Content {
	w, all := newWorld(t), []string{}
	for i := range 30 {
		all = append(all, w.add("0061", i+1, fmt.Sprintf("Distribution board %d of the north-eastern production building, second floor", i+1), "Total active energy imported", kindCounter, "kWh",
			func(at time.Time) float64 { return float64(i*37%30+20) * 10 / 288 }))
	}
	groups := []any{}
	for i := range 3 {
		groups = append(groups, groupFor(fmt.Sprintf("g%d", i+1), fmt.Sprintf("Production building %d, with its offices, workshops and stores", i+1), all[i*10:i*10+10]...))
	}
	column := []any{map[string]any{"measure": "energy", "figure": "total"}, map[string]any{"measure": "energy", "figure": "per_day"}, map[string]any{"measure": "energy", "figure": "highest_bucket"}, map[string]any{"measure": "energy", "figure": "cost"}}
	pages := []any{map[string]any{"id": "p1", "component": "comparison", "rows": "devices", "combined": true, "order_by": 0, "columns": column},
		map[string]any{"id": "p2", "component": "comparison", "rows": "groups", "combined": true, "print_devices": true, "columns": column}}
	texts := Texts{}
	for i := 3; i <= 19; i++ {
		id := fmt.Sprintf("p%d", i)
		pages = append(pages, map[string]any{"id": id, "component": "text"})
		texts[id] = PageTexts{Message: typed(fmt.Sprintf("Message %d, which says in one long sentence what the reader of this page should take with them", i)),
			Body: typed(strings.TrimSpace(strings.Repeat("Each building has its own boards, and each board its own meter. ", 12)))}
	}

	return w.document(scene{first: "2026-11-01", last: "2026-11-30", logo: true, texts: texts, definition: map[string]any{
		"title": "Energy of every distribution board in the north-eastern production buildings", "subtitle": "For the meeting of the operations managers with the board", "timezone": "Europe/London",
		"period": map[string]any{"unit": "month"}, "measures": []any{measureFor("energy", "Energy imported by the distribution boards", all, map[string]any{"price": map[string]any{"amount": 0.2075, "currency": "EUR"}})},
		"groups": groups, "pages": pages}})
}

func TestTheSharedDocumentsAreWhatThePlatformWrites(t *testing.T) {
	made := map[string]*Content{"management-month": managementMonth(t), "cold-chain-month": coldChainMonth(t), "maintenance-week": maintenanceWeek(t),
		"shares-month": sharesMonth(t), "day": oneDay(t), "quarter": quarterAgainstLastYear(t), "no-readings": noReadings(t), "long": long(t)}
	for name, content := range made {
		for i := range content.Pages {
			for _, problem := range content.Pages[i].problems() {
				if problem.Code != problemNoReadings {
					t.Errorf("%s has a problem on page %d: %+v", name, i+1, problem)
				}
			}
		}
		var written bytes.Buffer
		encoder := json.NewEncoder(&written)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(content); err != nil {
			t.Fatal(err)
		}
		if written.Len() > 2<<20 {
			t.Errorf("%s has %d bytes", name, written.Len())
		}
		var laidOut bytes.Buffer
		if err := json.Indent(&laidOut, written.Bytes(), "", " "); err != nil {
			t.Fatal(err)
		}
		files := []string{"fixtures/" + name + ".json"}
		if name == "management-month" {
			files = append(files, "report-content.fixture.json")
		}
		for _, file := range files {
			path := filepath.Join(fixtures, filepath.FromSlash(file))
			if os.Getenv("UPDATE_CONTRACTS") == "1" {
				if err := os.WriteFile(path, laidOut.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}

				continue
			}
			kept, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(kept, laidOut.Bytes()) {
				t.Errorf("%s is not what the platform writes now. An issued edition never changes: write the fixtures again with UPDATE_CONTRACTS=1 only for a new field, else raise calculationVersion", file)
			}
		}
	}
}
