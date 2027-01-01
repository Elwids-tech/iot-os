package devices

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Offline alert settings (spec 018, US5): a profile's, a device's overrides of them, and
// the platform's defaults under both. They are operational: saving them touches no draft
// and publishes nothing. The runtime is told what applies to each device whose settings
// change, under a generation that only grows.

const (
	staysConnected   = "stays_connected"
	connectsToReport = "connects_to_report"

	// automaticOfflineAfter's bounds (D16).
	leastAutomatic = 900
	mostAutomatic  = 604800

	// reportingCheckListed is how many devices a profile's reporting check names.
	reportingCheckListed = 20
	// reportedAtOnce is how many devices the runtime answers for in one request.
	reportedAtOnce = 500

	staleConnectivity = "These offline settings were changed by someone else. Reload them and try again."
	styleFromAdapter  = "This device's data source collects its readings, so it always connects to report."
)

// deviceProfileClass is the profile's class as the activity log names it.
const deviceProfileClass = `App\Domain\DeviceProfiles\Models\DeviceProfile`

// offlineSettings is what somebody set, on a profile or a device; a field left nil is
// inherited.
type offlineSettings struct {
	Enabled             *bool   `json:"enabled,omitempty"`
	Style               *string `json:"style,omitempty"`
	OfflineAfterSeconds *int64  `json:"offline_after_seconds,omitempty"`
	GraceSeconds        *int64  `json:"grace_seconds,omitempty"`
	Severity            *string `json:"severity,omitempty"`
}

func offlineSettingsOf(stored *string) offlineSettings {
	var settings offlineSettings
	if stored != nil {
		_ = json.Unmarshal([]byte(*stored), &settings)
	}

	return settings
}

// stored is the settings as their column keeps them: null when nothing is set.
func (s offlineSettings) stored() (any, error) {
	if s == (offlineSettings{}) {
		return nil, nil
	}
	encoded, err := json.Marshal(s)

	return string(encoded), err
}

// shown is every field, null where it is inherited.
func (s offlineSettings) shown() *php.Object {
	answer := pairs("enabled", nil, "style", orNull(s.Style), "offline_after_seconds", intOrNil(s.OfflineAfterSeconds),
		"grace_seconds", intOrNil(s.GraceSeconds), "severity", orNull(s.Severity))
	if s.Enabled != nil {
		answer.Set("enabled", *s.Enabled)
	}

	return answer
}

func (s offlineSettings) same(other offlineSettings) bool { return reflect.DeepEqual(s, other) }

func intOrNil(value *int64) php.Value {
	if value == nil {
		return nil
	}

	return php.Int(*value)
}

// offlineFields are the rules of each setting under a prefix ("" or "overrides.").
func offlineFields(prefix string) [][2]string {
	return [][2]string{
		{prefix + "enabled", "sometimes|nullable|boolean"},
		{prefix + "style", "sometimes|nullable|string|in:" + staysConnected + "," + connectsToReport},
		{prefix + "offline_after_seconds", "sometimes|nullable|integer|min:60|max:604800"},
		{prefix + "grace_seconds", "sometimes|nullable|integer|min:0|max:3600"},
		{prefix + "severity", "sometimes|nullable|string|in:critical,warning,info"},
	}
}

// offlineSettingsFrom reads validated fields.
func offlineSettingsFrom(fields *php.Object) offlineSettings {
	var settings offlineSettings
	if sent := fields.Values["enabled"]; sent != nil {
		on := boolOf(sent)
		settings.Enabled = &on
	}
	if sent, isText := fields.Values["style"].(string); isText {
		settings.Style = &sent
	}
	if sent := fields.Values["offline_after_seconds"]; sent != nil {
		seconds := rules.Whole(sent)
		settings.OfflineAfterSeconds = &seconds
	}
	if sent := fields.Values["grace_seconds"]; sent != nil {
		seconds := rules.Whole(sent)
		settings.GraceSeconds = &seconds
	}
	if sent, isText := fields.Values["severity"].(string); isText {
		settings.Severity = &sent
	}

	return settings
}

// connectivity is what applies to one device, and where each part comes from.
type connectivity struct {
	Enabled  bool
	Style    string
	After    *int64
	Grace    int64
	Severity string
	Poll     *int64
	// From names, per setting, `device`, `profile`, `adapter`, `automatic` or `default`.
	From map[string]string
}

// connectivityOf resolves the device's own settings, then its profile's, then the
// defaults. A device an adapter feeds always connects to report (D5).
func connectivityOf(profile, device offlineSettings, fed bool, poll *int64) connectivity {
	applied := connectivity{Enabled: true, Style: staysConnected, Grace: 120, Severity: "warning", Poll: poll, From: map[string]string{
		"enabled": "default", "style": "default", "offline_after_seconds": "automatic", "grace_seconds": "default", "severity": "default"}}
	for _, level := range []struct {
		from string
		set  offlineSettings
	}{{"profile", profile}, {"device", device}} {
		if level.set.Enabled != nil {
			applied.Enabled, applied.From["enabled"] = *level.set.Enabled, level.from
		}
		if level.set.Style != nil {
			applied.Style, applied.From["style"] = *level.set.Style, level.from
		}
		if level.set.OfflineAfterSeconds != nil {
			applied.After, applied.From["offline_after_seconds"] = level.set.OfflineAfterSeconds, level.from
		}
		if level.set.GraceSeconds != nil {
			applied.Grace, applied.From["grace_seconds"] = *level.set.GraceSeconds, level.from
		}
		if level.set.Severity != nil {
			applied.Severity, applied.From["severity"] = *level.set.Severity, level.from
		}
	}
	if fed {
		applied.Style, applied.From["style"] = connectsToReport, "adapter"
	}

	return applied
}

func (c connectivity) effective() *php.Object {
	return pairs("enabled", c.Enabled, "style", c.Style, "offline_after_seconds", intOrNil(c.After), "grace_seconds", php.Int(c.Grace),
		"severity", c.Severity, "poll_interval_seconds", intOrNil(c.Poll))
}

func (c connectivity) inheritedFrom() *php.Object {
	answer := php.NewObject()
	for _, field := range []string{"enabled", "style", "offline_after_seconds", "grace_seconds", "severity"} {
		answer.Set(field, c.From[field])
	}

	return answer
}

// runtime is what the runtime is told. Severity is how an alert is shown, so it stays
// here (D6).
func (c connectivity) runtime(generation int64) *php.Object {
	return pairs("generation", php.Int(generation), "enabled", c.Enabled, "style", c.Style, "offline_after_seconds", intOrNil(c.After),
		"poll_interval_seconds", intOrNil(c.Poll), "grace_seconds", php.Int(c.Grace))
}

// detectsAs is whether the runtime would judge a device the same under both.
func (c connectivity) detectsAs(other connectivity) bool {
	return reflect.DeepEqual(c.runtime(0), other.runtime(0))
}

// automaticOfflineAfter is the threshold the runtime learns for a device (D16): three
// times its reporting interval and its poll interval, in whole minutes.
func automaticOfflineAfter(interval, poll int64) int64 {
	return min(max((3*interval+poll+59)/60*60, leastAutomatic), mostAutomatic)
}

/* ------------------------------------------------ devices and their settings */

// settledDevice is a device with the settings that apply to it.
type settledDevice struct {
	ID               int64
	UUID             string
	Name             string
	OrganizationUUID string
	Lifecycle        string
	Overrides        *string
	Revision         int64
	Generation       int64
	ProfileID        *int64
	ProfileSettings  *string

	Fed  bool
	Poll *int64
}

func (d settledDevice) connectivity() connectivity {
	return connectivityOf(offlineSettingsOf(d.ProfileSettings), offlineSettingsOf(d.Overrides), d.Fed, d.Poll)
}

// profileOfDevice joins the profile whose settings a device `d` follows: the one of the
// configuration it is being given, runs, or last ran.
const profileOfDevice = `left join public.device_configurations configuration
		on configuration.uuid = coalesce(d.desired_configuration_uuid, d.applied_configuration_uuid, d.last_applied_configuration_uuid) and configuration.device_id = d.id
	left join public.device_profile_artifacts artifact on artifact.id = configuration.device_profile_artifact_id
	left join public.device_profiles profile on profile.id = artifact.device_profile_id`

// settledDevices are the devices the condition names, in the order of their ids.
func settledDevices(ctx context.Context, condition string, args ...any) ([]settledDevice, error) {
	found, err := db.Select[settledDevice](ctx, `select d.id, d.uuid::text as uuid, d.name, o.uuid::text as organization_uuid, d.lifecycle,
			d.connectivity_overrides::text as overrides, d.connectivity_revision as revision, d.connectivity_generation as generation,
			profile.id as profile_id, profile.connectivity_settings::text as profile_settings
		from public.devices d join public.organizations o on o.id = d.organization_id `+profileOfDevice+`
		where `+condition+` order by d.id`, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	ids := make([]int64, len(found))
	for i, device := range found {
		ids[i] = device.ID
	}
	fed, err := db.Select[struct{ DeviceID, AdapterID int64 }](ctx, `select i.device_id, c.device_adapter_id as adapter_id
		from public.device_installations i join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id
		where i.ended_at is null and i.device_id = any(?::bigint[]) order by i.id`, bigints(ids))
	if err != nil {
		return nil, err
	}
	adapterOf, adapterIDs := map[int64]int64{}, []int64{}
	for _, row := range fed {
		adapterOf[row.DeviceID] = row.AdapterID
		if !slices.Contains(adapterIDs, row.AdapterID) {
			adapterIDs = append(adapterIDs, row.AdapterID)
		}
	}
	running, err := db.Select[struct {
		ID         int64
		Source     *string
		Definition *string
	}](ctx, `select a.id, a.source::text as source,
			(select r.definition::text from public.device_adapter_revisions r where r.uuid = a.applied_revision_uuid limit 1) as definition
		from public.device_adapters a where a.id = any(?::bigint[])`, bigints(adapterIDs))
	if err != nil {
		return nil, err
	}
	polls := map[int64]*int64{}
	for _, adapter := range running {
		polls[adapter.ID] = pollInterval(decoded(adapter.Definition), decoded(adapter.Source))
	}
	for i := range found {
		if adapter, collects := adapterOf[found[i].ID]; collects {
			found[i].Fed, found[i].Poll = true, polls[adapter]
		}
	}

	return found, nil
}

// SendConnectivitySettings gives the settings of each device the next generation and
// sends them to the runtime. Call it in the transaction that changed them: the devices
// are locked first and read after, so a later generation never carries older settings.
func SendConnectivitySettings(ctx context.Context, ids []int64, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := db.Select[int64](ctx, `select id from public.devices where id = any(?::bigint[]) order by id for update`, bigints(ids)); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.devices set connectivity_generation = connectivity_generation + 1 where id = any(?::bigint[])`, bigints(ids)); err != nil {
		return err
	}
	devices, err := settledDevices(ctx, `d.id = any(?::bigint[])`, bigints(ids))
	if err != nil {
		return err
	}
	messages := make(php.List, 0, len(devices))
	for _, device := range devices {
		payload := pairs("organization_uuid", device.OrganizationUUID, "device_uuid", device.UUID)
		settings := device.connectivity().runtime(device.Generation)
		for _, key := range settings.Keys {
			payload.Set(key, settings.Values[key])
		}
		messages = append(messages, payload)
	}
	_, err = db.Exec(ctx, `insert into public.device_outbox (uuid, type, payload, created_at)
		select gen_random_uuid(), 'device.connectivity-settings.v1', message, ? from jsonb_array_elements(?::jsonb) with ordinality as sent (message, position) order by position`,
		now.UTC().Truncate(time.Second), php.EncodeStored(messages, false))

	return err
}

// sendActivatedSettings sends the settings of a device about to run a configuration,
// which may be another profile's. The defaults need no telling: the runtime starts there.
func sendActivatedSettings(ctx context.Context, device int64, now time.Time) error {
	found, err := settledDevices(ctx, `d.id = ?`, device)
	if err != nil || len(found) == 0 {
		return err
	}
	if found[0].Generation == 0 && found[0].connectivity().detectsAs(connectivityOf(offlineSettings{}, offlineSettings{}, false, nil)) {
		return nil
	}

	return SendConnectivitySettings(ctx, []int64{device}, now)
}

// AdapterPollInterval is how often an adapter polls as it runs now, or nil when it does not.
func AdapterPollInterval(ctx context.Context, adapter int64) (*int64, error) {
	found, err := db.Select[struct{ Source, Definition *string }](ctx, `select a.source::text as source,
			(select r.definition::text from public.device_adapter_revisions r where r.uuid = a.applied_revision_uuid limit 1) as definition
		from public.device_adapters a where a.id = ?`, adapter)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return pollInterval(decoded(found[0].Definition), decoded(found[0].Source)), nil
}

// SendAdapterConnectivity sends the settings of every device an adapter feeds: its poll
// interval is part of how long each may be silent.
func SendAdapterConnectivity(ctx context.Context, adapter int64, now time.Time) error {
	ids, err := db.Select[int64](ctx, `select distinct i.device_id from public.device_installations i
		join public.device_adapter_candidates c on c.id = i.device_adapter_candidate_id where c.device_adapter_id = ? and i.ended_at is null order by 1`, adapter)
	if err != nil {
		return err
	}

	return SendConnectivitySettings(ctx, ids, now)
}

/* ------------------------------------------------------------ the reporting check */

// reportingCheck is the check's entry of a device whose set Offline after is shorter than
// the time it goes without reporting, or nil (FR-004a).
func reportingCheck(device settledDevice, interval *int64) *php.Object {
	settings := device.connectivity()
	if !settings.Enabled || settings.After == nil || interval == nil {
		return nil
	}
	poll := int64(0)
	if device.Poll != nil {
		poll = *device.Poll
	}
	if *settings.After >= *interval+poll {
		return nil
	}

	return pairs("device_uuid", device.UUID, "name", device.Name, "reporting_interval_seconds", php.Int(*interval), "poll_interval_seconds", intOrNil(device.Poll),
		"offline_after_seconds", php.Int(*settings.After), "suggested_offline_after_seconds", php.Int(automaticOfflineAfter(*interval, poll)))
}

// profileReportingCheck looks for the profile's devices whose Offline after is too short.
// It is not available when the runtime, which learns the intervals, cannot be asked.
func profileReportingCheck(ctx context.Context, organizationUUID string, devices []settledDevice) *php.Object {
	asked := []settledDevice{}
	for _, device := range devices {
		if settings := device.connectivity(); device.Lifecycle == "active" && settings.Enabled && settings.After != nil {
			asked = append(asked, device)
		}
	}
	available, entries := true, []*php.Object{}
	for batch := range slices.Chunk(asked, reportedAtOnce) {
		uuids := make([]string, len(batch))
		for i, device := range batch {
			uuids[i] = device.UUID
		}
		reported, ok := connectivityReports(ctx, organizationUUID, uuids)
		if !ok {
			available, entries = false, nil

			break
		}
		for _, device := range batch {
			if entry := reportingCheck(device, reportingIntervalOf(reported[device.UUID])); entry != nil {
				entries = append(entries, entry)
			}
		}
	}
	interval := func(entry *php.Object) int64 { return phpInt(entry.Values["reporting_interval_seconds"]) }
	slices.SortStableFunc(entries, func(a, b *php.Object) int { return int(interval(b) - interval(a)) })
	listed := php.List{}
	for _, entry := range entries[:min(len(entries), reportingCheckListed)] {
		listed = append(listed, entry)
	}

	return pairs("available", available, "total", php.Int(len(entries)), "devices", listed)
}

func reportingIntervalOf(reported *php.Object) *int64 {
	if reported == nil {
		return nil
	}
	value, _ := reported.Get("reporting_interval_seconds")
	if value == nil {
		return nil
	}
	seconds := phpInt(value)

	return &seconds
}

/* ------------------------------------------------------------------ the profile */

type connectivityProfile struct {
	ID       int64
	UUID     string
	Name     string
	Settings *string
	Revision int64
}

const connectivityProfileQuery = `select id, uuid::text as uuid, name, connectivity_settings::text as settings, connectivity_revision as revision
	from public.device_profiles where id = ? and organization_id = ? and deleted_at is null`

// profileConnectivityContext is the request's profile, of this organization, for somebody
// with the permission.
func profileConnectivityContext(r *web.Request, permission string) (*access.Context, int64, *web.Response) {
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, 0, refused
	}
	in := access.In(r.Context())
	bound := in.BoundAt("profile")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return nil, 0, api.Message(http.StatusNotFound, "")
	}

	return in, bound.ID, nil
}

// ProfileConnectivity answers GET /v1/organizations/{organization}/device-profiles/{profile}/connectivity.
func ProfileConnectivity(r *web.Request) *web.Response {
	in, id, refused := profileConnectivityContext(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}

	return answerProfileConnectivity(r.Context(), in, id)
}

func answerProfileConnectivity(ctx context.Context, in *access.Context, id int64) *web.Response {
	found, err := db.Select[connectivityProfile](ctx, connectivityProfileQuery, id, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "")
	}
	devices, err := settledDevices(ctx, `d.organization_id = ? and d.lifecycle != 'archived' and profile.id = ?`, in.OrganizationID, id)
	if err != nil {
		return web.Fail(err)
	}
	defaults := connectivityOf(offlineSettings{}, offlineSettings{}, false, nil).effective()
	defaults.Delete("poll_interval_seconds")
	overriding := 0
	for _, device := range devices {
		if device.Overrides != nil {
			overriding++
		}
	}

	return runtime.JSON(data(pairs(
		"revision", php.Int(found[0].Revision),
		"settings", offlineSettingsOf(found[0].Settings).shown(),
		"defaults", defaults,
		"devices_total", php.Int(len(devices)),
		"devices_overriding", php.Int(overriding),
		"reporting_check", profileReportingCheck(ctx, in.OrganizationUUID, devices),
	)))
}

// UpdateProfileConnectivity answers PUT /v1/organizations/{organization}/device-profiles/{profile}/connectivity:
// every setting at once, null for one left to the default.
func UpdateProfileConnectivity(r *web.Request) *web.Response {
	ctx := r.Context()
	in, id, refused := profileConnectivityContext(r, authorization.DeviceManage)
	if refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, append([][2]string{{"revision", "required|integer|min:0"}}, offlineFields("")...)); invalid.Any() {
		return invalid.Response()
	}
	wanted, revision := offlineSettingsFrom(fields), rules.Whole(fields.Values["revision"])
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[connectivityProfile](ctx, connectivityProfileQuery+` for update`, id, in.OrganizationID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return refuse(api.Message(http.StatusNotFound, ""))
		}
		profile := locked[0]
		if profile.Revision != revision {
			return refuse(api.Message(http.StatusConflict, staleConnectivity))
		}
		before := offlineSettingsOf(profile.Settings)
		if before.same(wanted) {
			return nil
		}
		devices, err := settledDevices(ctx, `d.organization_id = ? and d.lifecycle != 'archived' and profile.id = ?`, in.OrganizationID, id)
		if err != nil {
			return err
		}
		stored, err := wanted.stored()
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.device_profiles set connectivity_settings = ?::jsonb, connectivity_revision = connectivity_revision + 1 where id = ?`, stored, id); err != nil {
			return err
		}
		changed := []int64{}
		for _, device := range devices {
			if !device.connectivity().detectsAs(connectivityOf(wanted, offlineSettingsOf(device.Overrides), device.Fed, device.Poll)) {
				changed = append(changed, device.ID)
			}
		}
		if err := SendConnectivitySettings(ctx, changed, date.Now(ctx)); err != nil {
			return err
		}

		return recordConnectivityChange(ctx, in, "device_profile.offline_settings.saved",
			&audit.Subject{Type: deviceProfileClass, ID: id, UUID: profile.UUID, Name: profile.Name}, before, wanted)
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}

	return answerProfileConnectivity(ctx, in, id)
}

// recordConnectivityChange is the activity log's entry for a save: only what changed.
func recordConnectivityChange(ctx context.Context, in *access.Context, action string, subject *audit.Subject, before, after offlineSettings) error {
	was, is := before.shown(), after.shown()
	old, changed := map[string]any{}, map[string]any{}
	for _, field := range is.Keys {
		if !reflect.DeepEqual(was.Values[field], is.Values[field]) {
			old[field], changed[field] = was.Values[field], is.Values[field]
		}
	}
	organization := in.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &in.User.ID, Subject: subject, Changed: changed, Old: old})
}

/* ------------------------------------------------------------------- the device */

// UpdateDeviceConnectivity answers PUT /v1/organizations/{organization}/devices/{device}/connectivity:
// every override at once, null for one left to the profile.
func UpdateDeviceConnectivity(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := commandFields(r)
	if invalid := rules.Validate(fields, append([][2]string{{"revision", "required|integer|min:0"}, {"overrides", "present|array"}}, offlineFields("overrides.")...)); invalid.Any() {
		return invalid.Response()
	}
	sent, _ := php.ObjectOf(fields.Values["overrides"])
	if sent == nil {
		sent = php.NewObject()
	}
	wanted, revision := offlineSettingsFrom(sent), rules.Whole(fields.Values["revision"])
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Select[int64](ctx, `select id from public.devices where id = ? for update`, in.Device.ID); err != nil {
			return err
		}
		found, err := settledDevices(ctx, `d.id = ?`, in.Device.ID)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return refuse(api.Message(http.StatusNotFound, ""))
		}
		device := found[0]
		if device.Lifecycle == "archived" {
			return refuse(api.Message(http.StatusConflict, "An archived device has no offline alerts."))
		}
		if device.Revision != revision {
			return refuse(api.Message(http.StatusConflict, staleConnectivity))
		}
		if device.Fed && wanted.Style != nil {
			return invalidValue("overrides.style", styleFromAdapter)
		}
		before := offlineSettingsOf(device.Overrides)
		if before.same(wanted) {
			return nil
		}
		stored, err := wanted.stored()
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.devices set connectivity_overrides = ?::jsonb, connectivity_revision = connectivity_revision + 1 where id = ?`, stored, device.ID); err != nil {
			return err
		}
		if !device.connectivity().detectsAs(connectivityOf(offlineSettingsOf(device.ProfileSettings), wanted, device.Fed, device.Poll)) {
			if err := SendConnectivitySettings(ctx, []int64{device.ID}, date.Now(ctx)); err != nil {
				return err
			}
		}

		return recordConnectivityChange(ctx, in, "device.offline_settings.saved",
			&audit.Subject{Type: php.Device, ID: device.ID, UUID: device.UUID, Name: device.Name}, before, wanted)
	})
	if answer := answerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}

	return answerDeviceConnectivity(r, in)
}
