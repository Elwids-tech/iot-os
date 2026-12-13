package entities

import (
	"encoding/json"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// PlacedDevices answers GET .../entities/{entity}/devices: the devices placed at the
// entity, or anywhere in its branch with `branch=1`, by name, 50 a page
// (PlacementController::devices).
func PlacedDevices(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "branch", "page")
	if invalid := rules.Validate(fields, [][2]string{{"branch", "sometimes|boolean"}, {"page", "sometimes|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	ctx := r.Context()
	placedAt := `p.entity_id = ?`
	if branch, sent := fields.Get("branch"); sent && input.Bool(branch) {
		placedAt = `p.entity_id in (select descendant_id from public.entity_closure where ancestor_id = ?)`
	}
	where := `d.organization_id = ? and d.id in (select p.device_id from public.entity_placements p where p.ended_at is null and ` + placedAt + `)`
	organization := access.In(ctx).OrganizationID
	total, err := db.SelectOne[int](ctx, `select count(*) from public.devices d where `+where, organization, entity.ID)
	if err != nil {
		return web.Fail(err)
	}
	page, perPage := api.PageNumber(r), 50
	rows, err := db.Select[struct {
		UUID       string
		Name       string
		Code       string
		Lifecycle  string
		EntityUUID *string
		EntityName *string
		EntityPath *string
	}](ctx, `select d.uuid::text as uuid, d.name, d.code, d.lifecycle, e.uuid::text as entity_uuid, e.name as entity_name, e.path as entity_path
		from public.devices d left join public.entities e on e.id = d.entity_id
		where `+where+` order by d.name, d.id limit ? offset ?`, organization, entity.ID, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	views := php.List{}
	for _, row := range rows {
		place := php.NewObject()
		place.Set("uuid", deref(row.EntityUUID))
		place.Set("name", deref(row.EntityName))
		place.Set("path", deref(row.EntityPath))
		view := php.NewObject()
		view.Set("uuid", row.UUID)
		view.Set("name", row.Name)
		view.Set("code", row.Code)
		view.Set("lifecycle", row.Lifecycle)
		view.Set("entity", place)
		views = append(views, view)
	}

	paged, err := json.Marshal(api.PaginateBare(r, make([]struct{}, len(views)), total, page, perPage))
	if err != nil {
		return web.Fail(err)
	}
	decoded, _ := php.Decode(paged)
	out, _ := php.ObjectOf(decoded)
	out.Set("data", views)

	return runtime.JSON(out)
}

// deref is PHP's (string) of a nullable text: empty for null.
func deref(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}
