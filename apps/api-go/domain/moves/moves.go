// Package moves answers what the PHP application's device moves (spec 031) say about
// the things a page shows: the devices that moved to another organization, and where
// a moved automation went.
package moves

import (
	"context"
	"time"

	"go.laravel.com/db"

	"app/support/api"
	"app/support/php"
)

// Among is MovedDevices::among: of the given device UUIDs, the ones that moved out of
// the organization, each once in the order of the moves, with where it went.
func Among(ctx context.Context, organization int64, uuids []string) (php.Value, error) {
	if len(uuids) == 0 {
		return php.List{}, nil
	}
	links, err := db.Select[struct {
		UUID             string
		Name             string
		OrganizationName *string
		CutoverAt        time.Time
	}](ctx, `
		select predecessor.uuid::text as uuid, predecessor.name, target.name as organization_name, link.cutover_at
		  from public.device_links link
		  join public.devices predecessor on predecessor.id = link.predecessor_device_id
		  left join public.organizations target on target.id = link.target_organization_id
		 where link.source_organization_id = ? and predecessor.organization_id = ? and predecessor.uuid in (?)
		 order by link.id`, organization, organization, db.In(uuids))
	if err != nil {
		return nil, err
	}
	byDevice := php.NewObject()
	for _, link := range links {
		moved := php.NewObject()
		moved.Set("device_uuid", link.UUID)
		moved.Set("name", link.Name)
		var organization php.Value
		if link.OrganizationName != nil {
			organization = *link.OrganizationName
		}
		moved.Set("organization_name", organization)
		moved.Set("cutover_at", api.Stamp(link.CutoverAt))
		byDevice.Set(link.UUID, moved)
	}
	list := php.List{}
	for _, key := range byDevice.Keys {
		list = append(list, byDevice.Values[key])
	}

	return list, nil
}

// AutomationsMovedTo is CarriedItems::movedTo: the name of the organization each of
// the given automations was moved to, by automation id.
func AutomationsMovedTo(ctx context.Context, ids []int64) (map[int64]string, error) {
	found := map[int64]string{}
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := db.Select[struct {
		ID   int64
		Name string
	}](ctx, `
		select item.source_item_id as id, target.name
		  from public.device_move_items item
		  join public.device_moves move on move.id = item.device_move_id
		  join public.organizations target on target.id = move.target_organization_id
		 where item.kind = 'automation' and item.action = 'move' and item.source_item_id in (?)`, db.In(ids))
	if err != nil {
		return nil, err
	}
	// pluck keeps the last name of an automation moved twice.
	for _, row := range rows {
		found[row.ID] = row.Name
	}

	return found, nil
}
