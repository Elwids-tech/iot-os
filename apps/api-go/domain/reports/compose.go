package reports

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/domain/devices"
)

// composer writes the content of an edition from its definition, its texts and the answers there
// are. It reads nothing itself: what it asks for and has no answer to is what is still to be read.
type composer struct {
	definition   *Definition
	texts        Texts
	at           frame
	organization string
	logo         bool
	// names are the devices' names now, for one that has no answer yet.
	names   map[string]string
	answers map[string]*devices.PeriodReading
	alerts  *alertsRead
	// earlier is the issued edition that fromEarlier, some of the answers, come from.
	earlier     *earlierEdition
	fromEarlier []*devices.PeriodReading

	asked   []devices.Question
	isAsked map[string]bool
	// wantsAlerts is whether a page shows alerts.
	wantsAlerts bool
	noted       []Note
	// doubted are the measures whose limit a page uses and no person has confirmed.
	doubted []*Measure
	// confirmed is whether the person who issues it accepts those limits.
	confirmed bool
	// issuedFor is whose schedule issues the edition by itself, empty when a person does.
	issuedFor string
	facts     []sentence
}

// compose writes the document. It can be called once.
func (c *composer) compose() *Content {
	c.isAsked = map[string]bool{}
	d := c.definition
	content := &Content{SchemaVersion: schemaVersion, CalculationVersion: calculationVersion, Title: d.Title, Subtitle: d.Subtitle, Organization: c.organization, Logo: c.logo,
		Timezone: c.at.zone.String(), Period: c.shownPeriod(c.at.period), Pages: []ContentPage{}}
	if c.at.open() {
		content.Period.CountedUntil = new(c.at.until.UTC().Truncate(time.Second))
		c.note(noteUnfinished, content.Period.Label+" is counted until "+c.at.until.In(c.at.zone).Format("2 January, 15:04")+".")
	}
	if c.at.before != nil {
		content.Compared = new(c.shownPeriod(*c.at.before))
	}
	first := -1
	for i := range d.Pages {
		page := &d.Pages[i]
		shown := c.page(page)
		content.Pages = append(content.Pages, shown)
		if first < 0 && page.Component != textPage && page.Component != actionsPage && page.Component != aboutPage {
			first = i
		}
	}
	// The summary needs every page, so it is written last.
	if first >= 0 && content.Pages[first].Body == nil {
		if summary := c.summary(); summary != "" {
			content.Pages[first].Body = &Said{summary, "platform"}
		}
	}

	return content
}

func (c *composer) shownPeriod(s span) ShownPeriod {
	return ShownPeriod{StartsOn: s.first.Format(day), EndsOn: s.last.Format(day), Label: s.label(c.at.unit), Days: s.days()}
}

// note adds what a reader must know, once.
func (c *composer) note(code, message string) { c.noteOf(nil, nil, code, message) }

// noteOf adds one about some measures and devices. The same said of another measure is one note.
func (c *composer) noteOf(measures, names []string, code, message string) {
	if message == "" {
		return
	}
	i := slices.IndexFunc(c.noted, func(one Note) bool { return one.Code == code && one.Message == message })
	if i < 0 {
		c.noted = append(c.noted, Note{code, message, slices.Clone(measures), slices.Clone(names)})

		return
	}
	for _, measure := range measures {
		if !slices.Contains(c.noted[i].Measures, measure) {
			c.noted[i].Measures = append(c.noted[i].Measures, measure)
		}
	}
}

// measuresOf are the measures that hold a reading.
func (c *composer) measuresOf(reading Reading) []string {
	var found []string
	for _, measure := range c.definition.Measures {
		if slices.Contains(measure.Readings, reading) {
			found = append(found, measure.ID)
		}
	}

	return found
}

// doubt remembers a measure whose limit a page uses and an AI chose.
func (c *composer) doubt(measure *Measure) bool {
	if measure.Limit == nil || measure.Limit.SetBy == "person" || c.confirmed {
		return false
	}
	if !slices.Contains(c.doubted, measure) {
		c.doubted = append(c.doubted, measure)
	}

	return true
}

func (c *composer) page(page *Page) ContentPage {
	shown, texts := ContentPage{ID: page.ID, Component: page.Component}, c.texts[page.ID]
	said := ""
	switch {
	case page.Figures != nil:
		for i, item := range page.Figures.Items {
			shown.Figures = append(shown.Figures, c.figure("f"+strconv.Itoa(i+1), item))
		}
		said = c.figuresMessage(shown.Figures)
	case page.Comparison != nil:
		shown.Comparison = c.comparison(page.Comparison)
		said = c.comparisonMessage(shown.Comparison)
	case page.Trend != nil:
		shown.Trend = c.trend(page.Trend, texts.MarkedDay)
		said = shown.Trend.message(c)
	case page.Times != nil:
		shown.Times = c.times(page.Times)
		said = c.timesMessage(shown.Times)
	case page.Alerts != nil:
		c.wantsAlerts = true
		shown.Alerts = c.alertsPage(page.Alerts, texts.Listed)
		said = c.alertsMessage(shown.Alerts)
	case page.Component == actionsPage:
		shown.Actions, shown.Decision = append([]Action{}, texts.Actions...), texts.Decision
		for i := range shown.Actions {
			// Who set it is for the author, with the texts.
			shown.Actions[i].SetBy = ""
		}
		said = actionsMessage(texts)
	case page.Component == aboutPage:
		c.about(&shown)
		said = c.aboutMessage(shown)
	}
	if texts.Message != nil {
		shown.Message = &Said{texts.Message.Text, texts.Message.By}
	} else if said != "" {
		shown.Message = &Said{said, "platform"}
	}
	if texts.Body != nil {
		shown.Body = &Said{texts.Body.Text, texts.Body.By}
	}

	return shown
}

func (c *composer) deviceName(uuid string) string {
	for _, answer := range c.answers {
		if answer.DeviceUUID == uuid && answer.Device != "" {
			return answer.Device
		}
	}
	if name := c.names[uuid]; name != "" {
		return name
	}

	return "A removed device"
}

// otherDevices is the last row of a comparison by groups: the devices in none.
const otherDevices = "Other devices"

// gathered are some devices under a name: a group, one device, or those in no group.
type gathered struct {
	name   string
	group  *string
	device *string
	// of is what targets go by; null for those in no group.
	of      *Of
	devices []string
	others  bool
}

// gather are the rows of a page: groups or devices that have a reading in one of the measures.
func (c *composer) gather(by string, measures []*Measure, of *Of) []gathered {
	var named []string
	for _, measure := range measures {
		for _, reading := range c.covered(measure, of) {
			if !slices.Contains(named, reading.DeviceUUID) {
				named = append(named, reading.DeviceUUID)
			}
		}
	}
	var rows []gathered
	if by == "devices" {
		for _, device := range named {
			row := gathered{name: c.deviceName(device), device: &device, of: &Of{Device: &device}, devices: []string{device}}
			if group := c.groupWith(device); group != nil {
				row.group = &group.ID
			}
			rows = append(rows, row)
		}

		return rows
	}
	for i := range c.definition.Groups {
		group := &c.definition.Groups[i]
		row := gathered{name: group.Name, group: &group.ID, of: &Of{Group: &group.ID}}
		for _, device := range group.DeviceUUIDs {
			if slices.Contains(named, device) {
				row.devices = append(row.devices, device)
			}
		}
		if len(row.devices) > 0 {
			rows = append(rows, row)
		}
	}
	rest := gathered{name: otherDevices, others: true}
	for _, device := range named {
		if c.groupWith(device) == nil {
			rest.devices = append(rest.devices, device)
		}
	}
	if len(rest.devices) > 0 {
		rows = append(rows, rest)
	}

	return rows
}

func (c *composer) groupWith(device string) *Group {
	for i := range c.definition.Groups {
		if slices.Contains(c.definition.Groups[i].DeviceUUIDs, device) {
			return &c.definition.Groups[i]
		}
	}

	return nil
}

// readingsOf are the measure's readings of some devices.
func readingsIn(measure *Measure, devices []string) []Reading {
	var found []Reading
	for _, reading := range measure.Readings {
		if slices.Contains(devices, reading.DeviceUUID) {
			found = append(found, reading)
		}
	}

	return found
}

// computeRow is a figure of a row, null when no device of it is in the measure.
func (c *composer) computeRow(measure *Measure, figure string, row gathered) *computed {
	readings := readingsIn(measure, row.devices)
	if len(readings) == 0 {
		return nil
	}
	of := row.of
	if row.others {
		// No target is for the devices in no group.
		of = &Of{Device: new("")}
	}

	return c.compute(measure, figure, of, readings)
}

func (c *composer) comparison(asked *Comparison) *ShownComparison {
	d := c.definition
	shown := &ShownComparison{Draw: asked.Draw, PrintDevices: asked.PrintDevices && asked.Rows == "groups", Columns: []ShownColumn{}, Rows: []ShownRow{}}
	var measures []*Measure
	for _, column := range asked.Columns {
		measures = append(measures, d.measure(column.Measure))
	}
	rows := c.gather(asked.Rows, measures, nil)
	table, scales, totals := make([][]*computed, len(rows)), make([]scale, len(asked.Columns)), make([]*computed, len(asked.Columns))
	inside := make([][][]*computed, len(rows))
	for i, row := range rows {
		table[i] = make([]*computed, len(asked.Columns))
		for j, column := range asked.Columns {
			table[i][j] = c.computeRow(measures[j], column.Figure, row)
		}
		if asked.Rows != "groups" {
			continue
		}
		for _, device := range row.devices {
			cells := make([]*computed, len(asked.Columns))
			for j, column := range asked.Columns {
				cells[j] = c.computeRow(measures[j], column.Figure, gathered{of: &Of{Device: &device}, devices: []string{device}})
			}
			inside[i] = append(inside[i], cells)
		}
	}
	for j, column := range asked.Columns {
		whole := c.compute(measures[j], column.Figure, nil, measures[j].Readings)
		if (asked.Combined || asked.Draw != "bars") && !(ofOneDevice(column.Figure) && len(whole.readings) > 1) {
			totals[j] = whole
		}
		// The whole is far larger than its parts, and would take the decimals they need.
		var values []*float64
		for i := range table {
			if one := table[i][j]; one != nil {
				values = append(values, one.value)
				// Of an amount only the percentage of its difference is written.
				if quantityOf(column.Figure) != amount {
					values = append(values, one.compared)
				}
				if one.target != nil {
					values = append(values, one.target.Value)
				}
			}
		}
		scales[j] = scaleOf(column.Figure, whole.unit, values...)
		heading := ShownColumn{Measure: column.Measure, Label: c.labelOf(whole), Figure: column.Figure, Limit: c.limitOf(whole), noun: c.noun(whole, column.Label)}
		if column.Label != nil {
			heading.Label = *column.Label
		}
		if scales[j].unit == "" && scales[j].quantity != duration && scales[j].quantity != count {
			scales[j].unit = whole.readingUnit()
		}
		if scales[j].unit != "" {
			heading.Unit = &scales[j].unit
		}
		if column.Figure == "cost" {
			heading.Price = new(priceText(measures[j].Price, whole.readingUnit()))
		}
		shown.Columns = append(shown.Columns, heading)
	}
	written := func(cells []*computed) []*Cell {
		shown := make([]*Cell, len(cells))
		for j, one := range cells {
			if one != nil {
				shown[j] = c.cell(one, scales[j])
			}
		}

		return shown
	}
	lead := 0
	if asked.OrderBy != nil && !asked.OrderBy.Target {
		lead = asked.OrderBy.Column
	}
	for _, i := range c.ordered(asked.OrderBy, lead, rows, table) {
		row := ShownRow{Name: rows[i].name, Group: rows[i].group, DeviceUUID: rows[i].device, Cells: written(table[i]), Devices: []DeviceRow{}}
		for k, cells := range inside[i] {
			one := DeviceRow{Name: c.deviceName(rows[i].devices[k]), DeviceUUID: rows[i].devices[k], Cells: written(cells)}
			for _, cell := range cells {
				if cell != nil && one.Reading == nil {
					one.Reading = c.readingName(cell, cell.readings[0])
				}
			}
			row.Devices = append(row.Devices, one)
		}
		shown.Rows = append(shown.Rows, row)
	}
	if totals[0] != nil || slices.ContainsFunc(totals, func(one *computed) bool { return one != nil }) {
		name := "All devices"
		if asked.Rows == "groups" {
			name = "All groups"
			if len(rows) > 0 && rows[len(rows)-1].others {
				name = "All devices"
			}
		}
		shown.Combined = &CombinedRow{Name: name, Cells: written(totals)}
	}
	if asked.Draw == "bars" {
		shown.Bars = barsOf(lead, shown.Rows, scales[lead])
	} else {
		names, values := []string{}, []*float64{}
		for _, row := range shown.Rows {
			names, values = append(names, row.Name), append(values, valueIn(row.Cells[0]))
		}
		whole := emptyText(totals[0].problem)
		if totals[0].value != nil {
			whole = scales[0].text(*totals[0].value)
		}
		shown.Shares = sharesOf(names, values, whole)
	}
	shown.Described = c.describeComparison(shown, scales[lead], lead, totals[lead])

	return shown
}

func valueIn(cell *Cell) *float64 {
	if cell == nil {
		return nil
	}

	return cell.Value
}

// ordered is the order of the rows: by a column, the largest first, or by how far each is past its
// target, or as given. One without a value stands last.
func (c *composer) ordered(by *Order, column int, rows []gathered, table [][]*computed) []int {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	if by == nil {
		return order
	}
	// Until somebody types a target, the highest stands first.
	byTarget := by.Target && slices.ContainsFunc(table, func(row []*computed) bool { return row[column] != nil && row[column].target != nil })
	weight := func(i int) (float64, bool) {
		one := table[i][column]
		if one == nil || one.value == nil {
			return 0, false
		}
		if !byTarget {
			return *one.value, true
		}
		if one.target == nil {
			return 0, false
		}
		past := *one.value - *one.target.Value
		if *one.target.Value != 0 {
			past /= math.Abs(*one.target.Value)
		}
		if one.target.Better == "higher" {
			past = -past
		}

		return past, true
	}
	slices.SortStableFunc(order, func(a, b int) int {
		x, hasX := weight(a)
		y, hasY := weight(b)
		if hasX != hasY {
			if hasX {
				return -1
			}

			return 1
		}

		return cmp.Compare(y, x)
	})

	return order
}

// barsOf is the length that the bars of a column share.
func barsOf(column int, rows []ShownRow, s scale) *ShownBars {
	var values []float64
	take := func(cell *Cell) {
		if cell == nil {
			return
		}
		for _, value := range []*float64{cell.Value, cell.ComparedValue} {
			if value != nil {
				values = append(values, *value)
			}
		}
		if cell.Target != nil {
			values = append(values, cell.Target.Value)
		}
	}
	for _, row := range rows {
		take(row.Cells[column])
	}
	axis := axisOf(true, values...)
	if s.quantity == duration {
		axis = timeAxisOf(slices.Max(append(values, 0)))
	}

	return &ShownBars{Column: column, Lowest: axis.Lowest, Highest: axis.Highest}
}

func (c *composer) trend(asked *Trend, marked *string) *ShownTrend {
	measure := c.definition.measure(asked.Measure)
	shown := &ShownTrend{Kind: "use", Label: measure.Name, Bucket: &asked.Bucket, Lines: []TrendLine{}, Series: []TrendShown{}, Marks: []string{}, MarkedFrom: marked}
	var unit *string
	waiting := false
	for _, of := range asked.Series {
		readings := c.covered(measure, of)
		for _, compared := range []bool{false, true} {
			if compared && (!asked.Compared || c.at.before == nil) {
				continue
			}
			line := TrendShown{Name: c.ofOf(&computed{measure: measure, of: of, readings: readings}).Name, Period: "current", Points: []TrendPoint{}}
			if compared {
				line.Period = "compared"
			}
			parts, missing, problem := c.lineOf(measure, readings, asked.Bucket, compared)
			waiting = waiting || missing
			if problem != nil && shown.Problem == nil && !compared {
				shown.Problem = problem
			} else if problem != nil && compared {
				c.note(noteNoCompared, problem.Message)
			}
			for _, part := range parts {
				if part.Kind == kindNumber {
					shown.Kind, shown.Bucket = "line", nil
				}
				if part.Unit != nil {
					unit = part.Unit
				}
				if part.HasReadings() && part.Covered < devices.LowCoverage && !slices.Contains(shown.Marks, markLowCoverage) {
					shown.Marks = append(shown.Marks, markLowCoverage)
				}
				if c.isEarlier(part) && !slices.Contains(shown.Marks, markFromEdition) {
					shown.Marks = append(shown.Marks, markFromEdition)
				}
				if c.missed(part, compared) != "" && !slices.Contains(shown.Marks, markAfterGap) {
					shown.Marks = append(shown.Marks, markAfterGap)
				}
			}
			line.Points = c.points(shown.Kind, parts, asked.Bucket, compared)
			shown.Series = append(shown.Series, line)
		}
	}
	shown.Unit = unit
	values := []float64{}
	for _, series := range shown.Series {
		for _, point := range series.Points {
			for _, value := range []*float64{point.Value, point.Lowest, point.Highest} {
				if value != nil {
					values = append(values, *value)
				}
			}
		}
	}
	switch {
	case waiting:
		shown.Problem = &Problem{problemCalculating, "This chart is still being calculated."}
	case shown.Problem == nil && len(values) == 0:
		shown.Problem = &Problem{problemNoReadings, "No readings"}
	}
	if len(values) > 0 {
		shown.Lines = c.linesFor(shown, measure, asked)
		for _, line := range shown.Lines {
			values = append(values, line.Value)
		}
	}
	shown.Axis = axisOf(shown.Kind == "use", values...)
	shown.Described = c.describeTrend(shown)

	return shown
}

// lineOf are the answers behind one line. The first one says whether the reading is a number, and
// then its points are asked for as well.
func (c *composer) lineOf(measure *Measure, readings []Reading, bucket string, compared bool) (parts []*devices.PeriodReading, waiting bool, problem *Problem) {
	for _, reading := range readings {
		answer := c.answer(c.question(measure, reading, bucket, "", compared))
		if answer != nil && answer.Problem == nil && answer.Kind == kindNumber {
			covered := answer.Covered
			if answer = c.answer(c.question(measure, reading, bucket, devices.LineDetail, compared)); answer != nil {
				one := *answer
				one.Covered = covered
				answer = &one
			}
		}
		switch {
		case answer == nil:
			waiting = true
		case answer.Problem != nil:
			if problem == nil {
				problem = &Problem{answer.Problem.Code, answer.Problem.Message}
			}
		default:
			parts = append(parts, answer)
		}
	}

	return parts, waiting, problem
}

// points are those of a line, or the bars of use with nulls where nothing was reported.
func (c *composer) points(kind string, parts []*devices.PeriodReading, bucket string, compared bool) []TrendPoint {
	points := []TrendPoint{}
	if kind == "line" {
		for _, part := range parts {
			for _, point := range part.Points {
				points = append(points, TrendPoint{At: point.At, Value: tidied(point.Value), Lowest: tidied(point.Lowest), Highest: tidied(point.Highest)})
			}
		}

		return points
	}
	used := devices.BucketsOf(parts)
	if len(used) == 0 {
		return points
	}
	from, until := c.at.from, c.at.until
	if compared {
		from, until = c.at.beforeFrom, c.at.beforeTo
	}
	next := 0
	for _, at := range devices.BucketStarts(bucket, from, until, c.at.zone) {
		for next < len(used) && used[next].At.Before(at) {
			next++
		}
		one := TrendPoint{At: at, Use: true}
		if next < len(used) && used[next].At.Equal(at) {
			one.Value, one.Cut = tidied(&used[next].Increase), used[next].Partial
		}
		points = append(points, one)
	}

	return points
}

// linesFor are the limit of a number, and the target of a total for each bucket.
func (c *composer) linesFor(shown *ShownTrend, measure *Measure, asked *Trend) []TrendLine {
	lines, unit := []TrendLine{}, ""
	if shown.Unit != nil {
		unit = *shown.Unit
	}
	if shown.Kind == "line" {
		if measure.Limit != nil {
			c.doubt(measure)
			lines = append(lines, TrendLine{"limit", measure.Limit.Value, "Limit, " + limitText(measure.Limit.Value, unit)})
		}

		return lines
	}
	days := map[string]float64{"1d": 1, "1w": 7}[asked.Bucket]
	if len(asked.Series) != 1 || days == 0 {
		return lines
	}
	a, each := 0.0, map[string]string{"1d": " a day", "1w": " a week"}[asked.Bucket]
	if target, _ := c.definition.targetFor(measure.ID, "per_day", asked.Series[0], c.at.period.days()); target != nil && target.Value != nil {
		a = *target.Value * days
	} else if target, other := c.definition.targetFor(measure.ID, "total", asked.Series[0], c.at.period.days()); target != nil && target.Value != nil && !other {
		a = *target.Value / float64(c.at.period.days()) * days
	} else {
		return lines
	}

	return append(lines, TrendLine{"target", devices.Tidy(a), "Target, " + withUnit(number(a, decimalsFor(new(math.Round(a*10)/10))), unit) + each})
}

func (c *composer) times(asked *Times) *ShownTimes {
	measure := c.definition.measure(asked.Measure)
	whole := c.compute(measure, asked.Figure, asked.Of, c.covered(measure, asked.Of))
	shown := &ShownTimes{Figure: asked.Figure, Label: c.labelOf(whole), Limit: c.limitOf(whole), Rows: []TimesRow{}}
	s := scaleOf(asked.Figure, "")
	rows := c.gather(asked.Rows, []*Measure{measure}, asked.Of)
	table := make([][]*computed, len(rows))
	longest := 0.0
	for i, row := range rows {
		table[i] = []*computed{c.computeRow(measure, asked.Figure, row)}
	}
	for _, i := range c.ordered(&Order{}, 0, rows, table) {
		one := table[i][0]
		row := TimesRow{Name: rows[i].name, DeviceUUID: rows[i].device, Text: emptyText(one.problem), Value: one.value, ComparedValue: one.compared, Marks: one.marks, Problem: one.problem, over: len(one.readings)}
		if one.value != nil {
			row.Text, longest = s.text(*one.value), max(longest, *one.value)
			row.Target = one.shownTarget(s)
		}
		if one.compared != nil {
			row.ComparedText, longest = new(s.text(*one.compared)), max(longest, *one.compared)
		}
		if asked.When && len(one.readings) == 1 {
			row.Spans = c.spans(one)
		}
		shown.Rows = append(shown.Rows, row)
	}
	if len(rows) > 1 {
		total := &TimesTotal{Text: emptyText(whole.problem), Value: whole.value, ComparedValue: whole.compared}
		if whole.value != nil {
			total.Text, total.Target = s.text(*whole.value), whole.shownTarget(s)
		}
		if whole.compared != nil {
			total.ComparedText = new(s.text(*whole.compared))
		}
		shown.Combined = total
	}
	axis := timeAxisOf(longest)
	shown.Highest, shown.Steps = axis.Highest, axis.Steps
	shown.Described = c.describeTimes(shown)

	return shown
}

// spans are when a device was in a state, or above or below its limit. For a limit they come from
// the points of the line, each of which stands for a couple of hours of a month: one counts when
// the reading was past the limit at any moment of it.
func (c *composer) spans(one *computed) []TimeSpan {
	spans, reading, state := []TimeSpan{}, one.readings[0], stateOf(one.figure)
	add := func(from, to time.Time, so *bool) {
		if !to.After(from) {
			return
		}
		if last := len(spans) - 1; last >= 0 && sameSo(spans[last].So, so) {
			spans[last].To = to

			return
		}
		spans = append(spans, TimeSpan{from, to, so})
	}
	if state != "" {
		if answer := c.answer(c.question(one.measure, reading, daily, devices.SpansDetail, false)); answer != nil {
			for _, span := range answer.Spans {
				var so *bool
				if span.Known {
					so = new(span.State == state)
				}
				add(*span.From, *span.To, so)
			}
		}

		return spans
	}
	answer := c.answer(c.question(one.measure, reading, daily, devices.LineDetail, false))
	if answer == nil || one.measure.Limit == nil || len(answer.Points) == 0 {
		return spans
	}
	limit := one.measure.Limit.Value
	if first := answer.Points[0].At; first.After(c.at.from) {
		add(c.at.from, first, nil)
	}
	for i, point := range answer.Points {
		until := c.at.until
		if i < len(answer.Points)-1 {
			until = answer.Points[i+1].At
		}
		var so *bool
		if point.Value != nil {
			lowest, highest := *point.Value, *point.Value
			if point.Lowest != nil {
				lowest = *point.Lowest
			}
			if point.Highest != nil {
				highest = *point.Highest
			}
			so = new(highest >= limit)
			if one.figure == "time_below" {
				so = new(lowest < limit)
			}
		}
		add(point.At, until, so)
	}

	return spans
}

func sameSo(a, b *bool) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// about is what stands behind the pages: how complete each reading is, and the notes.
func (c *composer) about(shown *ContentPage) {
	shown.Coverage, shown.Devices, shown.Notes = []ShownCoverage{}, []ShownDevice{}, []Note{}
	type behind struct {
		current, before *devices.PeriodReading
		waiting         bool
	}
	found, order := map[Reading]*behind{}, []Reading{}
	for _, q := range slices.Clone(c.asked) {
		if q.Detail == devices.LineDetail {
			continue
		}
		reading := Reading{q.Device, q.Parameter}
		if found[reading] == nil {
			found[reading] = &behind{}
			order = append(order, reading)
		}
		one, answer := found[reading], c.answers[q.Key()]
		period := &one.before
		if q.From.Equal(c.at.from) {
			period = &one.current
		}
		switch {
		case answer == nil:
			one.waiting = true
		case *period == nil || q.Bucket == daily:
			// Read by the day it says most exactly when it was silent.
			*period = answer
		}
	}
	type together struct {
		devices []string
		ShownCoverage
	}
	groups := map[string]*together{}
	var named, zones []string
	otherDays, otherMeasures := map[string][]string{}, map[string][]string{}
	var earlierDevices, earlierMeasures []string
	// silent are the devices without readings, by the reading and the periods it is missing in.
	type missing struct {
		reading, periods string
		devices          []string
		measures         []string
	}
	var silent []*missing
	for _, reading := range order {
		one, group, measures := found[reading], c.groupWith(reading.DeviceUUID), c.measuresOf(reading)
		device := ShownDevice{Device: c.deviceName(reading.DeviceUUID), Measures: slices.Clone(measures)}
		if device.Measures == nil {
			device.Measures = []string{}
		}
		name := "All devices"
		if len(c.definition.Groups) > 0 {
			name = otherDevices
		}
		if group != nil {
			device.Group, name = &group.Name, group.Name
		}
		for i, answer := range []*devices.PeriodReading{one.before, one.current} {
			compared := i == 0
			if answer == nil {
				continue
			}
			if answer.Reading != "" {
				device.Reading = answer.Reading
			}
			if answer.Problem != nil {
				continue
			}
			covered := new(roundTo(answer.Covered, 1))
			if compared {
				device.ComparedCoveredPercent = covered
			} else {
				device.CoveredPercent = covered
			}
		}
		if groups[name] == nil {
			groups[name] = &together{ShownCoverage: ShownCoverage{Name: name}}
			named = append(named, name)
		}
		in := groups[name]
		if !slices.Contains(in.devices, reading.DeviceUUID) {
			in.devices = append(in.devices, reading.DeviceUUID)
		}
		if device.CoveredPercent != nil && (in.LowestCoveredPercent == nil || *device.CoveredPercent < *in.LowestCoveredPercent) {
			in.LowestCoveredPercent, in.LowestDevice = device.CoveredPercent, &device.Device
		}
		shown.Devices = append(shown.Devices, device)
		var without []string
		for _, compared := range []bool{false, true} {
			answer := one.current
			if compared {
				answer = one.before
			}
			if answer != nil && answer.Problem == nil {
				if c.isEarlier(answer) {
					earlierDevices, earlierMeasures = append(earlierDevices, answer.Device), append(earlierMeasures, measures...)
				}
				c.notesOn(answer, measures, compared)
				if !answer.HasReadings() {
					without = append(without, c.at.name(compared))
				}
				if zone := answer.OwnTimezone; answer.Kind == kindCounter && zone != c.at.zone.String() && !slices.Contains(otherDays[zone], answer.Device) {
					if otherDays[zone] == nil {
						zones = append(zones, zone)
					}
					otherDays[zone] = append(otherDays[zone], answer.Device)
					otherMeasures[zone] = append(otherMeasures[zone], measures...)
				}
			}
		}
		if periods := strings.Join(without, " or "); periods != "" {
			i := slices.IndexFunc(silent, func(one *missing) bool { return one.reading == device.Reading && one.periods == periods })
			if i < 0 {
				i, silent = len(silent), append(silent, &missing{reading: device.Reading, periods: periods})
			}
			silent[i].devices = append(silent[i].devices, device.Device)
			silent[i].measures = append(silent[i].measures, measures...)
		}
	}
	for _, name := range named {
		one := groups[name]
		one.Devices = len(one.devices)
		shown.Coverage = append(shown.Coverage, one.ShownCoverage)
	}
	// Devices share these notes, or a report of thirty would have thirty of each.
	for _, one := range silent {
		has := " has"
		if len(one.devices) > 1 {
			has = " have"
		}
		c.noteOf(distinct(one.measures), one.devices, markLowCoverage, someOf(one.devices)+has+" no readings of "+one.reading+" for "+one.periods+".")
	}
	for _, zone := range zones {
		own := "its own pages"
		if len(otherDays[zone]) > 1 {
			own = "their own pages"
		}
		c.noteOf(distinct(otherMeasures[zone]), otherDays[zone], markOtherDays, "The days of "+someOf(otherDays[zone])+" start at midnight in "+zone+" on "+own+", and in "+c.at.zone.String()+" here.")
	}
	if named := distinct(earlierDevices); len(named) > 0 {
		c.noteOf(distinct(earlierMeasures), named, markFromEdition, "The figures of "+someOf(named)+" for "+c.at.spoken()+" are from the edition issued on "+
			c.earlier.IssuedAt.In(c.at.zone).Format("2 January 2006")+", since their readings are no longer kept.")
	}
	for _, measure := range c.doubted {
		c.noteOf([]string{measure.ID}, nil, markUnconfirmed, "The limit of "+measure.Name+" was chosen by an AI and is not confirmed.")
	}
	if c.issuedFor != "" {
		c.noteOf(nil, nil, markIssuedAlone, issuedByItself+c.issuedFor+".")
	}
	shown.Notes = append([]Note{}, c.noted...)
}

// notesOn says what is missing behind one reading.
func (c *composer) notesOn(answer *devices.PeriodReading, measures []string, compared bool) {
	name, period := answer.Device, c.at.name(compared)
	note := func(code, message string) { c.noteOf(measures, []string{name}, code, message) }
	about := name + "'s " + answer.Reading
	if answer.HasReadings() && answer.Covered < devices.LowCoverage {
		note(markLowCoverage, about+" has readings for "+number(roundTo(answer.Covered, 1), 1)+"% of "+period+".")
	}
	if answer.Shortened() {
		note(markShortened, about+" is kept from "+answer.StartedAt.In(c.at.zone).Format("2 January 2006")+" on, so what was before is not in its figures.")
	}
	note(markAfterGap, c.missed(answer, compared))
	if answer.AcrossStart() {
		note(markAfterGap, name+" was silent when "+period+" began. What it used until it reported again counts in "+period+".")
	}
	if answer.AcrossEnd() && (compared || !c.at.open()) {
		note(markAfterGap, name+" was silent when "+period+" ended. What it used from then on counts in the period after.")
	}
	if answer.AveragesDiffer() {
		note(markAverages, about+" is not reported at an even pace, so the average of its readings is not its average over time.")
	}
}

// distinct is a list with each of its names once, in order.
func distinct(names []string) []string {
	var found []string
	for _, name := range names {
		if !slices.Contains(found, name) {
			found = append(found, name)
		}
	}

	return found
}
