package devices

import (
	"app/support/api"
	"app/support/input"
	"context"
	"errors"
	"go.laravel.com/web"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The agent tool group_figures (spec 046 story 8): one figure for each group of devices, over a
// period, or of what is so now.

const (
	// maxGroupedReads is how many readings one question reads, both periods together, and
	// maxGroupedNow how many devices one about the present asks for (research R20).
	maxGroupedReads = 100
	maxGroupedNow   = 500
	groupedTime     = 45 * time.Second

	figureDevicesNow = "devices_now"
	figureAlerts     = "alerts"
)

var latestFigures = map[string]string{"latest_average": "average", "latest_lowest": "lowest", "latest_highest": "highest"}

// groupedFigures are the figures that several devices can have together, by the kind of reading.
var groupedFigures = map[string][]string{
	kindNumber: {"average", "average_over_time", "lowest", "highest", "time_above", "time_below", "average_above", "average_below", "times_above", "share:time_above", "share:time_below",
		"latest_average", "latest_lowest", "latest_highest"},
	kindCounter: {"total", "per_day", "cost", "highest_bucket", "lowest_bucket"},
	kindState:   {"changes"},
}

var kindInWords = map[string]string{kindNumber: "a number", kindCounter: "a counter", kindState: "a state"}

func stateIn(figure string) (string, bool) {
	state, is := strings.CutPrefix(strings.TrimPrefix(figure, ShareOf), timeIn)

	return state, is && state != ""
}

func knownGroupedFigure(figure string) bool {
	if _, isState := stateIn(figure); isState {
		return true
	}
	for _, figures := range groupedFigures {
		if slices.Contains(figures, figure) {
			return true
		}
	}

	return figure == figureDevicesNow || figure == figureAlerts
}

var groupFiguresRules = append([][2]string{
	{"by", "required|in:places,profiles,tags,devices,named"},
	{"level", "nullable|uuid"},
	{"readings", "nullable|array|max:10"},
	{"readings.*", "required|uuid"},
	{"figure", "required|string|max:200"},
	{"from", "nullable|date"},
	{"to", "nullable|date|required_with:from"},
	{"compared_from", "nullable|date"},
	{"compared_to", "nullable|date|required_with:compared_from"},
	{"limit", "nullable|numeric"},
	{"price", "nullable|array:amount,currency"},
	{"price.amount", "required_with:price|numeric|min:0"},
	{"price.currency", "required_with:price|string|size:3"},
	{"count_together", "nullable|array|max:50"},
	{"count_together.*", "required|uuid"},
	{"opened", "nullable|array:entity_uuid,profile_uuid,tag"},
	{"opened.entity_uuid", "nullable|uuid"},
	{"opened.profile_uuid", "nullable|uuid"},
	{"opened.tag", "nullable|string|max:255"},
}, withinRules...)

// AgentGroupFigures is the agent tool group_figures.
func AgentGroupFigures(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	timed, cancel := context.WithTimeout(ctx, groupedTime)
	defer cancel()
	result, refusal, err := groupFigures(timed, in, arguments)
	if (err != nil || refusal != nil) && ctx.Err() == nil && errors.Is(timed.Err(), context.DeadlineExceeded) {
		return nil, &AgentRefusal{Status: http.StatusGatewayTimeout, Code: refusedTooSlow,
			Message: "This took too long to read. Choose a shorter period or a smaller place."}, nil
	}

	return result, refusal, err
}

func groupFigures(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if invalid := rules.Validate(arguments, groupFiguresRules); invalid.Any() {
		return nil, &AgentRefusal{Invalid: invalid}, nil
	}
	q, refusal, err := groupQuestionOf(ctx, in, arguments)
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	about, refusal, err := askedWithin(ctx, in, arguments, q.by == byPlaces || rules.String(field(arguments.Values["opened"], "entity_uuid")) != "")
	if err != nil || refusal != nil {
		return nil, refusal, err
	}
	if q.by == byNamed && about.all() {
		return nil, refusedField("within", "Name the places or devices that are the groups."), nil
	}
	if q.level != "" && !about.hasLevel(q.level) {
		return nil, refusedField("level", "There is no place of this type in what you asked about. list_places gives the type of each place."), nil
	}
	if opened := arguments.Values["opened"]; opened != nil {
		if refusal := about.open(opened); refusal != nil {
			return nil, refusal, nil
		}
		q.by, q.level = byDevices, ""
	}
	switch q.figure {
	case figureDevicesNow:
		return about.devicesNow(ctx, q)
	case figureAlerts:
		return about.alerts(ctx, in, q)
	}
	readings := []string{}
	for _, one := range itemsOf(arguments.Values["readings"]) {
		readings = append(readings, strings.ToLower(rules.String(one)))
	}
	if len(readings) == 0 {
		return nil, refusedField("readings", "Name the reading by its parameter_uuid, one for each profile. find_readings gives them."), nil
	}
	if err := about.plant.readProfiles(ctx, about.plant.devices); err != nil {
		return nil, nil, err
	}
	items, absent, refusal := about.itemsOf(q, unique(readings))
	if refusal != nil {
		return nil, refusal, nil
	}
	targets := make([]string, len(items))
	for i, item := range items {
		targets[i] = item.device.UUID
	}
	most, latest := maxGroupedReads, latestFigures[q.figure]
	asked := len(items)
	if latest != "" {
		most = maxGroupedNow
	} else if q.before != nil {
		most /= 2
	}
	if asked > most {
		return nil, refusedMany("This is "+strconv.Itoa(asked)+" readings, and one question can have "+strconv.Itoa(most)+
			". Ask for one of the places below at a time. Do not answer for a part of them as if it were all.", asked, most, about.sizes(items)), nil
	}
	if latest != "" {
		result, refusal, err := about.latest(ctx, in, q, latest, items, absent)
		if result != nil {
			result.Targets = targets
			result.Data.Set("readings", namesOfReadings(items))
		}

		return result, refusal, err
	}
	if err := readItems(ctx, in, q, items); err != nil {
		return nil, nil, err
	}
	moves, err := movesOf(ctx, in.OrganizationID, about, items, q.from, q.until)
	if err != nil {
		return nil, nil, err
	}

	data := about.answer(q, items, absent, moves)
	data.Set("readings", namesOfReadings(items))

	return &AgentResult{Data: data, Targets: targets}, nil, nil
}

// open narrows a question to one of its groups, for the devices behind it.
func (w *within) open(group php.Value) *AgentRefusal {
	entity, profile, tag := rules.String(field(group, "entity_uuid")), strings.ToLower(rules.String(field(group, "profile_uuid"))), rules.String(field(group, "tag"))
	switch {
	case entity != "":
		at := w.plant.placeCalled(entity)
		if at == nil {
			return &AgentRefusal{NotFound: true}
		}
		covered := w.plant.covers(at.ID)
		w.opened = func(_ *plantDevice, at *place) bool { return at != nil && covered[at.ID] }
	case profile != "":
		w.opened = func(device *plantDevice, _ *place) bool { return device.ProfileUUID == profile }
	case tag != "":
		w.opened = func(device *plantDevice, _ *place) bool { return slices.Contains(device.Tags, tag) }
	default:
		return refusedField("opened", "Name the group by its entity_uuid, profile_uuid or tag.")
	}

	return nil
}

// namesOfReadings are what the devices call the readings of an answer.
func namesOfReadings(items []*placedReading) php.List {
	names := php.List{}
	for _, item := range items {
		if name := php.Value(item.reading.Name); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

// MeasurementGroups answers group_figures for the portal, which shows them below an answer of the
// assistant: read again, as the person who looks.
func MeasurementGroups(r *web.Request) *web.Response {
	result, refusal, err := AgentGroupFigures(r.Context(), access.In(r.Context()), input.JSON(r))
	switch {
	case errors.Is(err, errShape):
		r.Report(err)

		return api.Message(http.StatusServiceUnavailable, "The device runtime could not complete this request.")
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refusal == nil:
		return runtime.JSON(pairs("data", result.Data))
	case refusal.Denied:
		return api.Message(http.StatusForbidden, "")
	case refusal.NotFound:
		return api.Message(http.StatusNotFound, "A place or device asked about is gone.")
	case refusal.Invalid != nil:
		return refusal.Invalid.Response()
	}

	return api.Message(refusal.Status, refusal.Message)
}

// groupQuestionOf reads the figure and the periods.
func groupQuestionOf(ctx context.Context, in *access.Context, arguments *php.Object) (*groupQuestion, *AgentRefusal, error) {
	text := func(key string) string { return rules.String(arguments.Values[key]) }
	q := &groupQuestion{by: text("by"), level: strings.ToLower(text("level")), figure: text("figure")}
	if !knownGroupedFigure(q.figure) {
		return nil, refusedField("figure", "There is no such figure for groups. Choose one that fits the reading: "+figuresInWords()+
			"; or devices_now or alerts, which need no reading."), nil
	}
	if limit, isNumber := rules.Numeric(arguments.Values["limit"]); isNumber {
		q.limit = &limit
	}
	above := strings.TrimPrefix(q.figure, ShareOf)
	if needs := slices.Contains([]string{"time_above", "time_below", "times_above", "average_above", "average_below"}, above); needs && q.limit == nil {
		return nil, refusedField("limit", "Say above or below which value."), nil
	} else if !needs && q.limit != nil {
		return nil, refusedField("limit", "A limit is for time_above, time_below, times_above, average_above and average_below."), nil
	}
	if q.ofOneDevice() && q.by != byDevices && arguments.Values["opened"] == nil {
		return nil, refusedField("by", "The average above or below a value is of one device: ask by devices. For groups there is time_above and time_below."), nil
	}
	if price := arguments.Values["price"]; price != nil {
		amount, _ := rules.Numeric(field(price, "amount"))
		q.price, q.currency = &amount, strings.ToUpper(rules.String(field(price, "currency")))
	}
	if (q.figure == "cost") != (q.price != nil) {
		return nil, refusedField("price", "A price goes with the figure cost: what one unit of the reading costs, as the person said it."), nil
	}
	for _, one := range itemsOf(arguments.Values["count_together"]) {
		q.together = append(q.together, strings.ToLower(rules.String(one)))
	}
	zone, err := db.SelectOne[*string](ctx, `select timezone from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	q.zone = time.UTC
	if zone != nil {
		if q.zone, err = time.LoadLocation(*zone); err != nil {
			return nil, nil, err
		}
	}

	now := date.Now(ctx).UTC()
	q.from, q.to, q.until = now, now, now
	moment := q.figure == figureDevicesNow || latestFigures[q.figure] != ""
	if text("from") == "" {
		if !moment && q.figure != figureAlerts {
			return nil, refusedField("from", "This figure is over a period: send from and to."), nil
		}
		if text("compared_from") != "" {
			return nil, refusedField("compared_from", "Send from and to as well."), nil
		}

		return q, nil, nil
	}
	if moment {
		return nil, refusedField("from", "This figure is about now and has no period. Leave out from and to."), nil
	}
	q.from, _ = rules.ParseTime(text("from"))
	q.to, _ = rules.ParseTime(text("to"))
	switch {
	case !q.to.After(q.from):
		return nil, refusedField("to", "The period must end after it starts."), nil
	case !q.from.Before(now):
		return nil, refusedField("from", "The period has not begun."), nil
	}
	if q.until = q.to; now.Before(q.to) {
		q.until = now
	}
	if text("compared_from") != "" {
		from, _ := rules.ParseTime(text("compared_from"))
		to, _ := rules.ParseTime(text("compared_to"))
		switch {
		case !to.After(from):
			return nil, refusedField("compared_to", "The period must end after it starts."), nil
		case to.After(now):
			return nil, refusedField("compared_to", "This period has not ended."), nil
		}
		q.before, q.follows = &struct{ from, to time.Time }{from, to}, to.Equal(q.from)
	}

	return q, nil, nil
}

func figuresInWords() string {
	said := make([]string, 0, 3)
	for _, kind := range []string{kindCounter, kindNumber, kindState} {
		figures := groupedFigures[kind]
		if kind == kindState {
			figures = append([]string{"time_in:<state>", "share:time_in:<state>"}, figures...)
		}
		said = append(said, kindInWords[kind]+" has "+strings.Join(figures, ", "))
	}

	return strings.Join(said, "; ")
}

func (w *within) hasLevel(level string) bool {
	for _, one := range w.plant.places {
		if one.TypeUUID == level && (len(w.places) == 0 || w.covered[one.ID]) {
			return true
		}
	}

	return false
}

// itemsOf are the readings asked for of the devices asked about, and the devices left out.
func (w *within) itemsOf(q *groupQuestion, asked []string) (items []*placedReading, absent []leftOut, refused *AgentRefusal) {
	used := map[string]bool{}
	for _, device := range w.plant.devices {
		has := w.has(device, w.plant.at(device, ""))
		var its []*placedReading
		for _, reading := range w.plant.readingsOf(device) {
			at := w.plant.at(device, reading.UUID)
			if !slices.Contains(asked, reading.UUID) || !w.has(device, at) {
				continue
			}
			used[reading.UUID] = true
			if said := q.unfit(reading); said != "" {
				return nil, nil, refusedField("figure", device.Name+": "+said)
			}
			its = append(its, &placedReading{device: device, reading: reading, at: at})
		}
		if len(its) > 1 {
			for _, one := range its {
				if _, own := w.plant.own[device.ID][one.reading.UUID]; !own {
					return nil, nil, refusedField("readings", device.Name+" has "+strconv.Itoa(len(its))+" of these readings, "+its[0].reading.Name+" and "+its[1].reading.Name+
						". Two of one device are only added up where each has a place of its own. Choose one for each profile, or ask the person which is meant.")
				}
			}
		}
		if len(its) == 0 {
			if has {
				absent = append(absent, leftOut{device: device, why: whyNoFitting})
			}

			continue
		}
		for _, one := range its {
			if q.by == byPlaces && one.at == nil && w.all() {
				absent = append(absent, leftOut{device: device, why: whyNoPlace})

				continue
			}
			items = append(items, one)
		}
	}
	for i, one := range asked {
		// A group need not have the readings of the others.
		if !used[one] && w.opened == nil {
			return nil, nil, refusedField("readings."+strconv.Itoa(i), "None of the devices asked about has this reading. find_readings gives the ones they have.")
		}
	}

	return items, absent, nil
}

// unfit says why a reading does not have the figure, or "".
func (q *groupQuestion) unfit(reading plantReading) string {
	if state, isState := stateIn(q.figure); isState {
		if reading.Kind != kindState {
			return reading.Name + " is " + kindInWords[reading.Kind] + " and has no states. Choose " + strings.Join(groupedFigures[reading.Kind], ", ") + "."
		}
		if len(reading.States) == 0 || slices.ContainsFunc(reading.States, func(one plantState) bool { return one.Value == state }) {
			return ""
		}
		named := make([]string, len(reading.States))
		for i, one := range reading.States {
			named[i] = one.Value
		}

		return reading.Name + " has no state “" + state + "”. Its states are " + strings.Join(named, ", ") + "."
	}
	if slices.Contains(groupedFigures[reading.Kind], q.figure) {
		return ""
	}
	fitting := strings.Join(groupedFigures[reading.Kind], ", ")
	if reading.Kind == kindState {
		fitting = "time_in:<state>, share:time_in:<state>, " + fitting
	}

	return reading.Name + " is " + kindInWords[reading.Kind] + " and has no " + q.figure + ". Choose " + fitting + "."
}

// readItems reads each reading in both periods, a few side by side.
func readItems(ctx context.Context, in *access.Context, q *groupQuestion, items []*placedReading) error {
	var asks []func() error
	for _, item := range items {
		question := Question{Device: item.device.UUID, Parameter: item.reading.UUID, From: q.from, To: q.to, Until: q.until, Timezone: q.zone.String(), Limit: q.limit, Bucket: "1d"}
		asks = append(asks, func() (err error) {
			item.now, err = ReadPeriod(ctx, in, question)

			return err
		})
		if q.before != nil {
			earlier := question
			earlier.From, earlier.To, earlier.Until = q.before.from, q.before.to, q.before.to
			asks = append(asks, func() (err error) {
				item.before, err = ReadPeriod(ctx, in, earlier)

				return err
			})
		}
	}
	failures := make([]error, len(asks))
	turns := make(chan struct{}, readAtOnce)
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	var reads sync.WaitGroup
	for i, ask := range asks {
		reads.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			if stopping.Err() != nil {
				return
			}
			if failures[i] = ask(); failures[i] != nil {
				stop()
			}
		})
	}
	reads.Wait()
	for _, err := range failures {
		if err != nil {
			return err
		}
	}

	return ctx.Err()
}

// movesOf are the devices and readings that came to their present place during a period.
func movesOf(ctx context.Context, organization int64, about *within, items []*placedReading, from, to time.Time) ([]placeMove, error) {
	if len(about.plant.places) == 0 || len(items) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(items))
	for _, device := range devicesOf(items) {
		ids = append(ids, device.ID)
	}
	found, err := db.Select[struct {
		DeviceID int64
		At       time.Time
		FromPath *string
	}](ctx, `select now.device_id, now.started_at as at,
			(select e.path from public.entity_placements was join public.entities e on e.id = was.entity_id
			  where was.device_id = now.device_id and was.ended_at is not null and was.id < now.id order by was.id desc limit 1) as from_path
		from public.entity_placements now
		where now.organization_id = ? and now.ended_at is null and now.started_at > ? and now.started_at < ? and now.device_id in (?)
		union all
		select now.device_id, now.started_at,
			(select e.path from public.parameter_placements was join public.entities e on e.id = was.entity_id
			  where was.device_id = now.device_id and was.parameter_uuid = now.parameter_uuid and was.ended_at is not null and was.id < now.id order by was.id desc limit 1)
		from public.parameter_placements now
		where now.organization_id = ? and now.ended_at is null and now.started_at > ? and now.started_at < ? and now.device_id in (?)
		order by at, device_id`,
		organization, from.UTC(), to.UTC(), many(ids), organization, from.UTC(), to.UTC(), many(ids))
	if err != nil {
		return nil, err
	}
	var moves []placeMove
	for _, one := range found {
		// A place given for the first time is no move: the device was there without being entered.
		if one.FromPath != nil {
			moves = append(moves, placeMove{one.DeviceID, one.FromPath, one.At})
		}
	}

	return moves, nil
}

/* ---------------------------------------------------------- what is so now */

// latest is the average, lowest or highest of what the devices reported last.
func (w *within) latest(ctx context.Context, in *access.Context, q *groupQuestion, figure string, items []*placedReading, absent []leftOut) (*AgentResult, *AgentRefusal, error) {
	uuids := []string{}
	for _, device := range devicesOf(items) {
		uuids = append(uuids, device.UUID)
	}
	type value struct {
		value   *float64
		unit    string
		at      time.Time
		quality string
	}
	values := map[string]value{}
	for chunk := range slices.Chunk(uuids, 100) {
		named := strings.Join(chunk, ",")
		answer, refused, err := runtime.Get(ctx, "/internal/measurements/latest-batch", []runtime.Param{
			{Name: "organization_uuid", Value: &in.OrganizationUUID}, {Name: "devices", Value: &named}})
		if err != nil {
			return nil, nil, err
		}
		if refused != nil {
			return nil, readRefusal(refused), nil
		}
		for _, device := range chunk {
			for _, one := range itemsOf(field(field(field(answer, "data"), device), "data")) {
				found := value{unit: rules.String(field(one, "unit")), quality: rules.String(field(one, "quality"))}
				if number, isNumber := rules.Numeric(field(one, "value")); isNumber && !math.IsNaN(number) {
					found.value = &number
				}
				if at, isTime := parseReadingTime(rules.String(valueOr(field(one, "observed_at"), field(one, "received_at")))); isTime {
					found.at = at
				}
				values[device+"|"+strings.ToLower(rules.String(field(one, "parameter_uuid")))] = found
			}
		}
	}

	// The latest value is read as a period with one reading, so that the groups, units and names are
	// those of any other question.
	now := date.Now(ctx)
	var old []*plantDevice
	oldest := now
	for _, item := range items {
		found := values[item.device.UUID+"|"+item.reading.UUID]
		item.now = &PeriodReading{Kind: kindNumber, Covered: 100, OwnTimezone: q.zone.String(), From: q.from, StartedAt: q.from, Until: q.until}
		if found.value == nil {
			item.now.Numbers = &readingSummary{}

			continue
		}
		unit := or(found.unit, item.reading.Unit)
		if unit != "" {
			item.now.Unit = &unit
		}
		item.now.Numbers = &readingSummary{Minimum: found.value, Maximum: found.value, summaryPart: summaryPart{Count: 1, Sum: *found.value}}
		if found.quality != "good" || now.Sub(found.at) > time.Hour {
			old = append(old, item.device)
			if !found.at.IsZero() && found.at.Before(oldest) {
				oldest = found.at
			}
		}
	}
	asked := *q
	asked.figure = figure
	data := w.answer(&asked, items, absent, nil)
	data.Set("figure", q.figure)
	for _, key := range []string{"from", "to"} {
		data.Delete(key)
	}
	for _, view := range append(slices.Clone(itemsOf(data.Values["groups"])), data.Values["together"], data.Values["directly_here"], data.Values["without_a_tag"]) {
		if one, isObject := view.(*php.Object); isObject {
			one.Delete("covered_percent")
		}
	}
	if len(old) > 0 {
		notes, _ := data.Values["notes"].(php.List)
		data.Set("notes", append(notes, pairs("code", "old_values", "message", "The latest value of these is over an hour old, or marked as not good: "+namesTogether(unique(old))+
			". The oldest is from "+jsonTime(oldest)+".")))
	}

	return &AgentResult{Data: data}, nil, nil
}

// plainRow is a group counted without readings: how many devices, and more about them.
type plainRow struct {
	group *group
	items []*placedReading
	view  *php.Object
	by    []int
}

// plainGroups counts devices by group with a function that fills in a row.
func (w *within) plainGroups(q *groupQuestion, count func(items []*placedReading) (view *php.Object, by []int)) (*AgentResult, *AgentRefusal, error) {
	var items []*placedReading
	var absent []leftOut
	for _, device := range w.plant.devices {
		at := w.plant.at(device, "")
		if !w.has(device, at) {
			continue
		}
		if q.by == byPlaces && at == nil && w.all() {
			absent = append(absent, leftOut{device: device, why: whyNoPlace})

			continue
		}
		items = append(items, &placedReading{device: device, at: at})
	}
	if len(items) > maxGroupedNow {
		return nil, refusedMany("This is "+strconv.Itoa(len(items))+" devices, and one question can have "+strconv.Itoa(maxGroupedNow)+
			". Ask for one of the places below at a time.", len(items), maxGroupedNow, w.sizes(items)), nil
	}
	groups, nested := w.groupsFor(q.by, q.level, items)
	notes := &groupNotes{}
	if nested {
		notes.add("inside_another", "Places of this kind that are inside another one are part of the outer one.")
	}
	in := map[*placedReading]int{}
	var rows []*plainRow
	empty := php.List{}
	for _, one := range groups {
		row := &plainRow{group: one}
		for _, item := range items {
			if one.has(item) {
				row.items = append(row.items, item)
				in[item]++
			}
		}
		if len(row.items) == 0 {
			empty = append(empty, one.called())

			continue
		}
		row.view, row.by = count(row.items)
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b *plainRow) int {
		if order := slices.Compare(b.by, a.by); order != 0 {
			return order
		}

		return strings.Compare(a.group.called(), b.group.called())
	})
	listed := php.List{}
	for i, row := range rows {
		view, items := php.NewObject(), row.items
		key, about := row.group.about()
		if i == maxGroupsShown {
			key, about = "others", php.Int(len(rows)-i)
			for _, other := range rows[i+1:] {
				items = append(items, other.items...)
			}
			items = unique(items)
			row.view, _ = count(items)
		}
		view.Set(key, about)
		view.Set("devices", php.Int(len(items)))
		for _, name := range row.view.Keys {
			view.Set(name, row.view.Values[name])
		}
		listed = append(listed, view)
		if key == "others" {
			break
		}
	}
	data := pairs("figure", q.figure, "groups", listed)
	section := func(key string, items []*placedReading) {
		view, _ := count(items)
		whole := pairs("devices", php.Int(len(items)))
		for _, name := range view.Keys {
			whole.Set(name, view.Values[name])
		}
		data.Set(key, whole)
	}
	// Each device is counted once here, whatever groups it is in.
	section("together", items)
	var here []*placedReading
	var twice []*plantDevice
	for _, item := range items {
		if in[item] == 0 {
			here = append(here, item)
		} else if in[item] > 1 {
			twice = append(twice, item.device)
		}
	}
	if len(here) > 0 {
		key := "directly_here"
		if q.by == byTags {
			key = "without_a_tag"
		}
		section(key, here)
	}
	if len(twice) > 0 {
		data.Set("in_two_groups", pairs("devices", php.Int(len(twice)), "names", namesOf(twice)))
		notes.add("in_two_groups", namesTogether(twice)+verb(twice, " is", " are")+" in more than one group. Together counts each once, so the groups add up to more.")
	}
	if len(empty) > 0 {
		data.Set("groups_without_a_figure", pairs("groups", php.Int(len(empty)), "names", empty[:min(len(empty), maxNamed)]))
	}
	data.Set("not_in_it", notInIt(absent))
	data.Set("notes", notes.list())
	targets := make([]string, len(items))
	for i, item := range items {
		targets[i] = item.device.UUID
	}

	return &AgentResult{Data: data, Targets: targets}, nil, nil
}

// devicesNow is how many devices are online and offline, the group with the most offline first.
func (w *within) devicesNow(ctx context.Context, q *groupQuestion) (*AgentResult, *AgentRefusal, error) {
	var ids []int64
	for _, device := range w.plant.devices {
		if w.has(device, w.plant.at(device, "")) {
			ids = append(ids, device.ID)
		}
	}
	moment := date.Now(ctx)
	offline, offlineArgs := presence("offline", moment)
	online, onlineArgs := presence("online", moment)
	args := append(append(append([]any{}, offlineArgs...), onlineArgs...), many(ids))
	found, err := db.Select[struct {
		ID int64
		Is string
	}](ctx, `select d.id, case when `+offline+` then 'offline' when `+online+` then 'online' when d.presence = 'unseen' then 'never_seen' else 'unknown' end as is
		from public.devices d where d.id in (?)`, args...)
	if err != nil {
		return nil, nil, err
	}
	is := map[int64]string{}
	for _, one := range found {
		is[one.ID] = one.Is
	}

	return w.plainGroups(q, func(items []*placedReading) (*php.Object, []int) {
		counts := map[string]int{}
		var off []*plantDevice
		for _, item := range items {
			state := is[item.device.ID]
			counts[state]++
			if state == "offline" {
				off = append(off, item.device)
			}
		}
		view := pairs("online", php.Int(counts["online"]), "offline", php.Int(counts["offline"]), "unknown", php.Int(counts["unknown"]), "never_seen", php.Int(counts["never_seen"]))
		if len(off) > 0 {
			view.Set("offline_names", namesOf(off))
		}

		return view, []int{counts["offline"], len(items)}
	})
}

// alerts is how many alerts were raised in a period, or are open now.
func (w *within) alerts(ctx context.Context, in *access.Context, q *groupQuestion) (*AgentResult, *AgentRefusal, error) {
	var asked []string
	for _, device := range w.plant.devices {
		if w.has(device, w.plant.at(device, "")) {
			asked = append(asked, device.UUID)
		}
	}
	filter := alertFilter{devices: asked, condition: "active"}
	if q.to.After(q.from) {
		filter = alertFilter{devices: asked, from: q.from, to: q.until}
	}
	raised, err := alertsOf(ctx, in.OrganizationID, filter)
	if err != nil {
		return nil, nil, err
	}
	var before []RaisedAlert
	if q.before != nil {
		if before, err = AlertsRaised(ctx, in.OrganizationID, asked, q.before.from, q.before.to); err != nil {
			return nil, nil, err
		}
	}
	about := func(alerts []RaisedAlert, items []*placedReading) (count, open int, severe map[string]int, muted int) {
		here := map[string]bool{}
		for _, item := range items {
			here[item.device.UUID] = true
		}
		severe = map[string]int{}
		for _, alert := range alerts {
			if !slices.ContainsFunc(alert.Devices, func(device string) bool { return here[device] }) {
				continue
			}
			if alert.Muted {
				muted++

				continue
			}
			count++
			severe[alert.Severity]++
			if alert.ClearedAt == nil {
				open++
			}
		}

		return count, open, severe, muted
	}
	result, refusal, err := w.plainGroups(q, func(items []*placedReading) (*php.Object, []int) {
		count, open, severe, muted := about(raised, items)
		view := pairs("value", php.Int(count), "still_open", php.Int(open), "critical", php.Int(severe["critical"]), "muted", php.Int(muted))
		if q.before != nil {
			was, _, _, _ := about(before, items)
			view.Set("compared", php.Int(was))
			view.Set("difference", php.Int(count-was))
		}

		return view, []int{count, severe["critical"]}
	})
	if result != nil {
		if q.to.After(q.from) {
			result.Data.Set("from", jsonTime(q.from))
			result.Data.Set("to", jsonTime(q.until))
			result.Data.Set("timezone", q.zone.String())
		}
		if notes, isList := result.Data.Values["notes"].(php.List); isList {
			result.Data.Set("notes", append(notes, pairs("code", "alerts_counted", "message",
				"An alert about devices in two groups counts in both, and once in together. Muted alerts are counted apart.")))
		}
	}

	return result, refusal, err
}
