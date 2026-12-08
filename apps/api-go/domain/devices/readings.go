package devices

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Reading a device's measurements from the runtime (DeviceReadings), with the readings
// a moved device had before its move (spec 031 US6, ADR-039, ADR-040, ADR-041): its
// predecessor's whole history when the mover shared it, earlier moves included, and
// those of any earlier predecessor in its own organization, each read under the
// organization it was recorded in. Each reading carries `recorded_in`: `self`, or
// `source` for one recorded in another organization (JoinedReadings).

const (
	recordedSelf   = "self"
	recordedSource = "source"
	// maxHops is how many links back the walk goes at most (EarlierReadings::MAX_HOPS).
	maxHops = 50
	// earlierCursor marks the records pages from before the move:
	// `earlier.<records consumed before the part>.<the part's hops>.<runtime cursor>`.
	earlierCursor = "earlier."
)

// ReadingDevice is the device whose readings are read.
type ReadingDevice struct {
	ID, OrganizationID int64
	UUID               string
}

// Query is a runtime query in the order PHP builds it; a key set again keeps its place.
type Query []runtime.Param

// With is the query with a key set to a value.
func (q Query) With(name, value string) Query {
	out := slices.Clone(q)
	for i, param := range out {
		if param.Name == name {
			out[i].Value = &value

			return out
		}
	}

	return append(out, runtime.Param{Name: name, Value: &value})
}

// Without is the query without a key.
func (q Query) Without(name string) Query {
	return slices.DeleteFunc(slices.Clone(q), func(param runtime.Param) bool { return param.Name == name })
}

// Get is a key's value, and whether the query has it.
func (q Query) Get(name string) (string, bool) {
	for _, param := range q {
		if param.Name == name && param.Value != nil {
			return *param.Value, true
		}
	}

	return "", false
}

// earlierPart is one earlier part of a moved device's history (EarlierReadings): a
// predecessor's readings up to the cutover it left at, for the parameter its profile had
// before the copies, under the organization they were recorded in and its retention.
type earlierPart struct {
	organizationUUID, deviceUUID, parameterUUID string
	cutover                                     time.Time
	retentionDays                               int
	recordedIn                                  string
	hops                                        int
}

type deviceLink struct {
	PredecessorDeviceID, SourceOrganizationID, TargetOrganizationID int64
	CutoverAt                                                       time.Time
	HistoryIncluded                                                 bool
	HistoryStoppedAt                                                *time.Time
}

func linkTo(ctx context.Context, successor int64) (*deviceLink, error) {
	rows, err := db.Select[deviceLink](ctx, `select predecessor_device_id, source_organization_id, target_organization_id, cutover_at, history_included, history_stopped_at
		from public.device_links where successor_device_id = ? limit 1`, successor)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

type chainStep struct {
	link        deviceLink
	predecessor predecessorRow
	hops        int
	read        bool
}

type predecessorRow struct {
	ID                int64
	UUID              string
	Definition, Draft *string
	HasLastApplied    bool
}

// chain is EarlierReadings::chain: the device's links, newest first, each with its
// predecessor, how many links back it is and whether the device reads it.
func chain(ctx context.Context, device ReadingDevice) ([]chainStep, error) {
	var steps []chainStep
	reached := map[int64]bool{device.OrganizationID: true}
	after := true
	organization := device.OrganizationID
	seen := map[int64]bool{device.ID: true}
	link, err := linkTo(ctx, device.ID)
	if err != nil {
		return nil, err
	}
	for hops := 1; link != nil && link.TargetOrganizationID == organization && hops <= maxHops; hops++ {
		rows, err := db.Select[predecessorRow](ctx, `select d.id, d.uuid::text as uuid, c.definition::text as definition, d.draft::text as draft,
			c.id is not null as has_last_applied
			from public.devices d left join public.device_configurations c on c.uuid = d.last_applied_configuration_uuid
			where d.id = ?`, link.PredecessorDeviceID)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 || seen[rows[0].ID] {
			break
		}
		predecessor := rows[0]
		seen[predecessor.ID] = true
		shares, err := shared(ctx, *link)
		if err != nil {
			return nil, err
		}
		read := (after && shares) || reached[link.SourceOrganizationID]
		if read {
			reached[link.SourceOrganizationID] = true
		}
		steps = append(steps, chainStep{link: *link, predecessor: predecessor, hops: hops, read: read})
		after = read
		organization = link.SourceOrganizationID
		if link, err = linkTo(ctx, predecessor.ID); err != nil {
			return nil, err
		}
	}

	return steps, nil
}

// shared is EarlierReadings::shared: the mover chose to share, nobody stopped it, and
// both organizations are still in one billing account (Pipes::sameAccount).
func shared(ctx context.Context, link deviceLink) (bool, error) {
	if !link.HistoryIncluded || link.HistoryStoppedAt != nil {
		return false, nil
	}
	accounts, err := db.Select[struct {
		ID               int64
		BillingAccountID *int64
	}](ctx, `select id, billing_account_id from public.organizations where id in (?, ?) and deleted_at is null`, link.SourceOrganizationID, link.TargetOrganizationID)
	if err != nil || len(accounts) != 2 {
		return false, err
	}

	return accounts[0].BillingAccountID != nil && accounts[1].BillingAccountID != nil && *accounts[0].BillingAccountID == *accounts[1].BillingAccountID, nil
}

// errNoArtifact is PHP reading `$definition['profile_artifact_uuid']` from a
// configuration that has none: a warning, which Laravel turns into a failure.
type readingError string

func (e readingError) Error() string { return string(e) }

const errNoArtifact = readingError("the predecessor's last applied configuration lacks a field baseDraft reads")

// parameterOf is EarlierReadings::parameter: the predecessor's parameter the copied
// profile's parameter came from, the newest copy's map first.
func parameterOf(ctx context.Context, predecessor predecessorRow, targetOrganization int64, parameter string) (string, bool, error) {
	// MovePreview::baseDraft: the last applied configuration's artifact, else the draft's.
	var artifact string
	definition, _ := php.Decode([]byte(deref(predecessor.Definition)))
	if object, isObject := definition.(*php.Object); predecessor.HasLastApplied && isObject && len(object.Keys) > 0 {
		value, found := object.Get("profile_artifact_uuid")
		if !found {
			return "", false, errNoArtifact
		}
		// baseDraft also reads every mapping: one that is no array, or lacks what it reads, fails.
		for _, mapping := range itemsOf(field(definition, "mappings")) {
			entry, isEntry := mapping.(*php.Object)
			if !isEntry {
				if _, isList := mapping.(php.List); !isList {
					return "", false, errNotArray
				}
				entry = php.NewObject()
			}
			_, hasParameter := entry.Get("parameter_uuid")
			_, hasMetric := entry.Get("metric")
			mode, _ := entry.Get("conversion_mode")
			_, hasConversion := entry.Get("ingress_conversion")
			if !hasParameter || !hasMetric || (mode == "custom" && !hasConversion) {
				return "", false, errNoArtifact
			}
		}
		artifact, _ = value.(string)
	} else if list, isList := definition.(php.List); predecessor.HasLastApplied && isList && len(list) > 0 {
		return "", false, errNoArtifact
	} else {
		draft, _ := php.Decode([]byte(deref(predecessor.Draft)))
		value := field(draft, "artifact_uuid")
		if !rules.Truthy(value) {
			return "", false, nil
		}
		artifact = rules.String(value)
	}
	if artifact == "" {
		return "", false, nil
	}
	profiles, err := db.Select[int64](ctx, `select device_profile_id from public.device_profile_artifacts where uuid::text = ? limit 1`, artifact)
	if err != nil || len(profiles) == 0 {
		return "", false, err
	}
	maps, err := db.Select[string](ctx, `select parameter_map::text from public.device_profile_copies
		where source_profile_id = ? and target_organization_id = ? order by id desc`, profiles[0], targetOrganization)
	if err != nil {
		return "", false, err
	}
	for _, stored := range maps {
		// array_search with strict comparison; a key PHP holds as an integer is no string.
		decoded, _ := php.Decode([]byte(stored))
		if object, isObject := decoded.(*php.Object); isObject {
			for _, key := range object.Keys {
				if value, isText := object.Values[key].(string); isText && value == parameter {
					if php.IntegerKey(key) {
						break
					}

					return key, true, nil
				}
			}
		}
	}

	return "", false, nil
}

// earlierParts is EarlierReadings::for, less the parts the requested range does not
// reach (DeviceReadings::earlier): oldest first.
func earlierParts(ctx context.Context, device ReadingDevice, parameter string, from, to time.Time) ([]earlierPart, error) {
	steps, err := chain(ctx, device)
	if err != nil {
		return nil, err
	}
	var parts []earlierPart
	retention := map[int64]int{}
	for _, step := range steps {
		mapped, found, err := parameterOf(ctx, step.predecessor, step.link.TargetOrganizationID, parameter)
		if err != nil {
			return nil, err
		}
		if !found {
			break
		}
		parameter = mapped
		if !step.read {
			continue
		}
		id := step.link.SourceOrganizationID
		organizations, err := db.Select[string](ctx, `select uuid::text from public.organizations where id = ? and deleted_at is null`, id)
		if err != nil {
			return nil, err
		}
		if len(organizations) == 0 {
			continue
		}
		if _, known := retention[id]; !known {
			if retention[id], err = effectiveRetentionDays(ctx, id); err != nil {
				return nil, err
			}
		}
		recordedIn := recordedSource
		if id == device.OrganizationID {
			recordedIn = recordedSelf
		}
		parts = append(parts, earlierPart{organizationUUID: organizations[0], deviceUUID: step.predecessor.UUID, parameterUUID: parameter,
			cutover: step.link.CutoverAt, retentionDays: retention[id], recordedIn: recordedIn, hops: step.hops})
	}
	slices.Reverse(parts)
	now := date.Now(ctx)

	return slices.DeleteFunc(parts, func(part earlierPart) bool {
		_, _, reached := part.window(now, from, to)

		return !reached
	}), nil
}

// window is EarlierReadings::window: from the start of the range, or of the part's
// retention, to the cutover; false when that is empty.
func (p earlierPart) window(now, from, to time.Time) (time.Time, time.Time, bool) {
	start := later(from, now.AddDate(0, 0, -p.retentionDays))
	end := earlier(earlier(to, now), p.cutover)

	return start, end, end.After(start)
}

// query is EarlierReadings::query: the requested range ended at the cutover, under the
// part's organization, retention and parameter.
func (p earlierPart) query(values Query, to time.Time) Query {
	return values.With("to", jsonTime(earlier(to, p.cutover))).With("organization_uuid", p.organizationUUID).With("device_uuid", p.deviceUUID).
		With("parameter_uuid", p.parameterUUID).With("retention_days", strconv.Itoa(p.retentionDays))
}

// bucketSeconds is EarlierReadings::bucketSeconds: one bucket width for every read of
// an aggregate history, as the runtime would pick it for the joined range.
func bucketSeconds(now time.Time, parts []earlierPart, from, to time.Time, maxPoints, ownRetentionDays int) int {
	start := later(from, now.AddDate(0, 0, -ownRetentionDays))
	for _, part := range parts {
		if partFrom, _, reached := part.window(now, from, to); reached {
			start = earlier(start, partFrom)
		}
	}
	end := earlier(to, now)
	buckets := maxPoints / 2

	return max(1, int(math.Ceil(float64(end.UnixMilli()-start.UnixMilli())/1000/float64(buckets))))
}

func later(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}

	return a
}

func earlier(a, b time.Time) time.Time {
	if a.After(b) {
		return b
	}

	return a
}

// jsonTime is Carbon's toJSON: UTC with microseconds.
func jsonTime(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000Z") }

// field is `$value[$key] ?? null`.
func field(value php.Value, key string) php.Value {
	if object, isObject := value.(*php.Object); isObject {
		found, _ := object.Get(key)

		return found
	}

	return nil
}

// RetentionDays is the retention in effect for an organization (RetentionService::effective).
func RetentionDays(ctx context.Context, organization int64) (int, error) {
	return effectiveRetentionDays(ctx, organization)
}

// errNotArray is PHP's type check refusing what is not an array where one is declared.
const errNotArray = readingError("the runtime answered something other than an array where PHP declares one")

// mark is JoinedReadings::mark: each reading with where it was recorded.
func mark(readings php.Value, recordedIn string) (php.List, error) {
	out := php.List{}
	for _, reading := range itemsOf(readings) {
		object, isObject := reading.(*php.Object)
		if !isObject {
			if list, isList := reading.(php.List); isList {
				object = php.NewObject()
				for i, item := range list {
					object.Set(strconv.Itoa(i), item)
				}
			} else {
				return nil, errNotArray
			}
		}
		marked := php.NewObject()
		for _, key := range object.Keys {
			marked.Set(key, object.Values[key])
		}
		marked.Set("recorded_in", recordedIn)
		out = append(out, marked)
	}

	return out, nil
}

// itemsOf is the values of an array, in order; nothing for what is no array.
func itemsOf(value php.Value) php.List {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		out := make(php.List, 0, len(value.Keys))
		for _, key := range value.Keys {
			out = append(out, value.Values[key])
		}

		return out
	}

	return nil
}

// ReadHistory is DeviceReadings::history at receipt time, a series per configuration (the
// integration API's read): the device's own series and, for a moved device, each
// earlier part's first, every point marked with where it was recorded.
func ReadHistory(ctx context.Context, organizationUUID string, organization int64, device ReadingDevice, values Query, from, to time.Time, maxPoints int) (*php.Object, *web.Response, error) {
	days, err := effectiveRetentionDays(ctx, organization)
	if err != nil {
		return nil, nil, err
	}
	query := values.With("organization_uuid", organizationUUID).With("device_uuid", device.UUID).With("retention_days", strconv.Itoa(days))
	parameter, _ := values.Get("parameter_uuid")
	parts, err := earlierParts(ctx, device, parameter, from, to)
	if err != nil {
		return nil, nil, err
	}
	ask := func(query Query) (php.Value, *web.Response, error) {
		return runtime.GetWithin(ctx, runtime.RangeTimeout, "/internal/measurements/history", query)
	}
	if len(parts) == 0 {
		own, refused, err := ask(query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		series, err := markedSeries(field(own, "data"), recordedSelf)
		if err != nil {
			return nil, nil, err
		}

		return withKey(own, "data", series), nil, nil
	}
	width := bucketSeconds(date.Now(ctx), parts, from, to, maxPoints, days)
	own, refused, err := ask(query.With("bucket_seconds", strconv.Itoa(width)))
	if err != nil || refused != nil {
		return nil, refused, err
	}
	var series php.List
	earliestFrom := field(own, "from")
	for _, part := range parts {
		answer, refused, err := ask(part.query(values, to).With("bucket_seconds", strconv.Itoa(width)))
		if err != nil || refused != nil {
			return nil, refused, err
		}
		marked, err := markedSeries(field(answer, "data"), part.recordedIn)
		if err != nil {
			return nil, nil, err
		}
		series = append(series, marked...)
		earliestFrom = earliestOf(field(answer, "from"), earliestFrom)
	}
	marked, err := markedSeries(field(own, "data"), recordedSelf)
	if err != nil {
		return nil, nil, err
	}
	series = append(series, marked...)
	points := 0
	for _, one := range series {
		points += len(itemsOf(field(one, "points")))
	}
	// The runtime's own limit, over every answer.
	if points > 2000 {
		invalid := &api.Invalid{}
		invalid.Add("runtime", "This range contains too many values or configuration changes. Choose a shorter range.")

		return nil, invalid.Response(), nil
	}
	answer := withKey(own, "from", earliestFrom)

	return withKey(answer, "data", series), nil, nil
}

// markedSeries is JoinedReadings::markSeries over a list of series, unjoined.
func markedSeries(data php.Value, recordedIn string) (php.List, error) {
	out := php.List{}
	for _, one := range itemsOf(data) {
		series, isObject := one.(*php.Object)
		if !isObject {
			return nil, errNotArray
		}
		marked := php.NewObject()
		for _, key := range series.Keys {
			marked.Set(key, series.Values[key])
		}
		points, err := mark(field(series, "points"), recordedIn)
		if err != nil {
			return nil, err
		}
		marked.Set("points", points)
		if configurations, set := series.Get("configurations"); set && configurations != nil {
			if configurations, err = mark(configurations, recordedIn); err != nil {
				return nil, err
			}
			marked.Set("configurations", configurations)
		}
		out = append(out, marked)
	}

	return out, nil
}

// earliestOf is DeviceReadings::earliest: the earlier of two times, either missing.
func earliestOf(first, second php.Value) php.Value {
	if first == nil || second == nil {
		if first == nil {
			return second
		}

		return first
	}
	a, okA := rules.ParseTime(rules.String(first))
	b, okB := rules.ParseTime(rules.String(second))
	if okA && okB && a.Before(b) {
		return first
	}

	return second
}

// withKey is `[...$array, $key => $value]`.
func withKey(value php.Value, key string, set php.Value) *php.Object {
	out := php.NewObject()
	switch value := value.(type) {
	case *php.Object:
		for _, k := range value.Keys {
			out.Set(k, value.Values[k])
		}
	case php.List:
		for i, item := range value {
			out.Set(strconv.Itoa(i), item)
		}
	}
	out.Set(key, set)

	return out
}

// ReadRecords is DeviceReadings::records: stored readings, newest first, a page at a time.
// A moved device's pages continue into the readings from before its move once its own
// run out, newest part first, under the same limit.
func ReadRecords(ctx context.Context, organizationUUID string, organization int64, device ReadingDevice, values Query, from, to time.Time, limit, pageSize int) (*php.Object, *web.Response, error) {
	values = values.With("limit", strconv.Itoa(limit)).With("page_size", strconv.Itoa(pageSize))
	days, err := effectiveRetentionDays(ctx, organization)
	if err != nil {
		return nil, nil, err
	}
	query := values.With("organization_uuid", organizationUUID).With("device_uuid", device.UUID).With("retention_days", strconv.Itoa(days))
	parameter, _ := values.Get("parameter_uuid")
	parts, err := earlierParts(ctx, device, parameter, from, to)
	if err != nil {
		return nil, nil, err
	}
	slices.Reverse(parts)
	r := recordsReader{ctx: ctx, values: values, from: from, to: to, limit: limit, pageSize: pageSize}
	cursor, _ := values.Get("cursor")
	if strings.HasPrefix(cursor, earlierCursor) {
		pieces := append(strings.SplitN(cursor, ".", 4), "", "", "", "")
		consumed, hops, next := pieces[1], pieces[2], pieces[3]
		consumedN, consumedOK := digits(consumed)
		hopsN, hopsOK := digits(hops)
		if !consumedOK || consumedN >= int64(limit) || !hopsOK {
			invalid := &api.Invalid{}
			invalid.Add("cursor", "This cursor is not valid. Load the records again.")

			return nil, invalid.Response(), nil
		}
		rest := slices.DeleteFunc(slices.Clone(parts), func(part earlierPart) bool { return int64(part.hops) < hopsN })
		if len(rest) == 0 {
			meta := php.NewObject()
			fromValue, _ := values.Get("from")
			toValue, _ := values.Get("to")
			meta.Set("from", fromValue)
			meta.Set("to", toValue)
			meta.Set("limit", php.Int(limit))
			meta.Set("page_size", php.Int(pageSize))
			meta.Set("returned", php.Int(0))
			meta.Set("consumed", php.Int(consumedN))
			meta.Set("next_cursor", nil)
			meta.Set("has_more", false)
			meta.Set("limit_reached", false)
			answer := php.NewObject()
			answer.Set("data", php.List{})
			answer.Set("meta", meta)

			return answer, nil, nil
		}
		start := ""
		if int64(rest[0].hops) == hopsN {
			start = next
		}

		return r.earlierRecords(rest, int(consumedN), pageSize, start)
	}
	own, refused, err := runtime.Get(ctx, "/internal/measurements/records", query)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	marked, err := mark(field(own, "data"), recordedSelf)
	if err != nil {
		return nil, nil, err
	}
	result := withKey(own, "data", marked)
	meta := field(own, "meta")
	consumed := int(rules.Whole(valueOr(field(meta, "consumed"), php.Int(0))))
	if len(parts) == 0 || field(meta, "next_cursor") != nil || rules.Truthy(field(meta, "limit_reached")) || consumed >= limit {
		return result, nil, nil
	}
	room := pageSize - len(marked)
	if room < 1 {
		// This page is full: the readings from before start on the next one, if there are any.
		first, refused, err := r.firstEarlier(parts, consumed)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		fromValue, _ := values.Get("from")
		startFrom := valueOr(field(field(first, "meta"), "from"), valueOr(field(meta, "from"), fromValue))
		meta := withKey(meta, "from", startFrom)
		if first != nil {
			meta.Set("next_cursor", earlierCursor+strconv.Itoa(consumed)+"."+strconv.Itoa(parts[0].hops)+".")
		} else {
			meta.Set("next_cursor", nil)
		}
		meta.Set("has_more", first != nil)

		return withKey(result, "meta", meta), nil, nil
	}
	before, refused, err := r.earlierRecords(parts, consumed, room, "")
	if err != nil || refused != nil {
		return nil, refused, err
	}
	beforeData, _ := before.Get("data")
	beforeMeta, _ := before.Get("meta")
	joined := append(slices.Clone(marked), itemsOf(beforeData)...)
	toValue, _ := values.Get("to")
	joinedMeta := withKey(beforeMeta, "to", valueOr(field(meta, "to"), toValue))
	joinedMeta.Set("returned", php.Int(len(marked)+len(itemsOf(beforeData))))
	answer := php.NewObject()
	answer.Set("data", joined)
	answer.Set("meta", joinedMeta)

	return answer, nil, nil
}

type recordsReader struct {
	ctx             context.Context
	values          Query
	from, to        time.Time
	limit, pageSize int
}

// earlierRecords is DeviceReadings::earlierRecords: a page of the readings from before
// the move, after `consumed` records, each part in turn from `cursor` in the first.
func (r recordsReader) earlierRecords(parts []earlierPart, consumed, pageSize int, cursor string) (*php.Object, *web.Response, error) {
	data := php.List{}
	var meta php.Value = php.List{}
	for i, part := range parts {
		if len(data) >= pageSize {
			// This page is full: the next one starts with this part, if any part left has readings.
			first, refused, err := r.firstEarlier(parts[i:], consumed)
			if err != nil || refused != nil {
				return nil, refused, err
			}
			next := withKey(meta, "next_cursor", nil)
			if first != nil {
				next.Set("next_cursor", earlierCursor+strconv.Itoa(consumed)+"."+strconv.Itoa(part.hops)+".")
			}
			next.Set("has_more", first != nil)
			meta = next

			break
		}
		query := part.query(r.values.Without("cursor"), r.to).With("limit", strconv.Itoa(r.limit-consumed)).With("page_size", strconv.Itoa(pageSize-len(data)))
		if cursor != "" {
			query = query.With("cursor", cursor)
		}
		result, refused, err := runtime.Get(r.ctx, "/internal/measurements/records", query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		cursor = ""
		meta = valueOr(field(result, "meta"), php.List{})
		parameter, _ := r.values.Get("parameter_uuid")
		records, err := earlierRecordsOf(field(result, "data"), parameter, part.recordedIn)
		if err != nil {
			return nil, nil, err
		}
		data = append(data, records...)
		next := field(meta, "next_cursor")
		if next != nil {
			changed := withKey(meta, "next_cursor", earlierCursor+strconv.Itoa(consumed)+"."+strconv.Itoa(part.hops)+"."+rules.String(next))
			meta = changed
		}
		// The runtime counts from the part's first record, its cursor's included.
		consumed += int(rules.Whole(valueOr(field(meta, "consumed"), php.Int(0))))
		if next != nil || rules.Truthy(field(meta, "limit_reached")) || consumed >= r.limit {
			break
		}
	}
	out := withKey(meta, "limit", php.Int(r.limit))
	out.Set("page_size", php.Int(r.pageSize))
	out.Set("returned", php.Int(len(data)))
	out.Set("consumed", php.Int(consumed))
	answer := php.NewObject()
	answer.Set("data", data)
	answer.Set("meta", out)

	return answer, nil, nil
}

// firstEarlier is DeviceReadings::firstEarlier: a one-record page from the first part
// that has any record, or nil.
func (r recordsReader) firstEarlier(parts []earlierPart, consumed int) (php.Value, *web.Response, error) {
	for _, part := range parts {
		query := part.query(r.values.Without("cursor"), r.to).With("limit", strconv.Itoa(r.limit-consumed)).With("page_size", "1")
		result, refused, err := runtime.Get(r.ctx, "/internal/measurements/records", query)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		if len(itemsOf(field(result, "data"))) > 0 {
			return result, nil, nil
		}
	}

	return nil, nil, nil
}

// earlierRecordsOf is JoinedReadings::earlierRecords: a predecessor's records as the
// device's own parameter, without the predecessor's installation and adapter revision.
func earlierRecordsOf(records php.Value, parameter, recordedIn string) (php.List, error) {
	changed := php.List{}
	for _, record := range itemsOf(records) {
		object, isObject := record.(*php.Object)
		if !isObject {
			return nil, errNotArray
		}
		kept := php.NewObject()
		for _, key := range object.Keys {
			if key != "installation_uuid" && key != "adapter_revision_uuid" {
				kept.Set(key, object.Values[key])
			}
		}
		kept.Set("parameter_uuid", parameter)
		changed = append(changed, kept)
	}

	return mark(changed, recordedIn)
}

// valueOr is `$value ?? $otherwise`.
func valueOr(value, otherwise php.Value) php.Value {
	if value == nil {
		return otherwise
	}

	return value
}

// digits is ctype_digit and the number it writes.
func digits(text string) (int64, bool) {
	if text == "" || strings.TrimLeft(text, "0123456789") != "" {
		return 0, false
	}
	number, err := strconv.ParseInt(text, 10, 64)

	return number, err == nil
}
