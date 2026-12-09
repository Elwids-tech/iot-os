package integrations

import (
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/devices"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// bindingFields are what an application reads of a location binding
// (`location-binding.v1`), in the order the binding was stored with.
var bindingFields = []string{"schema_version", "uuid", "revision", "organization_uuid", "device_uuid",
	"configuration_uuid", "generation", "latitude_parameter_uuid", "longitude_parameter_uuid",
	"accuracy_parameter_uuid", "pairing", "max_age_seconds", "max_future_skew_seconds", "allow_unknown_accuracy"}

// bindingVersion is a version of a location binding: the deployment the runtime applied
// it in, and the binding as the deployment stored it.
type bindingVersion struct {
	UUID    string `db:"uuid"`
	Binding string `db:"binding"`
}

// bindingVersions is LocationController::query: every version of the device's binding the
// runtime applied for an automation of the organization, superseded and stopped ones
// included, so events from before a newer revision can still be read. Pending and failed
// versions are left out. The device is compared as the path names it.
func bindingVersions(r *web.Request, application *Application) (string, []any, *web.Response) {
	if _, refused := grantedTelemetryDevice(r, application); refused != nil {
		return "", nil, refused
	}

	return ` from public.automation_deployments dep
		where dep.automation_workflow_id in (select id from public.automation_workflows where organization_id = ?)
		  and dep.target = 'active' and dep.status = 'succeeded'
		  and (dep.definition->'binding'->>'device_uuid') = ?
		  and (dep.definition->'binding'->>'organization_uuid') = ?
		  and (dep.definition->'binding'->>'schema_version') = 'location-binding.v1'`,
		[]any{application.OrganizationID, r.PathValue("uuid"), organizationUUID(r)}, nil
}

// storedBinding is the binding as PHP decodes it from the deployment.
func storedBinding(raw string) php.Value {
	value, _ := php.Decode([]byte(raw))

	return value
}

// LocationBindings answers `GET .../devices/{uuid}/location-bindings`: a page of the
// versions of the device's location binding, oldest first.
func LocationBindings(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	asked, refused := pagination(r)
	if refused != nil {
		return refused
	}
	from, args, refused := bindingVersions(r, application)
	if refused != nil {
		return refused
	}
	counted, err := db.Select[struct{ N int64 }](ctx, `select count(*) as n`+from, args...)
	if err != nil {
		return web.Fail(err)
	}
	versions, err := db.Select[bindingVersion](ctx, `select dep.uuid::text as uuid, (dep.definition->'binding')::text as binding`+from+
		` order by dep.id limit ? offset ?`, append(args, asked.size, (asked.number-1)*asked.size)...)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for _, version := range versions {
		binding, err := only(storedBinding(version.Binding), bindingFields)
		if err != nil {
			return web.Fail(err)
		}
		item := php.NewObject()
		item.Set("version_uuid", version.UUID)
		item.Set("binding", binding)
		data = append(data, item)
	}

	return paged(data, asked.meta(counted[0].N))
}

// LocationShow answers `GET .../devices/{uuid}/locations/{event}`: one location event as
// the runtime reads it under a version of the device's binding, the binding sent whole.
func LocationShow(r *web.Request) *web.Response {
	ctx := r.Context()
	application, _ := Asking(ctx)
	fields := php.NewObject()
	if value, sent := api.Query(r)["version_uuid"]; sent {
		fields.Set("version_uuid", rules.From(value))
	}
	if invalid := rules.Validate(fields, [][2]string{{"version_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	from, args, refused := bindingVersions(r, application)
	if refused != nil {
		return refused
	}
	asked, _ := fields.Get("version_uuid")
	versions, err := db.Select[bindingVersion](ctx, `select dep.uuid::text as uuid, (dep.definition->'binding')::text as binding`+from+
		` and dep.uuid = ? limit 1`, append(args, rules.String(asked))...)
	if err != nil {
		return web.Fail(err)
	}
	if len(versions) == 0 {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.Deployment+"].")
	}
	retention, err := devices.RetentionDays(ctx, application.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	body := php.NewObject()
	body.Set("binding", storedBinding(versions[0].Binding))
	body.Set("event_id", r.PathValue("event"))
	body.Set("retention_days", php.Int(retention))
	result, refused, err := runtime.Post(ctx, "/internal/locations/read", body)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	answer, _ := result.(*php.Object)
	if answer == nil {
		return api.Message(http.StatusNotFound, "")
	}
	if found, _ := answer.Get("found"); !rules.Truthy(found) {
		return api.Message(http.StatusNotFound, "")
	}
	data, _ := answer.Get("data")
	out := php.NewObject()
	out.Set("version_uuid", versions[0].UUID)
	out.Set("data", data)

	return runtime.JSON(out)
}
