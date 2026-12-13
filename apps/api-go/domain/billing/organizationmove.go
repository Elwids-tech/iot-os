package billing

import (
	"context"
	"net/http"
	"sort"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/support/input"
	"app/support/rules"
)

// An organization moves to another billing account (spec 023, BillingAccounts::move):
// its assignment closes and a new one opens at one instant, its devices count for the
// new account, and readings shared from before a move stop being shared.

// Crossing is an organization the moving one shares devices or a move with, and the
// devices.
type Crossing struct {
	Name    string   `json:"name"`
	Devices []string `json:"devices"`
}

// crossings is Pipes::crossings: the organization's devices on other organizations'
// pipes, by pipe owner; others' devices on its pipes, by their organization; and the
// devices of moves still stopping, by the other side. Names sorted, devices once each.
func crossings(ctx context.Context, organization int64) ([]Crossing, error) {
	rows, err := db.Select[struct {
		Organization string
		Device       string
	}](ctx, `select organization, device from (
		select 1 as part, owner.name as organization, device.name as device, device.name as sort_name, 0 as sort_id
			from public.devices device
			join public.device_discovery_candidates candidate on candidate.id = device.device_discovery_candidate_id
			join public.organizations owner on owner.id = candidate.organization_id
			where device.organization_id = ? and device.lifecycle <> 'archived' and candidate.organization_id <> ?
		union all
		select 2, served.name, device.name, device.name, 0
			from public.devices device
			join public.device_discovery_candidates candidate on candidate.id = device.device_discovery_candidate_id
			join public.organizations served on served.id = device.organization_id
			where device.organization_id <> ? and device.lifecycle <> 'archived' and candidate.organization_id = ?
		union all
		select 3, coalesce(other.name, ''), coalesce(case when move.source_organization_id = ? then predecessor.name else row.name end, ''), '', row.id
			from public.device_moves move
			join public.device_move_devices row on row.device_move_id = move.id
			left join public.devices predecessor on predecessor.id = row.predecessor_device_id
			left join public.organizations other on other.id = case when move.source_organization_id = ?
				then move.target_organization_id else move.source_organization_id end
			where move.status = 'stopping' and (move.source_organization_id = ? or move.target_organization_id = ?)
	) crossing order by part, sort_name, sort_id`, organization, organization, organization, organization, organization, organization, organization, organization)
	if err != nil {
		return nil, err
	}
	byName := map[string][]string{}
	for _, row := range rows {
		byName[row.Organization] = append(byName[row.Organization], row.Device)
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	found := make([]Crossing, len(names))
	for i, name := range names {
		var devices []string
		seen := map[string]bool{}
		for _, device := range byName[name] {
			if !seen[device] {
				seen[device] = true
				devices = append(devices, device)
			}
		}
		found[i] = Crossing{Name: name, Devices: devices}
	}

	return found, nil
}

// MoveOrganization moves an organization to another billing account
// (`v1.admin.organizations.billing-account.update`).
func MoveOrganization(r *web.Request) *web.Response {
	organization, refused := administration.Bound(r)
	if refused != nil {
		return refused
	}
	user, _, refused := administration.PlatformStaff(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{{"confirm_retention", "sometimes|boolean"}, {"billing_account_uuid", "required|uuid"}})
	var target *accountRow
	if text, isText := fields.Values["billing_account_uuid"].(string); isText && !invalid.Has("billing_account_uuid") {
		found, err := accountByUUID(r, text)
		if err != nil {
			return web.Fail(err)
		}
		if found == nil {
			invalid.Add("billing_account_uuid", "The selected billing account uuid is invalid.")
		}
		target = found
	}
	if invalid.Any() {
		return invalid.Response()
	}

	committed := &afterCommit{}
	err := db.Transaction(r, func(ctx context.Context) error {
		ctx = committed.collect(ctx)

		return guardRetention(ctx, []int64{organization.ID}, func() error {
			current, err := db.SelectOne[int64](ctx, `select billing_account_id from public.organizations where id = ? for update`, organization.ID)
			if err != nil {
				return err
			}
			if current == target.ID {
				return nil
			}
			found, err := crossings(ctx, organization.ID)
			if err != nil {
				return err
			}
			if len(found) > 0 {
				return input.Refuse(web.JSON(map[string]any{
					"message": organization.Name + " has devices hosted across organizations of its billing account, or a move in progress. " +
						"Move or archive them before it leaves the account.",
					"hosted_devices": map[string]any{"organizations": found},
				}).WithStatus(http.StatusConflict))
			}
			from, err := db.SelectOne[accountRow](ctx, `select `+accountColumns+` from public.billing_accounts account where account.id = ?`, current)
			if err != nil {
				return err
			}
			at := stampNow(ctx)
			if _, err := db.Exec(ctx, `update public.billing_account_assignments set ended_at = ?, ended_by = ?
				where organization_uuid = ?::uuid and ended_at is null`, at, user.ID, organization.UUID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `insert into public.billing_account_assignments
				(billing_account_id, organization_id, organization_uuid, organization_name, started_at, assigned_by)
				values (?, ?, ?, ?, ?, ?)`, target.ID, organization.ID, organization.UUID, organization.Name, at, user.ID); err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `update public.organizations set billing_account_id = ?, updated_at = ? where id = ?`, target.ID, at, organization.ID); err != nil {
				return err
			}
			left, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organizations where billing_account_id = ? and deleted_at is null)`, from.ID)
			if err != nil {
				return err
			}
			if !left {
				if err := releaseAddresses(ctx, &from, &user.ID, "no_organizations"); err != nil {
					return err
				}
			}
			if _, err := db.Exec(ctx, `update public.device_links set history_stopped_at = ?, history_stopped_by = ?, history_stopped_reason = 'left_account', updated_at = ?
				where history_included and history_stopped_at is null and (source_organization_id = ? or target_organization_id = ?)`,
				at, user.ID, at, organization.ID, organization.ID); err != nil {
				return err
			}
			if err := recheckDeviceLimit(ctx, from.ID); err != nil {
				return err
			}
			if err := recheckDeviceLimit(ctx, target.ID); err != nil {
				return err
			}

			return audit.Record(ctx, audit.Entry{Action: "organization.billing_account_changed", Organization: &organization.ID, Actor: &user.ID,
				SubjectUUID: organization.UUID, Details: map[string]any{
					"from": map[string]any{"uuid": from.UUID, "name": from.Name},
					"to":   map[string]any{"uuid": target.UUID, "name": target.Name},
				}})
		}, "organization_moved", input.Bool(fields.Values["confirm_retention"]))
	})
	switch {
	case input.AnswerOf(err) != nil:
		return input.AnswerOf(err)
	case err != nil:
		return web.Fail(err)
	}
	if err := committed.run(r); err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}
