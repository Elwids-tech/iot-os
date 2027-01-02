// Package placements places, moves or takes many devices out of the hierarchy at once,
// from the Devices list and from a place's page. One request reviews the change and
// another makes it; both answer in the same words.
package placements

import (
	"context"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/entities"
	"app/domain/integrations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

var written = [][2]string{
	{"entity_uuid", "present|nullable|uuid"},
	{"device_uuids", "required|array|min:1|max:" + strconv.Itoa(devices.PlaceManyLimit)},
	{"device_uuids.*", "required|uuid|distinct"},
}

// request is what both operations are asked: the devices, and where they go, nil for
// out of the hierarchy.
type request struct {
	devices []string
	place   *devices.PlaceTo
}

// read checks who asks and what for.
func read(r *web.Request) (*request, *web.Response) {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(ctx, entities.PermissionManage); refused != nil {
		return nil, refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, written); invalid.Any() {
		worded := &api.Invalid{}
		invalid.EachMessage(func(field, message string) {
			if field == "device_uuids" && strings.Contains(message, "more than") {
				message = "Place at most " + strconv.Itoa(devices.PlaceManyLimit) + " devices at a time."
			}
			worded.Add(field, message)
		})

		return nil, worded.Response()
	}
	asked := &request{}
	if listed, ok := php.ObjectOf(fields.Values["device_uuids"]); ok {
		for _, key := range listed.Keys {
			asked.devices = append(asked.devices, rules.String(listed.Values[key]))
		}
	}
	if uuid := fields.Values["entity_uuid"]; uuid != nil {
		place, err := devices.PlaceOf(ctx, access.In(ctx).OrganizationID, rules.String(uuid))
		if err != nil {
			return nil, web.Fail(err)
		}
		if place == nil {
			return nil, api.Refused("entity_uuid", "Choose a place in this organization.")
		}
		asked.place = place
	}

	return asked, nil
}

// planned plans the change and describes it.
func planned(ctx context.Context, asked *request, lock bool) (*devices.PlacementPlan, *php.Object, error) {
	organization := access.In(ctx).OrganizationID
	if asked.place != nil {
		// A place archived or retyped since is refused as it stands now.
		place, err := devices.PlaceOf(ctx, organization, asked.place.UUID)
		if err != nil {
			return nil, nil, err
		}
		if place == nil {
			return nil, nil, input.Refuse(api.Refused("entity_uuid", "Choose a place in this organization."))
		}
		if reason := place.Refusal(); reason != "" {
			return nil, nil, input.Refuse(api.Refused("entity_uuid", reason))
		}
		asked.place = place
	}
	plan, err := devices.PlanPlacements(ctx, organization, asked.devices, asked.place, entities.SuggestPathName, lock)
	if err != nil {
		return nil, nil, err
	}
	if plan == nil {
		return nil, nil, input.Refuse(api.Refused("device_uuids", "Choose devices of this organization."))
	}
	view, err := viewOf(ctx, organization, plan)

	return plan, view, err
}

// Review answers POST .../device-placements/review: what placing the devices there, or
// taking them out, would do. It changes nothing.
func Review(r *web.Request) *web.Response {
	asked, refused := read(r)
	if refused != nil {
		return refused
	}
	_, view, err := planned(r.Context(), asked, false)
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return answerOf(view)
}

// Store answers POST .../device-placements: the devices placed there, or taken out, all
// or none. A device that cannot be is refused by name.
func Store(r *web.Request) *web.Response {
	asked, refused := read(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	var view *php.Object
	err := db.Transaction(ctx, func(ctx context.Context) error {
		plan, described, err := planned(ctx, asked, true)
		if err != nil {
			return err
		}
		for _, device := range plan.Devices {
			if device.Outcome == devices.PlacementRefused {
				return input.Refuse(api.Refused("device_uuids", device.Name+": "+device.Reason))
			}
		}
		view = described

		return devices.ApplyPlacements(ctx, in.OrganizationID, plan, in.User.ID)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return answerOf(view)
}

func answerOf(view *php.Object) *web.Response {
	answer := php.NewObject()
	answer.Set("data", view)

	return runtime.JSON(answer)
}

// viewOf is a plan as both operations answer it.
func viewOf(ctx context.Context, organization int64, plan *devices.PlacementPlan) (*php.Object, error) {
	view := php.NewObject()
	view.Set("entity", nil)
	var to *int64
	if plan.Place != nil {
		place := php.NewObject()
		place.Set("uuid", plan.Place.UUID)
		place.Set("name", plan.Place.Name)
		place.Set("path", plan.Place.Path)
		view.Set("entity", place)
		to = &plan.Place.ID
	}
	for _, outcome := range []string{devices.PlacementPlaced, devices.PlacementMoved, devices.PlacementRemoved, devices.PlacementUnchanged} {
		view.Set(outcome, php.Int(int64(plan.Count(outcome))))
	}
	view.Set("devices_changing_site", php.Int(int64(plan.ChangingSite)))
	view.Set("devices_changing_timezone", php.Int(int64(plan.ChangingTimezone)))
	view.Set("timezone", plan.Timezone)
	renamed, refused := php.List{}, php.List{}
	var from []*int64
	for _, device := range plan.Devices {
		if device.Moves() {
			from = append(from, device.FromID)
		}
		if device.Renamed == "" && device.Outcome != devices.PlacementRefused {
			continue
		}
		one := php.NewObject()
		one.Set("uuid", device.UUID)
		one.Set("name", device.Name)
		if device.Outcome == devices.PlacementRefused {
			one.Set("reason", device.Reason)
			refused = append(refused, one)
		} else {
			one.Set("example", device.Renamed)
			renamed = append(renamed, one)
		}
	}
	view.Set("renamed", renamed)
	view.Set("refused", refused)
	applications, err := integrations.PlacementChanges(ctx, organization, from, to)
	if err != nil {
		return nil, err
	}
	view.Set("applications", applications)

	return view, nil
}
