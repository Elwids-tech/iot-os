package entities

import (
	"context"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// PresetVersion is EntityPresets::VERSION.
const PresetVersion = 1

// presetType is one type a preset brings, with its rules.
type presetType struct {
	key, name                   string
	topLevel                    bool
	parents, members            []string
	devices, timezone, location bool
}

// preset is one of EntityPresets::definitions.
type preset struct {
	key, name, description string
	types                  []presetType
}

// presets are the built-in sets of types and rules (spec 009, FR-007), in the order
// the PHP application lists them.
var presets = []preset{
	{"manufacturing", "Manufacturing (ISA-95)", "Site, area, line, cell and asset. An asset may also sit directly under a line or an area.", []presetType{
		{key: "site", name: "Site", topLevel: true, devices: true, timezone: true, location: true},
		{key: "area", name: "Area", parents: []string{"site"}, devices: true},
		{key: "line", name: "Line", parents: []string{"area"}, devices: true},
		{key: "cell", name: "Cell", parents: []string{"line"}, devices: true},
		{key: "asset", name: "Asset", parents: []string{"cell", "line", "area"}, devices: true},
	}},
	{"buildings", "Buildings", "Site, building, floor, zone and room. A room may also sit directly under a floor.", []presetType{
		{key: "site", name: "Site", topLevel: true, devices: true, timezone: true, location: true},
		{key: "building", name: "Building", parents: []string{"site"}, devices: true, location: true},
		{key: "floor", name: "Floor", parents: []string{"building"}, devices: true},
		{key: "zone", name: "Zone", parents: []string{"floor"}, devices: true},
		{key: "room", name: "Room", parents: []string{"zone", "floor"}, devices: true},
	}},
	{"power_distribution", "Power distribution", "Region, substation and feeder, with the equipment on a feeder, meters, and divisions that group substations, feeders and transformers across the network.", []presetType{
		{key: "region", name: "Region", topLevel: true, timezone: true},
		{key: "substation", name: "Substation", parents: []string{"region"}, devices: true, location: true},
		{key: "feeder", name: "Feeder", parents: []string{"substation"}, devices: true},
		{key: "distribution_transformer", name: "Distribution transformer", parents: []string{"feeder"}, devices: true, location: true},
		{key: "recloser", name: "Recloser", parents: []string{"feeder"}, devices: true, location: true},
		{key: "ring_main_unit", name: "Ring main unit", parents: []string{"feeder"}, devices: true, location: true},
		{key: "switchgear", name: "Switchgear", parents: []string{"feeder"}, devices: true, location: true},
		{key: "capacitor_bank", name: "Capacitor bank", parents: []string{"feeder"}, devices: true, location: true},
		{key: "meter", name: "Meter", parents: []string{"distribution_transformer", "feeder"}, devices: true, location: true},
		{key: "division", name: "Division", parents: []string{"region"}, members: []string{"substation", "feeder", "distribution_transformer"}},
	}},
}

func presetOf(key string) *preset {
	for i := range presets {
		if presets[i].key == key {
			return &presets[i]
		}
	}

	return nil
}

// missing is `array_diff($wanted, $have) !== []`.
func missing(wanted, have []string) bool {
	for _, key := range wanted {
		if !slices.Contains(have, key) {
			return true
		}
	}

	return false
}

// union is `array_values(array_unique([...$have, ...$more]))`.
func union(have, more []string) []string {
	out := []string{}
	for _, key := range append(slices.Clone(have), more...) {
		if !slices.Contains(out, key) {
			out = append(out, key)
		}
	}

	return out
}

func typesByKey(ctx context.Context, organization int64) (map[string]*Type, error) {
	found, err := db.Select[Type](ctx, `select `+typeColumns+` from public.entity_types where organization_id = ?`, organization)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Type{}
	for i := range found {
		byKey[found[i].Key] = &found[i]
	}

	return byKey, nil
}

// PresetIndex answers `GET .../entity-presets`: each preset and what applying it here
// would do to each of its types (`add`, `merge` or `present`).
func PresetIndex(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	in := access.In(ctx)
	if _, err := EnsureSite(ctx, in.OrganizationID); err != nil {
		return web.Fail(err)
	}
	existing, err := typesByKey(ctx, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	list := php.List{}
	for _, p := range presets {
		types := php.List{}
		for _, item := range p.types {
			view := php.NewObject()
			view.Set("key", item.key)
			have := existing[item.key]
			switch {
			case have == nil:
				view.Set("name", item.name)
				view.Set("outcome", "add")
			case missing(item.parents, have.Parents()) || missing(item.members, have.Members()):
				view.Set("name", have.Name)
				view.Set("outcome", "merge")
			default:
				view.Set("name", have.Name)
				view.Set("outcome", "present")
			}
			types = append(types, view)
		}
		view := php.NewObject()
		view.Set("key", p.key)
		view.Set("name", p.name)
		view.Set("description", p.description)
		view.Set("version", php.Int(PresetVersion))
		view.Set("types", types)
		list = append(list, view)
	}

	return runtime.JSON(dataOf(list))
}

// PresetApply answers `POST .../entity-presets/{preset}/apply`: the preset's missing
// types added and the rules of those present combined (parents and members only).
// Applying it again changes nothing.
func PresetApply(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, PermissionTypeManage); refused != nil {
		return refused
	}
	p := presetOf(r.PathValue("preset"))
	if p == nil {
		return api.Message(404, "")
	}
	in := access.In(ctx)
	added, merged := []string{}, []string{}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, in.OrganizationID); err != nil {
			return err
		}
		if _, err := EnsureSite(ctx, in.OrganizationID); err != nil {
			return err
		}
		existing, err := typesByKey(ctx, in.OrganizationID)
		if err != nil {
			return err
		}
		at := storedTime(now(ctx))
		for _, item := range p.types {
			have := existing[item.key]
			if have == nil {
				name, err := freeTypeName(ctx, in.OrganizationID, item.name, p.name)
				if err != nil {
					return err
				}
				if _, err := db.Exec(ctx, `insert into public.entity_types (organization_id, key, name, top_level, parent_type_keys, member_type_keys, accepts_devices,
					carries_timezone, carries_location, preset_keys, created_by, updated_by, uuid, created_at, updated_at)
					values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, gen_random_uuid(), ?, ?)`,
					in.OrganizationID, item.key, name, item.topLevel, stored(item.parents), stored(item.members), item.devices, item.timezone, item.location,
					stored([]string{p.key}), in.User.ID, in.User.ID, at, at); err != nil {
					return err
				}
				added = append(added, item.key)

				continue
			}
			parents, members := union(have.Parents(), item.parents), union(have.Members(), item.members)
			presetKeys := union(keysOf(have.PresetKeys), []string{p.key})
			grew := !slices.Equal(parents, have.Parents()) || !slices.Equal(members, have.Members())
			if grew || !slices.Equal(presetKeys, keysOf(have.PresetKeys)) {
				if _, err := db.Exec(ctx, `update public.entity_types set parent_type_keys = ?, member_type_keys = ?, preset_keys = ?, updated_by = ?, updated_at = ? where id = ?`,
					stored(parents), stored(members), stored(presetKeys), in.User.ID, at, have.ID); err != nil {
					return err
				}
			}
			if grew {
				merged = append(merged, item.key)
			}
		}
		if len(added) == 0 && len(merged) == 0 {
			return nil
		}
		organization, actor := in.OrganizationID, in.User.ID

		return audit.Record(ctx, audit.Entry{Action: "entity_type.preset_applied", Organization: &organization, Actor: &actor,
			Details: map[string]any{"preset": p.key, "version": PresetVersion, "added": added, "merged": merged}})
	})
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("added", textList(added))
	answer.Set("merged", textList(merged))

	return runtime.JSON(dataOf(answer))
}
