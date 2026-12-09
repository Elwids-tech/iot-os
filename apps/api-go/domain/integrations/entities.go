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
