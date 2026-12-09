package entities

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The sites API (SiteController) is the compatibility view of the organization's active
// Site entities: the hierarchy's rules, the old shape.
const (
	siteClass         = `App\Domain\Devices\Models\Site`
	organizationClass = `App\Domain\Shared\Models\Organization`
	devicesView       = "Device.view"
	devicesManage     = "Device.manage"
)

const siteWhere = `e.archived_at is null and e.entity_type_id in (select id from public.entity_types where key = 'site')`

// siteView is Site::toView, with its devices counted.
func siteView(ctx context.Context, e *Entity) (*php.Object, error) {
	count, err := db.SelectOne[int64](ctx, `select count(*) from public.devices where site_id = ?`, e.ID)
	if err != nil {
		return nil, err
	}
	view := php.NewObject()
	siteOnly(e).each(func(name string, value php.Value) { view.Set(name, value) })
	view.Set("devices_count", php.Int(count))

	return view, nil
}

var siteFields = []string{"uuid", "name", "timezone", "address", "latitude", "longitude"}

// siteOnly is `$site->only(...)`, in the order SiteController lists the fields.
func siteOnly(e *Entity) orderedValues {
	return orderedValues{{"uuid", e.UUID}, {"name", e.Name}, {"timezone", textOf(e.Timezone)}, {"address", textOf(e.Address)},
		{"latitude", floatOf(e.Latitude)}, {"longitude", floatOf(e.Longitude)}}
}

type orderedValues [][2]any

func (values orderedValues) each(do func(name string, value php.Value)) {
	for _, pair := range values {
		do(pair[0].(string), pair[1])
	}
}

// SiteIndex answers `GET .../sites`.
func SiteIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, devicesView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	sites, err := db.Select[Entity](ctx, `select `+entityColumns+` from public.entities e where e.organization_id = ? and `+siteWhere+` order by e.name`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	data := php.List{}
	for i := range sites {
		view, err := siteView(ctx, &sites[i])
		if err != nil {
			return web.Fail(err)
		}
		data = append(data, view)
	}
	zone, err := db.SelectOne[*string](ctx, `select timezone from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", data)
	answer.Set("organization_timezone", textOf(zone))

	return runtime.JSON(answer)
}

// boundSite is the path's site, of the organization (DeviceAuthorization's 404 otherwise).
func boundSite(r *web.Request) (*Entity, *web.Response) {
	ctx := r.Context()
	bound := access.In(ctx).BoundAt("site")
	if bound == nil || bound.OrganizationID != access.In(ctx).OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	site, err := entityWhere(ctx, `e.id = ?`, bound.ID)
	if err != nil {
		return nil, web.Fail(err)
	}

	return site, nil
}

// siteValues is SiteController::values: the rules, the unique-name closure, a trimmed name.
func siteValues(ctx context.Context, fields *php.Object, site *Entity) (map[string]php.Value, *web.Response) {
	required := "required"
	if site != nil {
		required = "sometimes"
	}
	// The name's closure speaks after the name's own rules and before the other fields'.
	invalid := rules.Validate(fields, [][2]string{{"name", required + "|string|max:120"}})
	rest := rules.Validate(fields, [][2]string{
		{"timezone", required + "|timezone:all"},
		{"address", "sometimes|nullable|string|max:500"},
		{"latitude", "nullable|numeric|between:-90,90|required_with:longitude"},
		{"longitude", "nullable|numeric|between:-180,180|required_with:latitude"},
	})
	if name, present := fields.Get("name"); present && !(site == nil && blank(name)) {
		args := []any{access.In(ctx).OrganizationID, strings.ToLower(phpTrim(rules.String(name)))}
		other := ""
		if site != nil {
			other, args = ` and e.id <> ?`, append(args, site.ID)
		}
		taken, err := exists(ctx, `select 1 from public.entities e where e.organization_id = ? and `+siteWhere+` and lower(e.name) = ?`+other, args...)
		if err != nil {
			return nil, web.Fail(err)
		}
		if taken {
			invalid.Add("name", "The name has already been taken.")
		}
	}
	invalid.Merge(rest)
	if invalid.Any() {
		return nil, invalid.Response()
	}
	values := sent(fields, "name", "timezone", "address", "latitude", "longitude")
	if name, present := values["name"]; present && name != nil {
		values["name"] = phpTrim(rules.String(name))
	}

	return values, nil
}

// blank is a value `required` refuses.
func blank(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(value) == ""
	case php.List:
		return len(value) == 0
	case *php.Object:
		return len(value.Keys) == 0
	}

	return false
}

// phpTrim is PHP's trim with its default characters.
func phpTrim(text string) string { return strings.Trim(text, " \n\r\t\v\x00") }

// freeSitePathName is Site::freePathName.
func freeSitePathName(ctx context.Context, organization int64, name string) (string, error) {
	taken := func(candidate string) (bool, error) {
		return exists(ctx, `select 1 from public.entities where organization_id = ? and parent_id is null and archived_at is null and lower(path_name) = ?`,
			organization, strings.ToLower(candidate))
	}
	if suggested := SuggestPathName(name); suggested != "" {
		if used, err := taken(suggested); err != nil || !used {
			return suggested, err
		}
	}
	for n := 1; ; n++ {
		candidate := "Site" + strconv.Itoa(n)
		if used, err := taken(candidate); err != nil || !used {
			return candidate, err
		}
	}
}

func logSite(ctx context.Context, action string, e *Entity, changed, old map[string]any) error {
	in := access.In(ctx)
	organization, actor := in.OrganizationID, in.User.ID

	return audit.Record(ctx, audit.Entry{Action: action, Organization: &organization, Actor: &actor,
		Subject: &audit.Subject{Type: siteClass, ID: e.ID, UUID: e.UUID, Name: e.Name}, Changed: changed, Old: old})
}

func siteAnswer(ctx context.Context, id int64, status int) *web.Response {
	site, err := entityWhere(ctx, `e.id = ?`, id)
	if err != nil {
		return web.Fail(err)
	}
	view, err := siteView(ctx, site)
	if err != nil {
		return web.Fail(err)
	}

	answer := runtime.JSON(dataOf(view))
	answer.Status = status

	return answer
}

// SiteStore answers `POST .../sites`: a top-level Site entity.
func SiteStore(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, devicesManage); refused != nil {
		return refused
	}
	values, answer := siteValues(ctx, input.JSON(r), nil)
	if answer != nil {
		return answer
	}
	in := access.In(ctx)
	var made int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		pathName, err := freeSitePathName(ctx, in.OrganizationID, rules.String(values["name"]))
		if err != nil {
			return err
		}
		values["type_key"], values["path_name"] = SiteKey, pathName
		if made, err = createEntity(ctx, in.OrganizationID, values, false); err != nil {
			return err
		}
		site, err := entityWhere(ctx, `e.id = ?`, made)
		if err != nil {
			return err
		}

		return logSite(ctx, "site.created", site, nil, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return siteAnswer(ctx, made, http.StatusCreated)
}

// SiteUpdate answers `PATCH .../sites/{site}`.
func SiteUpdate(r *web.Request) *web.Response {
	ctx := r.Context()
	site, answer := boundSite(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, devicesManage); refused != nil {
		return refused
	}
	values, answer := siteValues(ctx, input.JSON(r), site)
	if answer != nil {
		return answer
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := updateEntity(ctx, site.ID, values, false); err != nil {
			return err
		}
		after, err := entityWhere(ctx, `e.id = ?`, site.ID)
		if err != nil {
			return err
		}
		before, now := map[string]php.Value{}, map[string]php.Value{}
		siteOnly(site).each(func(name string, value php.Value) { before[name] = value })
		siteOnly(after).each(func(name string, value php.Value) { now[name] = value })
		delete(before, "uuid")
		delete(now, "uuid")
		changed, old := describedChanges(before, now)
		if len(changed) == 0 {
			return nil
		}

		return logSite(ctx, "site.updated", after, changed, old)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return siteAnswer(ctx, site.ID, http.StatusOK)
}

// SiteDestroy answers `DELETE .../sites/{site}`: refused while entities sit under it;
// otherwise its devices are unplaced and the site entity archived.
func SiteDestroy(r *web.Request) *web.Response {
	ctx := r.Context()
	site, answer := boundSite(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, devicesManage); refused != nil {
		return refused
	}
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if held, err := exists(ctx, `select 1 from public.entities where parent_id = ? and archived_at is null`, site.ID); err != nil {
			return err
		} else if held {
			return refused("site", "Move or archive the entities under "+site.Name+" first.")
		}
		devices, err := db.Select[int64](ctx, `select device_id from public.entity_placements where entity_id = ? and ended_at is null`, site.ID)
		if err != nil {
			return err
		}
		for _, device := range devices {
			if err := lockTree(ctx, site.OrganizationID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `update public.entity_placements set ended_at = ?, end_reason = 'entity_archived', ended_by = ? where device_id = ? and ended_at is null`,
				storedTime(now(ctx)), in.User.ID, device); err != nil {
				return err
			}
			if err := refreshAnchors(ctx, device); err != nil {
				return err
			}
		}
		// Devices given this site without a placement (older fixtures) lose it too.
		if _, err := db.Exec(ctx, `update public.devices set site_id = null where site_id = ? and entity_id is null`, site.ID); err != nil {
			return err
		}
		if err := archiveEntity(ctx, site.ID, false); err != nil {
			return err
		}

		return logSite(ctx, "site.deleted", site, nil, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// refreshAnchors is DeviceAnchors::refreshDevices for one device.
func refreshAnchors(ctx context.Context, device int64) error {
	if _, err := db.Exec(ctx, `update public.devices set entity_id = case when lifecycle = 'archived'
			then (select p.entity_id from public.entity_placements p where p.device_id = devices.id order by p.ended_at is null desc, p.ended_at desc, p.id desc limit 1)
			else (select p.entity_id from public.entity_placements p where p.device_id = devices.id and p.ended_at is null) end
		where id = ?`, device); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.devices set site_id = case when entity_id is null then null else (
			select c.ancestor_id from public.entity_closure c join public.entities x on x.id = c.ancestor_id join public.entity_types t on t.id = x.entity_type_id
			where c.descendant_id = devices.entity_id and t.key = 'site' order by c.depth limit 1) end
		where id = ?`, device)

	return err
}

// OrganizationTimezone answers `PUT .../settings/timezone`: the zone of devices without a site.
func OrganizationTimezone(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, devicesManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"timezone", "present|nullable|timezone:all"}}); invalid.Any() {
		return invalid.Response()
	}
	value, _ := fields.Get("timezone")
	var zone *string
	if value != nil {
		text := rules.String(value)
		zone = &text
	}
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		before, err := db.SelectOne[*string](ctx, `select timezone from public.organizations where id = ?`, in.OrganizationID)
		if err != nil {
			return err
		}
		var changed, old map[string]any
		if !sameZone(before, zone) {
			if _, err := db.Exec(ctx, `update public.organizations set timezone = ?, updated_at = ? where id = ?`, zone, storedTime(now(ctx)), in.OrganizationID); err != nil {
				return err
			}
			changed, old = map[string]any{"timezone": zone}, map[string]any{"timezone": before}
		}
		organization, actor := in.OrganizationID, in.User.ID

		return audit.Record(ctx, audit.Entry{Action: "organization.timezone.updated", Organization: &organization, Actor: &actor,
			Subject: &audit.Subject{Type: organizationClass, ID: in.OrganizationID, UUID: in.OrganizationUUID, Name: in.OrganizationName},
			Details: map[string]any{"timezone": zone}, Changed: changed, Old: old})
	})
	if err != nil {
		return web.Fail(err)
	}
	data := php.NewObject()
	data.Set("timezone", textOf(zone))

	return runtime.JSON(dataOf(data))
}

func sameZone(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}
