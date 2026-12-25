// Package thresholds keeps the thresholds an organization sets on a device profile's
// readings, and the override of one device (spec 048, ADR-074): their rules, saving and
// reading them, and what applies to a device. Nothing here evaluates a reading.
package thresholds

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"app/support/api"
	"app/support/php"
)

// The kinds of thresholds, from the reading: ranges on a number, a level per value of an
// on/off or choice reading, and use per period of a counter.
const (
	KindNumeric = "numeric"
	KindValues  = "values"
	KindCounter = "counter"
)

// The levels, mildest first.
const (
	levelNormal   = "normal"
	levelWarning  = "warning"
	levelCritical = "critical"
)

var levels = []string{levelNormal, levelWarning, levelCritical}

const (
	maxRanges, maxValues, maxLimits = 10, 50, 10
	maxLabel                        = 80
	maxHoldSeconds                  = 86400
	defaultHoldSeconds              = 300
	maxEvery                        = 366
)

// periodDays is the longest a period of each unit can be, in days.
var periodDays = map[string]float64{"hour": 1.0 / 24, "day": 1, "week": 7, "month": 31}

var (
	keyPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	colourPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// anchorLayout is the local date and time a period is counted from.
const anchorLayout = "2006-01-02T15:04"

// Definition is what a set holds, by kind: ranges, values or limits, with the hold time
// and, for numbers, the clearing margin.
type Definition struct {
	Ranges      []Range  `json:"ranges,omitempty"`
	Values      []Value  `json:"values,omitempty"`
	Limits      []Limit  `json:"limits,omitempty"`
	HoldSeconds *int     `json:"hold_seconds,omitempty"`
	Margin      *float64 `json:"margin,omitempty"`
}

// Range is one part of a number's values: from a value, which belongs to it, up to the
// next range. The lowest has no start.
type Range struct {
	Key   string   `json:"key"`
	From  *float64 `json:"from"`
	Label string   `json:"label"`
	Level string   `json:"level"`
	// Color is the row's own colour; absent, it has its level's.
	Color string `json:"color,omitempty"`
	Alert bool   `json:"alert"`
}

// Value is one value of an on/off or choice reading; an on/off one is "true" or "false".
type Value struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Level string `json:"level"`
	Color string `json:"color,omitempty"`
	Alert bool   `json:"alert"`
}

// Limit is a limit on a counter's use within a period.
type Limit struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Level  string  `json:"level"`
	Color  string  `json:"color,omitempty"`
	Amount float64 `json:"amount"`
	Alert  bool    `json:"alert"`
	Period Period  `json:"period"`
}

// Period is every N hours, days, weeks or months, counted from a local date and time.
type Period struct {
	Unit   string `json:"unit"`
	Every  int    `json:"every"`
	Anchor string `json:"anchor"`
}

// subject is what a definition is checked against: the reading it is for.
type subject struct {
	kind string
	// options are the values a values reading can take, nil when the profile does not
	// say.
	options []string
	// retentionDays is how long the organization keeps readings: a counter's period
	// cannot be longer.
	retentionDays int
}

// kindOf is the kind of thresholds a parameter takes, or "" when it takes none: text,
// timestamps, bytes and colours have none.
func kindOf(parameterKind, dataType string) string {
	switch dataType {
	case "integer", "number":
		if parameterKind == "counter" {
			return KindCounter
		}

		return KindNumeric
	case "boolean", "enum":
		return KindValues
	}

	return ""
}

// parse reads a definition as it was sent, and says what is wrong with it under
// `definition`. The result is nil when anything is.
func parse(sent php.Value, of subject) (*Definition, *api.Invalid) {
	p := &parser{invalid: &api.Invalid{}}
	object, isObject := sent.(*php.Object)
	if !isObject {
		p.fail("definition", "The definition field is required.")

		return nil, p.invalid
	}
	definition := &Definition{}
	allowed := map[string][]string{
		KindNumeric: {"ranges", "hold_seconds", "margin"},
		KindValues:  {"values", "hold_seconds"},
		KindCounter: {"limits"},
	}[of.kind]
	p.only(object, "definition", allowed)

	switch of.kind {
	case KindNumeric:
		definition.Ranges = p.ranges(object)
		definition.HoldSeconds = p.hold(object)
		margin := 0.0
		if sent, found := object.Get("margin"); found && sent != nil {
			value, isNumber := number(sent)
			if !isNumber || value < 0 {
				p.fail("definition.margin", "The clearing margin must be 0 or more.")
			} else {
				margin = value
			}
		}
		definition.Margin = &margin
	case KindValues:
		definition.Values = p.values(object, of.options)
		definition.HoldSeconds = p.hold(object)
	case KindCounter:
		definition.Limits = p.limits(object, of.retentionDays)
	}
	if p.invalid.Any() {
		return nil, p.invalid
	}

	return definition, p.invalid
}

type parser struct{ invalid *api.Invalid }

func (p *parser) fail(field, message string) { p.invalid.Add(field, message) }

// only refuses keys the object may not carry.
func (p *parser) only(object *php.Object, path string, allowed []string) {
	for _, key := range object.Keys {
		if !slices.Contains(allowed, key) {
			p.fail(path+"."+key, "This setting does not apply here.")
		}
	}
}

// list is the objects under a key, at least one and at most most.
func (p *parser) list(object *php.Object, key string, most int, what string) []*php.Object {
	path := "definition." + key
	sent, _ := object.Get(key)
	items, isList := sent.(php.List)
	switch {
	case !isList || len(items) == 0:
		p.fail(path, "Give at least one "+what+".")

		return nil
	case len(items) > most:
		p.fail(path, "Give at most "+strconv.Itoa(most)+" "+what+"s.")

		return nil
	}
	objects := make([]*php.Object, len(items))
	for i, item := range items {
		row, isObject := item.(*php.Object)
		if !isObject {
			p.fail(path+"."+strconv.Itoa(i), "Each "+what+" is an object.")

			return nil
		}
		objects[i] = row
	}

	return objects
}

// colour is the row's own colour, "" when it has none.
func (p *parser) colour(row *php.Object, path string) string {
	sent, _ := row.Get("color")
	if sent == nil {
		return ""
	}
	colour, _ := sent.(string)
	if !colourPattern.MatchString(colour) {
		p.fail(path+".color", "A colour is six hex digits, such as #f5a623.")
	}

	return colour
}

// common reads what every row carries: its label, its level and whether it alerts.
func (p *parser) common(row *php.Object, path string) (label, level string, alert bool) {
	sent, _ := row.Get("label")
	label, _ = sent.(string)
	switch {
	case label == "":
		p.fail(path+".label", "Enter a label.")
	case utf8.RuneCountInString(label) > maxLabel:
		p.fail(path+".label", "The label is longer than 80 characters.")
	}
	sent, _ = row.Get("level")
	level, _ = sent.(string)
	if !slices.Contains(levels, level) {
		p.fail(path+".level", "Choose normal, warning or critical.")
	}
	sent, _ = row.Get("alert")
	alert, isBool := sent.(bool)
	if sent != nil && !isBool {
		p.fail(path+".alert", "The alert field is true or false.")
	}
	if alert && level == levelNormal {
		p.fail(path+".alert", "Only warning and critical can alert.")
	}

	return label, level, alert
}

// key is the row's own key, or a new one when it has none. Keys are unique within a set.
func (p *parser) key(row *php.Object, path, prefix string, taken map[string]bool) string {
	sent, _ := row.Get("key")
	if sent == nil {
		return ""
	}
	key, isText := sent.(string)
	switch {
	case !isText || !keyPattern.MatchString(key):
		p.fail(path+".key", "A key is up to 32 letters, digits, dashes and underscores.")
	case taken[key]:
		p.fail(path+".key", "Each "+prefix+" needs its own key.")
	}
	taken[key] = true

	return key
}

// fillKeys gives a key to each row sent without one.
func fillKeys(prefix string, keys []*string, taken map[string]bool) {
	next := 1
	for _, key := range keys {
		if *key != "" {
			continue
		}
		for taken[prefix+strconv.Itoa(next)] {
			next++
		}
		*key = prefix + strconv.Itoa(next)
		taken[*key] = true
	}
}

func (p *parser) ranges(object *php.Object) []Range {
	rows := p.list(object, "ranges", maxRanges, "range")
	if rows == nil {
		return nil
	}
	ranges := make([]Range, len(rows))
	taken := map[string]bool{}
	unbounded := 0
	var previous *float64
	ordered := true
	for i, row := range rows {
		path := "definition.ranges." + strconv.Itoa(i)
		p.only(row, path, []string{"key", "from", "label", "level", "color", "alert"})
		ranges[i].Key = p.key(row, path, "range", taken)
		ranges[i].Label, ranges[i].Level, ranges[i].Alert = p.common(row, path)
		ranges[i].Color = p.colour(row, path)
		sent, found := row.Get("from")
		if !found || sent == nil {
			unbounded++
			ordered = ordered && i == 0

			continue
		}
		from, isNumber := number(sent)
		if !isNumber {
			p.fail(path+".from", "Enter a number.")

			continue
		}
		ordered = ordered && (previous == nil || from > *previous)
		previous, ranges[i].From = &from, &from
	}
	switch {
	case unbounded != 1:
		p.fail("definition.ranges", "Exactly one range, the lowest, has no starting value.")
	case !ordered:
		p.fail("definition.ranges", "Give the lowest range first, then each higher one with a different starting value.")
	}
	keys := make([]*string, len(ranges))
	for i := range ranges {
		keys[i] = &ranges[i].Key
	}
	fillKeys("r", keys, taken)
	if !p.invalid.Any() {
		p.alertingRanges(ranges)
	}

	return ranges
}

// alertingRanges holds ranges that alert to FR-009: a normal range, the normal ones next
// to each other, and no level falling on the way away from them.
func (p *parser) alertingRanges(ranges []Range) {
	if !slices.ContainsFunc(ranges, func(r Range) bool { return r.Alert }) {
		return
	}
	normal := func(r Range) bool { return r.Level == levelNormal }
	first := slices.IndexFunc(ranges, normal)
	if first < 0 {
		p.fail("definition.ranges", "Thresholds that alert need a normal range.")

		return
	}
	last := first
	for i := first + 1; i < len(ranges); i++ {
		if normal(ranges[i]) {
			last = i
		}
	}
	rank := func(i int) int { return slices.Index(levels, ranges[i].Level) }
	for i := first; i <= last; i++ {
		if !normal(ranges[i]) {
			p.fail("definition.ranges", "The normal ranges must be next to each other.")

			return
		}
	}
	for i := last + 1; i < len(ranges); i++ {
		if rank(i) < rank(i-1) {
			p.fail("definition.ranges."+strconv.Itoa(i)+".level", "Levels cannot fall moving away from the normal ranges.")

			return
		}
	}
	for i := first - 1; i >= 0; i-- {
		if rank(i) < rank(i+1) {
			p.fail("definition.ranges."+strconv.Itoa(i)+".level", "Levels cannot fall moving away from the normal ranges.")

			return
		}
	}
}

func (p *parser) values(object *php.Object, options []string) []Value {
	rows := p.list(object, "values", maxValues, "value")
	if rows == nil {
		return nil
	}
	values := make([]Value, len(rows))
	seen := map[string]bool{}
	for i, row := range rows {
		path := "definition.values." + strconv.Itoa(i)
		p.only(row, path, []string{"value", "label", "level", "color", "alert"})
		sent, _ := row.Get("value")
		value, isText := sent.(string)
		switch {
		case !isText || value == "":
			p.fail(path+".value", "Enter the value.")
		case options != nil && !slices.Contains(options, value):
			p.fail(path+".value", "This reading cannot take that value.")
		case seen[value]:
			p.fail(path+".value", "Give each value one level.")
		}
		seen[value] = true
		values[i].Value = value
		values[i].Label, values[i].Level, values[i].Alert = p.common(row, path)
		values[i].Color = p.colour(row, path)
	}

	return values
}

func (p *parser) limits(object *php.Object, retentionDays int) []Limit {
	rows := p.list(object, "limits", maxLimits, "limit")
	if rows == nil {
		return nil
	}
	limits := make([]Limit, len(rows))
	taken := map[string]bool{}
	for i, row := range rows {
		path := "definition.limits." + strconv.Itoa(i)
		p.only(row, path, []string{"key", "label", "level", "color", "amount", "alert", "period"})
		limits[i].Key = p.key(row, path, "limit", taken)
		limits[i].Label, limits[i].Level, limits[i].Alert = p.common(row, path)
		limits[i].Color = p.colour(row, path)
		sent, _ := row.Get("amount")
		amount, isNumber := number(sent)
		if !isNumber || amount <= 0 {
			p.fail(path+".amount", "Enter an amount above 0.")
		}
		limits[i].Amount = amount
		limits[i].Period = p.period(row, path+".period", retentionDays)
	}
	keys := make([]*string, len(limits))
	for i := range limits {
		keys[i] = &limits[i].Key
	}
	fillKeys("l", keys, taken)

	return limits
}

func (p *parser) period(row *php.Object, path string, retentionDays int) Period {
	sent, _ := row.Get("period")
	object, isObject := sent.(*php.Object)
	if !isObject {
		p.fail(path, "Choose a period.")

		return Period{}
	}
	p.only(object, path, []string{"unit", "every", "anchor"})
	var period Period
	sent, _ = object.Get("unit")
	period.Unit, _ = sent.(string)
	longest, known := periodDays[period.Unit]
	if !known {
		p.fail(path+".unit", "Choose hour, day, week or month.")
	}
	sent, _ = object.Get("every")
	every, isWhole := sent.(php.Int)
	if !isWhole || every < 1 || every > maxEvery {
		p.fail(path+".every", "Enter a whole number from 1 to 366.")
	}
	period.Every = int(every)
	sent, _ = object.Get("anchor")
	period.Anchor, _ = sent.(string)
	if _, err := time.Parse(anchorLayout, period.Anchor); err != nil {
		p.fail(path+".anchor", "Give the start as a local date and time, such as 2026-01-05T06:00.")
	}
	if known && longest*float64(period.Every) > float64(retentionDays) {
		p.fail(path, "The period is longer than the "+strconv.Itoa(retentionDays)+" days readings are kept.")
	}

	return period
}

// hold is the hold time, 5 minutes when none is given.
func (p *parser) hold(object *php.Object) *int {
	seconds := defaultHoldSeconds
	if sent, found := object.Get("hold_seconds"); found && sent != nil {
		whole, isWhole := sent.(php.Int)
		if !isWhole || whole < 0 || whole > maxHoldSeconds {
			p.fail("definition.hold_seconds", "The hold time is from 0 to 86400 seconds.")
		} else {
			seconds = int(whole)
		}
	}

	return &seconds
}

// number is a finite JSON number; text that reads as one is not a number here.
func number(sent php.Value) (float64, bool) {
	switch sent := sent.(type) {
	case php.Int:
		return float64(sent), true
	case php.Float:
		value := float64(sent)

		return value, !math.IsInf(value, 0) && !math.IsNaN(value)
	}

	return 0, false
}
