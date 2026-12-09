package entities

import (
	"context"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/integrations"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// chosenParent is EntityController::parent: an entity of the organization, archived or
// not, or none for the top level.
func chosenParent(ctx context.Context, organization int64, uuid php.Value, field string) (*Entity, error) {
	if uuid == nil {
		return nil, nil
	}
	parent, err := entityWhere(ctx, `e.organization_id = ? and e.uuid = ?`, organization, rules.String(uuid))
	if err != nil {
		return nil, err
	}
	if parent == nil {
		return nil, refused(field, "Choose an entity of this organization.")
	}

	return parent, nil
}

// MoveImpact answers `GET .../entities/{entity}/move-impact`: what moving the entity
// under `parent` would change, for the confirmation people see first.
func MoveImpact(r *web.Request) *web.Response {
	ctx := r.Context()
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionView); refused != nil {
		return refused
	}
	fields := queryFields(r, "parent")
	if invalid := rules.Validate(fields, [][2]string{{"parent", "sometimes|nullable|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	uuid, _ := fields.Get("parent")
	parent, err := chosenParent(ctx, entity.OrganizationID, uuid, "parent")
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	impact, err := moveImpact(ctx, entity, parent)
	if err != nil {
		return web.Fail(err)
	}

	return runtime.JSON(dataOf(impact))
}

// moveImpact is EntityTree::impact.
func moveImpact(ctx context.Context, entity, parent *Entity) (*php.Object, error) {
	branch, err := db.Select[int64](ctx, `select descendant_id from public.entity_closure where ancestor_id = ?`, entity.ID)
	if err != nil {
		return nil, err
	}
	inBranch := map[int64]bool{}
	for _, id := range branch {
		inBranch[id] = true
	}
	type device struct {
		EntityID int64  `db:"entity_id"`
		SiteID   *int64 `db:"site_id"`
	}
	devices, err := db.Select[device](ctx, `select entity_id, site_id from public.devices
		where entity_id in (select descendant_id from public.entity_closure where ancestor_id = ?) and lifecycle <> 'archived' order by id`, entity.ID)
	if err != nil {
		return nil, err
	}
	// A device keeps its site when that site is inside the branch; otherwise it takes the new parent's.
	var newSite int64
	if parent != nil {
		sites, err := db.Select[int64](ctx, `select x.id from public.entity_closure c join public.entities x on x.id = c.ancestor_id
			join public.entity_types t on t.id = x.entity_type_id where c.descendant_id = ? and t.key = 'site' order by c.depth limit 1`, parent.ID)
		if err != nil {
			return nil, err
		}
		if len(sites) > 0 {
			newSite = sites[0]
		}
	}
	changing := 0
	for _, d := range devices {
		var site int64
		if d.SiteID != nil {
			site = *d.SiteID
		}
		if (d.SiteID == nil || !inBranch[site]) && site != newSite {
			changing++
		}
	}
	// A device keeps its zone when a zone is set inside the branch at or above it.
	zoned := map[int64]bool{}
	if len(devices) > 0 {
		found, err := db.Select[int64](ctx, `select distinct c.descendant_id from public.entity_closure c join public.entities x on x.id = c.ancestor_id
			where c.descendant_id in (select entity_id from public.devices where entity_id in (select descendant_id from public.entity_closure where ancestor_id = ?) and lifecycle <> 'archived')
			and c.ancestor_id in (select descendant_id from public.entity_closure where ancestor_id = ?) and x.timezone is not null`, entity.ID, entity.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range found {
			zoned[id] = true
		}
	}
	zoneOf := func(at *Entity) (string, error) {
		if at != nil {
			return effectiveTimezone(ctx, at)
		}
		zones, err := db.Select[*string](ctx, `select timezone from public.organizations where id = ?`, entity.OrganizationID)
		if err != nil || len(zones) == 0 || zones[0] == nil {
			return "UTC", err
		}

		return *zones[0], nil
	}
	var oldParent *Entity
	if entity.ParentID != nil {
		if oldParent, err = entityWhere(ctx, `e.id = ?`, *entity.ParentID); err != nil {
			return nil, err
		}
	}
	oldZone, err := zoneOf(oldParent)
	if err != nil {
		return nil, err
	}
	newZone, err := zoneOf(parent)
	if err != nil {
		return nil, err
	}
	zoneChanges := 0
	if oldZone != newZone {
		for _, d := range devices {
			if !zoned[d.EntityID] {
				zoneChanges++
			}
		}
	}
	anchors := make([]int64, 0, len(devices))
	for _, d := range devices {
		anchors = append(anchors, d.EntityID)
	}
	var newParent *int64
	if parent != nil {
		newParent = &parent.ID
	}
	applications, err := integrations.MoveChanges(ctx, entity.OrganizationID, entity.ID, entity.ParentID, newParent, anchors)
	if err != nil {
		return nil, err
	}
	impact := php.NewObject()
	impact.Set("entities", php.Int(int64(len(branch))))
	impact.Set("devices", php.Int(int64(len(devices))))
	impact.Set("devices_changing_site", php.Int(int64(changing)))
	impact.Set("devices_changing_timezone", php.Int(int64(zoneChanges)))
	impact.Set("applications", applications)

	return impact, nil
}

// Move answers `POST .../entities/{entity}/move`: the entity and its branch under
// `parent_uuid`, or to the top level when it is null.
func Move(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"parent_uuid", "present|nullable|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	uuid, _ := fields.Get("parent_uuid")
	in := access.In(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		chosen, err := chosenParent(ctx, bound.OrganizationID, uuid, "parent_uuid")
		if err != nil {
			return err
		}
		if err := lockTree(ctx, bound.OrganizationID); err != nil {
			return err
		}
		b, err := freshEntity(ctx, bound.ID)
		if err != nil {
			return err
		}
		var parent *Entity
		if chosen != nil {
			if parent, err = entityWhere(ctx, `e.id = ?`, chosen.ID); err != nil {
				return err
			}
		}
		if b.ArchivedAt != nil {
			return refused("parent_uuid", "Restore this entity before moving it.")
		}
		if parent != nil && parent.ArchivedAt != nil {
			return refused("parent_uuid", "The new parent is archived.")
		}
		var newParent *int64
		if parent != nil {
			newParent = &parent.ID
		}
		if sameParent(newParent, b.ParentID) {
			return nil
		}
		if parent != nil {
			if below, err := exists(ctx, `select 1 from public.entity_closure where ancestor_id = ? and descendant_id = ?`, b.ID, parent.ID); err != nil {
				return err
			} else if below {
				return refused("parent_uuid", "An entity cannot move under itself or one of its descendants.")
			}
		}
		if err := checkPlacement(ctx, b.t, parent, "parent_uuid"); err != nil {
			return err
		}
		var depth int64
		if parent != nil {
			depth = parent.Depth + 1
		}
		below, err := db.SelectOne[int64](ctx, `select coalesce(max(depth), 0) from public.entity_closure where ancestor_id = ?`, b.ID)
		if err != nil {
			return err
		}
		if err := checkDepth(depth+below, "parent_uuid"); err != nil {
			return err
		}
		if err := checkSibling(ctx, b.OrganizationID, newParent, b.PathName, &b.ID, "path_name"); err != nil {
			return err
		}
		// Detach the branch from its old ancestors, then attach it under the new parent's.
		if _, err := db.Exec(ctx, `delete from public.entity_closure where descendant_id in (select descendant_id from public.entity_closure where ancestor_id = ?)
			and ancestor_id not in (select descendant_id from public.entity_closure where ancestor_id = ?)`, b.ID, b.ID); err != nil {
			return err
		}
		if parent != nil {
			if _, err := db.Exec(ctx, `insert into public.entity_closure (ancestor_id, descendant_id, depth) select above.ancestor_id, below.descendant_id, above.depth + below.depth + 1
				from public.entity_closure above cross join public.entity_closure below where above.descendant_id = ? and below.ancestor_id = ?`, parent.ID, b.ID); err != nil {
				return err
			}
		}
		at := storedTime(now(ctx))
		if _, err := db.Exec(ctx, `update public.entities set parent_id = ?, updated_by = ?, updated_at = ? where id = ?`, newParent, in.User.ID, at, b.ID); err != nil {
			return err
		}
		if err := rewriteBranch(ctx, b.Entity, joined(parent, b.PathName), b.PathName, depth-b.Depth); err != nil {
			return err
		}
		if err := refreshSites(ctx, b.Entity); err != nil {
			return err
		}
		if err := change(ctx, b.Entity, "moved", map[string]any{"old_parent_id": b.ParentID, "new_parent_id": newParent}); err != nil {
			return err
		}
		after, err := entityWhere(ctx, `e.id = ?`, b.ID)
		if err != nil {
			return err
		}

		return logEntity(ctx, "entity.moved", after, map[string]any{"from": b.Path, "to": after.Path},
			map[string]any{"path": after.Path}, map[string]any{"path": b.Path})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return entityAnswer(ctx, bound.ID, http.StatusOK)
}

func sameParent(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}
