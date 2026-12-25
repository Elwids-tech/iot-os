package thresholds

import (
	"context"
	"encoding/json"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/devices"
	"app/support/php"
)

// What the assistant reads and saves (spec 048, story 8). It reads through Watching and
// saves a person's approval through Prepare and Store, so a proposal is held to the same
// rules as the editor.

// Current is a set as it stands. A reading without one has revision 0 and no definition.
type Current struct {
	Revision   int
	Definition json.RawMessage
}

// Reading is one reading of a profile that can take thresholds.
type Reading struct {
	ParameterUUID, Key, Label, Kind string
	Unit                            *string
	// Options are the values an on/off or choice reading can take, when the profile lists them.
	Options []string
	// Profile is the profile's set, Device the override of the device asked about.
	Profile, Device Current
	// Overrides is how many devices have a set of their own.
	Overrides int
}

// Watched is a profile's thresholds, and one of its devices' when one was asked about.
type Watched struct {
	ProfileUUID, ProfileName string
	// Devices is how many devices run the profile: a set of the profile applies to each
	// that has none of its own.
	Devices                int
	DeviceUUID, DeviceName string
	Readings               []Reading
}

// runningProfile is the devices of an organization that run, or last ran, a profile.
const runningProfile = `select count(*) from public.devices d
	  join public.device_configurations c on c.uuid = coalesce(d.applied_configuration_uuid, d.last_applied_configuration_uuid) and c.device_id = d.id
	  join public.device_profile_artifacts a on a.id = c.device_profile_artifact_id
	 where d.organization_id = ? and a.device_profile_id = ?`

// Watching reads the thresholds of a profile, or of a device and its profile. It is nil
// when the organization has no such profile or device, or the device runs no profile.
func Watching(ctx context.Context, organization int64, profileUUID, deviceUUID string) (*Watched, error) {
	var override *device
	var found *profile
	var err error
	if deviceUUID != "" {
		if override, err = deviceOf(ctx, organization, deviceUUID); err != nil || override == nil || override.ProfileID == nil {
			return nil, err
		}
		rows, err := db.Select[profile](ctx, `select id, uuid::text as uuid, name from public.device_profiles
			where id = ? and organization_id = ? and deleted_at is null`, *override.ProfileID, organization)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		found = &rows[0]
		if profileUUID != "" && !strings.EqualFold(profileUUID, found.UUID) {
			return nil, nil
		}
	} else if found, err = profileOf(ctx, organization, profileUUID); err != nil || found == nil {
		return nil, err
	}
	watched := &Watched{ProfileUUID: found.UUID, ProfileName: found.Name}
	if override != nil {
		watched.DeviceUUID, watched.DeviceName = override.UUID, override.Name
	}
	if watched.Devices, err = db.SelectOne[int](ctx, runningProfile, organization, found.ID); err != nil {
		return nil, err
	}
	parameters, err := db.Select[struct {
		UUID, Key, Label, Kind, DataType string
		Unit                             *string
		ValidationLogic                  *string
	}](ctx, `select uuid::text as uuid, key, label, kind, data_type, unit, validation_logic::text as validation_logic
		from public.profile_parameters where device_profile_id = ? order by sort_order, key`, found.ID)
	if err != nil {
		return nil, err
	}
	stored, err := db.Select[struct {
		ParameterUUID, Definition string
		DeviceID                  *int64
		Revision                  int
	}](ctx, `select parameter_uuid::text as parameter_uuid, definition::text as definition, device_id, revision
		from public.threshold_sets where organization_id = ? and device_profile_id = ?`, organization, found.ID)
	if err != nil {
		return nil, err
	}
	for _, each := range parameters {
		kind := kindOf(each.Kind, each.DataType)
		if kind == "" {
			continue
		}
		reading := Reading{ParameterUUID: each.UUID, Key: each.Key, Label: each.Label, Kind: kind, Unit: each.Unit,
			Options: parameter{DataType: each.DataType, ValidationLogic: each.ValidationLogic}.options()}
		for _, set := range stored {
			if set.ParameterUUID != each.UUID {
				continue
			}
			current := Current{Revision: set.Revision, Definition: json.RawMessage(set.Definition)}
			switch {
			case set.DeviceID == nil:
				reading.Profile = current
			default:
				reading.Overrides++
				if override != nil && *set.DeviceID == override.ID {
					reading.Device = current
				}
			}
		}
		watched.Readings = append(watched.Readings, reading)
	}

	return watched, nil
}

// Change is one set as it is to be: of a profile's reading, or of one device's override.
type Change struct {
	ProfileUUID, ParameterUUID, DeviceUUID string
	Definition                             php.Value
}

// Prepared is a change that passed the rules of a save.
type Prepared struct {
	// Definition has a key on every row.
	Definition *Definition
	found      *profile
	about      parameter
	override   *device
	wanted     setValues
}

// Prepare holds a change to the rules of a save. The answer is what a save would be
// refused with.
func Prepare(ctx context.Context, organization int64, change Change) (*Prepared, *web.Response, error) {
	found, about, override, wanted, refused, err := subjectOf(ctx, organization, change.ProfileUUID, change.ParameterUUID, change.DeviceUUID)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	checked := subject{kind: wanted.kind, options: about.options()}
	if wanted.kind == KindCounter {
		if checked.retentionDays, err = devices.RetentionDays(ctx, organization); err != nil {
			return nil, nil, err
		}
	}
	definition, invalid := parse(change.Definition, checked)
	if invalid.Any() {
		return nil, invalid.Response(), nil
	}
	wanted.definition = definition

	return &Prepared{Definition: definition, found: found, about: about, override: override, wanted: wanted}, nil, nil
}

// Store saves a prepared change made from this revision, inside the caller's transaction.
// Who is told, and whether of clearing, stays as it was: a proposal does not set them.
func Store(ctx context.Context, in *access.Context, prepared *Prepared, revision int) error {
	wanted := prepared.wanted
	kept, err := db.Select[struct {
		Recipients    string
		NotifyOnClear bool
	}](ctx, `select recipients::text as recipients, notify_on_clear from public.threshold_sets
		where organization_id = ? and parameter_uuid = ?::uuid and device_id is not distinct from ?`,
		in.OrganizationID, wanted.parameterUUID, wanted.deviceID)
	if err != nil {
		return err
	}
	wanted.recipients, wanted.notifyOnClear = []int64{}, true
	if len(kept) > 0 {
		if err := json.Unmarshal([]byte(kept[0].Recipients), &wanted.recipients); err != nil {
			return err
		}
		wanted.notifyOnClear = kept[0].NotifyOnClear
	}
	_, err = store(ctx, in, wanted, revision, func(previous *stored) audit.Entry {
		return savedEntry(in, prepared.found, prepared.about, prepared.override, wanted, previous)
	})

	return err
}
