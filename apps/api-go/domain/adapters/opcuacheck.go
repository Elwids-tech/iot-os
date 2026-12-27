package adapters

import (
	"context"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// An OPC UA data source tested (spec 038 US3, spec 040): PointMaps::check, the review
// check of a revision's point map. The adapter manager finds and reads every point once;
// the organization's point limit and the connection's write sign-in add their problems.

// pointConnection is PointMaps::connection: the organization's connection a source
// names, or the field error asking for one.
func pointConnection(ctx context.Context, organization int64, uuid string) (*connectionRow, *web.Response, error) {
	refused := api.Refused("source.connection_uuid", "Choose a connection to the server.")
	if !api.IsUUID(uuid) {
		return nil, refused, nil
	}
	found, err := connectionsWhere(ctx, `c.organization_id = ? and c.uuid = ?::uuid limit 1`, organization, uuid)
	if err != nil || len(found) == 0 {
		return nil, refused, err
	}

	return &found[0], nil, nil
}

// pointCount is PointMaps::pointCount: each piece of equipment's readings less those it
// is missing.
func pointCount(pointMap php.Value) int64 {
	readings := int64(len(list(get(pointMap, "readings"))))
	var count int64
	for _, equipment := range list(get(pointMap, "equipment")) {
		count += readings - int64(len(list(get(equipment, "missing"))))
	}

	return count
}

// mapCommands is the keys of PointMaps::commands: the readings marked as commands.
func mapCommands(pointMap php.Value) []string {
	var keys []string
	seen := map[string]bool{}
	for _, reading := range list(get(pointMap, "readings")) {
		command := get(reading, "command")
		if _, isList := command.(php.List); !isList {
			if _, isObject := command.(*php.Object); !isObject {
				continue
			}
		}
		key := text(get(reading, "key"))
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}

	return keys
}

// pointLimit is PointMaps::limit: the organization's point limit with this map in place
// of the data source's own. Only revisions that run take from it.
func pointLimit(ctx context.Context, organization int64, pointMap php.Value, adapter int64) (*php.Object, error) {
	definitions, err := db.Select[string](ctx, `select r.definition::text from public.device_adapter_revisions r
		where r.uuid in (select a.applied_revision_uuid from public.device_adapters a where a.organization_id = ? and a.id <> ?
			and a.adapter_connection_id is not null and a.applied_revision_uuid is not null)`, organization, adapter)
	if err != nil {
		return nil, err
	}
	var used int64
	for i := range definitions {
		source := get(decoded(&definitions[i]), "source")
		if text(get(source, "type")) == "opcua" {
			used += pointCount(or(get(source, "point_map"), php.List{}))
		}
	}
	max := int64(settings.From(ctx).OPCUAPoints)
	adding := pointCount(pointMap)
	limit := php.NewObject()
	limit.Set("max", php.Int(max))
	limit.Set("used", php.Int(used))
	limit.Set("adding", php.Int(adding))
	limit.Set("over", php.Int(maxInt(0, used+adding-max)))

	return limit, nil
}

func maxInt(a, b int64) int64 {
	if a > b {
		return a
	}

	return b
}

// checkPointMap is PointMaps::check: the manager's review of the map, with the limit,
// the commands a connection without a write sign-in cannot send, and those the device type
// `definition` labels with another state's name.
func checkPointMap(ctx context.Context, organization, adapter int64, definition, source php.Value) (php.Value, *web.Response, error) {
	connection, refused, err := pointConnection(ctx, organization, text(get(source, "connection_uuid")))
	if refused != nil || err != nil {
		return nil, refused, err
	}
	pointMap := get(source, "point_map")
	extra := php.NewObject()
	extra.Set("point_map", pointMap)
	result, refused, err := callConnection(ctx, connection, "/opcua/check", extra)
	if refused != nil || err != nil {
		return nil, refused, err
	}
	limit, err := pointLimit(ctx, organization, pointMap, adapter)
	if err != nil {
		return nil, nil, err
	}
	problems := append(php.List{}, list(get(result, "problems"))...)
	problem := func(key php.Value, message string) {
		row := php.NewObject()
		row.Set("source_id", nil)
		row.Set("key", key)
		row.Set("problem", message)
		problems = append(problems, row)
	}
	added := 0
	if over := int64(limit.Values["over"].(php.Int)); over > 0 {
		noun := "points"
		if over == 1 {
			noun = "point"
		}
		problem(nil, strconv.FormatInt(over, 10)+" "+noun+" over this organization's limit of "+strconv.FormatInt(int64(limit.Values["max"].(php.Int)), 10)+".")
		added++
	}
	if connection.WriteIdentity == nil {
		for _, key := range mapCommands(pointMap) {
			problem(key, "This reading is marked as a command, but the connection "+connection.Name+" has no write sign-in. Give the connection one, or leave the reading read only.")
			added++
		}
	}
	mislabelled := mislabelledCommands(definition, pointMap, result)
	problems = append(problems, mislabelled...)
	added += len(mislabelled)
	out := spread(result)
	out.Set("problems", problems)
	out.Set("limit", limit)
	out.Set("valid", rules.Truthy(get(result, "valid")) && added == 0)

	return out, nil, nil
}
