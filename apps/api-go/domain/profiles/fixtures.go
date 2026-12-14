package profiles

import (
	"context"
	"errors"

	"go.laravel.com/db"

	"app/support/php"
	"app/support/rules"
)

// CreateFromDefinition is how the fixture commands (devices:prepare-simulator, the GPS
// use-case seeder) make a profile from a contract definition: the profile, its
// parameters in order, its calculations and their inputs, then PublishDeviceProfile at
// draft revision 1. Calculations name parameters by the definition's UUIDs; the
// parameters get UUIDs of their own. A description, when given, is the profile's. Call
// it inside a transaction. It answers the profile's id.
func CreateFromDefinition(ctx context.Context, organization, actor int64, code, name string, description *string, definition *php.Object) (int64, error) {
	stamp := now(ctx)
	described, _ := php.ObjectOf(definition.Values["profile"])
	if described == nil {
		return 0, errors.New("the definition has no profile")
	}
	profile, err := db.SelectOne[int64](ctx, `insert into public.device_profiles (organization_id, code, name, category, description, created_by, updated_by, uuid, updated_at, created_at)
		values (?, ?, ?, ?, ?, ?, ?, gen_random_uuid(), ?, ?) returning id`,
		organization, code, name, described.Values["category"], description, actor, actor, stamp, stamp)
	if err != nil {
		return 0, err
	}
	parameters := map[string]int64{}
	for index, item := range listValues(definition.Values["parameters"]) {
		parameter, _ := php.ObjectOf(item)
		if parameter == nil {
			continue
		}
		id, err := db.SelectOne[int64](ctx, `insert into public.profile_parameters (device_profile_id, key, label, kind, data_type, format, unit,
				reports_state, accepts_command, validation_logic, display_config, reporting_config, counter_config, sort_order, uuid, updated_at, created_at)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?::jsonb, ?, gen_random_uuid(), ?, ?) returning id`,
			profile, parameter.Values["key"], parameter.Values["label"], parameter.Values["kind"], parameter.Values["data_type"],
			parameter.Values["format"], parameter.Values["unit"], rules.Truthy(parameter.Values["reports_state"]), rules.Truthy(parameter.Values["accepts_command"]),
			storedOrNull(parameter.Values["validation"]), storedOrNull(parameter.Values["display"]), storedOrNull(parameter.Values["reporting"]),
			storedOrNull(parameter.Values["counter"]), index, stamp, stamp)
		if err != nil {
			return 0, err
		}
		parameters[rules.String(parameter.Values["uuid"])] = id
	}
	for _, item := range listValues(definition.Values["calculations"]) {
		calculation, _ := php.ObjectOf(item)
		if calculation == nil {
			continue
		}
		made, err := db.SelectOne[int64](ctx, `insert into public.profile_calculations (device_profile_id, target_profile_parameter_id, engine, expression,
			trigger, failure_policy, uuid, created_at, updated_at) values (?, ?, ?, ?::jsonb, ?, ?, gen_random_uuid(), ?, ?) returning id`,
			profile, parameters[rules.String(calculation.Values["target_parameter_uuid"])], calculation.Values["engine"],
			storedOrNull(calculation.Values["expression"]), calculation.Values["trigger"], calculation.Values["failure_policy"], stamp, stamp)
		if err != nil {
			return 0, err
		}
		for _, entry := range listValues(calculation.Values["inputs"]) {
			input, _ := php.ObjectOf(entry)
			if input == nil {
				continue
			}
			if _, err := db.Exec(ctx, `insert into public.profile_calculation_inputs (profile_calculation_id, profile_parameter_id, alias, created_at, updated_at)
				values (?, ?, ?, ?, ?)`, made, parameters[rules.String(input.Values["parameter_uuid"])], input.Values["alias"], stamp, stamp); err != nil {
				return 0, err
			}
		}
	}
	found, err := db.Select[profileRow](ctx, `select `+profileColumns+` from public.device_profiles where id = ? for update`, profile)
	if err != nil {
		return 0, err
	}
	locked := &found[0]
	if locked.DraftRevision != 1 {
		return 0, conflict()
	}
	if _, err := publishLocked(ctx, locked, actor); err != nil {
		return 0, err
	}

	return profile, nil
}

// storedOrNull is an `array` cast's column: the value as PHP stores it, or null.
func storedOrNull(value php.Value) any {
	if value == nil {
		return nil
	}

	return php.EncodeStored(value, false)
}
