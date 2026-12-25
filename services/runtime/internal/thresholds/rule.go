// Package thresholds judges readings against the thresholds an organization set on them
// (spec 048, ADR-074; specs/048-parameter-thresholds/contracts/evaluation.md). It is pure:
// it holds no clock, database or broker, so live evaluation and the preview cannot differ.
package thresholds

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// Level is how bad a reading is: normal, warning or critical.
type Level int

const (
	Normal Level = iota
	Warning
	Critical
)

var levelNames = [...]string{"normal", "warning", "critical"}

func (l Level) String() string { return levelNames[l] }

func (l Level) MarshalJSON() ([]byte, error) { return json.Marshal(l.String()) }

func (l *Level) UnmarshalJSON(raw []byte) error {
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return err
	}
	for i, known := range levelNames {
		if name == known {
			*l = Level(i)
			return nil
		}
	}
	return fmt.Errorf("unknown level %q", name)
}

// The kinds of thresholds the runtime judges. Counters join with their periods.
const (
	KindNumeric = "numeric"
	KindValues  = "values"
)

// The conditions: the side of a number, or the value of an on/off or choice reading. Each
// has its own alert.
const (
	Above = "above"
	Below = "below"
	Value = "value"
)

// Document is what one device's readings are judged against (device.thresholds.v1).
type Document struct {
	OrganizationUUID string      `json:"organization_uuid"`
	DeviceUUID       string      `json:"device_uuid"`
	Revision         int64       `json:"revision"`
	TimeZone         string      `json:"time_zone"`
	Parameters       []Parameter `json:"parameters"`
}

// Parameter is the alerting set of one of the device's parameters.
type Parameter struct {
	ParameterUUID string     `json:"parameter_uuid"`
	SetUUID       string     `json:"set_uuid"`
	Kind          string     `json:"kind"`
	Definition    Definition `json:"definition"`
}

// Definition is the set's ranges or values, as the control plane stores them.
type Definition struct {
	Ranges      []Range `json:"ranges,omitempty"`
	Values      []State `json:"values,omitempty"`
	HoldSeconds int     `json:"hold_seconds"`
	Margin      float64 `json:"margin,omitempty"`
}

// Range is a number's values from From, which belongs to it, up to the next range.
type Range struct {
	Key   string   `json:"key"`
	From  *float64 `json:"from"`
	Label string   `json:"label"`
	Level Level    `json:"level"`
	Color string   `json:"color,omitempty"`
	Alert bool     `json:"alert"`
}

// State is one value of an on/off or choice reading.
type State struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Level Level  `json:"level"`
	Color string `json:"color,omitempty"`
	Alert bool   `json:"alert"`
}

// Rule is a parameter's set made ready to judge readings. The zero Rule alerts on nothing.
type Rule struct {
	hold   time.Duration
	margin float64
	// The boundary of warning (0) and critical (1) on each side: the nearest to normal at
	// which a reading is at least that level, nil when none alerts.
	above, below [2]*float64
	values       map[string]Level
}

// ErrUnsupported is a kind this runtime does not judge.
var ErrUnsupported = errors.New("thresholds of this kind are not evaluated")

// Compile reads a parameter's set. A kind the runtime does not judge is ErrUnsupported.
func Compile(p Parameter) (Rule, error) {
	d := p.Definition
	rule := Rule{hold: time.Duration(d.HoldSeconds) * time.Second, margin: d.Margin}
	if d.HoldSeconds < 0 || d.Margin < 0 {
		return Rule{}, errors.New("the hold time and margin cannot be negative")
	}
	switch p.Kind {
	case KindValues:
		for _, state := range d.Values {
			if state.Alert && state.Level > Normal {
				if rule.values == nil {
					rule.values = map[string]Level{}
				}
				rule.values[state.Value] = state.Level
			}
		}
		return rule, nil
	case KindNumeric:
		return rule, rule.boundaries(d.Ranges)
	}
	return Rule{}, ErrUnsupported
}

func (r *Rule) boundaries(ranges []Range) error {
	first, last, alerting := -1, -1, false
	for i, row := range ranges {
		if i > 0 && (row.From == nil || (ranges[i-1].From != nil && *row.From <= *ranges[i-1].From)) {
			return errors.New("ranges are not in ascending order")
		}
		if row.Level == Normal {
			if first < 0 {
				first = i
			}
			last = i
		}
		alerting = alerting || (row.Alert && row.Level > Normal)
	}
	if !alerting {
		return nil
	}
	if first < 0 {
		return errors.New("thresholds that alert need a normal range")
	}
	// Away from normal: upwards each alerting range starts its level at its own start;
	// downwards it starts where the range above it does. The nearest one to normal of a
	// level, or of a worse one, is that level's boundary.
	for i := last + 1; i < len(ranges); i++ {
		if ranges[i].Alert {
			for level := Warning; level <= ranges[i].Level; level++ {
				if r.above[level-1] == nil {
					r.above[level-1] = ranges[i].From
				}
			}
		}
	}
	for i := first - 1; i >= 0; i-- {
		if ranges[i].Alert {
			for level := Warning; level <= ranges[i].Level; level++ {
				if r.below[level-1] == nil {
					r.below[level-1] = ranges[i+1].From
				}
			}
		}
	}
	return nil
}

// Conditions are what the rule can alert on.
func (r Rule) Conditions() []string {
	conditions := []string{}
	if r.above[0] != nil {
		conditions = append(conditions, Above)
	}
	if r.below[0] != nil {
		conditions = append(conditions, Below)
	}
	if len(r.values) > 0 {
		conditions = append(conditions, Value)
	}
	return conditions
}

// Has says whether the rule can alert on a condition.
func (r Rule) Has(condition string) bool {
	switch condition {
	case Above:
		return r.above[0] != nil
	case Below:
		return r.below[0] != nil
	}
	return condition == Value && len(r.values) > 0
}

// judge says, per level, whether a reading is at that level or worse, and whether it is
// past clearing it. Between a boundary and its margin it is neither. ok is false for a
// value the condition cannot judge.
func (r Rule) judge(condition string, value any) (at, clear [2]bool, ok bool) {
	if condition == Value {
		text, known := textOf(value)
		if !known {
			return at, clear, false
		}
		level := r.values[text]
		for i := range at {
			at[i] = level > Level(i)
			clear[i] = !at[i]
		}
		return at, clear, true
	}
	number, known := numberOf(value)
	if !known {
		return at, clear, false
	}
	boundaries := r.above
	if condition == Below {
		boundaries = r.below
	}
	for i, boundary := range boundaries {
		switch {
		case boundary == nil:
			clear[i] = true
		case condition == Below:
			at[i], clear[i] = number < *boundary, number >= *boundary+r.margin
		default:
			at[i], clear[i] = number >= *boundary, number < *boundary-r.margin
		}
	}
	return at, clear, true
}

// levelOf is the level a reading is at, margins aside.
func (r Rule) levelOf(condition string, value any) (Level, bool) {
	at, _, ok := r.judge(condition, value)
	switch {
	case !ok:
		return Normal, false
	case at[1]:
		return Critical, true
	case at[0]:
		return Warning, true
	}
	return Normal, true
}

func numberOf(value any) (float64, bool) {
	var number float64
	switch v := value.(type) {
	case float64:
		number = v
	case int:
		number = float64(v)
	case int64:
		number = float64(v)
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	return number, !math.IsNaN(number) && !math.IsInf(number, 0)
}

// textOf is a value as a set writes it: an on/off reading is "true" or "false".
func textOf(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number:
		return v.String(), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	return "", false
}
