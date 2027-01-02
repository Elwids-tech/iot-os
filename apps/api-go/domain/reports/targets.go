package reports

import "math"

// Targets are typed into the report, each for a figure of a group or of all devices (FR-046;
// research R18). One for a total holds for the length of period it was typed for.

// targetFor is the target of a figure for some devices, and whether it was typed for another
// length of period than days.
func (d *Definition) targetFor(measure, figure string, of *Of, days int) (target *Target, other bool) {
	if of != nil && of.Device != nil {
		return nil, false
	}
	for i := range d.Targets {
		one := &d.Targets[i]
		if one.Measure != measure || one.Figure != figure || ofKey(groupOf(one.Group)) != ofKey(of) {
			continue
		}

		return one, one.forAnother(d.Period.Unit, days)
	}

	return nil, false
}

// forAnother is whether the target was typed for another length of period, and so says nothing about
// this one. None is ever converted.
func (t *Target) forAnother(unit string, days int) bool {
	return t.Value != nil && forItsPeriod(t.Figure) && (t.For != unit || unit == chosenDates && t.ForDays != days)
}

// better is which way the author said is better for a figure of some devices, or "". A device takes
// it from its group, and anything without a target of its own from the others of the figure, when
// they agree.
func (d *Definition) better(measure, figure string, of *Of) string {
	if target, _ := d.targetFor(measure, figure, of, 0); target != nil {
		return target.Better
	}
	said := ""
	for _, one := range d.Targets {
		switch {
		case one.Measure != measure || one.Figure != figure:
		case said == "":
			said = one.Better
		case said != one.Better:
			return ""
		}
	}

	return said
}

// against is a value beside its target. sure is whether the readings say enough to call it met
// or missed.
func (t *Target) against(value float64, s scale, sure bool) *ShownTarget {
	shown := &ShownTarget{Value: *t.Value, Text: s.text(*t.Value)}
	by := s.round(value) - s.round(*t.Value)
	switch size := s.apart(math.Abs(by)); {
	case by == 0:
		shown.DifferenceText = "On target"
	case by > 0:
		shown.DifferenceText = size + " over target"
	default:
		shown.DifferenceText = size + " under target"
	}
	if sure {
		shown.Met = new(by == 0 || (by < 0) == (t.Better == "lower"))
	}

	return shown
}

// apart is the size of a difference in the unit of the figure.
func (s scale) apart(size float64) string {
	switch s.quantity {
	case count:
		return s.bare(size)
	case percentage:
		return s.bare(size) + " points"
	}

	return s.text(size)
}

// verdict is better or worse, null where nobody said which way is better or nothing changed.
func verdict(better string, s scale, value, compared float64) *string {
	by := s.round(value) - s.round(compared)
	if better == "" || by == 0 {
		return nil
	}
	if (by < 0) == (better == "lower") {
		return new("better")
	}

	return new("worse")
}
