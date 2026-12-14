package devicemoves

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/adapters"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/geospatial"
	"app/domain/moves"
	"app/domain/profiles"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// The cutover (MoveCutover, spec 031 FR-007, research R1, R4, R6, R7): one transaction,
// once every predecessor has stopped. It archives each predecessor as moved, creates its
// successor in the target from the predecessor's last applied configuration rewritten
// onto a copy of its profile version, hands over the device-limit place, links the two,
// and ends what does not move. A successor behind a gateway takes the same gateway
// source and activates against its live birth. Dashboards and automations are moved,
// copied, kept or archived as confirmed (CarriedItems).

func init() {
	moves.Continue = Continue
}

// errOPCUAInstalled is a predecessor an OPC UA adapter came to feed while the move
// waited: its redeployment is not in this build (AdapterMoves), so the move fails as a
// cutover that can't complete.
var errOPCUAInstalled = errors.New("a device of the move reports through an OPC UA adapter, which this build does not redeploy")

// lockedMove is a move as the cutover reads it under its lock.
type lockedMove struct {
	ID                   int64
	UUID                 string
	SourceOrganizationID int64
	TargetOrganizationID int64
	BillingAccountID     int64
	MoverID              int64
	Status               string
	IncludeHistory       bool
	TurnsOnAutomations   bool
	ConfirmedAt          time.Time
}

// moveDevice is a row of `device_move_devices`.
type moveDevice struct {
	ID                  int64
	PredecessorDeviceID int64
	Name                string
	Code                string
	WasActive           bool
	ArrivesActive       bool
	State               string
	TargetEntityID      *int64
}

// predecessor is a device of the move as the cutover reads it under its lock.
type predecessor struct {
	ID                           int64
	UUID                         string
	Code                         string
	Name                         string
	Lifecycle                    string
	DeploymentStatus             string
	DeploymentGeneration         int64
	DraftRevision                int64
	AppliedConfigurationUUID     *string
	LastAppliedConfigurationUUID *string
	Draft                        *string
	Definition                   *string
	OrganizationID               int64
	DesiredConfigurationUUID     *string
	CandidateID                  *int64
	ReservedSourceUUID           *string
}

// row is the device as the review reads it.
func (p predecessor) row() deviceRow {
	return deviceRow{ID: p.ID, UUID: p.UUID, Code: p.Code, Name: p.Name, Lifecycle: p.Lifecycle, DeploymentStatus: p.DeploymentStatus,
		DeploymentGeneration: p.DeploymentGeneration, DraftRevision: p.DraftRevision, AppliedConfigurationUUID: p.AppliedConfigurationUUID,
		LastAppliedConfigurationUUID: p.LastAppliedConfigurationUUID, Draft: p.Draft, Definition: p.Definition}
}

// successorRow is a successor as the carried items bind it.
type successorRow struct {
	ID                       int64
	UUID                     string
	DesiredConfigurationUUID *string
	DeploymentGeneration     int64
}

func lockMove(ctx context.Context, id int64) (*lockedMove, error) {
	found, err := db.Select[lockedMove](ctx, `select id, uuid::text as uuid, source_organization_id, target_organization_id, billing_account_id, mover_id,
		status, include_history, turns_on_automations, confirmed_at from public.device_moves where id = ? for update`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// organizationOf is an organization that is not deleted, or nil.
func organizationOf(ctx context.Context, id int64, deleted bool) (*organizationRow, error) {
	where := ` and deleted_at is null`
	if deleted {
		where = ""
	}
	found, err := db.Select[organizationRow](ctx, `select `+organizationColumns+` from public.organizations where id = ?`+where, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// userByID is the person, or nil.
func userByID(ctx context.Context, id int64) (*authentication.User, error) {
	found, err := db.Select[struct {
		ID           int64
		Name         string
		Email        string
		IsSuperAdmin bool
	}](ctx, `select id, name, email, is_super_admin from public.users where id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &authentication.User{ID: found[0].ID, Name: found[0].Name, Email: found[0].Email, IsSuperAdmin: found[0].IsSuperAdmin}, nil
}

// runCutover is MoveCutover::run: it changes nothing unless the move is stopping and
// every device has stopped.
func runCutover(ctx context.Context, id int64) error {
	var stopped []predecessor
	var source *organizationRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		ends, err := db.SelectOne[struct {
			SourceOrganizationID int64
			TargetOrganizationID int64
		}](ctx, `select source_organization_id, target_organization_id from public.device_moves where id = ?`, id)
		if err != nil {
			return err
		}
		if err := lockOrganizations(ctx, ends.SourceOrganizationID, ends.TargetOrganizationID); err != nil {
			return err
		}
		move, err := lockMove(ctx, id)
		if err != nil || move == nil {
			return err
		}
		rows, err := db.Select[moveDevice](ctx, `select id, predecessor_device_id, name, code, was_active, arrives_active, state, target_entity_id
			from public.device_move_devices where device_move_id = ? order by id`, move.ID)
		if err != nil {
			return err
		}
		if move.Status != "stopping" || slices.ContainsFunc(rows, func(row moveDevice) bool { return row.State != "waiting" && row.State != "stopped" }) {
			return nil
		}
		if source, err = organizationOf(ctx, move.SourceOrganizationID, false); err != nil {
			return err
		}
		target, err := organizationOf(ctx, move.TargetOrganizationID, false)
		if err != nil {
			return err
		}
		user, err := userByID(ctx, move.MoverID)
		if err != nil {
			return err
		}
		var mover *person
		if user != nil {
			if mover, err = personOf(ctx, user); err != nil {
				return err
			}
		}
		var ids []int64
		for _, row := range rows {
			ids = append(ids, row.PredecessorDeviceID)
		}
		locked, err := db.Select[predecessor](ctx, `select d.id, d.uuid::text as uuid, d.code, d.name, d.lifecycle, d.deployment_status, d.deployment_generation,
			d.draft_revision, d.applied_configuration_uuid::text as applied_configuration_uuid,
			d.last_applied_configuration_uuid::text as last_applied_configuration_uuid, d.draft::text as draft, c.definition::text as definition,
			d.organization_id, d.desired_configuration_uuid::text as desired_configuration_uuid, d.device_discovery_candidate_id as candidate_id,
			d.reserved_source_uuid::text as reserved_source_uuid
			from public.devices d left join public.device_configurations c on c.uuid = d.last_applied_configuration_uuid
			where d.id in (?) order by d.id for update of d`, db.In(ids))
		if err != nil {
			return err
		}
		byID := map[int64]predecessor{}
		for _, device := range locked {
			byID[device.ID] = device
		}
		reason, err := cutoverRefusal(ctx, move, source, target, mover, rows, byID, locked)
		if err != nil {
			return err
		}
		if reason != "" {
			return failMove(ctx, move.ID, reason)
		}
		copies := map[int64]*profiles.Copy{}
		for _, device := range locked {
			artifact, err := sourceArtifact(ctx, device, source.ID)
			if err != nil {
				return err
			}
			if artifact != 0 && copies[artifact] == nil {
				if copies[artifact], err = profiles.CopyInto(ctx, artifact, target.ID, user.ID); err != nil {
					return err
				}
			}
		}
		activate := mover.can(target.ID, authorization.DeviceActivate)
		at := date.Now(ctx).UTC().Truncate(time.Second)
		successors := map[string]successorRow{}
		var order []string
		var redeploy []int64
		for _, row := range rows {
			device := byID[row.PredecessorDeviceID]
			successor, adapter, err := makeSuccessor(ctx, row, device, target, user.ID, copies, row.ArrivesActive && activate)
			if err != nil {
				return err
			}
			if adapter != nil {
				redeploy = append(redeploy, *adapter)
			}
			if _, err := db.Exec(ctx, `insert into public.device_links (uuid, predecessor_device_id, successor_device_id, source_organization_id, target_organization_id,
				device_move_id, cutover_at, history_included, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				uuid.NewString(), device.ID, successor.ID, source.ID, target.ID, move.ID, at, move.IncludeHistory, at, at); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `update public.device_move_devices set successor_device_id = ?, state = 'moved', outstanding_key = null, updated_at = ? where id = ?`,
				successor.ID, at, row.ID); err != nil {
				return err
			}
			successors[device.UUID] = *successor
			order = append(order, device.UUID)
			if err := audit.Record(ctx, audit.Entry{Action: "device.moved_out", Organization: &source.ID, Actor: &user.ID,
				Subject: &audit.Subject{Type: php.Device, ID: device.ID, UUID: device.UUID, Name: device.Name},
				Details: map[string]any{"target": target.Name, "move_uuid": move.UUID}}); err != nil {
				return err
			}
			if err := audit.Record(ctx, audit.Entry{Action: "device.moved_in", Organization: &target.ID, Actor: &user.ID,
				Subject: &audit.Subject{Type: php.Device, ID: successor.ID, UUID: successor.UUID, Name: row.Name},
				Details: map[string]any{"source": source.Name, "move_uuid": move.UUID}}); err != nil {
				return err
			}
			stopped = append(stopped, device)
		}
		parameters := map[string]string{}
		for _, device := range locked {
			artifact, err := sourceArtifact(ctx, device, source.ID)
			if err != nil {
				return err
			}
			if copied := copies[artifact]; copied != nil {
				for from, to := range copied.ParameterMap {
					parameters[from] = to
				}
			}
		}
		if err := applyItems(ctx, move, source, target, user, mover, successors, order, parameters); err != nil {
			return err
		}
		if err := endAlerts(ctx, move, source.ID, ids); err != nil {
			return err
		}
		for _, device := range locked {
			if err := geospatial.RemoveDevice(ctx, source.ID, device.ID, device.UUID, &user.ID); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.device_moves set status = 'completed', cutover_at = ?, finished_at = ?, updated_at = ? where id = ?`,
			at, at, at, move.ID); err != nil {
			return err
		}
		subject := &audit.Subject{Type: moveClass, ID: move.ID, UUID: move.UUID}
		if err := audit.Record(ctx, audit.Entry{Action: "device_move.completed", Organization: &source.ID, Actor: &user.ID, Subject: subject,
			Details: map[string]any{"target": target.Name, "devices": len(rows)}}); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{Action: "device_move.completed", Organization: &target.ID, Actor: &user.ID, Subject: subject,
			Details: map[string]any{"source": source.Name, "devices": len(rows)}}); err != nil {
			return err
		}

		return db.AfterCommit(ctx, func(ctx context.Context) error {
			if err := adapters.RedeployOnce(ctx, redeploy, user.ID); err != nil {
				return err
			}
			stopCaptures(ctx, source, stopped)

			return nil
		})
	})

	return err
}

// cutoverRefusal is MoveCutover::refusal: why the cutover can't go ahead, or "".
func cutoverRefusal(ctx context.Context, move *lockedMove, source, target *organizationRow, mover *person, rows []moveDevice,
	byID map[int64]predecessor, locked []predecessor) (string, error) {
	if source == nil || target == nil {
		return "The organizations are no longer in one billing account.", nil
	}
	same, err := devices.SameBillingAccount(ctx, source.ID, target.ID)
	if err != nil {
		return "", err
	}
	if !same || source.BillingAccountID == nil || *source.BillingAccountID != move.BillingAccountID {
		return "The organizations are no longer in one billing account.", nil
	}
	if mover == nil || !mover.can(source.ID, authorization.DeviceMove) || !mover.can(target.ID, authorization.DeviceMove) {
		return "The person who moved the devices can no longer move devices between " + source.Name + " and " + target.Name + ".", nil
	}
	for _, row := range rows {
		device := byID[row.PredecessorDeviceID]
		if device.Lifecycle == "archived" || device.AppliedConfigurationUUID != nil || device.DesiredConfigurationUUID != nil || device.DeploymentStatus == "pending" {
			return device.Name + " changed in " + source.Name + " while the move waited.", nil
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.devices where organization_id = ? and code = ?)`, target.ID, row.Code)
		if err != nil {
			return "", err
		}
		if taken {
			return "The code " + row.Code + " was taken in " + target.Name + " while the move waited.", nil
		}
	}
	var uuids []string
	for _, device := range locked {
		uuids = append(uuids, device.UUID)
	}

	return itemsRefusal(ctx, move, source, target, mover, uuids)
}

// sourceArtifact is MoveCutover::artifact: the profile version of the source the
// predecessor's successor starts from, or 0.
func sourceArtifact(ctx context.Context, device predecessor, source int64) (int64, error) {
	base, err := baseDraft(device.row())
	if err != nil || base == nil {
		return 0, err
	}
	found, err := db.Select[int64](ctx, `select a.id from public.device_profile_artifacts a
		join public.device_profiles profile on profile.id = a.device_profile_id and profile.deleted_at is null and profile.organization_id = ?
		where a.uuid::text = ? order by a.id limit 1`, source, rules.String(base.Values["artifact_uuid"]))
	if err != nil || len(found) == 0 {
		return 0, err
	}

	return found[0], nil
}

// makeSuccessor is MoveCutover::successor: the predecessor archived as moved and its
// successor created in the target, placed where the mover chose, holding the place
// the predecessor held, and activated when it arrives active and has a draft.
func makeSuccessor(ctx context.Context, row moveDevice, device predecessor, target *organizationRow, mover int64,
	copies map[int64]*profiles.Copy, activate bool) (*successorRow, *int64, error) {
	base, err := baseDraft(device.row())
	if err != nil {
		return nil, nil, err
	}
	artifact, err := sourceArtifact(ctx, device, device.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	var draft *string
	if copied := copies[artifact]; base != nil && copied != nil {
		made := php.NewObject()
		made.Set("artifact_uuid", copied.TargetArtifactUUID)
		made.Set("candidate_uuid", base.Values["candidate_uuid"])
		made.Set("birth_revision", base.Values["birth_revision"])
		mappings := php.List{}
		for _, item := range listOf(base.Values["mappings"]) {
			mapping, _ := php.ObjectOf(item)
			if mapping == nil {
				mapping = php.NewObject()
			}
			// `['parameter_uuid' => ...] + $mapping`: the key first, the rest as they were.
			remapped := php.NewObject()
			parameter := mapping.Values["parameter_uuid"]
			if to, has := copied.ParameterMap[rules.String(parameter)]; has && parameter != nil {
				parameter = to
			}
			remapped.Set("parameter_uuid", parameter)
			for _, key := range mapping.Keys {
				if key != "parameter_uuid" {
					remapped.Set(key, mapping.Values[key])
				}
			}
			mappings = append(mappings, remapped)
		}
		made.Set("mappings", mappings)
		text := php.EncodeStored(made, false)
		draft = &text
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	// DeviceInstallation::end: the predecessor's installation on an adapter source ends as moved.
	ended, err := db.Select[struct {
		ID          int64
		CandidateID int64
	}](ctx, `select id, device_adapter_candidate_id as candidate_id from public.device_installations where device_id = ? and ended_at is null limit 1 for update`, device.ID)
	if err != nil {
		return nil, nil, err
	}
	if len(ended) > 0 {
		if _, err := db.Exec(ctx, `update public.device_installations set ended_at = ?, ended_reason = 'moved', updated_at = ? where id = ?`, now.Format(time.DateTime), now.Format(time.DateTime), ended[0].ID); err != nil {
			return nil, nil, err
		}
	}
	// A gateway source stays with its owner, who can onboard it again once no device holds it.
	if _, err := db.Exec(ctx, `update public.device_onboardings set released_at = ?, updated_at = ? where device_id = ? and released_at is null`,
		now.Format(time.DateTime), now.Format(time.DateTime), device.ID); err != nil {
		return nil, nil, err
	}
	if _, err := db.Exec(ctx, `update public.devices set lifecycle = 'archived', reserved_source_uuid = null, draft_revision = draft_revision + 1,
		updated_by = ?, updated_at = ? where id = ?`, mover, now, device.ID); err != nil {
		return nil, nil, err
	}
	// Its place ends here and stays its anchor; nothing of the source's hierarchy travels (spec 009, R7).
	if err := devices.MovedOutPlacement(ctx, device.ID, device.OrganizationID, mover); err != nil {
		return nil, nil, err
	}
	successor, err := db.SelectOne[successorRow](ctx, `insert into public.devices (uuid, organization_id, name, code, serial_number, description, tags,
		custom_attributes, device_discovery_candidate_id, reserved_source_uuid, draft, created_by, updated_by, created_at, updated_at)
		select ?, ?, ?, ?, serial_number, description, tags, custom_attributes, ?, ?::uuid, ?::jsonb, ?, ?, ?, ? from public.devices where id = ?
		returning id, uuid::text as uuid, desired_configuration_uuid::text as desired_configuration_uuid, deployment_generation`,
		uuid.NewString(), target.ID, row.Name, row.Code, device.CandidateID, device.ReservedSourceUUID, draft, mover, mover, now, now, device.ID)
	if err != nil {
		return nil, nil, err
	}
	if row.TargetEntityID != nil {
		if err := devices.PlaceMoved(ctx, successor.ID, target.ID, *row.TargetEntityID, mover); err != nil {
			return nil, nil, err
		}
	}
	// AdapterService::install: the successor takes the same adapter source, its
	// installation the adapter's organization's and stamped with its running revision.
	var adapter *int64
	if len(ended) > 0 {
		source, err := db.SelectOne[struct {
			AdapterID      int64
			OrganizationID int64
			Applied        *string
			SourceDeviceID string
		}](ctx, `select a.id as adapter_id, a.organization_id, a.applied_revision_uuid::text as applied, c.source_device_id
			from public.device_adapter_candidates c join public.device_adapters a on a.id = c.device_adapter_id where c.id = ?`, ended[0].CandidateID)
		if err != nil {
			return nil, nil, err
		}
		opcua, err := adapters.RedeploysOPCUA(ctx, source.AdapterID)
		if err != nil {
			return nil, nil, err
		}
		if opcua {
			return nil, nil, errOPCUAInstalled
		}
		if _, err := db.Exec(ctx, `insert into public.device_installations (uuid, organization_id, device_id, device_adapter_candidate_id, adapter_revision_uuid,
			manufacturer_serial, started_at, keeps_last_readings, created_by, created_at, updated_at) values (?, ?, ?, ?, ?::uuid, ?, ?, false, ?, ?, ?)`,
			uuid.NewString(), source.OrganizationID, successor.ID, ended[0].CandidateID, source.Applied, source.SourceDeviceID, now, mover, now, now); err != nil {
			return nil, nil, err
		}
		adapter = &source.AdapterID
	}
	if err := devices.TransferPlace(ctx, device.ID, successor.ID); err != nil {
		return nil, nil, err
	}
	if activate && draft != nil {
		// Its draft stays, so a member of the target activates it later (research R6).
		refused, err := devices.ActivateForMove(ctx, successor.ID, 1, mover)
		if err != nil {
			return nil, nil, err
		}
		if refused != nil {
			if err := devices.SetDiagnostic(ctx, successor.ID, *refused); err != nil {
				return nil, nil, err
			}
			if err := devices.ReleasePlace(ctx, successor.ID, target.ID); err != nil {
				return nil, nil, err
			}
		}
	} else if err := devices.ReleasePlace(ctx, successor.ID, target.ID); err != nil {
		return nil, nil, err
	}

	fresh, err := db.SelectOne[successorRow](ctx, `select id, uuid::text as uuid, desired_configuration_uuid::text as desired_configuration_uuid,
		deployment_generation from public.devices where id = ?`, successor.ID)

	return &fresh, adapter, err
}

// endAlerts is MoveCutover::endAlerts: the predecessors' open alerts end as
// `device_moved`, and the connectivity alerts their stop ended as `device_deactivated`
// during the move are relabelled (research R7). A gateway alert that still lists a
// device staying behind the gateway stays open.
func endAlerts(ctx context.Context, move *lockedMove, source int64, ids []int64) error {
	ending := `(a.subject_device_id in (?) or (exists (select 1 from public.automation_alert_devices ad join public.devices d on d.id = ad.device_id
		where ad.automation_alert_id = a.id and d.id in (?))
		and (a.kind != 'gateway_offline' or not exists (select 1 from public.automation_alert_devices ad join public.devices d on d.id = ad.device_id
		where ad.automation_alert_id = a.id and d.id not in (?)))))`
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.automation_alerts a set cleared_at = ?, stopped_reason = 'device_moved', updated_at = ?
		where a.organization_id = ? and a.cleared_at is null and `+ending, now, now, source, db.In(ids), db.In(ids), db.In(ids)); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.automation_alerts a set stopped_reason = 'device_moved', updated_at = ?
		where a.organization_id = ? and a.stopped_reason = 'device_deactivated' and a.cleared_at >= ? and `+ending,
		now, source, move.ConfirmedAt, db.In(ids), db.In(ids), db.In(ids))

	return err
}

// stopCaptures is MoveCutover::stopCaptures: the source's running captures of the
// moved devices or their sources are stopped. Best effort: a capture the runtime does
// not stop expires within ten minutes.
func stopCaptures(ctx context.Context, source *organizationRow, moved []predecessor) {
	if source == nil || len(moved) == 0 {
		return
	}
	var uuids, sources []string
	for _, device := range moved {
		uuids = append(uuids, device.UUID)
		if device.CandidateID != nil {
			found, err := db.Select[string](ctx, `select g.uuid::text || '/' || c.source_device_id from public.device_discovery_candidates c
				join public.sparkplug_gateways g on g.id = c.sparkplug_gateway_id where c.id = ?`, *device.CandidateID)
			if err == nil && len(found) > 0 {
				sources = append(sources, found[0])
			}
		}
	}
	organization := source.UUID
	answer, refused, err := runtime.Get(ctx, "/internal/telemetry/captures", []runtime.Param{{Name: "organization_uuid", Value: &organization}})
	if err != nil || refused != nil {
		slog.InfoContext(ctx, "Captures of moved devices were left to expire.", "organization_uuid", organization)

		return
	}
	for _, item := range listOf(lookup(answer, "data")) {
		capture, _ := php.ObjectOf(item)
		if capture == nil {
			continue
		}
		scope := capture.Values["scope"]
		gateway := lookup(scope, "source_device_id")
		named := slices.Contains(uuids, rules.String(lookup(scope, "device_uuid"))) ||
			(gateway != nil && slices.Contains(sources, rules.String(lookup(scope, "gateway_uuid"))+"/"+rules.String(gateway)))
		if named && !rules.Truthy(capture.Values["stopped"]) {
			body := php.NewObject()
			body.Set("organization_uuid", organization)
			body.Set("action", "stop")
			if _, refused, err := runtime.Post(ctx, "/internal/telemetry/captures/"+url.PathEscape(rules.String(capture.Values["id"])), body); err != nil || refused != nil {
				slog.InfoContext(ctx, "Captures of moved devices were left to expire.", "organization_uuid", organization)

				return
			}
		}
	}
}
