package devices

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// defaultRetentionDays is `devices.default_retention_days`.
const defaultRetentionDays = 400

// A page of the state holds at most statePageDevices devices, and fewer once the
// definitions and births its pending devices carry pass statePageBytes, so its size
// follows neither the number of devices nor how large their profiles are (ADR-086).
const (
	statePageDevices = 1000
	statePageBytes   = 2 << 20
)

// stateRange is which devices an answer covers, by their number: after, up to and
// including last. A paged answer carries only the definitions the runtime acts on.
type stateRange struct {
	paged       bool
	after, last int64
}

// RuntimeState answers GET /internal/devices/state, what the runtime reconciles against
// every 30 seconds. With `after` it is one page (internal.control-state-page.v1), the
// devices numbered after it; without, as a runtime from before the pages asks, it is
// everything (internal.control-state.v1). Either is built with a fixed number of queries
// however many devices and organizations exist; only a pending adapter-fed activation
// asks for more.
func RuntimeState(r *web.Request) *web.Response {
	ctx := r.Context()
	now := date.Now(ctx).UTC()
	within := stateRange{last: math.MaxInt64}
	if query := r.URL.Query(); query.Has("after") {
		after, err := strconv.ParseInt(query.Get("after"), 10, 64)
		if err != nil || after < 0 {
			return api.Refused("after", "The after field must be the number the page before gave as next.")
		}
		within.paged, within.after = true, after
	}

	organizations, err := db.Select[struct {
		ID   int64
		UUID string
	}](ctx, `select id, uuid::text as uuid from public.organizations where deleted_at is null order by id`)
	if err != nil {
		return web.Fail(err)
	}
	organizationUUID := make(map[int64]string, len(organizations))
	for _, organization := range organizations {
		organizationUUID[organization.ID] = organization.UUID
	}

	// What is not about one device comes with the first page.
	connections, retention := php.List{}, php.List{}
	if within.after == 0 {
		if connections, err = stateConnections(ctx, organizationUUID); err != nil {
			return web.Fail(err)
		}
		if retention, err = stateRetention(ctx, now); err != nil {
			return web.Fail(err)
		}
	}
	devices, next, err := stateDevices(ctx, organizationUUID, within, now)
	if err != nil {
		return web.Fail(err)
	}

	answer := php.NewObject()
	answer.Set("connections", connections)
	answer.Set("devices", devices)
	answer.Set("retention", retention)
	if within.paged {
		answer.Set("next", next)
	}

	return raw(answer)
}

// stateConnections is every ready connection with the credentials the runtime signs
// in to the broker with.
func stateConnections(ctx context.Context, organizationUUID map[int64]string) (php.List, error) {
	rows, err := db.Select[struct {
		UUID           string
		OrganizationID int64
		GroupID        string
		HostID         string
		Username       *string
		Password       *string
	}](ctx, `select uuid::text as uuid, organization_id, group_id, host_id, username, password
		from public.sparkplug_connections where status = 'ready' order by id`)
	if err != nil {
		return nil, err
	}
	broker := settings.From(ctx).BrokerURL
	connections := make(php.List, 0, len(rows))
	for _, row := range rows {
		organization, known := organizationUUID[row.OrganizationID]
		if !known {
			return nil, errUnknownOrganization
		}
		var password php.Value
		if row.Password != nil {
			// The model's `encrypted` cast: the text encrypted with the application key.
			opened, err := crypt.DecryptString(ctx, *row.Password)
			if err != nil {
				return nil, err
			}
			password = opened
		}
		connection := php.NewObject()
		connection.Set("uuid", row.UUID)
		connection.Set("organization_uuid", organization)
		connection.Set("group_id", row.GroupID)
		connection.Set("host_id", row.HostID)
		connection.Set("username", orNull(row.Username))
		connection.Set("password", password)
		connection.Set("broker_url", broker)
		connections = append(connections, connection)
	}

	return connections, nil
}

func orNull(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}

// stateDevice is a device that is not archived, with the operation of its current
// generation.
type stateDevice struct {
	ID                       int64
	UUID                     string
	OrganizationID           int64
	DeploymentGeneration     int64
	Lifecycle                string
	DeploymentStatus         string
	DesiredConfigurationUUID *string
	AppliedConfigurationUUID *string
	DiscoveryCandidateID     *int64
	OperationUUID            *string
	ConnectivityGeneration   int64
	ConnectivityOverrides    *string
	ProfileConnectivity      *string
	// Carried is the size of the definition and the birth a page carries for it.
	Carried int64
}

// stateCarried is stateDevice.Carried.
const stateCarried = `case when d.deployment_status = 'pending' then
		       coalesce((select octet_length(c.definition::text) from public.device_configurations c where c.uuid = d.desired_configuration_uuid), 0)
		       + coalesce((select octet_length(b.metrics::text) from public.device_discovery_candidates b where b.id = d.device_discovery_candidate_id), 0)
		       else 0 end`

// stateDevices is the devices within a range and, of a page with more after it, the
// number the next one starts after.
func stateDevices(ctx context.Context, organizationUUID map[int64]string, within stateRange, now time.Time) (php.List, php.Value, error) {
	carried, limit := "0", ""
	if within.paged {
		carried, limit = stateCarried, " limit "+strconv.Itoa(statePageDevices+1)
	}
	rows, err := db.Select[stateDevice](ctx, `select d.id, d.uuid::text as uuid, d.organization_id, d.deployment_generation, d.lifecycle, d.deployment_status,
		       d.desired_configuration_uuid::text as desired_configuration_uuid, d.applied_configuration_uuid::text as applied_configuration_uuid,
		       d.device_discovery_candidate_id as discovery_candidate_id,
		       (select o.uuid::text from public.device_operations o
		         where o.device_id = d.id and o.generation = d.deployment_generation limit 1) as operation_uuid,
		       d.connectivity_generation, d.connectivity_overrides::text as connectivity_overrides, profile.connectivity_settings::text as profile_connectivity,
		       `+carried+` as carried
		  from public.devices d `+profileOfDevice+` where d.lifecycle != 'archived' and d.id > ? and d.id <= ? order by d.id`+limit, within.after, within.last)
	if err != nil {
		return nil, nil, err
	}

	var next php.Value
	if within.paged {
		if held := statePageOf(rows); held < len(rows) {
			rows = rows[:held]
			next = php.Int(rows[held-1].ID)
		}
		if len(rows) > 0 {
			within.last = rows[len(rows)-1].ID
		}
	}

	// The runtime acts on the definition of a pending device alone, and holds those it
	// applied itself, so a page leaves the others out. What to read follows from the rows
	// above: a device that settles meanwhile would otherwise go out as pending with no
	// definition, which asks the runtime to stop it.
	var wanted []string
	var announced []int64
	for _, row := range rows {
		pending := row.DeploymentStatus == "pending"
		if row.DesiredConfigurationUUID != nil && (pending || !within.paged) {
			wanted = append(wanted, *row.DesiredConfigurationUUID)
		}
		if row.AppliedConfigurationUUID != nil && !within.paged {
			wanted = append(wanted, *row.AppliedConfigurationUUID)
		}
		if row.DiscoveryCandidateID != nil && pending {
			announced = append(announced, *row.DiscoveryCandidateID)
		}
	}
	stored, err := db.Select[struct {
		UUID       string
		Definition string
	}](ctx, `select uuid::text as uuid, definition::text as definition from public.device_configurations
		where uuid = any(?::uuid[])`, "{"+strings.Join(wanted, ",")+"}")
	if err != nil {
		return nil, nil, err
	}
	definitions := make(map[string]php.Value, len(stored))
	for _, configuration := range stored {
		definitions[configuration.UUID], _ = php.Decode([]byte(configuration.Definition))
	}

	// A pending adapter-fed activation carries its source's stored birth, as the outbox message does.
	births, err := db.Select[struct {
		ID      int64
		Metrics *string
	}](ctx, `select id, metrics::text as metrics from public.device_discovery_candidates
		where id = any(?::bigint[])`, bigints(announced))
	if err != nil {
		return nil, nil, err
	}
	metrics := make(map[int64]php.Value, len(births))
	for _, birth := range births {
		if birth.Metrics != nil {
			metrics[birth.ID], _ = php.Decode([]byte(*birth.Metrics))
		}
	}

	// Each device's offline-alert settings (spec 018) take the poll interval of the adapter behind it.
	polls, err := adapterPolls(ctx, within)
	if err != nil {
		return nil, nil, err
	}

	devices := make(php.List, 0, len(rows))
	for _, row := range rows {
		organization, known := organizationUUID[row.OrganizationID]
		if !known {
			return nil, nil, errUnknownOrganization
		}
		var desired, applied php.Value
		if row.DesiredConfigurationUUID != nil {
			desired = definitions[*row.DesiredConfigurationUUID]
			if desired == nil && row.DeploymentStatus == "pending" {
				return nil, nil, fmt.Errorf("the configuration device %s is to run has no definition", row.UUID)
			}
		}
		if row.AppliedConfigurationUUID != nil {
			applied = definitions[*row.AppliedConfigurationUUID]
		}
		device := php.NewObject()
		device.Set("uuid", row.UUID)
		device.Set("organization_uuid", organization)
		device.Set("generation", php.Int(row.DeploymentGeneration))
		device.Set("operation_uuid", orNull(row.OperationUUID))
		device.Set("lifecycle", row.Lifecycle)
		device.Set("deployment_status", row.DeploymentStatus)
		if !within.paged || row.DeploymentStatus == "pending" {
			device.Set("desired", desired)
		}
		if !within.paged {
			device.Set("applied", applied)
		}
		if row.DeploymentStatus == "pending" && row.DesiredConfigurationUUID != nil && row.DiscoveryCandidateID != nil {
			birth, err := storedBirth(ctx, desired, metrics[*row.DiscoveryCandidateID], now)
			if err != nil {
				return nil, nil, err
			}
			if birth != nil {
				device.Set("birth_metrics", birth)
			}
		}
		poll, fed := polls[row.ID]
		device.Set("connectivity", connectivityOf(offlineSettingsOf(row.ProfileConnectivity), offlineSettingsOf(row.ConnectivityOverrides), fed, poll).
			runtime(row.ConnectivityGeneration))
		devices = append(devices, device)
	}

	return devices, next, nil
}

// statePageOf is how many of the rows one page holds: at least one, so a definition larger
// than a page still goes out, alone.
func statePageOf(rows []stateDevice) int {
	var carried int64
	for i, row := range rows {
		carried += row.Carried
		if i == statePageDevices || i > 0 && carried > statePageBytes {
			return i
		}
	}

	return len(rows)
}

// adapterPolls is ConnectivitySettings::adapters: the poll interval of the adapter
// behind each device of a range with an open installation, nil where it does not poll.
func adapterPolls(ctx context.Context, within stateRange) (map[int64]*int64, error) {
	rows, err := db.Select[struct {
		DeviceID   int64
		Source     *string
		Definition *string
	}](ctx, `select i.device_id, a.source::text as source,
		       (select r.definition::text from public.device_adapter_revisions r where r.uuid = a.applied_revision_uuid limit 1) as definition
		  from public.device_installations i
		  join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		  join public.device_adapters a on a.id = c.device_adapter_id
		 where i.ended_at is null and i.device_id > ? and i.device_id <= ? order by i.id`, within.after, within.last)
	if err != nil {
		return nil, err
	}
	polls := make(map[int64]*int64, len(rows))
	for _, row := range rows {
		polls[row.DeviceID] = pollInterval(decoded(row.Definition), decoded(row.Source))
	}

	return polls, nil
}

func decoded(stored *string) php.Value {
	if stored == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*stored))

	return value
}

// pollInterval is DeviceAdapter::pollInterval: the poll interval of a running
// revision's definition, else of the saved source; nil when it does not poll.
func pollInterval(applied, source php.Value) *int64 {
	if running := at(applied, "source"); running != nil {
		source = running
	}
	kind, _ := at(source, "type").(string)
	var seconds php.Value
	switch kind {
	case "poll":
		seconds = at(source, "interval_seconds")
	case "opcua":
		seconds = at(at(source, "point_map"), "rhythm_seconds")
	default:
		return nil
	}
	interval := int64(300)
	if seconds != nil {
		interval = phpInt(seconds)
	}

	return &interval
}

// at is `$value[$key] ?? null`.
func at(value php.Value, key string) php.Value {
	object, isObject := value.(*php.Object)
	if !isObject {
		return nil
	}
	found, _ := object.Get(key)

	return found
}

// phpInt is PHP's `(int)` of a decoded JSON value.
func phpInt(value php.Value) int64 {
	switch value := value.(type) {
	case php.Int:
		return int64(value)
	case php.Float:
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return 0
		}

		return int64(value)
	case bool:
		if value {
			return 1
		}
	case string:
		digits := strings.TrimLeft(value, " \t\n\r\v\f")
		end := 0
		for end < len(digits) && (digits[end] >= '0' && digits[end] <= '9' || end == 0 && (digits[end] == '-' || digits[end] == '+')) {
			end++
		}
		number, _ := strconv.ParseInt(digits[:end], 10, 64)

		return number
	case php.List:
		if len(value) > 0 {
			return 1
		}
	case *php.Object:
		return 1
	}

	return 0
}

// storedBirth is DeviceConfigurationService::storedBirth: the metrics of the source's
// stored birth for an adapter-fed configuration, each with the value its source last
// reported when whoever activated the device chose to keep them. Nil where the
// configuration is not adapter-fed or the source has no birth.
func storedBirth(ctx context.Context, definition, metrics php.Value, now time.Time) (php.List, error) {
	adapter := at(definition, "adapter")
	if adapter == nil || !truthy(metrics) {
		return nil, nil
	}
	installation, _ := at(adapter, "installation_uuid").(string)
	kept, err := keptValues(ctx, installation, metrics, now)
	if err != nil {
		return nil, err
	}
	birth := php.List{}
	for _, metric := range items(metrics) {
		name := at(metric, "name")
		entry := php.NewObject()
		entry.Set("name", name)
		entry.Set("datatype", at(metric, "datatype"))
		if named, isText := name.(string); isText {
			if values := kept[named]; values != nil {
				for _, key := range values.Keys {
					entry.Set(key, values.Values[key])
				}
			}
		}
		birth = append(birth, entry)
	}

	return birth, nil
}

// truthy is PHP's truth of a decoded JSON value.
func truthy(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != "" && value != "0"
	case php.Int:
		return value != 0
	case php.Float:
		return value != 0
	case php.List:
		return len(value) > 0
	}

	return true
}

// items is a PHP array's values in order.
func items(value php.Value) []php.Value {
	switch value := value.(type) {
	case php.List:
		return value
	case *php.Object:
		values := make([]php.Value, len(value.Keys))
		for i, key := range value.Keys {
			values[i] = value.Values[key]
		}

		return values
	}

	return nil
}

// reported is one metric of a source's last report.
type reported struct {
	value  php.Value
	at     time.Time
	source string
}

// keptValues is DeviceConfigurationService::keptValues with lastReport: the values a
// source reported before its device's first activation, stamped with the installation
// so the runtime stores them as its first readings. Each metric takes whichever of
// the stored birth and the adapter's preview the source observed later; a retained
// preview is never a reading, and nothing older than the organization's retention is
// kept.
func keptValues(ctx context.Context, installationUUID string, birth php.Value, now time.Time) (map[string]*php.Object, error) {
	if !api.IsUUID(installationUUID) {
		return nil, nil
	}
	found, err := db.Select[struct {
		UUID            string
		RevisionUUID    string
		Keeps           bool
		FirstActivation bool
		OrganizationID  int64
		Preview         *string
		LastSeenAt      *time.Time
	}](ctx, `select i.uuid::text as uuid, i.adapter_revision_uuid::text as revision_uuid, i.keeps_last_readings as keeps,
		       d.last_applied_configuration_uuid is null as first_activation, d.organization_id,
		       c.preview::text as preview, c.last_seen_at
		  from public.device_installations i
		  join public.devices d on d.id = i.device_id
		  join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		 where i.uuid = ? limit 1`, installationUUID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	installation := found[0]
	if !installation.Keeps || !installation.FirstActivation {
		return nil, nil
	}

	names, report, err := lastReport(ctx, birth, installation.Preview, installation.LastSeenAt, installation.OrganizationID, now)
	if err != nil {
		return nil, err
	}
	kept := make(map[string]*php.Object, len(report))
	for _, name := range names {
		metric := report[name]
		values := php.NewObject()
		values.Set("value", metric.value)
		values.Set("timestamp", metric.at.UTC().Format("2006-01-02T15:04:05.000Z"))
		values.Set("timestamp_source", metric.source)
		values.Set("installation_uuid", installation.UUID)
		values.Set("adapter_revision_uuid", installation.RevisionUUID)
		kept[name] = values
	}

	return kept, nil
}

// lastReport is DeviceConfigurationService::lastReport: what a source last reported,
// metric by metric in the order first reported, from its stored birth and its
// adapter's preview, whichever the source observed later. A retained preview is never
// a reading, and nothing older than the organization's retention is kept.
func lastReport(ctx context.Context, birth php.Value, preview *string, lastSeenAt *time.Time, organizationID int64, now time.Time) ([]string, map[string]reported, error) {
	report := map[string]reported{}
	var names []string
	keep := func(name string, value reported) {
		if _, known := report[name]; !known {
			names = append(names, name)
		}
		report[name] = value
	}
	for _, metric := range items(birth) {
		name, named := at(metric, "name").(string)
		stamp, stamped := at(metric, "timestamp").(string)
		value := at(metric, "value")
		if !named || !stamped || value == nil {
			continue
		}
		observed, parsed := moment(stamp)
		if !parsed {
			continue
		}
		source, told := at(metric, "timestamp_source").(string)
		if !told {
			source = "source"
		}
		keep(name, reported{value, observed, source})
	}
	previewed := decoded(preview)
	if !truthy(at(previewed, "retained")) && lastSeenAt != nil {
		observed, source := lastSeenAt.UTC(), "receipt"
		if stamp, told := at(previewed, "observedAt").(string); told {
			if parsed, ok := moment(stamp); ok {
				observed, source = parsed, "source"
			}
		}
		for _, metric := range items(at(previewed, "metrics")) {
			name, named := at(metric, "name").(string)
			value := at(metric, "value")
			if !named || value == nil || at(metric, "datatype") == nil {
				continue
			}
			if earlier, known := report[name]; known && observed.Before(earlier.at) {
				continue
			}
			keep(name, reported{value, observed, source})
		}
	}

	days, err := effectiveRetentionDays(ctx, organizationID)
	if err != nil {
		return nil, nil, err
	}
	cutoff := now.AddDate(0, 0, -days)
	var within []string
	for _, name := range names {
		if !report[name].at.Before(cutoff) {
			within = append(within, name)
		}
	}

	return within, report, nil
}

// Reported is one metric of what a source last reported.
type Reported struct {
	Name  string
	Value php.Value
	At    time.Time
}

// LastReport is what a source last reported inside its organization's retention, from
// its stored birth and its adapter's preview (DeviceConfigurationService::lastReport).
func LastReport(ctx context.Context, birth php.Value, preview *string, lastSeenAt *time.Time, organizationID int64) ([]Reported, error) {
	names, report, err := lastReport(ctx, birth, preview, lastSeenAt, organizationID, date.Now(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]Reported, 0, len(names))
	for _, name := range names {
		out = append(out, Reported{Name: name, Value: report[name].value, At: report[name].at})
	}

	return out, nil
}

// moment reads a time a source or an adapter wrote: ISO 8601, with or without a zone
// (none is UTC, the application's).
func moment(stamp string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
		if parsed, err := time.Parse(layout, stamp); err == nil {
			return parsed, true
		}
	}

	return time.Time{}, false
}

// retentionRow is what decides one organization's retention: its own setting, its
// billing account's allowance, and the longest grace floor still running.
type retentionRow struct {
	ID           int64
	UUID         string
	OverrideDays *int64
	Revision     int64
	BillingDays  *int64
	Floor        *int64
}

// retentionQuery reads every organization's retention inputs in one statement
// (RetentionService::effective and cleanupDays, which the PHP application asks per
// organization). The billing allowance is the account's override, else its open
// plan's.
const retentionQuery = `
	select o.id, o.uuid::text as uuid, s.days as override_days, coalesce(s.revision, 0) as revision,
	       (select case
	                 when exists (select 1 from public.billing_allowance_overrides override
	                               where override.billing_account_id = account.id and override.kind = 'retention_days')
	                   then (select override.value from public.billing_allowance_overrides override
	                          where override.billing_account_id = account.id and override.kind = 'retention_days' limit 1)
	                 else (select allowance.value from public.billing_plan_allowances allowance
	                        where allowance.kind = 'retention_days' and allowance.billing_plan_id = (
	                          select assignment.billing_plan_id from public.billing_plan_assignments assignment
	                           where assignment.billing_account_id = account.id and assignment.ended_at is null
	                           order by assignment.id limit 1) limit 1)
	               end::bigint
	          from public.billing_accounts account
	         where account.id = o.billing_account_id and account.deleted_at is null) as billing_days,
	       (select max(f.days) from public.telemetry_retention_floors f
	         where f.organization_id = o.id and f.until > ?)::bigint as floor
	  from public.organizations o
	  left join public.telemetry_retention_settings s on s.scope_key = 'organization:' || o.uuid::text
	 where o.deleted_at is null`

// platformRetentionDays is the platform's own default, or the built-in one.
func platformRetentionDays(ctx context.Context) (days int64, set bool, err error) {
	rows, err := db.Select[struct{ Days *int64 }](ctx, `select days from public.telemetry_retention_settings where scope_key = 'platform'`)
	if err != nil || len(rows) == 0 || rows[0].Days == nil {
		return defaultRetentionDays, false, err
	}

	return *rows[0].Days, true, nil
}

// effective is RetentionService::effective for one organization's row.
func (row retentionRow) effective(platformDays int64, platformSet bool) (days int64, source string) {
	switch {
	case row.OverrideDays != nil:
		return *row.OverrideDays, "organization"
	case row.BillingDays != nil:
		return *row.BillingDays, "billing_account"
	case platformSet:
		return platformDays, "platform"
	}

	return defaultRetentionDays, "default"
}

// effectiveRetentionDays is the retention in effect for one organization.
func effectiveRetentionDays(ctx context.Context, organization int64) (int, error) {
	platformDays, platformSet, err := platformRetentionDays(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := db.Select[retentionRow](ctx, retentionQuery+` and o.id = ?`, date.Now(ctx).UTC(), organization)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return int(platformDays), nil
	}
	days, _ := rows[0].effective(platformDays, platformSet)

	return int(days), nil
}

// stateRetention is what cleanup keeps for each organization: its retention in
// effect, held at a shortened period's grace floor until that ends (spec 029 US4).
func stateRetention(ctx context.Context, now time.Time) (php.List, error) {
	platformDays, platformSet, err := platformRetentionDays(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.Select[retentionRow](ctx, retentionQuery+` order by o.id`, now)
	if err != nil {
		return nil, err
	}
	retention := make(php.List, 0, len(rows))
	for _, row := range rows {
		days, source := row.effective(platformDays, platformSet)
		if row.Floor != nil {
			days = max(days, *row.Floor)
		}
		var override php.Value
		if row.OverrideDays != nil {
			override = php.Int(*row.OverrideDays)
		}
		entry := php.NewObject()
		entry.Set("organization_uuid", row.UUID)
		entry.Set("days", php.Int(days))
		entry.Set("source", source)
		entry.Set("override_days", override)
		entry.Set("revision", php.Int(row.Revision))
		entry.Set("platform_days", php.Int(platformDays))
		entry.Set("cutoff", now.AddDate(0, 0, -int(days)).Format("2006-01-02T15:04:05-07:00"))
		retention = append(retention, entry)
	}

	return retention, nil
}
