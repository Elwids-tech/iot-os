package dashboards

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"app/support/php"
)

// Panels the platform builds itself, for one who names only a kind, readings and a title
// (spec 045): the colours, bands and other settings are the platform's.

// Palette and Neutral are the portal's own (contracts/dashboards/v1/panel-suggestions.fixture.json).
var Palette = []string{"#3987e5", "#d95926", "#199e70", "#c98500", "#d55181", "#9085e9"}

const (
	NeutralLabel  = "Current"
	NeutralColour = "#64748b"
)

// Reading is a device's reading, by the profile's parameter.
type Reading struct{ Device, Parameter string }

// Build is a panel of these readings, as a dashboard save would keep it, or why there can
// be none. A problem's field is `title`, `sources.0` or the like.
func Build(ctx context.Context, organization int64, kind, title string, readings []Reading, settings *php.Object) (*php.Object, []Problem, error) {
	object := func(pairs ...php.Value) *php.Object {
		out := php.NewObject()
		for i := 0; i+1 < len(pairs); i += 2 {
			out.Set(pairs[i].(string), pairs[i+1])
		}

		return out
	}
	sources := php.List{}
	for i, reading := range readings {
		sources = append(sources, object("device_uuid", strings.ToLower(reading.Device), "parameter_uuid", strings.ToLower(reading.Parameter), "data_type", "number",
			"color", Palette[i%len(Palette)], "base", object("label", NeutralLabel, "color", NeutralColour), "thresholds", php.List{}))
	}
	config := object("sources", sources)
	if settings != nil {
		for _, key := range settings.Keys {
			config.Set(key, settings.Values[key])
		}
	}
	panel := object("id", uuid.NewString(), "schema_version", php.Int(2), "type", kind, "title", title, "description", "", "config", config)
	checked, problems, err := Check(ctx, organization, object("name", "Panel", "widgets", php.List{panel}, "layouts", php.NewObject(),
		"defaults", object("range", object("mode", "relative", "preset", "24h"), "timezone", "browser", "refresh", php.Int(0))), false)
	if err != nil {
		return nil, nil, err
	}
	for i := range problems {
		problems[i].Field = strings.TrimPrefix(strings.TrimPrefix(problems[i].Field, "widgets.0."), "config.")
	}
	if len(problems) > 0 {
		return nil, problems, nil
	}
	widgets, _ := php.ObjectOf(checked.Values["widgets"])
	built, _ := php.ObjectOf(widgets.Values[widgets.Keys[0]])

	return built, nil, nil
}
