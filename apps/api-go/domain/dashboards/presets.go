package dashboards

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"app/support/php"
	"app/support/rules"
)

// A Stat panel's layouts (spec 050, ADR-076). Rows are for any readings; a preset is data that
// fills them for one kind of device, from what the device profile marks its parameters as.

const (
	statLayouts = "cells,rows"
	// maxRows is how many rows a panel laid out in rows has, and how many readings a row.
	maxRows = 8
)

// wanted is one kind of reading a preset shows: the whole device's, or one of each group.
type wanted struct {
	Quantity string
	Total    bool
	// Counter is whether it must be a running total, which only a counter parameter is.
	Counter bool
	// Required is the row the card cannot do without; its groups are the card's columns. A
	// device without groups marks these as its total.
	Required bool
}

// Preset is a ready-made card of one device. What it says and how it looks is in the
// portal's definition of the same name (apps/portal/src/dashboards/presets.ts).
type Preset struct {
	Name, Reason string
	// Unmarked says to the assistant what the profile must mark first.
	Unmarked string
	// Limit is from how many percent off the average a group is named; 0 never says so.
	Limit         float64
	Width, Height int64
	Readings      []wanted
}

var presets = []Preset{{
	Name: "energy_meter", Reason: "Use today, each phase and apparent power.",
	Unmarked: "This device's profile does not mark which reading is the current of each phase, or marks two as the same one, so the card cannot tell them apart. A person marks them in the device profile, under Parameters, Behavior: each phase with a group, such as L1, or the whole device if there is only one phase. Then the new version is put on the device. Show the readings without the preset, and say so.",
	Limit:    10, Width: 4, Height: 11,
	Readings: []wanted{
		{Quantity: "energy", Total: true, Counter: true},
		{Quantity: "current", Required: true},
		{Quantity: "voltage"},
		{Quantity: "apparent_power", Total: true},
	},
}}

// quantities are the units of what the presets show, as the unit catalogue has them.
var quantities = map[string][]string{
	"energy":         {"Wh", "kWh", "MWh", "GWh", "J", "kJ", "MJ", "GJ", "BTU"},
	"current":        {"mA", "A", "kA"},
	"voltage":        {"mV", "V", "kV"},
	"apparent_power": {"VA", "kVA", "MVA"},
}

// PresetOf is a preset by its name, or nil.
func PresetOf(name php.Value) *Preset {
	at := slices.IndexFunc(presets, func(one Preset) bool { return php.Value(one.Name) == name })
	if at < 0 {
		return nil
	}

	return &presets[at]
}

// StatPresets and StatLayouts are the ready-made layouts and the plain ones.
func StatPresets() (names []string) {
	for _, one := range presets {
		names = append(names, one.Name)
	}

	return names
}
func StatLayouts() []string { return strings.Split(statLayouts, ",") }

// OneDevice is said of a card given the readings of several.
const OneDevice = "This card shows one device. Add a panel for each device."

// checkArrangement settles how a Stat panel lays its readings out: a preset for one device,
// rows the person filled, or tiles.
func checkArrangement(path string, config, sources *php.Object) *refused {
	preset := PresetOf(get(config, "preset"))
	if preset != nil {
		config.Delete("layout")
		device := ""
		for _, si := range sources.Keys {
			source, _ := php.ObjectOf(sources.Values[si])
			if one := rules.String(get(source, "device_uuid")); device == "" {
				device = one
			} else if !strings.EqualFold(device, one) {
				return &refused{path + ".config.sources." + si, OneDevice}
			}
		}
	} else {
		config.Delete("preset")
	}
	if limit, found := config.Get("compare_limit"); found {
		number, _ := rules.Numeric(limit)
		if preset == nil || number == preset.Limit {
			config.Delete("compare_limit")
		} else {
			config.Set("compare_limit", php.Float(number))
		}
	}
	rows := get(config, "layout") == "rows"
	settleRows(config, rows)
	held, row := map[int64]int{}, int64(1)
	for _, si := range sources.Keys {
		source, _ := php.ObjectOf(sources.Values[si])
		if !rows {
			source.Delete("row")
			sources.Set(si, source)

			continue
		}
		// A reading without a row stands beside the one before it.
		if given := get(source, "row"); given != nil {
			row = rules.Whole(given)
		}
		if held[row]++; held[row] > maxRows {
			return &refused{path + ".config.sources." + si + ".row", "A row holds up to " + strconv.Itoa(maxRows) + " readings."}
		}
		source.Set("row", php.Int(row))
		sources.Set(si, source)
	}

	return nil
}

// settleRows keeps what a person says of each row, without the ones that say nothing.
func settleRows(config *php.Object, rows bool) {
	given, _ := php.ObjectOf(get(config, "rows"))
	config.Delete("rows")
	if !rows || given == nil {
		return
	}
	kept, last := php.List{}, 0
	for _, at := range given.Keys {
		row, _ := php.ObjectOf(given.Values[at])
		one := php.NewObject()
		if label := strings.TrimSpace(rules.String(get(row, "label"))); label != "" {
			one.Set("label", label)
		}
		if bar := get(row, "bar"); bar != nil && filterBoolean(bar) {
			one.Set("bar", true)
		}
		says := len(one.Keys) > 0
		if !says {
			// An empty object would be stored as an empty list.
			one.Set("bar", false)
		}
		if kept = append(kept, php.Array(one)); says {
			last = len(kept)
		}
	}
	if last > 0 {
		config.Set("rows", kept[:last])
	}
}

// mark is what the profile says a parameter is of its device: the whole device's figure, or
// one of a group such as a phase.
func (c Candidate) mark() (group string, total bool) {
	group, _ = get(c.display(), "group").(string)

	return strings.TrimSpace(group), get(c.display(), "role") == "total"
}

// measures is whether this parameter is of the quantity a preset wants.
func (w wanted) measures(c Candidate) bool {
	return slices.Contains(quantities[w.Quantity], rules.String(get(c.Parameter, "unit"))) && (get(c.Parameter, "kind") == "counter") == w.Counter
}

// pick is the readings of one device that this preset shows, in its order, or none when the
// profile does not mark them, leaves one out, or marks two as the same one: nothing is guessed.
func (p *Preset) pick(candidates []Candidate) []Candidate {
	var groups []string
	// A device without groups, such as a single-phase meter, has one column without a name.
	whole := !slices.ContainsFunc(candidates, func(one Candidate) bool {
		group, total := one.mark()

		return group != "" && !total && slices.ContainsFunc(p.Readings, func(want wanted) bool { return want.Required && want.measures(one) })
	})
	found := make([]map[string]Candidate, len(p.Readings))
	for i, want := range p.Readings {
		found[i] = map[string]Candidate{}
		for _, one := range candidates {
			group, total := one.mark()
			if total != (want.Total || whole) || !want.measures(one) || !total && group == "" {
				continue
			}
			if total {
				group = ""
			}
			if _, taken := found[i][group]; taken {
				return nil
			}
			found[i][group] = one
			if want.Required {
				groups = append(groups, group)
			}
		}
	}
	if len(groups) == 0 || len(groups) > maxRows {
		return nil
	}
	// A phase with a voltage and no current is a mark that was forgotten, not a smaller meter.
	for i, want := range p.Readings {
		for group := range found[i] {
			if !want.Total && !slices.Contains(groups, group) {
				return nil
			}
		}
	}
	var picked []Candidate
	for i, want := range p.Readings {
		names := groups
		if want.Total {
			names = []string{""}
		}
		for _, group := range names {
			if one, has := found[i][group]; has {
				picked = append(picked, one)
			}
		}
	}

	return picked
}

// kinds is how many of the readings it wants are among these.
func (p *Preset) kinds(picked []Candidate) (count int) {
	for _, want := range p.Readings {
		if slices.ContainsFunc(picked, want.measures) {
			count++
		}
	}

	return count
}

// presetFor is the preset made of exactly these readings, or nil. One kind of reading alone,
// such as the currents of some pumps, is not enough to offer a card unasked.
func presetFor(candidates []Candidate) *Preset {
	for _, one := range candidates {
		if one.Device != candidates[0].Device {
			return nil
		}
	}
	for i := range presets {
		if picked := presets[i].pick(candidates); len(picked) == len(candidates) && presets[i].kinds(picked) > 1 {
			return &presets[i]
		}
	}

	return nil
}

// PresetReadings are the readings of a device this preset shows, or none when its applied
// profile does not mark them.
func PresetReadings(ctx context.Context, organization int64, preset *Preset, device string) ([]Reading, error) {
	found, err := devicesNumbered(ctx, organization, []string{device})
	if err != nil {
		return nil, err
	}
	one, known := found[strings.ToLower(device)]
	if !known || one.Profile == nil {
		return nil, nil
	}
	parameters, _ := php.ObjectOf(parametersIn(*one.Profile))
	if parameters == nil {
		return nil, nil
	}
	var candidates []Candidate
	for _, at := range parameters.Keys {
		if listed, _ := php.ObjectOf(parameters.Values[at]); one.parameter(rules.String(get(listed, "uuid"))) != nil {
			candidates = append(candidates, Candidate{Parameter: listed})
		}
	}
	var readings []Reading
	for _, picked := range preset.pick(candidates) {
		readings = append(readings, Reading{Device: one.UUID, Parameter: rules.String(get(picked.Parameter, "uuid"))})
	}

	return readings, nil
}

// sizeOf is how large a new panel is on the computer's grid: a card made for one device is
// narrower than the half width other panels start with, and a board of states is wider.
func sizeOf(panel php.Value) (width, height int64) {
	widget, _ := php.ObjectOf(panel)
	config, _ := php.ObjectOf(get(widget, "config"))
	if preset := PresetOf(get(config, "preset")); preset != nil {
		return preset.Width, preset.Height
	}
	if boarded(config) {
		return boardSize(get(config, "layout"), int64(len(listOf(get(config, "sources")))))
	}

	return GridColumns / 2, newPanelRows
}
