package integrations

import (
	"context"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/audit"
	"app/support/php"
)

// PlacedPoint is a point at an entity as EntityPoints::at reports it: the device it
// belongs to, its name there and whether it holds the name.
type PlacedPoint struct {
	Entity, Device int64
	Name, State    string
}

// PointsAt is EntityPoints::at for the hierarchy's own checks.
func PointsAt(ctx context.Context, entities []int64) ([]PlacedPoint, error) {
	found, err := pointsAt(ctx, entities)
	if err != nil {
		return nil, err
	}
	points := make([]PlacedPoint, 0, len(found))
	for _, p := range found {
		points = append(points, PlacedPoint{Entity: p.entity, Device: p.device, Name: p.name, State: p.state})
	}

	return points, nil
}

// EntityArchived is ApplicationGrants::entityArchived: an application whose scope named
// the entity loses it, its tokens and its webhooks' pending deliveries, and says why.
func EntityArchived(ctx context.Context, organization int64, uuid, name string, site bool) error {
	type scoped struct {
		ID            int64
		UUID          string
		Revision      int64
		GrantRevision int64
		Scope         string `db:"entity_uuids"`
	}
	applications, err := db.Select[scoped](ctx, `select id, uuid::text as uuid, revision, grant_revision, entity_uuids::text as entity_uuids
		from public.integration_applications where organization_id = ? and entity_uuids is not null order by id for update`, organization)
	if err != nil {
		return err
	}
	actor := access.In(ctx).User.ID
	for _, application := range applications {
		decoded, _ := php.Decode([]byte(application.Scope))
		scope := texts(nil)
		named := false
		for _, item := range itemsOf(decoded) {
			text, isText := item.(string)
			if isText && text == uuid {
				named = true

				continue
			}
			scope = append(scope, item)
		}
		if !named {
			continue
		}
		if _, err := db.Exec(ctx, `update public.integration_applications set entity_uuids = ?, revision = ?, grant_revision = ?, updated_at = ? where id = ?`,
			php.EncodeStored(scope, false), application.Revision+1, application.GrantRevision+1, now(ctx), application.ID); err != nil {
			return err
		}
		if err := deleteTokens(ctx, application.ID); err != nil {
			return err
		}
		reason, details := "Application grants changed: a granted entity was archived.",
			map[string]any{"reason": "entity_archived", "entity_uuid": uuid, "entity_name": name, "entity_uuids": plain(scope)}
		if site {
			reason = "Application grants changed: a granted site was deleted."
			details = map[string]any{"reason": "site_deleted", "site_uuid": uuid, "site_name": name, "entity_uuids": plain(scope)}
		}
		if err := cancelWebhooks(ctx, application.ID, reason); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{Action: "application.grants_updated", Organization: &organization, Actor: &actor,
			SubjectUUID: application.UUID, Details: details}); err != nil {
			return err
		}
	}

	return nil
}

// MoveChanges is ApplicationGrants::moveChanges: the applications that gain or lose
// devices when an entity's branch moves from one parent to another. devices are the
// anchors of the branch's active devices, one for each device.
func MoveChanges(ctx context.Context, organization, entity int64, oldParent, newParent *int64, devices []int64) (php.List, error) {
	result := php.List{}
	if len(devices) == 0 || sameParent(oldParent, newParent) {
		return result, nil
	}
	ids := func(query string, args ...any) (map[int64]bool, error) {
		found, err := db.Select[int64](ctx, query, args...)
		set := map[int64]bool{}
		for _, id := range found {
			set[id] = true
		}

		return set, err
	}
	branch, err := ids(`select descendant_id from public.entity_closure where ancestor_id = ?`, entity)
	if err != nil {
		return nil, err
	}
	above := func(id *int64) (map[int64]bool, error) {
		if id == nil {
			return map[int64]bool{}, nil
		}

		return ids(`select ancestor_id from public.entity_closure where descendant_id = ?`, *id)
	}
	oldAbove, err := above(oldParent)
	if err != nil {
		return nil, err
	}
	newAbove, err := above(newParent)
	if err != nil {
		return nil, err
	}
	// Each device's ancestors inside the branch.
	inBranch := map[int64]map[int64]bool{}
	for _, anchor := range devices {
		if _, done := inBranch[anchor]; done {
			continue
		}
		set, err := ids(`select ancestor_id from public.entity_closure where descendant_id = ?`, anchor)
		if err != nil {
			return nil, err
		}
		inBranch[anchor] = map[int64]bool{}
		for id := range set {
			if branch[id] {
				inBranch[anchor][id] = true
			}
		}
	}
	type row struct {
		UUID    string
		Name    string
		Devices string `db:"device_uuids"`
		Scope   string `db:"entity_uuids"`
	}
	applications, err := db.Select[row](ctx, `select uuid::text as uuid, name, device_uuids::text as device_uuids, entity_uuids::text as entity_uuids
		from public.integration_applications where organization_id = ? and revoked_at is null and entity_uuids is not null order by name`, organization)
	if err != nil {
		return nil, err
	}
	meets := func(a, b map[int64]bool) bool {
		for id := range a {
			if b[id] {
				return true
			}
		}

		return false
	}
	for _, application := range applications {
		scope, _ := php.Decode([]byte(application.Scope))
		listed, _ := php.Decode([]byte(application.Devices))
		if len(itemsOf(scope)) == 0 || len(itemsOf(listed)) > 0 {
			continue
		}
		query, args := scopedQuery(&Application{OrganizationID: organization, EntityUUIDs: textsOf(scope)})
		scoped, err := ids(query, args...)
		if err != nil {
			return nil, err
		}
		before, after := meets(scoped, oldAbove), meets(scoped, newAbove)
		if before == after {
			continue
		}
		moving := int64(0)
		for _, anchor := range devices {
			if !meets(scoped, inBranch[anchor]) {
				moving++
			}
		}
		if moving == 0 {
			continue
		}
		change := php.NewObject()
		change.Set("uuid", application.UUID)
		change.Set("name", application.Name)
		change.Set("gains", php.Int(map[bool]int64{true: moving}[after]))
		change.Set("loses", php.Int(map[bool]int64{true: moving}[before]))
		result = append(result, change)
	}

	return result, nil
}

// PlacementChanges is the applications that gain or lose devices when devices go to the
// entity, or nowhere for nil. from is where each device is now, nil for nowhere.
func PlacementChanges(ctx context.Context, organization int64, from []*int64, to *int64) (php.List, error) {
	result := php.List{}
	applications, err := db.Select[struct {
		UUID    string
		Name    string
		Devices string `db:"device_uuids"`
		Scope   string `db:"entity_uuids"`
	}](ctx, `select uuid::text as uuid, name, device_uuids::text as device_uuids, entity_uuids::text as entity_uuids
		from public.integration_applications where organization_id = ? and revoked_at is null and entity_uuids is not null order by name`, organization)
	if err != nil || len(from) == 0 {
		return result, err
	}
	for _, application := range applications {
		scope, _ := php.Decode([]byte(application.Scope))
		listed, _ := php.Decode([]byte(application.Devices))
		if len(itemsOf(scope)) == 0 || len(itemsOf(listed)) > 0 {
			continue
		}
		query, args := branchQuery(&Application{OrganizationID: organization, EntityUUIDs: textsOf(scope)})
		scoped, err := db.Select[int64](ctx, query, args...)
		if err != nil {
			return nil, err
		}
		covered := map[int64]bool{}
		for _, id := range scoped {
			covered[id] = true
		}
		after := to != nil && covered[*to]
		var gains, loses int64
		for _, place := range from {
			before := place != nil && covered[*place]
			if after && !before {
				gains++
			}
			if before && !after {
				loses++
			}
		}
		if gains+loses == 0 {
			continue
		}
		change := php.NewObject()
		change.Set("uuid", application.UUID)
		change.Set("name", application.Name)
		change.Set("gains", php.Int(gains))
		change.Set("loses", php.Int(loses))
		result = append(result, change)
	}

	return result, nil
}

func sameParent(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}
