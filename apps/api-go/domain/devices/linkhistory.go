package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// stopOnly is the controller's own message for `enabled.declined`.
const stopOnly = "Sharing can only be stopped. It can’t be turned back on."

// StopLinkHistory answers POST .../devices/{device}/link/history: the readings from
// before a move stop being shared with the organization the device moved to, once
// (spec 031; DeviceLinkController::history). It answers the device's link.
func StopLinkHistory(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := in.InThisOrganization(); refused != nil {
		return refused
	}
	if refused := access.Authorize(ctx, authorization.DeviceMove); refused != nil {
		return refused
	}
	if invalid := rules.Validate(input.JSON(r), [][2]string{{"enabled", "required|boolean|declined"}}); invalid.Any() {
		worded := &api.Invalid{}
		invalid.EachMessage(func(field, message string) {
			if message == "The enabled field must be declined." {
				message = stopOnly
			}
			worded.Add(field, message)
		})

		return worded.Response()
	}
	device := in.Device.ID
	linked, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_links where predecessor_device_id = ?)`, device)
	if err != nil {
		return web.Fail(err)
	}
	if !linked {
		return api.Message(http.StatusNotFound, "")
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		links, err := db.Select[struct {
			ID                   int64
			SuccessorDeviceID    int64
			TargetOrganizationID int64
			HistoryIncluded      bool
			HistoryStoppedAt     *time.Time
		}](ctx, `select id, successor_device_id, target_organization_id, history_included, history_stopped_at
			from public.device_links where predecessor_device_id = ? order by id limit 1 for update`, device)
		if err != nil {
			return err
		}
		if len(links) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model [App\\Domain\\Devices\\Models\\DeviceLink]."))
		}
		link := links[0]
		if !link.HistoryIncluded {
			return refuse(api.Message(http.StatusConflict, "The readings from before the move aren’t shared."))
		}
		if link.HistoryStoppedAt != nil {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.device_links set history_stopped_at = ?, history_stopped_by = ?, history_stopped_reason = 'stopped', updated_at = ?
			where id = ?`, date.Now(ctx), in.User.ID, date.Now(ctx), link.ID); err != nil {
			return err
		}
		targets, err := db.Select[struct {
			Name    string
			Trashed bool
		}](ctx, `select name, deleted_at is not null as trashed from public.organizations where id = ?`, link.TargetOrganizationID)
		if err != nil {
			return err
		}
		var targetName any
		if len(targets) > 0 {
			targetName = targets[0].Name
		}
		self, err := linkedDevice(ctx, device)
		if err != nil {
			return err
		}
		source := in.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device_link.history_stopped", Organization: &source, Actor: &in.User.ID,
			Subject: self, Details: map[string]any{"target": targetName}}); err != nil {
			return err
		}
		if len(targets) == 0 || targets[0].Trashed {
			return nil
		}
		successor, err := linkedDevice(ctx, link.SuccessorDeviceID)
		if err != nil {
			return err
		}
		target := link.TargetOrganizationID

		return audit.Record(ctx, audit.Entry{Action: "device_link.history_stopped", Organization: &target, Actor: &in.User.ID,
			Subject: successor, Details: map[string]any{"source": in.OrganizationName}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	view, err := linkView(ctx, device)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": view})
}

// linkedDevice is `Device::find($id)` as an activity's subject: nil when it is gone.
func linkedDevice(ctx context.Context, id int64) (*audit.Subject, error) {
	found, err := db.Select[struct {
		UUID string
		Name string
	}](ctx, `select uuid::text as uuid, name from public.devices where id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &audit.Subject{Type: php.Device, ID: id, UUID: found[0].UUID, Name: found[0].Name}, nil
}

// linkView is DeviceView::link: where the device moved to, or else where it moved from,
// with the other organization's name (a deleted one's too); nil when it never moved.
func linkView(ctx context.Context, device int64) (*Link, error) {
	for _, to := range []bool{true, false} {
		column, other, direction := "successor_device_id", "source_organization_id", "moved_from"
		if to {
			column, other, direction = "predecessor_device_id", "target_organization_id", "moved_to"
		}
		links, err := db.Select[struct {
			OrganizationName     *string
			CutoverAt            time.Time
			HistoryIncluded      bool
			HistoryStoppedAt     *time.Time
			HistoryStoppedReason *string
		}](ctx, `select (select name from public.organizations where id = link.`+other+`) as organization_name,
			link.cutover_at, link.history_included, link.history_stopped_at, link.history_stopped_reason
			from public.device_links link where link.`+column+` = ? order by link.id limit 1`, device)
		if err != nil {
			return nil, err
		}
		if len(links) == 0 {
			continue
		}
		link := links[0]

		return &Link{Direction: direction, OrganizationName: link.OrganizationName, CutoverAt: api.Stamp(link.CutoverAt),
			History: History{Included: link.HistoryIncluded, StoppedAt: api.StampOrNull(link.HistoryStoppedAt), StoppedReason: link.HistoryStoppedReason}}, nil
	}

	return nil, nil
}
