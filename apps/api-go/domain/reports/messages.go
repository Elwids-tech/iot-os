package reports

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/domain/devices"
)

// The platform's own words, written without AI (FR-014; research R8): a message for each page it
// fills, a description of each chart, and a summary for the first page. They say "more" or "less",
// and "better" or "worse" only where a figure's verdict does.

// sentence is what a page adds to the summary.
type sentence struct {
	component string
	text      string
}

func (c *composer) tell(component, text string) {
	if text != "" {
		c.facts = append(c.facts, sentence{component, text})
	}
}

// isWaiting is whether something is still being calculated.
func isWaiting(problem *Problem) bool { return problem != nil && problem.Code == problemCalculating }

func (c *composer) soFar() string {
	if c.at.open() {
		return " so far"
	}

	return ""
}

func (c *composer) figuresMessage(figures []ShownFigure) string {
	message := ""
	for i, one := range figures {
		if isWaiting(one.Problem) {
			return ""
		}
		said := one.Label + " has no readings"
		if one.Problem != nil && one.Problem.Code != problemNoReadings {
			said = one.Label + " could not be calculated"
		}
		if one.Value != nil {
			said = one.begins + one.Text + one.ends + c.soFar()
			if !strings.HasSuffix(one.begins, " ") {
				said = one.begins + c.soFar()
			}
			switch {
			case one.DifferenceText != nil:
				said += ", " + *one.DifferenceText
			case one.PerDay != nil && one.PerDay.DifferenceText != nil:
				said += ", " + *one.PerDay.DifferenceText + " for each day"
			}
			full := said
			if one.Verdict != nil {
				full += ", which is " + *one.Verdict
			}
			if one.Target != nil {
				full += ", and " + lowered(one.Target.DifferenceText)
			}
			c.tell(figuresPage, full)
		}
		if i == 0 {
			message = said
		}
	}

	return shortened(message)
}

// shortened keeps a message to the length a person's may have.
func shortened(message string) string {
	if runes := []rune(message); len(runes) > maxMessage {
		return strings.TrimRight(string(runes[:maxMessage-1]), " ,") + "…"
	}

	return message
}

// inColumn is a cell's text with the unit its column has in the heading.
func inColumn(cell *Cell, s scale) string {
	if cell.Value == nil {
		return cell.Text
	}

	return s.text(*cell.Value)
}

func (c *composer) comparisonMessage(shown *ShownComparison) string {
	lead := 0
	if shown.Bars != nil {
		lead = shown.Bars.Column
	}
	column, missed, judged := shown.Columns[lead], []string{}, 0
	largest := -1
	for i, row := range shown.Rows {
		cell := row.Cells[lead]
		if cell == nil {
			continue
		}
		if isWaiting(cell.Problem) {
			return ""
		}
		if cell.Value != nil && (largest < 0 || *cell.Value > *shown.Rows[largest].Cells[lead].Value) {
			largest = i
		}
		if cell.Target != nil && cell.Target.Met != nil {
			judged++
			if !*cell.Target.Met {
				missed = append(missed, row.Name)
			}
		}
	}
	if largest < 0 {
		return shortened(column.Label + ": no readings")
	}
	switch {
	case judged > 0 && len(missed) == 0:
		return shortened(column.Label + ": every target was met")
	case judged > 0:
		return shortened(column.Label + ": " + someOf(missed) + " missed the target")
	case len(shown.Rows) == 1:
		return shortened(column.Label + ": " + shown.Rows[0].Name)
	case shown.Shares != nil && len(shown.Shares.Parts) > 0:
		part := shown.Shares.Parts[0]

		return shortened(shown.Rows[part.Row].Name + " has " + part.Text + " of " + lowered(column.Label))
	}
	unit := ""
	if column.Unit != nil {
		unit = *column.Unit
	}
	cell := shown.Rows[largest].Cells[lead]
	text, most := cell.Text, "highest"
	if quantityOf(column.Figure) == duration {
		most = "longest"
	}
	if quantityOf(column.Figure) != percentage {
		text = withUnit(text, unit)
	}

	return shortened(column.noun + " was " + most + " at " + shown.Rows[largest].Name + ", with " + text)
}

func (c *composer) describeComparison(shown *ShownComparison, s scale, lead int, whole *computed) string {
	said := []string{}
	for _, row := range shown.Rows {
		cell := row.Cells[lead]
		if cell == nil {
			continue
		}
		one := row.Name + ": " + inColumn(cell, s)
		if cell.Target != nil {
			one += ", " + lowered(cell.Target.DifferenceText)
		} else if cell.DifferenceText != nil && c.at.before != nil {
			one += ", " + *cell.DifferenceText + " since " + c.at.spoken()
		}
		said = append(said, one)
	}
	if whole != nil && whole.value != nil {
		said = append(said, "All together: "+s.text(*whole.value))
	}
	if len(said) == 0 {
		return ""
	}

	return shown.Columns[lead].Label + ". " + strings.Join(said, ". ") + "."
}

// message is a trend's: what stands out in it.
func (t *ShownTrend) message(c *composer) string {
	if t.Problem != nil {
		if isWaiting(t.Problem) {
			return ""
		}

		return shortened(t.Label + ": " + lowered(strings.TrimSuffix(t.Problem.Message, ".")))
	}
	highest, _ := t.extremes()
	if highest == nil {
		return ""
	}
	text := withUnit(number(highest.value, decimalsFor(&highest.value)), t.unit())
	if t.Kind == "line" {
		return shortened(t.Label + " was highest on " + dayText(highest.point.At, c.at.zone) + ", at " + text)
	}
	switch *t.Bucket {
	case "1h":
		return shortened(t.Label + " was highest " + c.moment(highest.point.At, true) + ", with " + text)
	case "1w":
		return shortened(t.Label + " was highest in the week from " + dayText(highest.point.At, c.at.zone) + ", with " + text)
	}

	return shortened(t.Label + " was highest on " + dayText(highest.point.At, c.at.zone) + ", with " + text)
}

// moment is a day of the period, or an hour of one: `on 12 November`, `at 14:00`.
func (c *composer) moment(at time.Time, hourly bool) string {
	hour, on := "at "+at.In(c.at.zone).Format("15:04"), "on "+dayText(at, c.at.zone)
	switch {
	case hourly && c.at.unit == oneDay:
		return hour
	case hourly:
		return hour + " " + on
	}

	return on
}

func (t *ShownTrend) unit() string {
	if t.Unit == nil {
		return ""
	}

	return *t.Unit
}

type extreme struct {
	value float64
	point TrendPoint
}

// extremes are the highest and the lowest value of the period itself.
func (t *ShownTrend) extremes() (highest, lowest *extreme) {
	for _, series := range t.Series {
		if series.Period != "current" {
			continue
		}
		for _, point := range series.Points {
			if point.Value == nil {
				continue
			}
			high, low := *point.Value, *point.Value
			if point.Highest != nil {
				high = *point.Highest
			}
			if point.Lowest != nil {
				low = *point.Lowest
			}
			if highest == nil || high > highest.value {
				highest = &extreme{high, point}
			}
			if lowest == nil || low < lowest.value {
				lowest = &extreme{low, point}
			}
		}
	}

	return highest, lowest
}

func (c *composer) describeTrend(t *ShownTrend) string {
	highest, lowest := t.extremes()
	if highest == nil {
		if t.Problem != nil && !isWaiting(t.Problem) {
			return t.Label + ": " + t.Problem.Message
		}

		return ""
	}
	write := func(value float64) string {
		return withUnit(number(value, decimalsFor(&highest.value, &lowest.value)), t.unit())
	}
	each, hourly := "", t.Bucket != nil && *t.Bucket == "1h"
	if t.Bucket != nil {
		each = map[string]string{"1h": " an hour", "1d": " a day", "1w": " a week"}[*t.Bucket]
	}
	gaps := false
	for _, series := range t.Series {
		gaps = gaps || slices.ContainsFunc(series.Points, func(point TrendPoint) bool { return point.Value == nil })
	}
	text := t.Label + each + ": between " + write(lowest.value) + " " + c.moment(lowest.point.At, hourly) + " and " + write(highest.value) + " " + c.moment(highest.point.At, hourly) + "."
	for _, line := range t.Lines {
		text += " " + line.Label + "."
	}
	if gaps {
		text += " The line is open where nothing was reported."
		if t.Kind == "use" {
			text = strings.TrimSuffix(text, "The line is open where nothing was reported.") + "There is no bar where nothing was reported."
		}
	}

	return text
}

func (c *composer) timesMessage(shown *ShownTimes) string {
	if len(shown.Rows) == 0 {
		return ""
	}
	if slices.ContainsFunc(shown.Rows, func(row TimesRow) bool { return isWaiting(row.Problem) }) {
		return ""
	}
	// The longest stands first.
	first := shown.Rows[0]
	if first.Value == nil {
		return shortened(shown.Label + ": no readings")
	}
	where := "in this state"
	switch {
	case shown.Limit != nil && shown.Figure == "time_below":
		where = "below " + shown.Limit.Text
	case shown.Limit != nil:
		where = "above " + shown.Limit.Text
	default:
		if _, state, found := strings.Cut(shown.Label, ": "); found {
			where = "in “" + state + "”"
		}
	}
	if *first.Value == 0 {
		said := "No time " + where
		c.tell(timesPage, "Nothing was "+where+" at any time")

		return shortened(said)
	}
	said := first.Name + " was " + where + " for " + first.Text + addedUp(first.over) + c.soFar()
	if len(shown.Rows) > 1 {
		c.tell(timesPage, first.Name+" was "+where+" for longest, "+first.Text+addedUp(first.over))
	} else {
		c.tell(timesPage, said)
	}

	return shortened(said)
}

func (c *composer) describeTimes(shown *ShownTimes) string {
	said := []string{}
	for _, row := range shown.Rows {
		one := row.Name + ": " + row.Text
		if row.ComparedText != nil {
			one += ", and " + *row.ComparedText + " " + inPeriod(c.at.spoken())
		}
		if row.Target != nil {
			one += ", " + lowered(row.Target.DifferenceText)
		}
		said = append(said, one+c.when(row.Spans))
	}
	if len(said) == 0 {
		return ""
	}

	return shown.Label + ". " + strings.Join(said, ". ") + "."
}

// spokenSpans is how many times are said of one row, before the rest are only counted.
const spokenSpans = 5

// when says in words what is drawn: the longest times in order, and how many more there were.
func (c *composer) when(spans []TimeSpan) string {
	was := slices.DeleteFunc(slices.Clone(spans), func(one TimeSpan) bool { return one.So == nil || !*one.So })
	if len(was) == 0 {
		return ""
	}
	more := max(len(was)-spokenSpans, 0)
	slices.SortStableFunc(was, func(a, b TimeSpan) int { return cmp.Compare(b.To.Sub(b.From), a.To.Sub(a.From)) })
	was = was[:len(was)-more]
	slices.SortFunc(was, func(a, b TimeSpan) int { return a.From.Compare(b.From) })
	said := make([]string, len(was))
	for i, one := range was {
		from, to := one.From.In(c.at.zone), one.To.In(c.at.zone)
		until := to.Format("2 January, 15:04")
		if from.YearDay() == to.YearDay() && from.Year() == to.Year() {
			until = to.Format("15:04")
		}
		said[i] = from.Format("2 January, 15:04") + " to " + until
	}
	if more > 0 {
		said[len(said)-1] += ", and " + strconv.Itoa(more) + " shorter " + map[bool]string{true: "time", false: "times"}[more == 1]
	}

	return ". When: " + strings.Join(said, "; ")
}

func (c *composer) alertsMessage(shown *ShownAlerts) string {
	if shown.Problem != nil {
		return ""
	}
	said := counted(shown.Count, "alert")
	if shown.Count == 0 {
		said = "No alerts"
	}
	said += c.soFar()
	if shown.ComparedCount != nil && !c.at.open() {
		before := *shown.ComparedCount
		switch by := shown.Count - before; {
		case by == 0 && before == 0:
			said += ", as " + inPeriod(c.at.spoken())
		case by == 0:
			said += ", as many as " + inPeriod(c.at.spoken())
		case by > 0:
			said += ", " + strconv.Itoa(by) + " more than " + inPeriod(c.at.spoken())
		default:
			said += ", " + strconv.Itoa(-by) + " fewer than " + inPeriod(c.at.spoken())
		}
	}
	verb := " were raised"
	if shown.Count == 1 {
		verb = " was raised"
	}
	number, rest, _ := strings.Cut(said, ",")
	if rest != "" {
		rest = "," + rest
	}
	c.tell(alertsPage, number+verb+rest)

	return said
}

func actionsMessage(texts PageTexts) string {
	open := 0
	for _, action := range texts.Actions {
		if action.State == "open" {
			open++
		}
	}
	said := ""
	switch {
	case open > 0:
		said = counted(open, "open action")
	case len(texts.Actions) > 0:
		said = "Every action is done"
	}
	if texts.Decision == nil {
		return said
	}
	if said == "" {
		return "One decision to make"
	}

	return said + ", and one decision to make"
}

func (c *composer) aboutMessage(shown ContentPage) string {
	seen := []string{}
	for _, one := range shown.Devices {
		if !slices.Contains(seen, one.Device) {
			seen = append(seen, one.Device)
		}
	}
	if len(seen) == 0 {
		return "What stands behind these pages"
	}
	if len(seen) == 1 {
		return seen[0] + " stands behind these pages"
	}

	return counted(len(seen), "device") + " stand behind these pages"
}

// longer says that the compared period has not as many days, which decides how to read what adds up
// (US4 scenario 2).
func (f frame) longer() string {
	switch by := f.before.days() - f.period.days(); {
	case by > 0:
		return ", which is " + counted(by, "day") + " longer"
	case by < 0:
		return ", which is " + counted(-by, "day") + " shorter"
	}

	return ""
}

// summary is two to five sentences for the first page. There is none before every figure is there.
func (c *composer) summary() string {
	var short []string
	covered := map[string]bool{}
	for _, q := range c.asked {
		answer := c.answers[q.Key()]
		if answer == nil {
			return ""
		}
		covered[q.Device] = true
		if q.From.Equal(c.at.from) && answer.Problem == nil && answer.Covered < devices.LowCoverage && answer.Device != "" && q.Detail != devices.LineDetail &&
			!slices.Contains(short, answer.Device) {
			short = append(short, answer.Device)
		}
	}
	if c.wantsAlerts && c.alerts == nil {
		return ""
	}
	if len(covered) == 0 {
		covered = map[string]bool{}
		for _, device := range c.definition.devices() {
			covered[device] = true
		}
	}
	within := " from "
	switch {
	case c.at.unit == "month" || c.at.unit == "year":
		within = " in "
	case c.at.period.days() == 1:
		within = " on "
	}
	first := "This report covers " + counted(len(covered), "device") + within + c.at.period.label(c.at.unit)
	if c.at.before != nil {
		first += ", compared with " + c.at.spoken() + c.at.longer()
	}
	said, taken := []string{first}, map[string]int{}
	for _, one := range c.facts {
		most := 1
		if one.component == figuresPage {
			most = 2
		}
		if taken[one.component] < most && len(said) < 4 && !slices.Contains(said, one.text) {
			taken[one.component]++
			said = append(said, one.text)
		}
	}
	switch {
	case len(short) > 0:
		said = append(said, "Readings are missing for "+someOf(short)+", as the last page shows")
	case len(said) < 2:
		said = append(said, "The readings are complete enough for every figure")
	}
	text := strings.Join(said, ". ") + "."
	if len([]rune(text)) > maxBody {
		text = strings.Join(said[:2], ". ") + "."
	}

	return text
}
