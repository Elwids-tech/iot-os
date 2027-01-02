package reports

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"app/domain/devices"
)

// How values and periods are written. A text is written here once, so that the page, the PDF, the
// slide and an agent say the same.

// quantity is what a figure counts, which decides how it and a difference are written.
type quantity int

const (
	// amount is use, or money: a difference is a percentage.
	amount quantity = iota
	// level is a value of a scale without a zero of its own, such as °C: a difference is in its unit.
	level
	duration
	count
	percentage
)

func quantityOf(figure string) quantity {
	switch {
	case strings.HasPrefix(figure, share):
		return percentage
	case isTime(figure):
		return duration
	case figure == "times_above" || figure == "changes":
		return count
	case figure == "total" || figure == "per_day" || figure == "cost" || figure == "highest_bucket" || figure == "lowest_bucket":
		return amount
	}

	return level
}

const minus = "−"

// decimalsFor is how many decimals the values of one column or figure are written with: enough for
// the largest, and none that all of them have as zeros.
func decimalsFor(values ...*float64) int {
	largest := 0.0
	for _, value := range values {
		if value != nil {
			largest = max(largest, math.Abs(*value))
		}
	}
	decimals := 3
	switch {
	case largest >= 1000:
		decimals = 0
	case largest >= 100:
		decimals = 1
	case largest >= 1 || largest == 0:
		decimals = 2
	case largest < 0.01:
		decimals = min(9, 2+int(math.Ceil(-math.Log10(largest))))
	}
	for decimals > 0 {
		fewer := math.Pow10(decimals - 1)
		for _, value := range values {
			if value != nil && math.Abs(math.Round(*value*fewer)/fewer-*value) >= 0.5/math.Pow10(decimals) {
				return decimals
			}
		}
		decimals--
	}

	return 0
}

// number writes a value with commas between thousands: `138,800`, `−18.5`.
func number(value float64, decimals int) string {
	text := strconv.FormatFloat(math.Abs(value), 'f', decimals, 64)
	whole, rest, _ := strings.Cut(text, ".")
	var grouped strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(digit)
	}
	if rest != "" {
		grouped.WriteString("." + rest)
	}
	if value < 0 && strings.Trim(text, "0.") != "" {
		return minus + grouped.String()
	}

	return grouped.String()
}

// withUnit puts the unit after a number. A percent sign stands close to it.
func withUnit(text, unit string) string {
	switch unit {
	case "":
		return text
	case "%":
		return text + unit
	}

	return text + " " + unit
}

// scale is how the values of a figure or a column are written.
type scale struct {
	quantity quantity
	unit     string
	decimals int
}

func scaleOf(figure, unit string, values ...*float64) scale {
	s := scale{quantityOf(figure), unit, 0}
	switch s.quantity {
	case duration, count:
	case percentage:
		s.unit, s.decimals = "%", 1
	default:
		s.decimals = decimalsFor(values...)
	}
	if figure == "cost" && s.decimals > 0 {
		s.decimals = 2
	}

	return s
}

// bare is a value without its unit, as a column whose heading has the unit writes it.
func (s scale) bare(value float64) string {
	if s.quantity == duration {
		return devices.DurationText(value)
	}

	return number(value, s.decimals)
}

func (s scale) text(value float64) string {
	switch s.quantity {
	case duration:
		return s.bare(value)
	case count:
		if value == 1 {
			return "once"
		}

		return s.bare(value) + " times"
	}

	return withUnit(s.bare(value), s.unit)
}

// perDay is the scale for each day.
func (s scale) perDay(value float64) string { return s.text(value) + " a day" }

// round is the value as it is written, for comparing what a reader sees.
func (s scale) round(value float64) float64 {
	if s.quantity == duration || s.quantity == count {
		return math.Round(value)
	}
	scale := math.Pow10(s.decimals)

	return math.Round(value*scale) / scale
}

// percentOf is a difference in percent of what it was, null where that means nothing.
func (s scale) percentOf(value, compared float64) *float64 {
	if compared <= 0 || s.quantity == level || s.quantity == percentage {
		return nil
	}

	return new(math.Round((value-compared)/compared*1000) / 10)
}

// difference says how a value differs from the period before: `6.2% less than October`.
func (s scale) difference(value, compared float64, before string) string {
	by := s.round(value) - s.round(compared)
	if by == 0 {
		return "the same as " + before
	}
	more, less := "more", "less"
	size := s.text(math.Abs(by))
	switch s.quantity {
	case count:
		less, size = "fewer", s.bare(math.Abs(by))
	case level:
		more, less = "higher", "lower"
	case percentage:
		size = s.bare(math.Abs(by)) + " points"
		if s.bare(math.Abs(by)) == "1.0" {
			size = "1.0 point"
		}
	case amount:
		if percent := s.percentOf(value, compared); percent != nil && *percent != 0 && math.Abs(*percent) < 1000 {
			size = number(math.Abs(*percent), 1) + "%"
		}
	}
	if by > 0 {
		return size + " " + more + " than " + before
	}

	return size + " " + less + " than " + before
}

// change is a difference in a table: `+13.2%`, `−0.4`.
func (s scale) change(value, compared float64) string {
	by := s.round(value) - s.round(compared)
	if by == 0 {
		return "no change"
	}
	size := s.bare(math.Abs(by))
	if percent := s.percentOf(value, compared); s.quantity == amount && percent != nil && *percent != 0 && math.Abs(*percent) < 1000 {
		size = number(math.Abs(*percent), 1) + "%"
	}
	if by > 0 {
		return "+" + size
	}

	return minus + size
}

// lowered is a name inside a sentence: `Energy` is `energy`, and `CO2` stays.
func lowered(name string) string {
	runes := []rune(name)
	if len(runes) == 0 || len(runes) > 1 && !unicode.IsLower(runes[1]) && runes[1] != ' ' {
		return name
	}
	runes[0] = unicode.ToLower(runes[0])

	return string(runes)
}

// listedWords joins names as a sentence does: `A, B and C`.
func listedWords(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}

	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// someOf is up to three names, and how many more there are.
func someOf(names []string) string {
	if len(names) <= 4 {
		return listedWords(names)
	}

	return strings.Join(names[:3], ", ") + " and " + strconv.Itoa(len(names)-3) + " others"
}

// label is a period's name: `November 2026`, `2 to 8 November 2026`.
func (s span) label(unit string) string {
	switch {
	case unit == "month":
		return s.first.Format("January 2006")
	case unit == "quarter":
		return s.first.Format("January") + " to " + s.last.Format("January 2006")
	case unit == "year":
		return s.first.Format("2006")
	case s.first.Equal(s.last):
		return s.first.Format("2 January 2006")
	case s.first.Year() != s.last.Year():
		return s.first.Format("2 January 2006") + " to " + s.last.Format("2 January 2006")
	case s.first.Month() != s.last.Month():
		return s.first.Format("2 January") + " to " + s.last.Format("2 January 2006")
	}

	return s.first.Format("2") + " to " + s.last.Format("2 January 2006")
}

// spoken is the compared period inside a sentence: `October`, `the week before`,
// `the Sunday before`, `the day before`, `the same quarter a year earlier`.
func (s span) spoken(unit, comparison string, beside span) string {
	switch {
	case unit == oneDay && comparison == yearBefore:
		return "the " + s.first.Format("Monday") + " a year earlier"
	case unit == oneDay && comparison == "previous":
		return "the day before"
	case unit == oneDay:
		return "the " + s.first.Format("Monday") + " before"
	case unit == "year":
		return s.first.Format("2006")
	case unit == chosenDates && comparison == yearBefore:
		return "the same dates a year earlier"
	case unit == chosenDates && s.days() == 1:
		return "the day before"
	case unit == chosenDates:
		return "the " + strconv.Itoa(s.days()) + " days before"
	case unit != "month" && comparison == yearBefore:
		return "the same " + unit + " a year earlier"
	case unit != "month":
		return "the " + unit + " before"
	case s.first.Year() != beside.first.Year():
		return s.first.Format("January 2006")
	}

	return s.first.Format("January")
}

// periodWord is a period of the unit after "a".
func periodWord(unit string) string {
	if unit == chosenDates {
		return "period"
	}

	return unit
}

// lengthOf is how long a period is: `a month`, `14 days`.
func lengthOf(unit string, days int) string {
	if unit == chosenDates {
		return counted(days, "day")
	}

	return "a " + unit
}

// inPeriod is the compared period after a value: `in October`, `the week before`,
// `in the same quarter a year earlier`.
func inPeriod(before string) string {
	if strings.HasPrefix(before, "the ") && !strings.HasPrefix(before, "the same ") {
		return before
	}

	return "in " + before
}

// dayText is a day inside the period: `12 November`.
func dayText(at time.Time, zone *time.Location) string { return at.In(zone).Format("2 January") }

// limitText is a limit with its unit: `−18 °C`.
func limitText(value float64, unit string) string {
	return withUnit(number(value, decimalsFor(&value)), unit)
}

// priceText says what a cost was worked out with.
func priceText(price *Price, unit string) string {
	decimals := max(2, decimalsFor(&price.Amount))
	if price.Amount != math.Round(price.Amount*math.Pow10(decimals))/math.Pow10(decimals) {
		_, rest, _ := strings.Cut(strconv.FormatFloat(price.Amount, 'f', -1, 64), ".")
		decimals = len(rest)
	}
	each := "unit"
	if unit != "" {
		each = unit
	}

	return "At " + number(price.Amount, decimals) + " " + price.Currency + " for each " + each
}

func roundTo(value float64, decimals int) float64 {
	power := math.Pow10(decimals)

	return math.Round(value*power) / power
}
