package devices

import (
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// Latest answers GET /v1/organizations/{organization}/devices/{device}/measurements/latest:
// the runtime's latest readings for the device (the PHP application's
// DeviceController::latest and DeviceReadings::latest). The runtime holds them; this
// asks it with the configuration the device runs, or last ran.
func Latest(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}

	found, err := db.Select[row](r.Context(), `select `+columns+` from public.devices d where d.id = ?`, in.Device.ID)
	if err != nil || len(found) == 0 {
		r.Report(err)

		return api.ServerError()
	}
	device := found[0]
	configuration := device.AppliedConfigurationUUID
	if configuration == nil {
		configuration = device.LastAppliedConfigurationUUID
	}

	answer, refused, err := runtime.Get(r.Context(), "/internal/measurements/latest", []runtime.Param{
		{Name: "organization_uuid", Value: &in.OrganizationUUID},
		{Name: "device_uuid", Value: &device.UUID},
		{Name: "configuration_uuid", Value: configuration},
	})
	switch {
	case err != nil:
		r.Report(err)

		return api.ServerError()
	case refused != nil:
		return refused
	}

	// A hosted device's readings keep their installation and serial, not the pipe
	// owner's adapter revision (spec 031, ADR-039).
	shown, err := views(r.Context(), in, found)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if pipe := shown[0].Pipe; pipe != nil && pipe.Hosted {
		answer = withoutAdapterRevision(answer)
	}

	return runtime.JSON(answer)
}

// withoutAdapterRevision empties every `adapter_revision_uuid`, at any depth.
func withoutAdapterRevision(value php.Value) php.Value {
	switch value := value.(type) {
	case php.List:
		for i, item := range value {
			value[i] = withoutAdapterRevision(item)
		}
	case *php.Object:
		for _, key := range value.Keys {
			value.Values[key] = withoutAdapterRevision(value.Values[key])
		}
		if _, found := value.Get("adapter_revision_uuid"); found {
			value.Set("adapter_revision_uuid", nil)
		}
	}

	return value
}
