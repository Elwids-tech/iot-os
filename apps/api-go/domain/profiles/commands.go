package profiles

import (
	"context"

	"go.laravel.com/db"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
)

// CommandChange is what a point map's command point asks of its parameter (spec 040
// FR-005): it reports state, accepts commands and shows this display configuration.
type CommandChange struct {
	UUID    string
	Display php.Value
}

// PublishCommands is the write of PointMaps::deviceTypeFor: the person allowed to edit
// and publish device types, the parameters changed as asked in one draft change, and
// that draft published as the device type's next revision. It answers the new
// revision's uuid; a refusal is an error input.AnswerOf reads.
func PublishCommands(ctx context.Context, profile int64, changes []CommandChange) (string, error) {
	for _, permission := range []string{permissionUpdate, permissionPublish} {
		if refused := access.Authorize(ctx, permission); refused != nil {
			return "", input.Refuse(refused)
		}
	}
	actor := access.In(ctx).User.ID
	byUUID := map[string]php.Value{}
	for _, change := range changes {
		byUUID[change.UUID] = change.Display
	}
	var uuid string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		draft, err := mutateProfile(ctx, profile, nil, "parameter.updated", false, func(ctx context.Context, locked *profileRow) (string, error) {
			parameters, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters
				where device_profile_id = ? order by id`, locked.ID)
			if err != nil {
				return "", err
			}
			for i := range parameters {
				parameter := &parameters[i]
				display, wanted := byUUID[parameter.UUID]
				if !wanted {
					continue
				}
				attributes := parameter.attributes()
				fields := php.NewObject()
				for _, key := range []string{"kind", "data_type", "validation_logic", "reporting_config", "counter_config"} {
					fields.Set(key, attributes.Values[key])
				}
				fields.Set("display_config", display)
				if invalid := configurationErrors(fields); invalid.Any() {
					return "", input.Refuse(api.Refused("source.point_map", parameter.Label+": "+invalid.First()))
				}
				values := php.NewObject()
				values.Set("reports_state", true)
				values.Set("accepts_command", true)
				values.Set("display_config", display)
				if err := writeParameterChange(ctx, locked, parameter.UUID, values, false); err != nil {
					return "", err
				}
			}

			return "", nil
		})
		if err != nil {
			return err
		}
		// PublishDeviceProfile::handle of the draft at its own revision.
		locked, err := profileByID(ctx, draft.ID, true)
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
		uuid = view.Values["uuid"].(string)

		return nil
	})

	return uuid, err
}
