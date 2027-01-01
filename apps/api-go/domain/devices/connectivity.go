package devices

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// A device's offline-alert settings and what the runtime's tracker knows about it
// (spec 018; the PHP application's DeviceConnectivityController and ConnectivityState).
// connectivitysettings.go resolves and saves the settings.

// connectivityFields are what the runtime reports per device besides its state, in
// ConnectivityState::FIELDS order.
var connectivityFields = []string{"monitoring_since", "last_heard_at", "last_observed_at", "anchor_at", "reporting_interval_seconds", "readings_counted",
	"poll_interval_seconds", "offline_after_seconds", "offline_after_automatic", "suppressed_by_gateway", "interruption"}

// connectivityStates are the states the tracker may report (ConnectivityState::STATES).
var connectivityStates = []string{"waiting", "learning", "monitored", "pending", "offline", "recovering", "interrupted", "disabled"}

// DeviceConnectivity answers GET /v1/organizations/{organization}/devices/{device}/connectivity.
func DeviceConnectivity(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}

	return answerDeviceConnectivity(r, in)
}

// answerDeviceConnectivity is the device's settings and state, as reading and saving
// them both answer.
func answerDeviceConnectivity(r *web.Request, in *access.Context) *web.Response {
	ctx := r.Context()
	failed := func(err error) *web.Response {
		r.Report(err)

		return api.ServerError()
	}
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.id = ?`, in.Device.ID)
	if err != nil || len(found) == 0 {
		return failed(err)
	}
	settled, err := settledDevices(ctx, `d.id = ?`, in.Device.ID)
	if err != nil || len(settled) == 0 {
		return failed(err)
	}
	shown, err := views(ctx, in, found)
	if err != nil {
		return failed(err)
	}
	mute, err := muteOfDevice(ctx, in.OrganizationID, in.Device.ID, date.Now(ctx))
	if err != nil {
		return failed(err)
	}
	device := settled[0]
	settings := device.connectivity()
	var locked, alert, warning php.Value
	if device.Fed {
		locked = pairs("reason", "adapter")
	}
	if shown[0].OfflineAlert != nil {
		alert = phpOf(shown[0].OfflineAlert)
	}
	state := ConnectivityStateOf(ctx, in.OrganizationUUID, found[0])
	if entry := reportingCheck(device, reportingIntervalOf(state)); entry != nil {
		warning = entry
	}

	return runtime.JSON(data(pairs(
		"revision", php.Int(device.Revision),
		"overrides", offlineSettingsOf(device.Overrides).shown(),
		"effective", settings.effective(),
		"inherited_from", settings.inheritedFrom(),
		"style_locked", locked,
		"state", state,
		"warning", warning,
		"alert", alert,
		"mute", mute,
	)))
}

// ConnectivityStateOf is ConnectivityState::of: `inactive` without asking the runtime
// when the device is not active, `unknown` when the runtime cannot say.
func ConnectivityStateOf(ctx context.Context, organizationUUID string, device row) *php.Object {
	state := func(name string, reported *php.Object, before bool) *php.Object {
		answer := pairs("state", name)
		for _, field := range connectivityFields {
			var value php.Value
			if reported != nil {
				value, _ = reported.Get(field)
			}
			answer.Set(field, value)
		}
		answer.Set("before_monitoring", before)

		return answer
	}
	if device.Lifecycle != "active" || device.AppliedConfigurationUUID == nil || *device.AppliedConfigurationUUID == "" {
		return state("inactive", nil, false)
	}
	reported := connectivityReported(ctx, organizationUUID, device.UUID)
	if reported == nil {
		return state("unknown", nil, false)
	}
	name, _ := reported.Get("state")
	text, isText := name.(string)
	if !isText || !slices.Contains(connectivityStates, text) {
		return state("unknown", nil, false)
	}
	before := false
	since, _ := reported.Get("monitoring_since")
	if sinceText, ok := since.(string); ok && text == "waiting" && sinceText != "" && sinceText != "0" && device.LastSeenAt != nil {
		if at, err := parseCarbon(sinceText); err == nil {
			before = device.LastSeenAt.Before(at)
		}
	}

	return state(text, reported, before)
}

// connectivityReported is what the runtime reports for one device, or nil when it does
// not monitor it or cannot say (ConnectivityState::reported).
func connectivityReported(ctx context.Context, organizationUUID, deviceUUID string) *php.Object {
	reported, _ := connectivityReports(ctx, organizationUUID, []string{deviceUUID})

	return reported[deviceUUID]
}

// connectivityReports is what the runtime reports for at most 500 of an organization's
// devices, by UUID; false when it cannot be asked.
func connectivityReports(ctx context.Context, organizationUUID string, deviceUUIDs []string) (map[string]*php.Object, bool) {
	named := strings.Join(deviceUUIDs, ",")
	answer, refused, err := runtime.Get(ctx, "/internal/connectivity", []runtime.Param{
		{Name: "organization", Value: &organizationUUID},
		{Name: "devices", Value: &named},
	})
	if err != nil || refused != nil {
		return nil, false
	}
	reported := map[string]*php.Object{}
	for _, entry := range itemsOf(at(answer, "devices")) {
		object, ok := php.ObjectOf(entry)
		if !ok {
			continue
		}
		if uuid, isText := object.Values["device_uuid"].(string); isText && slices.Contains(deviceUUIDs, uuid) {
			reported[uuid] = object
		}
	}

	return reported, true
}

// parseCarbon reads a time as Carbon::parse reads the runtime's RFC 3339 times.
func parseCarbon(text string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, text)
}
