package reports

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The periods a report can have.
var units = []string{oneDay, "week", "month", "quarter", "year", chosenDates}

const (
	// yearBefore compares a period with the same one a year earlier.
	yearBefore = "year_before"
	// weekBefore compares a day with the same weekday a week earlier: a Monday beside a Sunday
	// mostly shows the weekend.
	weekBefore = "week_before"
)

// comparisonsOf are what a period of a unit can stand beside, the usual one first.
func comparisonsOf(unit string) []string {
	if unit == oneDay {
		return []string{weekBefore, "previous", yearBefore, "none"}
	}

	return []string{"previous", yearBefore, "none"}
}

var currencyShape = regexp.MustCompile(`^[A-Z]{3}$`)

// parse reads a definition: its fields, their limits, and that everything a page, a group or
// a target points to is in it. What the readings themselves allow is check's.
func parse(value php.Value, path string) (*Definition, *api.Invalid) {
	invalid := &api.Invalid{}
	fields := object(value, path, invalid)
	definition := &Definition{
		Title: fields.text("title", maxTitle), Subtitle: fields.textOrNull("subtitle", maxSubtitle), Audience: fields.textOrNull("audience", maxAudience),
		Timezone: fields.textOrNull("timezone", 64), Measures: []Measure{}, Groups: []Group{}, Targets: []Target{}, Pages: []Page{},
	}
	if definition.Timezone != nil && !isZone(*definition.Timezone) {
		fields.refuse("timezone", "Choose a time zone such as Europe/London.")
	}
	period := fields.sub("period")
	definition.Period.Unit = period.one("unit", false, units...)
	definition.Period.Comparison = period.one("comparison", true, comparisonsOf(definition.Period.Unit)...)
	period.done()

	fields.each("measures", 1, maxMeasures, "measure", func(r *reader) { definition.Measures = append(definition.Measures, measureFrom(r)) })
	fields.each("groups", 0, maxGroups, "group", func(r *reader) {
		group := Group{ID: r.id("id"), Name: r.text("name", maxName), DeviceUUIDs: []string{}}
		for i, item := range r.list("device_uuids", 1, maxDevices, "device") {
			device, valid := uuid(item)
			if !valid {
				r.refuse("device_uuids."+strconv.Itoa(i), "Send a UUID.")
			}
			group.DeviceUUIDs = append(group.DeviceUUIDs, device)
		}
		definition.Groups = append(definition.Groups, group)
	})
	fields.each("targets", 0, maxTargets, "target", func(r *reader) {
		target := Target{Measure: r.id("measure"), Figure: r.text("figure", 200), Value: r.number("value"),
			Better: r.one("better", false, "lower", "higher"), For: r.one("for", false, units...), SetBy: r.setBy("set_by")}
		if days := r.whole("for_days", 1, 366, 0); target.For == chosenDates {
			// Chosen dates have no length of their own.
			if target.ForDays = days; days == 0 && target.Value != nil && forItsPeriod(target.Figure) {
				r.refuse("for_days", "Say for how many days this target is.")
			}
		}
		if r.value("group") != nil {
			group := r.id("group")
			target.Group = &group
		}
		definition.Targets = append(definition.Targets, target)
	})
	fields.each("pages", 0, maxPages, "page", func(r *reader) { definition.Pages = append(definition.Pages, pageFrom(r)) })
	fields.done()
	if invalid.Any() {
		return nil, invalid
	}
	definition.finish()
	definition.connected(fields)

	return definition, invalid
}

func isZone(name string) bool {
	fields := php.NewObject()
	fields.Set("zone", name)

	return !rules.Validate(fields, [][2]string{{"zone", "timezone"}}).Any()
}

func measureFrom(r *reader) Measure {
	measure := Measure{ID: r.id("id"), Name: r.text("name", maxName), Readings: []Reading{}}
	r.each("readings", 1, maxDevices, "device", func(one *reader) {
		measure.Readings = append(measure.Readings, Reading{DeviceUUID: one.uuid("device_uuid"), ParameterUUID: one.uuid("parameter_uuid")})
	})
	if r.value("limit") != nil {
		limit := r.sub("limit")
		value := limit.number("value")
		if value == nil {
			limit.refuse("value", "Enter the limit.")
			value = new(float64)
		}
		measure.Limit = &Limit{Value: *value, SetBy: limit.one("set_by", true, "person", "agent", "assistant")}
		limit.done()
	}
	if r.value("price") != nil {
		price := r.sub("price")
		amount := price.number("amount")
		if amount == nil || *amount < 0 {
			price.refuse("amount", "Enter the price of one unit.")
			amount = new(float64)
		}
		currency, _ := price.value("currency").(string)
		if !currencyShape.MatchString(currency) {
			price.refuse("currency", "Use the three letters of a currency, such as EUR.")
		}
		measure.Price = &Price{Amount: *amount, Currency: currency, SetBy: price.setBy("set_by")}
		price.done()
	}

	return measure
}

func pageFrom(r *reader) Page {
	page := Page{ID: r.id("id"), Component: r.one("component", false, components...)}
	of := func(field string) *Of { return ofFrom(r, field) }
	switch page.Component {
	case figuresPage:
		page.Figures = &Figures{Items: []Figure{}}
		r.each("items", 1, maxFigures, "figure", func(one *reader) {
			page.Figures.Items = append(page.Figures.Items, Figure{Measure: one.id("measure"), Figure: one.text("figure", 200), Of: ofFrom(one, "of"),
				Label: one.textOrNull("label", maxName)})
		})
	case comparisonPage:
		shown := &Comparison{Draw: r.one("draw", true, "bars", "doughnut", "pie"), Rows: r.one("rows", false, "groups", "devices"), Columns: []Column{},
			Combined: r.yes("combined"), PrintDevices: r.yes("print_devices")}
		r.each("columns", 1, maxColumns, "column", func(one *reader) {
			shown.Columns = append(shown.Columns, Column{Measure: one.id("measure"), Figure: one.text("figure", 200), Label: one.textOrNull("label", maxName)})
		})
		switch order := r.value("order_by").(type) {
		case nil:
		case string:
			if order != "target" {
				r.refuse("order_by", "Choose a column by its number from 0, or target.")
			}
			shown.OrderBy = &Order{Target: true}
		default:
			shown.OrderBy = &Order{Column: r.whole("order_by", 0, max(len(shown.Columns)-1, 0), 0)}
		}
		page.Comparison = shown
	case trendPage:
		shown := &Trend{Measure: r.id("measure"), Series: []*Of{}, Bucket: r.one("bucket", true, "", hourly, daily, weekly), Compared: r.yes("compared")}
		for i, item := range r.list("series", 0, maxSeries, "line") {
			shown.Series = append(shown.Series, ofOf(item, r.at("series")+"."+strconv.Itoa(i), r.invalid))
		}
		if len(shown.Series) == 0 {
			shown.Series = []*Of{nil}
		}
		page.Trend = shown
	case timesPage:
		page.Times = &Times{Measure: r.id("measure"), Figure: r.text("figure", 200), Rows: r.one("rows", false, "groups", "devices"), Of: of("of"), When: r.yes("when")}
	case alertsPage:
		page.Alerts = &Alerts{Of: of("of"), Show: r.one("show", true, "list", "groups"), Most: r.whole("most", 1, maxListed, defaultListed)}
	}

	return page
}

func ofFrom(r *reader, field string) *Of { return ofOf(r.value(field), r.at(field), r.invalid) }

// ofOf reads `null`, `{"group": id}` or `{"device": uuid}`.
func ofOf(value php.Value, path string, invalid *api.Invalid) *Of {
	if value == nil {
		return nil
	}
	fields := object(value, path, invalid)
	of := &Of{}
	if fields.value("group") != nil {
		group := fields.id("group")
		of.Group = &group
	}
	if fields.value("device") != nil {
		device := fields.uuid("device")
		of.Device = &device
	}
	if (of.Group == nil) == (of.Device == nil) {
		invalid.Add(path, "Name a group or a device, or send null for all devices.")
	}
	fields.done()

	return of
}

// finish puts the page about the data last, and adds it where it is missing (FR-002).
func (d *Definition) finish() {
	about := Page{ID: aboutPage, Component: aboutPage}
	pages := make([]Page, 0, len(d.Pages)+1)
	found := false
	for _, page := range d.Pages {
		if page.Component != aboutPage {
			pages = append(pages, page)

			continue
		}
		if !found {
			about, found = page, true
		}
	}
	for !found && slices.ContainsFunc(pages, func(page Page) bool { return page.ID == about.ID }) {
		about.ID += "_"
	}
	d.Pages = append(pages, about)
	for i := range d.Pages {
		// Parts of a whole are read against the whole.
		if shown := d.Pages[i].Comparison; shown != nil && shown.Draw != "bars" {
			shown.Combined = true
		}
		if shown := d.Pages[i].Trend; shown != nil && shown.Bucket == "" {
			shown.Bucket = usualBucket(d.Period.Unit)
		}
	}
}

// usualBucket is the step of a line where nobody chose one.
func usualBucket(unit string) string {
	if unit == oneDay {
		return hourly
	}

	return daily
}

// connected refuses what is named twice, and what points to nothing in the report.
func (d *Definition) connected(fields *reader) {
	refuse := fields.refuse
	unique := func(kind string, ids []string) {
		for i, id := range ids {
			if slices.Index(ids, id) != i {
				refuse(kind+"."+strconv.Itoa(i)+".id", "This id is used twice.")
			}
		}
	}
	var measures, groups, pages []string
	for i, measure := range d.Measures {
		at := "measures." + strconv.Itoa(i)
		measures = append(measures, measure.ID)
		seen := map[string]bool{}
		for j, reading := range measure.Readings {
			if seen[reading.DeviceUUID] {
				refuse(at+".readings."+strconv.Itoa(j), "Each device has one reading in a measure.")
			}
			seen[reading.DeviceUUID] = true
		}
	}
	for _, page := range d.Pages {
		pages = append(pages, page.ID)
	}
	if len(d.Pages) > maxPages {
		refuse("pages", "Use at most "+counted(maxPages, "page")+", with the one about the data.")
	}
	if devices := len(d.devices()); devices > maxDevices {
		refuse("measures", "A report covers at most "+counted(maxDevices, "device")+"; this one names "+strconv.Itoa(devices)+".")
	}
	total := 0
	for _, measure := range d.Measures {
		total += len(measure.Readings)
	}
	if total > maxReadings {
		refuse("measures", "A report reads at most "+counted(maxReadings, "reading")+"; this one names "+strconv.Itoa(total)+".")
	}
	named, placed := d.devices(), map[string]string{}
	for i, group := range d.Groups {
		groups = append(groups, group.ID)
		for j, device := range group.DeviceUUIDs {
			at := "groups." + strconv.Itoa(i) + ".device_uuids." + strconv.Itoa(j)
			if other, twice := placed[device]; twice {
				refuse(at, "This device is already in "+other+". A device in two groups would be counted twice.")
			}
			placed[device] = group.Name
			if !slices.Contains(named, device) {
				refuse(at, "No measure of the report has a reading of this device.")
			}
		}
	}
	unique("measures", measures)
	unique("groups", groups)
	unique("pages", pages)

	seen := map[string]bool{}
	for i, target := range d.Targets {
		at, group := "targets."+strconv.Itoa(i), ""
		if target.Group != nil {
			group = *target.Group
			if d.group(group) == nil {
				refuse(at+".group", "The report has no such group.")
			}
		}
		if d.measure(target.Measure) == nil {
			refuse(at+".measure", "The report has no such measure.")
		}
		key := strings.Join([]string{target.Measure, target.Figure, group}, "\x00")
		if seen[key] {
			refuse(at, "This figure already has a target.")
		}
		seen[key] = true
	}
}

// fact is what is known of a reading: its device's configuration has it, or had it.
type fact struct {
	device, label, unit, kind string
	// states are the values the profile lists for a state, none when it lists none.
	states []string
}

// checker checks a parsed definition against what its readings are.
type checker struct {
	definition *Definition
	// facts are the readings the organization's devices have.
	facts map[Reading]fact
	// before is the report as it is saved, nil for a new one. What it names already may stay
	// when the device is gone or no longer has the reading.
	before *Definition
	// mayAdd is whether the person may see devices, and so name another one.
	mayAdd bool
	path   string

	invalid *api.Invalid
}

func (c *checker) refuse(field, message string) { c.invalid.Add(c.path+"."+field, message) }

// kept is whether the saved report has the measure with the same readings.
func (c *checker) kept(measure Measure) bool {
	if c.before == nil {
		return false
	}
	old := c.before.measure(measure.ID)

	return old != nil && slices.Equal(old.Readings, measure.Readings)
}

// check refuses readings the devices do not have, measures of two units or kinds, and figures
// their measure cannot give.
func (c *checker) check() *api.Invalid {
	c.invalid = &api.Invalid{}
	var known []Reading
	if c.before != nil {
		known = c.before.readings()
	}
	kinds := map[string]string{}
	for i, measure := range c.definition.Measures {
		at := "measures." + strconv.Itoa(i)
		for j, reading := range measure.Readings {
			if slices.Contains(known, reading) {
				continue
			}
			if !c.mayAdd {
				c.refuse(at+".readings."+strconv.Itoa(j), "You need to see the organization's devices to add a reading.")
			} else if _, found := c.facts[reading]; !found {
				c.refuse(at+".readings."+strconv.Itoa(j), "Choose a number, a counter or a state that a device of this organization reports.")
			}
		}
		kinds[measure.ID] = c.kindOf(at, measure)
	}
	for i, target := range c.definition.Targets {
		measure := c.definition.measure(target.Measure)
		at := "targets." + strconv.Itoa(i)
		c.figure(at+".figure", measure, kinds[target.Measure], target.Figure, len(c.covered(measure, groupOf(target.Group))) > 1)
	}
	for i := range c.definition.Pages {
		c.page("pages."+strconv.Itoa(i), &c.definition.Pages[i], kinds)
	}

	return c.invalid
}

func groupOf(id *string) *Of {
	if id == nil {
		return nil
	}

	return &Of{Group: id}
}

// kindOf is the one kind of a measure's readings, "" when it is not known.
func (c *checker) kindOf(at string, measure Measure) string {
	first, mixed := fact{}, false
	for i, reading := range measure.Readings {
		found, isKnown := c.facts[reading]
		if !isKnown {
			continue
		}
		if first.kind == "" {
			first = found

			continue
		}
		field, message := at+".readings."+strconv.Itoa(i), ""
		switch {
		case found.kind != first.kind:
			message = found.device + "'s " + found.label + " is " + kindName(found.kind) + ", and " + first.device + "'s " + first.label + " is " + kindName(first.kind) + "."
		case found.unit != first.unit:
			message = found.device + "'s " + found.label + " is " + inUnit(found.unit) + ", and " + first.device + "'s " + first.label + " is " + inUnit(first.unit) + "."
		default:
			continue
		}
		mixed = true
		// A unit that changed in a profile does not stop the rest of the report from being
		// saved; its draft says so.
		if !c.kept(measure) {
			c.refuse(field, message+" A measure has one kind and one unit.")
		}
	}
	if mixed {
		return ""
	}
	if first.kind != "" && first.kind != kindNumber && measure.Limit != nil {
		c.refuse(at+".limit", "Only a number has a limit, and "+measure.Name+" is "+kindName(first.kind)+".")
	}
	if first.kind != "" && first.kind != kindCounter && measure.Price != nil {
		c.refuse(at+".price", "Only a counter has a price, and "+measure.Name+" is "+kindName(first.kind)+".")
	}

	return first.kind
}

func kindName(kind string) string {
	return map[string]string{kindNumber: "a number", kindCounter: "a counter", kindState: "a state"}[kind]
}

func inUnit(unit string) string {
	if unit == "" {
		return "without a unit"
	}

	return "in " + unit
}

// covered are the measure's devices that of names.
func (c *checker) covered(measure *Measure, of *Of) []string {
	var devices []string
	if measure == nil {
		return nil
	}
	for _, reading := range measure.Readings {
		switch {
		case of == nil:
		case of.Device != nil:
			if reading.DeviceUUID != *of.Device {
				continue
			}
		case of.Group != nil:
			if group := c.definition.group(*of.Group); group == nil || !slices.Contains(group.DeviceUUIDs, reading.DeviceUUID) {
				continue
			}
		}
		devices = append(devices, reading.DeviceUUID)
	}

	return devices
}

// of refuses devices that are not in the report or not in the measure, and says how many of
// the measure's are named.
func (c *checker) of(at string, measure *Measure, of *Of) int {
	if of != nil && of.Group != nil && c.definition.group(*of.Group) == nil {
		c.refuse(at, "The report has no such group.")

		return 0
	}
	if measure == nil {
		return 0
	}
	devices := len(c.covered(measure, of))
	if devices == 0 {
		c.refuse(at, "No device here has a reading in "+measure.Name+".")
	}

	return devices
}

// figure refuses a figure that the measure cannot give. several is whether it is for more
// than one device.
func (c *checker) figure(at string, measure *Measure, kind, figure string, several bool) {
	if measure == nil {
		return
	}
	state := stateOf(figure)
	switch {
	case kind == "" && !aFigure(figure), kind != "" && state != "" && kind != kindState, kind != "" && state == "" && !slices.Contains(figuresOf[kind], figure):
		c.refuse(at, c.noFigure(measure, kind, figure))
	case c.definition.Period.Unit == oneDay && byDay(figure):
		c.refuse(at, "A report of one day has no figure for each day. Choose total.")
	case kind == kindState && state != "" && !c.hasState(measure, state):
		c.refuse(at, measure.Name+" has no state “"+state+"”.")
	case needsLimit(figure) && measure.Limit == nil:
		c.refuse(at, "Set a limit for "+measure.Name+" first.")
	case figure == "cost" && measure.Price == nil:
		c.refuse(at, "Set a price for "+measure.Name+" first.")
	case several && ofOneDevice(figure):
		c.refuse(at, "This figure is for one device. Choose a device, or another figure.")
	}
}

func (c *checker) noFigure(measure *Measure, kind, figure string) string {
	if kind == "" {
		return "There is no figure “" + figure + "”."
	}
	fitting := slices.Clone(figuresOf[kind])
	if kind == kindState {
		fitting = append([]string{timeIn + "<state>", share + timeIn + "<state>"}, fitting...)
	}

	return measure.Name + " is " + kindName(kind) + " and has no “" + figure + "”. Choose " + or(fitting) + "."
}

// hasState is whether a device of the measure can be in the state. One whose profile does not
// list its states can be in any.
func (c *checker) hasState(measure *Measure, state string) bool {
	for _, reading := range measure.Readings {
		found, isKnown := c.facts[reading]
		if !isKnown || len(found.states) == 0 || slices.Contains(found.states, state) {
			return true
		}
	}

	return false
}

// rows says how many rows a page has, and refuses groups where the report has none.
func (c *checker) rows(at, by string, measure *Measure, of *Of) int {
	if by == "devices" {
		return len(c.covered(measure, of))
	}
	if len(c.definition.Groups) == 0 {
		c.refuse(at+".rows", "The report has no groups. Choose devices.")

		return 0
	}
	rows, grouped := 0, 0
	for i := range c.definition.Groups {
		if devices := len(c.covered(measure, &Of{Group: &c.definition.Groups[i].ID})); devices > 0 {
			rows, grouped = rows+1, grouped+devices
		}
	}
	// Devices in no group stand in a last row.
	if measure != nil && grouped < len(measure.Readings) {
		rows++
	}

	return rows
}

func (c *checker) page(at string, page *Page, kinds map[string]string) {
	named := func(field, id string) *Measure {
		measure := c.definition.measure(id)
		if measure == nil {
			c.refuse(at+"."+field, "The report has no such measure.")
		}

		return measure
	}
	switch {
	case page.Figures != nil:
		for i, item := range page.Figures.Items {
			one := "items." + strconv.Itoa(i)
			measure := named(one+".measure", item.Measure)
			c.figure(at+"."+one+".figure", measure, kinds[item.Measure], item.Figure, c.of(at+"."+one+".of", measure, item.Of) > 1)
		}
	case page.Comparison != nil:
		c.comparison(at, page.Comparison, kinds, named)
	case page.Trend != nil:
		c.trend(at, page.Trend, kinds, named)
	case page.Times != nil:
		shown := page.Times
		measure := named("measure", shown.Measure)
		if c.of(at+".of", measure, shown.Of) == 0 {
			return
		}
		rows := c.rows(at, shown.Rows, measure, shown.Of)
		if !isTime(shown.Figure) {
			c.refuse(at+".figure", "This page shows a time: time_above, time_below or time_in:<state>.")
		} else {
			c.figure(at+".figure", measure, kinds[shown.Measure], shown.Figure, true)
		}
		if shown.When && (shown.Rows != "devices" || rows > maxTimedRows) {
			c.refuse(at+".when", "When it was can be drawn for up to "+counted(maxTimedRows, "device")+".")
		}
	case page.Alerts != nil:
		shown := page.Alerts
		if shown.Of != nil && (shown.Of.Group == nil || c.definition.group(*shown.Of.Group) == nil) {
			c.refuse(at+".of", "Choose a group of the report, or send null for all its devices.")
		}
		if shown.Show == "groups" && len(c.definition.Groups) == 0 {
			c.refuse(at+".show", "The report has no groups. Choose list.")
		}
	}
}

func (c *checker) comparison(at string, shown *Comparison, kinds map[string]string, named func(field, id string) *Measure) {
	for i, column := range shown.Columns {
		one := "columns." + strconv.Itoa(i)
		measure := named(one+".measure", column.Measure)
		rows := c.rows(at, shown.Rows, measure, nil)
		c.figure(at+"."+one+".figure", measure, kinds[column.Measure], column.Figure, shown.Rows == "groups")
		if shown.Draw == "bars" || measure == nil || i > 0 {
			continue
		}
		switch {
		case len(shown.Columns) > 1:
			c.refuse(at+".columns", "A "+shown.Draw+" shows one figure.")
		case !addsUp(column.Figure):
			c.refuse(at+"."+one+".figure", "A "+shown.Draw+" shows parts of a whole, and this figure does not add up. Choose bars, or a total, a cost, a time or a count.")
		case rows > 0 && (rows < leastSlices || rows > maxSlices):
			c.refuse(at+".draw", "A "+shown.Draw+" has "+strconv.Itoa(leastSlices)+" to "+strconv.Itoa(maxSlices)+" parts; this one would have "+strconv.Itoa(rows)+".")
		}
	}
	if shown.OrderBy != nil && !shown.OrderBy.Target && shown.OrderBy.Column >= len(shown.Columns) {
		c.refuse(at+".order_by", "The page has no such column.")
	}
}

func (c *checker) trend(at string, shown *Trend, kinds map[string]string, named func(field, id string) *Measure) {
	measure := named("measure", shown.Measure)
	kind := kinds[shown.Measure]
	if kind == kindState {
		c.refuse(at+".measure", "A trend shows a number or a counter. Use the page for times to show a state.")
	}
	if shown.Compared && len(shown.Series) > 1 {
		c.refuse(at+".compared", "The period before can stand beside one line, and this page has "+strconv.Itoa(len(shown.Series))+".")
	}
	if c.definition.Period.Unit == oneDay && shown.Bucket != hourly {
		c.refuse(at+".bucket", "A day is drawn by the hour. Choose 1h.")
	}
	if points := pointsIn(c.definition.Period.Unit, shown.Bucket); points > maxChartPoints {
		c.refuse(at+".bucket", "Hours of a whole "+periodWord(c.definition.Period.Unit)+" are too many points to read. Choose days.")
	}
	if shown.Compared && kind == kindCounter && shown.Bucket == daily && c.definition.Period.Unit == "year" {
		c.refuse(at+".bucket", "Days of a whole year beside the year before are too many bars to read. Choose weeks.")
	}
	seen := []string{}
	for i, of := range shown.Series {
		field := at + ".series." + strconv.Itoa(i)
		devices := c.of(field, measure, of)
		if devices > 1 && kind == kindNumber {
			c.refuse(field, "A number has one line for each device. Choose a device.")
		}
		key := ofKey(of)
		if slices.Contains(seen, key) {
			c.refuse(field, "This line is already on the page.")
		}
		seen = append(seen, key)
	}
}

func ofKey(of *Of) string {
	switch {
	case of == nil:
		return ""
	case of.Group != nil:
		return "group " + *of.Group
	}

	return "device " + *of.Device
}

// pointsIn is the most points a line has with a bucket.
func pointsIn(unit, bucket string) int {
	days := map[string]int{oneDay: 1, "week": 7, "month": 31, "quarter": 92}[unit]
	if days == 0 {
		// A year, and chosen dates may be as long.
		days = 366
	}
	hours := map[string]int{"1h": 1, "1d": 24, "1w": 168}[bucket]
	if hours == 0 {
		return 0
	}

	return int(math.Ceil(float64(days*24) / float64(hours)))
}
