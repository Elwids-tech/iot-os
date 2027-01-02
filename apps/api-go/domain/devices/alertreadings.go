package devices

import (
	"encoding/json"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
)

// What the rows of an alert list say about a value (spec 056): the reading each alert
// watches, its limit, and the reading's newest value. It is asked for after the list, so a
// runtime that is slow or down holds no list up.

type alertReading struct {
	AlertUUID string        `json:"alert_uuid"`
	Watched   *alertWatched `json:"watched"`
	Reading   *readingNow   `json:"reading"`
}

// alertWatched is the reading that feeds the alert, the nearest when there are several. The
// limit is stated by the rule of an alert's trigger, and only when the newest value can be
// held against it: not over a window.
type alertWatched struct {
	DeviceUUID       string          `json:"device_uuid"`
	ParameterUUID    string          `json:"parameter_uuid"`
	Name             json.RawMessage `json:"name"`
	Unit             json.RawMessage `json:"unit"`
	Precision        json.RawMessage `json:"precision"`
	Limit            json.RawMessage `json:"limit"`
	SustainedSeconds json.RawMessage `json:"sustained_seconds"`
	limited          bool
}

// watchedReading is the one reading a list shows for an alert, nil when it watches none.
func watchedReading(watch alertWatch) *alertWatched {
	if watch.trigger == nil {
		return nil
	}
	listed, _ := watch.trigger.Get("readings")
	readings, _ := listed.(php.List)
	if len(readings) == 0 {
		return nil
	}
	first := readings[0]
	shown := &alertWatched{
		DeviceUUID: rules.String(keyed(first, "device_uuid")), ParameterUUID: rules.String(keyed(first, "parameter_uuid")),
		Name: asJSON(keyed(first, "name")), Unit: asJSON(keyed(first, "unit")), Precision: asJSON(watch.precision[0]),
		Limit: asJSON(nil), SustainedSeconds: asJSON(nil),
	}
	if limit := keyed(watch.trigger, "condition"); limit != nil && keyed(watch.trigger, "window") == nil {
		shown.Limit, shown.SustainedSeconds = asJSON(limit), asJSON(keyed(watch.trigger, "sustained_seconds"))
		shown.limited = true
	}

	return shown
}

// AlertReadings answers GET .../alert-readings: what each alert asked for watches, and the
// newest value of it when one limit decides the alert. An alert of another organization is
// left out, as one that does not exist.
func AlertReadings(r *web.Request) *web.Response {
	in, refused := alertAllowed(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	asked, invalid := readingsAsked(r, "alerts")
	if invalid != nil {
		return invalid
	}
	ctx := r.Context()
	ids, err := db.Select[int64](ctx, `select id from public.automation_alerts where organization_id = ? and uuid in (?) order by id desc`, in.OrganizationID, many(asked))
	if err != nil {
		return web.Fail(err)
	}
	alerts, err := loadAlerts(ctx, ids)
	if err != nil {
		return web.Fail(err)
	}
	watches, err := alertWatches(ctx, in.OrganizationID, alerts)
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]alertReading, len(alerts))
	wanted := []string{}
	for i, alert := range alerts {
		rows[i] = alertReading{AlertUUID: alert.UUID, Watched: watchedReading(watches[i])}
		if rows[i].Watched != nil && rows[i].Watched.limited {
			wanted = append(wanted, rows[i].Watched.DeviceUUID)
		}
	}
	devices, err := devicesOwned(ctx, in.OrganizationID, wanted)
	if err != nil {
		return web.Fail(err)
	}
	readings, available, err := readingsNow(ctx, in.OrganizationUUID, devices)
	if err != nil {
		return web.Fail(err)
	}
	for i, row := range rows {
		if row.Watched == nil || !row.Watched.limited {
			continue
		}
		for _, reading := range readings[row.Watched.DeviceUUID] {
			if rules.String(keyed(reading, "parameter_uuid")) == row.Watched.ParameterUUID {
				now := readingNowOf(reading)
				rows[i].Reading = &now

				break
			}
		}
	}

	return web.JSON(struct {
		Data []alertReading `json:"data"`
		Meta readingsMeta   `json:"meta"`
	}{rows, readingsMeta{available}})
}
