package profiles

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// bindingClass is the PHP model a missing transport binding's 404 names.
const bindingClass = `App\Domain\DeviceProfiles\Models\TransportBinding`

func init() {
	access.Bind(access.Binding{Parameter: "binding", After: "transport-bindings", Table: "transport_bindings", Class: bindingClass})
}

// bindingRow is a transport binding as its resource reads it.
type bindingRow struct {
	ID            int64
	UUID          string
	ProfileID     int64 `db:"device_profile_id"`
	AdapterKey    string
	Name          string
	Status        string
	AdapterConfig *string
	CompileStatus string
}

// boundBinding is the binding the path names, a 404 unless it is the profile's own
// (TransportBindingController::ensureBinding).
func boundBinding(ctx context.Context) (*bindingRow, *web.Response) {
	in := access.In(ctx)
	found, err := db.Select[bindingRow](ctx, `select id, uuid::text as uuid, device_profile_id, adapter_key, name, status,
		adapter_config::text as adapter_config, compile_status from public.transport_bindings where id = ?`, in.BoundAt("binding").ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 || found[0].ProfileID != in.BoundAt("profile").ID {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return &found[0], nil
}

// mappingViews are a binding's parameter mappings as its resource lists them, in the
// table's order (the relation has none of its own).
func mappingViews(ctx context.Context, binding int64) (php.List, error) {
	mappings, err := db.Select[struct {
		UUID             string
		ParameterUUID    string
		Direction        string
		TransportLocator string
		CodecConfig      *string
		TransformConfig  *string
	}](ctx, `select m.uuid::text as uuid, p.uuid::text as parameter_uuid, m.direction, m.transport_locator::text as transport_locator,
			m.codec_config::text as codec_config, m.transform_config::text as transform_config
		from public.binding_parameter_mappings m join public.profile_parameters p on p.id = m.profile_parameter_id
		where m.transport_binding_id = ? order by m.ctid`, binding)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for _, m := range mappings {
		row := php.NewObject()
		row.Set("uuid", m.UUID)
		row.Set("parameter_uuid", m.ParameterUUID)
		row.Set("direction", m.Direction)
		locator := m.TransportLocator
		row.Set("transport_locator", decoded(&locator))
		row.Set("codec_config", decoded(m.CodecConfig))
		row.Set("transform_config", decoded(m.TransformConfig))
		listed = append(listed, row)
	}

	return listed, nil
}

// BindingStore answers POST .../device-profiles/{profile}/transport-bindings: a binding
// added to the draft, 201.
func BindingStore(r *web.Request) *web.Response {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"adapter_key", "required|string|max:255|regex:/^[a-z0-9][a-z0-9._-]*$/"}, {"name", "required|string|max:255"},
		{"adapter_config", "nullable|array"}, {"status", "nullable|in:draft,active,archived"},
		{"compile_status", "nullable|in:pending,valid,invalid"}, revisionRule,
	}); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionBindings); refused != nil {
		return refused
	}
	given := validated(fields, "adapter_key", "name", "adapter_config", "status", "compile_status")
	expected := rules.Whole(fields.Values["draft_revision"])
	view := php.NewObject()
	_, err := mutate(r.Context(), &expected, "transport_binding.created", func(ctx context.Context, locked *profileRow) (string, error) {
		columns, marks, args := []string{"device_profile_id"}, []string{"?"}, []any{locked.ID}
		for _, key := range given.Keys {
			v := given.Values[key]
			columns = append(columns, key)
			switch {
			case key == "adapter_config" && v != nil:
				marks, args = append(marks, "?::jsonb"), append(args, php.EncodeStored(v, false))
			case v == nil:
				marks, args = append(marks, "?"), append(args, nil)
			default:
				marks, args = append(marks, "?"), append(args, rules.String(v))
			}
		}
		stamp := now(ctx)
		columns, marks, args = append(columns, "uuid", "updated_at", "created_at"), append(marks, "gen_random_uuid()", "?", "?"), append(args, stamp, stamp)
		uuid, err := db.SelectOne[string](ctx, `insert into public.transport_bindings (`+strings.Join(columns, ", ")+`) values (`+
			strings.Join(marks, ", ")+`) returning uuid::text`, args...)
		if err != nil {
			return "", err
		}
		// The resource of the model as made: what was not given reads null, and the
		// mappings, not loaded, are left out.
		view.Set("uuid", uuid)
		view.Set("adapter_key", given.Values["adapter_key"])
		view.Set("name", given.Values["name"])
		view.Set("status", given.Values["status"])
		view.Set("adapter_config", given.Values["adapter_config"])
		view.Set("compile_status", given.Values["compile_status"])

		return rules.String(given.Values["name"]), nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// MappingStore answers POST .../transport-bindings/{binding}/parameter-mappings: a
// parameter mapped to a place of the transport, 201 with the binding and its mappings.
func MappingStore(r *web.Request) *web.Response {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"parameter_uuid", "required|uuid"}, {"direction", "required|in:ingress,egress,bidirectional"},
		{"transport_locator", "required|array"}, {"codec_config", "nullable|array"}, {"transform_config", "nullable|array"}, revisionRule,
	}); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionBindings); refused != nil {
		return refused
	}
	ctx := r.Context()
	binding, refused := boundBinding(ctx)
	if refused != nil {
		return refused
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	stored := func(name string) any {
		if v := fields.Values[name]; v != nil {
			return php.EncodeStored(v, false)
		}

		return nil
	}
	_, err := mutate(ctx, &expected, "transport_binding.mapping_saved", func(ctx context.Context, locked *profileRow) (string, error) {
		parameter, err := db.Select[int64](ctx, `select id from public.profile_parameters where device_profile_id = ? and uuid::text = ? order by ctid limit 1`,
			locked.ID, strings.ToLower(rules.String(fields.Values["parameter_uuid"])))
		if err != nil {
			return "", err
		}
		if len(parameter) == 0 {
			return "", input.Refuse(api.Refused("parameter_uuid", "The parameter must belong to this profile."))
		}
		stamp := now(ctx)
		if _, err := db.Exec(ctx, `insert into public.binding_parameter_mappings (transport_binding_id, profile_parameter_id, direction, transport_locator,
			codec_config, transform_config, uuid, updated_at, created_at) values (?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, gen_random_uuid(), ?, ?)`,
			binding.ID, parameter[0], rules.String(fields.Values["direction"]), stored("transport_locator"), stored("codec_config"),
			stored("transform_config"), stamp, stamp); err != nil {
			return "", err
		}

		return binding.Name, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	fresh, refused := boundBinding(ctx)
	if refused != nil {
		return refused
	}
	mappings, err := mappingViews(ctx, fresh.ID)
	if err != nil {
		return web.Fail(err)
	}
	view := php.NewObject()
	view.Set("uuid", fresh.UUID)
	view.Set("adapter_key", fresh.AdapterKey)
	view.Set("name", fresh.Name)
	view.Set("status", fresh.Status)
	view.Set("adapter_config", decoded(fresh.AdapterConfig))
	view.Set("compile_status", fresh.CompileStatus)
	view.Set("parameter_mappings", mappings)
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// BindingDestroy answers DELETE .../transport-bindings/{binding}: the binding and its
// mappings deleted, 204.
func BindingDestroy(r *web.Request) *web.Response {
	if refused := allowed(r, permissionBindings); refused != nil {
		return refused
	}
	ctx := r.Context()
	binding, refused := boundBinding(ctx)
	if refused != nil {
		return refused
	}
	revision, invalid := requiredRevision(r)
	if invalid != nil {
		return invalid
	}
	_, err := mutate(ctx, &revision, "transport_binding.deleted", func(ctx context.Context, locked *profileRow) (string, error) {
		_, err := db.Exec(ctx, `delete from public.transport_bindings where device_profile_id = ? and id = ?`, locked.ID, binding.ID)

		return binding.Name, err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}
