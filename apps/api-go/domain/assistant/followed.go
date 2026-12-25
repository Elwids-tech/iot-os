package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"app/support/php"

	"app/domain/dashboards"
	"app/domain/thresholds"
	"app/support/rules"
)

// A reading's thresholds as a panel follows them (spec 048): what the portal does for a
// panel a person makes, done for one the assistant makes, changes or reads.

// followed are the thresholds in force for readings, in the unit each reading has now.
type followed map[dashboards.Reading]followedReading

type followedReading struct {
	kind       string
	definition thresholds.Definition
}

// fits is whether a panel of this kind draws these thresholds.
func (f followedReading) fits(kind string) bool {
	switch kind {
	case "status", "gauge", "timeseries", "table":
		return f.kind == thresholds.KindNumeric
	case "state_history":
		return f.kind == thresholds.KindValues
	}

	return false
}

// followedBy are the thresholds that apply to the readings of these sources.
func followedBy(ctx context.Context, organization int64, sources php.List) (followed, error) {
	uuids := []string{}
	for _, source := range sources {
		if device := readingOf(source).Device; device != "" && !slices.Contains(uuids, device) {
			uuids = append(uuids, device)
		}
	}
	found := followed{}
	if len(uuids) == 0 {
		return found, nil
	}
	devices, err := thresholds.Applying(ctx, organization, uuids)
	if err != nil {
		return nil, err
	}
	for _, device := range devices {
		for _, one := range device.Thresholds {
			// Ranges written in another unit than the reading now has would mislead.
			if one.UnitChanged {
				continue
			}
			var definition thresholds.Definition
			if err := json.Unmarshal(one.Definition, &definition); err != nil {
				return nil, err
			}
			found[dashboards.Reading{Device: strings.ToLower(device.DeviceUUID), Parameter: strings.ToLower(one.ParameterUUID)}] = followedReading{one.Kind, definition}
		}
	}

	return found, nil
}

// follows is whether a panel's source takes its ranges from its reading.
func follows(source php.Value) bool { return rules.Truthy(lookup(source, "follow_thresholds")) }

var levelTones = map[string]string{"normal": "good", "warning": "warning", "critical": "critical"}

// drawn is a source as its panel draws it: one that follows its reading has the reading's
// ranges, in this panel's colours.
func (f followed) drawn(source php.Value) php.Value {
	own, isObject := php.ObjectOf(source)
	if !isObject || !follows(own) {
		return source
	}
	chosen := map[string]string{}
	for _, one := range values(own.Values["range_colors"]) {
		chosen[rules.String(lookup(one, "key"))] = rules.String(lookup(one, "color"))
	}
	colour := func(key, color, level string) string {
		if picked := chosen[key]; picked != "" {
			return picked
		}
		if color != "" {
			return color
		}
		hex, _ := dashboards.Colour(levelTones[level])

		return hex
	}
	out := php.NewObject()
	for _, key := range own.Keys {
		out.Set(key, own.Values[key])
	}
	applies := f[readingOf(own)]
	ranges := slices.Clone(applies.definition.Ranges)
	slices.SortStableFunc(ranges, func(a, b thresholds.Range) int {
		switch {
		case a.From == nil:
			return -1
		case b.From == nil:
			return 1
		case *a.From < *b.From:
			return -1
		case *a.From > *b.From:
			return 1
		}

		return 0
	})
	base, listed := object("label", dashboards.NeutralLabel, "color", dashboards.NeutralColour), php.List{}
	for _, one := range ranges {
		if one.From == nil {
			base = object("label", one.Label, "color", colour(one.Key, one.Color, one.Level))

			continue
		}
		var from php.Value = php.Float(*one.From)
		if whole := int64(*one.From); float64(whole) == *one.From {
			from = php.Int(whole)
		}
		listed = append(listed, object("value", from, "label", one.Label, "color", colour(one.Key, one.Color, one.Level)))
	}
	out.Set("base", base)
	out.Set("thresholds", listed)
	if len(applies.definition.Values) > 0 {
		states := php.List{}
		for _, one := range applies.definition.Values {
			var value php.Value = one.Value
			if rules.String(own.Values["data_type"]) == "boolean" {
				value = one.Value == "true"
			}
			states = append(states, object("value", value, "color", colour(one.Value, one.Color, one.Level)))
		}
		out.Set("state_colors", states)
	}

	return out
}

// follow has a source take its ranges from its reading; unfollow leaves it the ones it
// was drawing, as its own.
func follow(source *php.Object) {
	source.Set("follow_thresholds", true)
	source.Set("thresholds", php.List{})
}

func (f followed) unfollow(source *php.Object) {
	if !follows(source) {
		return
	}
	shown, _ := php.ObjectOf(f.drawn(source))
	for _, key := range []string{"base", "thresholds", "state_colors"} {
		if value, found := shown.Get(key); found {
			source.Set(key, value)
		}
	}
	source.Delete("follow_thresholds")
	source.Delete("range_colors")
}
