package profiles

import (
	"context"
	"encoding/json"
	"strconv"

	"go.laravel.com/db"

	"app/support/php"
	"app/support/rules"
)

// Copy is a profile version copied into another organization (DeviceProfileCopy): the
// copy's artifact and the map from the source's parameter UUIDs to the copy's.
type Copy struct {
	TargetArtifactID   int64
	TargetArtifactUUID string
	ParameterMap       map[string]string
}

// CopyInto is ProfileCopier::copy inside the caller's transaction, which holds the
// target organization's lock: the version's profile rebuilt in the target from its
// canonical definition and published there (spec 031, research R5). A version copied
// before answers its copy. Every version of one source profile goes to the same target
// profile, which keeps one parameter row, and so one UUID, per key.
func CopyInto(ctx context.Context, artifact, target, actor int64) (*Copy, error) {
	var copied *Copy
	err := db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := db.Select[struct {
			TargetArtifactID int64
			ParameterMap     string
		}](ctx, `select target_artifact_id, parameter_map::text as parameter_map from public.device_profile_copies
			where source_artifact_id = ? and target_organization_id = ? order by id limit 1`, artifact, target)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			copied, err = copyOf(ctx, existing[0].TargetArtifactID, existing[0].ParameterMap)

			return err
		}
		source, err := db.SelectOne[struct {
			DeviceProfileID int64
			Definition      string
		}](ctx, `select device_profile_id, definition::text as definition from public.device_profile_artifacts where id = ?`, artifact)
		if err != nil {
			return err
		}
		decodedDefinition, _ := php.Decode([]byte(source.Definition))
		definition, _ := php.ObjectOf(decodedDefinition)
		if definition == nil {
			definition = php.NewObject()
		}
		header, _ := php.ObjectOf(definition.Values["profile"])
		if header == nil {
			header = php.NewObject()
		}
		origin, err := db.SelectOne[struct {
			ID          int64
			Description *string
			Extensions  *string
		}](ctx, `select id, description, extensions::text as extensions from public.device_profiles where id = ?`, source.DeviceProfileID)
		if err != nil {
			return err
		}
		at := now(ctx)
		name, category := header.Values["name"], header.Values["category"]
		profile, err := copyTarget(ctx, source.DeviceProfileID, target)
		if err != nil {
			return err
		}
		if profile != 0 {
			locked, err := profileByID(ctx, profile, true)
			if err != nil {
				return err
			}
			// DeviceProfile::beginDraft of a published profile.
			if locked.Status == "published" {
				locked.Status = "draft"
				locked.DraftRevision++
			}
			if _, err := db.Exec(ctx, `update public.device_profiles set status = ?, draft_revision = ?, name = ?, category = ?, updated_by = ?, updated_at = ? where id = ?`,
				locked.Status, locked.DraftRevision, rules.String(name), textOf(category), actor, at, profile); err != nil {
				return err
			}
		} else {
			code, err := CopyCode(ctx, CopySource{ArtifactID: artifact, ProfileID: source.DeviceProfileID, DefinitionCode: textPointer(header.Values["code"])}, target)
			if err != nil {
				return err
			}
			if profile, err = db.SelectOne[int64](ctx, `insert into public.device_profiles (organization_id, code, name, category, description, extensions, connectivity_settings,
				created_by, updated_by, uuid, status, revision, draft_revision, created_at, updated_at)
				values (?, ?, ?, ?, ?, ?::jsonb, (select connectivity_settings from public.device_profiles where id = ?), ?, ?, gen_random_uuid(), 'draft', 0, 1, ?, ?) returning id`,
				target, code, rules.String(name), textOf(category), origin.Description, origin.Extensions, origin.ID, actor, actor, at, at); err != nil {
				return err
			}
		}
		parameters, err := rebuild(ctx, profile, origin.ID, definition)
		if err != nil {
			return err
		}
		locked, err := profileByID(ctx, profile, true)
		if err != nil {
			return err
		}
		if locked.Status == "archived" {
			return refusal("Archived profiles cannot be published.")
		}
		if locked.Status == "published" {
			return refusal("There are no unpublished changes.")
		}
		view, err := publishLocked(ctx, locked, actor)
		if err != nil {
			return err
		}
		published, err := db.SelectOne[int64](ctx, `select id from public.device_profile_artifacts where uuid = ?::uuid`, view.Values["uuid"])
		if err != nil {
			return err
		}
		mapped := php.NewObject()
		for _, key := range parameters.Keys {
			mapped.Set(key, parameters.Values[key])
		}
		if _, err := db.Exec(ctx, `insert into public.device_profile_copies (source_profile_id, source_artifact_id, target_organization_id, target_profile_id,
			target_artifact_id, parameter_map, created_at, updated_at) values (?, ?, ?, ?, ?, ?::jsonb, ?, ?)`,
			origin.ID, artifact, target, profile, published, php.EncodeStored(mapped, false), at, at); err != nil {
			return err
		}
		copied = &Copy{TargetArtifactID: published, TargetArtifactUUID: rules.String(view.Values["uuid"]), ParameterMap: map[string]string{}}
		for _, key := range parameters.Keys {
			copied.ParameterMap[key] = rules.String(parameters.Values[key])
		}

		return nil
	})

	return copied, err
}

// copyOf is a copy already made.
func copyOf(ctx context.Context, artifact int64, parameterMap string) (*Copy, error) {
	uuid, err := db.SelectOne[string](ctx, `select uuid::text from public.device_profile_artifacts where id = ?`, artifact)
	if err != nil {
		return nil, err
	}
	copied := &Copy{TargetArtifactID: artifact, TargetArtifactUUID: uuid, ParameterMap: map[string]string{}}
	var mapped map[string]any
	if err := json.Unmarshal([]byte(parameterMap), &mapped); err == nil {
		for key, value := range mapped {
			if text, isText := value.(string); isText {
				copied.ParameterMap[key] = text
			}
		}
	}

	return copied, nil
}

// copyTarget is ProfileCopier::targetProfile: the target profile earlier versions of
// the same source profile were copied into, unless it was archived or deleted since;
// 0 for none.
func copyTarget(ctx context.Context, sourceProfile, target int64) (int64, error) {
	found, err := db.Select[int64](ctx, `select profile.id from public.device_profiles profile
		where profile.id = (select copy.target_profile_id from public.device_profile_copies copy
		                     where copy.source_profile_id = ? and copy.target_organization_id = ? order by copy.id desc limit 1)
		  and profile.deleted_at is null and profile.status <> 'archived'`, sourceProfile, target)
	if err != nil || len(found) == 0 {
		return 0, err
	}

	return found[0], nil
}

// rebuild is ProfileCopier::rebuild: the profile's draft rebuilt from a canonical
// definition, parameters by key and calculations; groups and descriptions are not in
// the definition, so they come from the source profile as it is now. It answers the
// map from the source's parameter UUIDs to the copy's, in the definition's order.
func rebuild(ctx context.Context, profile, origin int64, definition *php.Object) (*php.Object, error) {
	if _, err := db.Exec(ctx, `delete from public.profile_calculations where device_profile_id = ?`, profile); err != nil {
		return nil, err
	}
	listed := listValues(definition.Values["parameters"])
	var uuids []string
	for _, item := range listed {
		parameter, _ := php.ObjectOf(item)
		if parameter != nil {
			uuids = append(uuids, rules.String(parameter.Values["uuid"]))
		}
	}
	sources := map[string]struct {
		Description *string
		GroupCode   *string
	}{}
	if len(uuids) > 0 {
		found, err := db.Select[struct {
			UUID        string
			Description *string
			GroupCode   *string
		}](ctx, `select p.uuid::text as uuid, p.description, g.code as group_code from public.profile_parameters p
			left join public.profile_parameter_groups g on g.id = p.parameter_group_id where p.uuid::text in (?)`, db.In(uuids))
		if err != nil {
			return nil, err
		}
		for _, one := range found {
			sources[one.UUID] = struct {
				Description *string
				GroupCode   *string
			}{one.Description, one.GroupCode}
		}
	}
	groups, err := copyGroups(ctx, profile, origin)
	if err != nil {
		return nil, err
	}
	existingRows, err := db.Select[struct {
		ID   int64
		UUID string
		Key  string
	}](ctx, `select id, uuid::text as uuid, key from public.profile_parameters where device_profile_id = ? order by id`, profile)
	if err != nil {
		return nil, err
	}
	existing := map[string][2]any{}
	for _, row := range existingRows {
		if _, seen := existing[row.Key]; !seen {
			existing[row.Key] = [2]any{row.ID, row.UUID}
		}
	}
	at := now(ctx)
	mapped := php.NewObject()
	var kept []int64
	ids := map[string]int64{}
	for order, item := range listed {
		parameter, _ := php.ObjectOf(item)
		if parameter == nil {
			parameter = php.NewObject()
		}
		uuid := rules.String(parameter.Values["uuid"])
		key := rules.String(parameter.Values["key"])
		source := sources[uuid]
		var group *int64
		if source.GroupCode != nil {
			if id, has := groups[*source.GroupCode]; has {
				group = &id
			}
		}
		values := []any{
			rules.String(parameter.Values["label"]), source.Description, rules.String(parameter.Values["kind"]), rules.String(parameter.Values["data_type"]),
			column("format", parameter.Values["format"]), column("unit", parameter.Values["unit"]),
			truthy(parameter.Values["reports_state"]), truthy(parameter.Values["accepts_command"]),
			column("validation_logic", parameter.Values["validation"]), column("display_config", parameter.Values["display"]),
			column("reporting_config", parameter.Values["reporting"]), column("counter_config", parameter.Values["counter"]),
			column("ingress_conversion", parameter.Values["ingress_conversion"]), group, order, at,
		}
		var id int64
		var made string
		if row, has := existing[key]; has {
			id, made = row[0].(int64), row[1].(string)
			if _, err := db.Exec(ctx, `update public.profile_parameters set label = ?, description = ?, kind = ?, data_type = ?, format = ?, unit = ?,
				reports_state = ?, accepts_command = ?, validation_logic = ?::jsonb, display_config = ?::jsonb, reporting_config = ?::jsonb,
				counter_config = ?::jsonb, ingress_conversion = ?::json, parameter_group_id = ?, sort_order = ?, updated_at = ? where id = ?`,
				append(values, id)...); err != nil {
				return nil, err
			}
		} else {
			row, err := db.SelectOne[struct {
				ID   int64
				UUID string
			}](ctx, `insert into public.profile_parameters (label, description, kind, data_type, format, unit, reports_state, accepts_command,
				validation_logic, display_config, reporting_config, counter_config, ingress_conversion, parameter_group_id, sort_order, updated_at,
				device_profile_id, key, uuid, created_at)
				values (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?::jsonb, ?::json, ?, ?, ?, ?, ?, gen_random_uuid(), ?)
				returning id, uuid::text as uuid`, append(values, profile, key, at)...)
			if err != nil {
				return nil, err
			}
			id, made = row.ID, row.UUID
			existing[key] = [2]any{id, made}
		}
		mapped.Set(uuid, made)
		kept = append(kept, id)
		ids[made] = id
	}
	stale, err := db.Select[int64](ctx, `select id from public.profile_parameters where device_profile_id = ? and not (id = any(?::bigint[]))`, profile, idArray(kept))
	if err != nil {
		return nil, err
	}
	if len(stale) > 0 {
		if _, err := db.Exec(ctx, `delete from public.binding_parameter_mappings where profile_parameter_id in (?)`, db.In(stale)); err != nil {
			return nil, err
		}
		if _, err := db.Exec(ctx, `delete from public.profile_parameters where id in (?)`, db.In(stale)); err != nil {
			return nil, err
		}
	}
	remap := map[string]string{}
	for _, key := range mapped.Keys {
		remap[key] = rules.String(mapped.Values[key])
	}
	for _, item := range listValues(definition.Values["calculations"]) {
		calculation, _ := php.ObjectOf(item)
		if calculation == nil {
			continue
		}
		targetID := ids[remap[rules.String(calculation.Values["target_parameter_uuid"])]]
		created, err := db.SelectOne[int64](ctx, `insert into public.profile_calculations (device_profile_id, target_profile_parameter_id, engine, expression,
			trigger, failure_policy, uuid, created_at, updated_at) values (?, ?, ?, ?::jsonb, ?, ?, gen_random_uuid(), ?, ?) returning id`,
			profile, targetID, rules.String(calculation.Values["engine"]), php.EncodeStored(remapped(calculation.Values["expression"], remap), false),
			rules.String(calculation.Values["trigger"]), rules.String(calculation.Values["failure_policy"]), at, at)
		if err != nil {
			return nil, err
		}
		for _, entry := range listValues(calculation.Values["inputs"]) {
			input, _ := php.ObjectOf(entry)
			if input == nil {
				continue
			}
			if _, err := db.Exec(ctx, `insert into public.profile_calculation_inputs (profile_calculation_id, profile_parameter_id, alias, created_at, updated_at)
				values (?, ?, ?, ?, ?)`, created, ids[remap[rules.String(input.Values["parameter_uuid"])]], rules.String(input.Values["alias"]), at, at); err != nil {
				return nil, err
			}
		}
	}

	return mapped, nil
}

// copyGroups is ProfileCopier::groups: the source profile's groups in the copy, matched
// by code, by id.
func copyGroups(ctx context.Context, profile, origin int64) (map[string]int64, error) {
	rows, err := db.Select[struct {
		ID   int64
		Code string
	}](ctx, `select id, code from public.profile_parameter_groups where device_profile_id = ? order by id`, profile)
	if err != nil {
		return nil, err
	}
	groups := map[string]int64{}
	for _, row := range rows {
		groups[row.Code] = row.ID
	}
	from, err := db.Select[struct {
		Code        string
		Label       string
		Description *string
		SortOrder   int64
	}](ctx, `select code, label, description, sort_order from public.profile_parameter_groups where device_profile_id = ? order by id`, origin)
	if err != nil {
		return nil, err
	}
	at := now(ctx)
	for _, group := range from {
		if id, has := groups[group.Code]; has {
			if _, err := db.Exec(ctx, `update public.profile_parameter_groups set label = ?, description = ?, sort_order = ?, updated_at = ? where id = ?`,
				group.Label, group.Description, group.SortOrder, at, id); err != nil {
				return nil, err
			}

			continue
		}
		id, err := db.SelectOne[int64](ctx, `insert into public.profile_parameter_groups (device_profile_id, code, label, description, sort_order, uuid, created_at, updated_at)
			values (?, ?, ?, ?, ?, gen_random_uuid(), ?, ?) returning id`, profile, group.Code, group.Label, group.Description, group.SortOrder, at, at)
		if err != nil {
			return nil, err
		}
		groups[group.Code] = id
	}

	return groups, nil
}

// remapped is ProfileCopier::remap: every string that is a mapped UUID becomes the copy's.
func remapped(value php.Value, mapping map[string]string) php.Value {
	switch value := value.(type) {
	case string:
		if to, has := mapping[value]; has {
			return to
		}

		return value
	case php.List:
		out := make(php.List, len(value))
		for i, item := range value {
			out[i] = remapped(item, mapping)
		}

		return out
	case *php.Object:
		out := php.NewObject()
		for _, key := range value.Keys {
			out.Set(key, remapped(value.Values[key], mapping))
		}

		return out
	}

	return value
}

// listValues is an array's values in order.
func listValues(value php.Value) []php.Value {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return nil
	}
	values := make([]php.Value, 0, len(object.Keys))
	for _, key := range object.Keys {
		values = append(values, object.Values[key])
	}

	return values
}

// textOf is a value as a nullable text column takes it.
func textOf(value php.Value) any {
	if value == nil {
		return nil
	}

	return rules.String(value)
}

// idArray is ids as a PostgreSQL array literal.
func idArray(ids []int64) string {
	text := "{"
	for i, id := range ids {
		if i > 0 {
			text += ","
		}
		text += strconv.FormatInt(id, 10)
	}

	return text + "}"
}
