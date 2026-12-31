package reports

import (
	"slices"
	"strings"
)

// The kinds of reading, as comparing readings has them (domain/devices/comparison.go).
const (
	kindNumber  = "number"
	kindCounter = "counter"
	kindState   = "state"
)

const (
	timeIn = "time_in:"
	share  = "share:"
)

// figuresOf are the figures of a kind of reading, without the ones that name a state.
var figuresOf = map[string][]string{
	kindNumber: {"average", "lowest", "highest", "time_above", "time_below", "average_above", "average_below", "times_above",
		"share:time_above", "share:time_below"},
	kindCounter: {"total", "per_day", "cost", "highest_bucket", "lowest_bucket"},
	kindState:   {"changes"},
}

// aFigure is whether any kind of reading has the figure.
func aFigure(figure string) bool {
	return stateOf(figure) != "" || slices.ContainsFunc([]string{kindNumber, kindCounter, kindState}, func(kind string) bool {
		return slices.Contains(figuresOf[kind], figure)
	})
}

// stateOf is the state a figure is about, or "".
func stateOf(figure string) string {
	state, _ := strings.CutPrefix(strings.TrimPrefix(figure, share), timeIn)
	if !strings.HasPrefix(strings.TrimPrefix(figure, share), timeIn) || len(state) > 191 {
		return ""
	}

	return state
}

// isTime is whether a figure is a time.
func isTime(figure string) bool {
	return figure == "time_above" || figure == "time_below" || strings.HasPrefix(figure, timeIn)
}

// needsLimit is whether a figure is counted from the measure's limit.
func needsLimit(figure string) bool {
	return slices.Contains([]string{"time_above", "time_below", "average_above", "average_below", "times_above"}, strings.TrimPrefix(figure, share))
}

// byDay is whether a figure compares or averages the days of a period.
func byDay(figure string) bool {
	return figure == "per_day" || figure == "highest_bucket" || figure == "lowest_bucket"
}

// ofOneDevice is whether a figure means nothing for several devices together.
func ofOneDevice(figure string) bool { return figure == "average_above" || figure == "average_below" }

// addsUp is whether the figures of several devices add up to that of all of them, so that
// each has a share of the whole (FR-049).
func addsUp(figure string) bool {
	return slices.Contains([]string{"total", "cost", "times_above", "changes"}, figure) || isTime(figure)
}

// forItsPeriod is whether a target for the figure holds for one length of period only.
func forItsPeriod(figure string) bool { return figure == "total" || figure == "cost" }
