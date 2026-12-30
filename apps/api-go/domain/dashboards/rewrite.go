package dashboards

import (
	"context"
	"slices"

	"app/domain/access"
	"app/support/php"
	"app/support/rules"
)

// Rewriting a dashboard's panels onto other devices (spec 031, research R11): the PHP
// application's DashboardRewrite, a pure function of the panels, their layouts and maps
// from old UUIDs to new ones. Device references are panel sources (`config.sources[]`,
// `device_uuid` and `parameter_uuid`), device health devices (`config.devices[]`) and
// map devices (`config.location_device_uuids[]`); a map's geofence and an alert
// panel's automation stay only when mapped, and so do links to other dashboards. Anything unmapped is dropped, a panel left
// with nothing to show is omitted, and both are reported.

// OmittedPanel is a panel a rewrite leaves out, with the devices it named.
type OmittedPanel struct {
	ID, Title string
	Devices   []string
}

// OmittedSource is a device a kept panel no longer shows.
type OmittedSource struct{ Panel, DeviceUUID string }

// OmittedReference is an automation or geofence a kept panel no longer names.
type OmittedReference struct{ Panel, Kind, UUID string }

// Omitted is what a rewrite leaves out.
type Omitted struct {
	Panels     []OmittedPanel
	Sources    []OmittedSource
	References []OmittedReference
}

// Rewritten is DashboardRewrite::rewrite's answer: the panels and layouts it keeps, and
// what it left out.
type Rewritten struct {
	Widgets php.List
	Layouts php.Value
	Omitted Omitted
}

// DevicesOf is DashboardRewrite::devices: the device UUIDs a dashboard's stored panels
// name, each once.
func DevicesOf(widgets php.Value) ([]string, error) { return devicesNamed(widgets) }

// Rewrite is DashboardRewrite::rewrite. devices, parameters and references map old
// UUIDs to new ones; with keepOnly (a copy), a panel naming nothing mapped is left out.
func Rewrite(widgets, layouts php.Value, devices, parameters, references map[string]string, keepOnly bool) (Rewritten, error) {
	out := Rewritten{Widgets: php.List{}}
	all := php.NewObject()
	if widgets != nil {
		var ok bool
		if all, ok = php.ObjectOf(widgets); !ok {
			return out, errNotAnArray
		}
	}
	for _, key := range all.Keys {
		widget, ok := php.ObjectOf(all.Values[key])
		if !ok {
			return out, errNotAnArray
		}
		config := php.NewObject()
		if stored, _ := widget.Get("config"); stored != nil {
			if config, ok = php.ObjectOf(stored); !ok {
				return out, errNotAnArray
			}
		}
		title, _ := widget.Get("title")
		panel := rules.String(title)
		var dropped []string
		var droppedReferences []OmittedReference

		if stored, _ := config.Get("sources"); stored != nil {
			list, ok := php.ObjectOf(stored)
			if !ok {
				return out, errNotAnArray
			}
			sources := php.List{}
			for _, at := range list.Keys {
				source, ok := php.ObjectOf(list.Values[at])
				if !ok {
					return out, errNotAnArray
				}
				device, hasDevice := devices[keyOf(source.Values["device_uuid"])]
				parameter, hasParameter := parameters[keyOf(source.Values["parameter_uuid"])]
				if hasDevice && hasParameter {
					source.Set("device_uuid", device)
					source.Set("parameter_uuid", parameter)
					sources = append(sources, php.Array(source))
				} else {
					dropped = append(dropped, rules.String(source.Values["device_uuid"]))
				}
			}
			config.Set("sources", sources)
		}
		if stored, _ := config.Get("devices"); stored != nil {
			list, ok := php.ObjectOf(stored)
			if !ok {
				return out, errNotAnArray
			}
			entries := php.List{}
			for _, at := range list.Keys {
				entry, ok := php.ObjectOf(list.Values[at])
				if !ok {
					return out, errNotAnArray
				}
				if device, mapped := devices[keyOf(entry.Values["device_uuid"])]; mapped {
					entry.Set("device_uuid", device)
					entries = append(entries, php.Array(entry))
				} else {
					dropped = append(dropped, rules.String(entry.Values["device_uuid"]))
				}
			}
			config.Set("devices", entries)
		}
		if stored, _ := config.Get("location_device_uuids"); stored != nil {
			list, ok := php.ObjectOf(stored)
			if !ok {
				return out, errNotAnArray
			}
			located := php.List{}
			for _, at := range list.Keys {
				if device, mapped := devices[keyOf(list.Values[at])]; mapped {
					located = append(located, device)
				} else {
					dropped = append(dropped, rules.String(list.Values[at]))
				}
			}
			config.Set("location_device_uuids", located)
		}
		for _, field := range [][2]string{{"workflow_uuid", "workflow"}, {"geofence_uuid", "geofence"}} {
			stored, _ := config.Get(field[0])
			if stored == nil {
				continue
			}
			if mapped, found := references[keyOf(stored)]; found {
				config.Set(field[0], mapped)
			} else {
				droppedReferences = append(droppedReferences, OmittedReference{Panel: panel, Kind: field[1], UUID: rules.String(stored)})
				config.Delete(field[0])
			}
		}

		// Other dashboards stay behind unless mapped, and are not worth a report: the panel shows
		// what it did.
		if links := LinksOf(all.Values[key]); len(links) > 0 {
			var kept []string
			for _, uuid := range links {
				if mapped, found := references[uuid]; found {
					kept = append(kept, mapped)
				}
			}
			SetLinks(config, kept)
		}

		counted := func(field string) int {
			list, _ := config.Values[field].(php.List)

			return len(list)
		}
		_, hasWorkflow := config.Get("workflow_uuid")
		mapped := counted("sources") + counted("devices") + counted("location_device_uuids")
		if hasWorkflow {
			mapped++
		}
		var shows bool
		switch kind, _ := widget.Get("type"); kind {
		case "text":
			shows = !keepOnly
		case "alerts":
			shows = hasWorkflow
		case "location":
			shows = counted("location_device_uuids") > 0 || hasWorkflow
		case "device_health":
			shows = counted("devices") > 0
		default:
			shows = counted("sources") > 0
		}
		if !shows || (keepOnly && mapped == 0) {
			original, ok := php.ObjectOf(all.Values[key])
			if !ok {
				return out, errNotAnArray
			}
			named, err := panelDevices(original)
			if err != nil {
				return out, err
			}
			id, _ := widget.Get("id")
			out.Omitted.Panels = append(out.Omitted.Panels, OmittedPanel{ID: rules.String(id), Title: panel, Devices: named})

			continue
		}
		var seen []string
		for _, uuid := range dropped {
			if !slices.Contains(seen, uuid) {
				seen = append(seen, uuid)
				out.Omitted.Sources = append(out.Omitted.Sources, OmittedSource{Panel: panel, DeviceUUID: uuid})
			}
		}
		out.Omitted.References = append(out.Omitted.References, droppedReferences...)
		widget.Set("config", php.Array(config))
		out.Widgets = append(out.Widgets, php.Array(widget))
	}

	omitted := map[string]bool{}
	for _, panel := range out.Omitted.Panels {
		omitted[panel.ID] = true
	}
	breakpoints := php.NewObject()
	if layouts != nil {
		stored, ok := php.ObjectOf(layouts)
		if !ok {
			return out, errNotAnArray
		}
		for _, breakpoint := range stored.Keys {
			items, ok := php.ObjectOf(stored.Values[breakpoint])
			if !ok {
				return out, errNotAnArray
			}
			kept := php.List{}
			for _, at := range items.Keys {
				item, ok := php.ObjectOf(items.Values[at])
				if !ok {
					return out, errNotAnArray
				}
				if !omitted[rules.String(item.Values["i"])] {
					kept = append(kept, items.Values[at])
				}
			}
			breakpoints.Set(breakpoint, kept)
		}
	}
	out.Layouts = php.Array(breakpoints)

	return out, nil
}

// keyOf is a value as PHP uses it for an array key: text as it is, a whole number as its
// digits, a missing value as ”.
func keyOf(value php.Value) string {
	switch value.(type) {
	case string, php.Int, bool:
		return rules.String(value)
	}

	return ""
}

// MayDelete is DashboardAccess::abilities(...)['delete'] for one dashboard of the
// request's organization: Dashboard.view and Dashboard.manage, or its owner's.
func MayDelete(ctx context.Context, in *access.Context, id int64, createdBy *int64, accessValue string) (bool, error) {
	can, err := abilitiesOf(ctx, in, row{ID: id, CreatedBy: createdBy, Access: accessValue})
	if err != nil {
		return false, err
	}

	return can.delete, nil
}

// Snapshot is SaveDashboard::snapshot: the dashboard as it now is kept as a version,
// for a dashboard a device move copied.
func Snapshot(ctx context.Context, id int64) error {
	return snapshot(ctx, id, nil)
}
