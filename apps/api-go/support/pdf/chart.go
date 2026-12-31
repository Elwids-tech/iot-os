package pdf

import (
	"math"
	"time"

	"codeberg.org/go-pdf/fpdf"
)

// Charts, drawn from what a report's content says: its axis, its gaps and its texts are given,
// and nothing here works one out (ADR-072). A chart is first a list of marks at their places,
// which the tests read, and then drawn. What differs by colour also differs by its line or its
// pattern, so a page printed in black and white says the same (FR-031).

// The colours of charts and of the text on wide pages.
var (
	Ink      = Color{0x17, 0x1c, 0x26}
	Muted    = Color{0x58, 0x61, 0x70}
	Faint    = Color{0xd9, 0xdd, 0xe3}
	Tint     = Color{0xf3, 0xf5, 0xf8}
	Paper    = Color{0xff, 0xff, 0xff}
	Main     = Color{0x25, 0x7d, 0xe0}
	Before   = Color{0xd3, 0xe4, 0xf8}
	Limiting = Color{0xb4, 0x23, 0x18}
	Good     = Color{0x0b, 0x6e, 0x4f}
)

// Series are the colours of the lines of a trend and the parts of a whole, in an order whose
// neighbours stay apart for people who do not see all colours.
var Series = []Color{Main, {0xf4, 0x72, 0x30}, {0x00, 0xb8, 0x94}, {0xf2, 0xa6, 0x00}, {0xee, 0x7f, 0xac}, {0x00, 0x8a, 0x17}, {0x6a, 0x4c, 0xe2}, {0xec, 0x46, 0x47}}

// Together is the colour of the small parts drawn as one.
var Together = Color{0xb4, 0xba, 0xc4}

// dashes tell lines apart without their colour.
var dashes = [][]float64{nil, {7, 3}, {2, 2.5}, {9, 3, 2, 3}}

// The marks' names.
const (
	markBar       = "bar"
	markCompared  = "compared"
	markCut       = "cut"
	markLine      = "line"
	markRange     = "range"
	markPoint     = "point"
	markRule      = "rule"
	markGrid      = "grid"
	markSince     = "since"
	markPart      = "part"
	markPercent   = "percent"
	markLead      = "lead"
	markWas       = "was"
	markWasNot    = "was not"
	markUnknown   = "unknown"
	markLabel     = "label"
	markTargetBar = "target"
)

// mark is one thing on a chart.
type mark struct {
	name   string
	points []fpdf.PointType
	// closed joins the last point to the first.
	closed bool
	fill   *Color
	// hatch draws lines across the fill.
	hatch *Color
	line  *Color
	width float64
	dash  []float64
	text  string
	style Style
	// at is where the text goes from its point: -1 ends there, 0 is around it, 1 begins there.
	at int
}

func (d *Document) draw(marks []mark) {
	for _, one := range marks {
		if one.text != "" {
			x := one.points[0].X
			switch one.at {
			case 0:
				x -= d.Wide(one.text, one.style) / 2
			case -1:
				x -= d.Wide(one.text, one.style)
			}
			d.Text(x, one.points[0].Y, one.text, one.style)

			continue
		}
		if one.fill != nil {
			d.file.SetFillColor(one.fill[0], one.fill[1], one.fill[2])
			d.file.Polygon(one.points, "F")
		}
		if one.hatch != nil {
			d.hatch(one.points, *one.hatch)
		}
		if one.line == nil {
			continue
		}
		d.file.SetDrawColor(one.line[0], one.line[1], one.line[2])
		d.file.SetLineWidth(one.width)
		d.file.SetLineJoinStyle("round")
		d.file.SetDashPattern(one.dash, 0)
		if one.closed {
			d.file.Polygon(one.points, "D")
		} else {
			d.file.MoveTo(one.points[0].X, one.points[0].Y)
			for _, point := range one.points[1:] {
				d.file.LineTo(point.X, point.Y)
			}
			d.file.DrawPath("D")
		}
		d.file.SetDashPattern(nil, 0)
		d.file.SetLineWidth(ruleWidth)
	}
}

// hatch draws slanted lines inside a shape.
func (d *Document) hatch(points []fpdf.PointType, color Color) {
	left, top, right, bottom := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		left, right = min(left, point.X), max(right, point.X)
		top, bottom = min(top, point.Y), max(bottom, point.Y)
	}
	d.file.ClipPolygon(points, false)
	d.file.SetDrawColor(color[0], color[1], color[2])
	d.file.SetLineWidth(0.8)
	// From the page's edge, so that the lines of neighbours meet.
	const apart = 4.5
	for at := math.Floor((left-bottom)/apart) * apart; at < right-top; at += apart {
		d.file.Line(at+top, top, at+bottom, bottom)
	}
	d.file.ClipEnd()
	d.file.SetLineWidth(ruleWidth)
}

func box(name string, x, y, w, h float64) mark {
	return mark{name: name, closed: true, points: []fpdf.PointType{{X: x, Y: y}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}}}
}

func across(name string, x1, x2, y float64, color Color, width float64, dash []float64) mark {
	return mark{name: name, points: []fpdf.PointType{{X: x1, Y: y}, {X: x2, Y: y}}, line: &color, width: width, dash: dash}
}

func label(text string, x, y float64, style Style, at int) mark {
	return mark{name: markLabel, text: text, points: []fpdf.PointType{{X: x, Y: y}}, style: style, at: at}
}

// compared is how a bar of the compared period looks: light, with a dashed edge.
func compared(one mark) mark {
	one.fill, one.line, one.width, one.dash = &Before, &Muted, 0.7, []float64{2, 1.5}

	return one
}

// Scale is an axis as the content gives it, with its steps' texts.
type Scale struct {
	Lowest, Highest float64
	Steps           []Step
}

// Step is a line of a grid.
type Step struct {
	Value float64
	Text  string
}

// part is where a value is on the axis, from 0 to 1.
func (s Scale) part(value float64) float64 {
	if s.Highest <= s.Lowest {
		return 0
	}

	return min(max((value-s.Lowest)/(s.Highest-s.Lowest), 0), 1)
}

// Rule is a value drawn across a chart: a limit, or a target.
type Rule struct {
	Value float64
	// Text stands on the line. It is empty where the keys say what the line is.
	Text  string
	Limit bool
}

// Tick is a label under a chart. At is a part of its width, from 0 to 1.
type Tick struct {
	At   float64
	Text string
}

// Labels is the style of a chart's texts.
var Labels = Style{Size: 11, Color: Muted}

// frame is what trends share: the grid with its steps, the ticks, and the rules. It returns
// where the values go, the marks below them and those above.
func (d *Document) frame(place Box, scale Scale, ticks []Tick, rules []Rule) (plot Box, below, above []mark) {
	wide := 0.0
	for _, step := range scale.Steps {
		wide = max(wide, d.Wide(step.Text, Labels))
	}
	plot = Box{X: place.X + wide + 8, Y: place.Y + 8, W: place.W - wide - 8, H: place.H - 8 - 22}
	for _, step := range scale.Steps {
		y := plot.Bottom() - scale.part(step.Value)*plot.H
		color, width := Faint, 0.7
		if step.Value == 0 {
			color, width = Muted, 0.9
		}
		below = append(below, across(markGrid, plot.X, plot.Right(), y, color, width, nil), label(step.Text, plot.X-8, y-Labels.Tall(1)/2, Labels, -1))
	}
	end := math.Inf(-1)
	for _, tick := range ticks {
		// A label that would run into the one before it is left out.
		half, x := d.Wide(tick.Text, Labels)/2, plot.X+tick.At*plot.W
		x = min(max(x, plot.X+half), plot.Right()-half)
		if x-half < end+8 {
			continue
		}
		end = x + half
		below = append(below, label(tick.Text, x, plot.Bottom()+6, Labels, 0))
	}
	for _, rule := range rules {
		y := plot.Bottom() - scale.part(rule.Value)*plot.H
		color, dash := ruleLook(rule.Limit)
		above = append(above, across(markRule, plot.X, plot.Right(), y, color, 1.6, dash))
		if rule.Text == "" {
			continue
		}
		style := Style{Size: 11, Bold: true, Color: color}
		// Its value stands on the line, or under it at the top of the chart.
		over := y - style.Tall(1) - 2
		if over < place.Y {
			over = y + 3
		}
		text := label(rule.Text, plot.Right(), over, style, -1)
		wide := d.Wide(rule.Text, style)
		back := box(markLabel, plot.Right()-wide-3, over, wide+3, style.Tall(1))
		back.fill = &Paper
		above = append(above, back, text)
	}

	return plot, below, above
}

func ruleLook(limit bool) (Color, []float64) {
	if limit {
		return Limiting, []float64{6, 3}
	}

	return Ink, []float64{2, 2}
}

// Since marks a chart from a day on.
type Since struct {
	At   float64
	Text string
}

func (d *Document) since(plot Box, since *Since) []mark {
	if since == nil {
		return nil
	}
	x := plot.X + since.At*plot.W
	band := box(markSince, x, plot.Y, plot.Right()-x, plot.H)
	band.fill = &Tint
	edge := mark{name: markSince, points: []fpdf.PointType{{X: x, Y: plot.Y}, {X: x, Y: plot.Bottom()}}, line: &Muted, width: 0.9}
	style := Style{Size: 11, Bold: true, Color: Ink}
	text := label(since.Text, x+5, plot.Y+3, style, 1)
	if x+5+d.Wide(since.Text, style) > plot.Right() {
		text = label(since.Text, x-5, plot.Y+3, style, -1)
	}

	return []mark{band, edge, text}
}

// Line is one line of a trend. A point without a value is a gap, and nothing is drawn over it.
type Line struct {
	Points []LinePoint
	// Compared is a line of the compared period.
	Compared bool
	// Look is the line's place among those of its period: its colour and dashes.
	Look int
	// Range fills between the points' lowest and highest.
	Range bool
}

// LinePoint is a point at a part of the chart's width.
type LinePoint struct {
	At                     float64
	Value, Lowest, Highest *float64
}

// LineChart is one reading or several over the period.
type LineChart struct {
	Scale Scale
	Ticks []Tick
	Rules []Rule
	Since *Since
	Lines []Line
}

func lineLook(line Line) (Color, float64, []float64) {
	if line.Compared {
		return Color{0x8a, 0x93, 0xa1}, 1.1, []float64{2.5, 2}
	}

	return Series[line.Look%len(Series)], 1.8, dashes[line.Look%len(dashes)]
}

// LineChart draws lines over time.
func (d *Document) LineChart(place Box, chart LineChart) { d.draw(d.lines(place, chart)) }

func (d *Document) lines(place Box, chart LineChart) []mark {
	plot, below, above := d.frame(place, chart.Scale, chart.Ticks, chart.Rules)
	marks := append(d.since(plot, chart.Since), below...)
	x := func(at float64) float64 { return plot.X + at*plot.W }
	y := func(value float64) float64 { return plot.Bottom() - chart.Scale.part(value)*plot.H }
	for _, line := range chart.Lines {
		color, width, dash := lineLook(line)
		run := []LinePoint{}
		finish := func() {
			if line.Range && len(run) > 1 {
				band := mark{name: markRange, closed: true, fill: &Before}
				for _, point := range run {
					band.points = append(band.points, fpdf.PointType{X: x(point.At), Y: y(orValue(point.Highest, point))})
				}
				for i := len(run) - 1; i >= 0; i-- {
					band.points = append(band.points, fpdf.PointType{X: x(run[i].At), Y: y(orValue(run[i].Lowest, run[i]))})
				}
				marks = append(marks, band)
			}
			switch len(run) {
			case 0:
			case 1:
				// A point between two gaps has no line.
				dot := mark{name: markPoint, closed: true, fill: &color}
				for turn := range 12 {
					angle := float64(turn) * math.Pi / 6
					dot.points = append(dot.points, fpdf.PointType{X: x(run[0].At) + 1.8*math.Cos(angle), Y: y(*run[0].Value) + 1.8*math.Sin(angle)})
				}
				marks = append(marks, dot)
			default:
				path := mark{name: markLine, line: &color, width: width, dash: dash}
				if line.Compared {
					path.name = markCompared
				}
				for _, point := range run {
					path.points = append(path.points, fpdf.PointType{X: x(point.At), Y: y(*point.Value)})
				}
				marks = append(marks, path)
			}
			run = nil
		}
		for _, point := range line.Points {
			if point.Value == nil {
				finish()

				continue
			}
			run = append(run, point)
		}
		finish()
	}

	return append(marks, above...)
}

func orValue(value *float64, point LinePoint) float64 {
	if value != nil {
		return *value
	}

	return *point.Value
}

// UseChart is a counter's use in each part of the period, as bars.
type UseChart struct {
	Scale Scale
	Rules []Rule
	Since *Since
	Slots []UseSlot
	// Series is how many bars stand side by side in a slot: several readings, or one with its
	// compared period.
	Series int
}

// UseSlot is one part of the period.
type UseSlot struct {
	// Text is under it, where there is room. Name says which part it is.
	Text, Name string
	Bars       []UseBar
}

// UseBar is a use. Series says where in the slot it stands.
type UseBar struct {
	Value    float64
	Series   int
	Look     int
	Compared bool
	// Cut is whether the use does not cover its whole part of the period.
	Cut bool
}

// UseChart draws bars over time.
func (d *Document) UseChart(place Box, chart UseChart) { d.draw(d.uses(place, chart)) }

func (d *Document) uses(place Box, chart UseChart) []mark {
	slots := max(len(chart.Slots), 1)
	ticks := []Tick{}
	for i, slot := range chart.Slots {
		if slot.Text != "" {
			ticks = append(ticks, Tick{At: (float64(i) + 0.5) / float64(slots), Text: slot.Text})
		}
	}
	plot, below, above := d.frame(place, chart.Scale, ticks, chart.Rules)
	marks := append(d.since(plot, chart.Since), below...)
	each := plot.W / float64(slots)
	wide := min(each*0.8, 90) / float64(max(chart.Series, 1))
	zero := plot.Bottom() - chart.Scale.part(0)*plot.H
	for i, slot := range chart.Slots {
		left := plot.X + (float64(i)+0.5)*each - wide*float64(max(chart.Series, 1))/2
		for _, bar := range slot.Bars {
			top := plot.Bottom() - chart.Scale.part(bar.Value)*plot.H
			gap := min(wide*0.08, 1)
			one := box(markBar, left+wide*float64(bar.Series)+gap, min(top, zero), wide-2*gap, math.Abs(zero-top))
			switch {
			case bar.Compared:
				one.name = markCompared
				if one = compared(one); wide < 5 {
					one.line = nil
				}
			case bar.Cut:
				one.name, one.fill, one.hatch, one.line, one.width = markCut, &Paper, &Series[bar.Look%len(Series)], &Series[bar.Look%len(Series)], 0.8
			default:
				one.fill = &Series[bar.Look%len(Series)]
				if bar.Look%2 == 1 {
					one.hatch = &Paper
				}
			}
			marks = append(marks, one)
		}
	}

	return append(marks, above...)
}

// Slice is a part of a whole. From and To are parts of the circle, clockwise from the top.
type Slice struct {
	From, To float64
	Text     string
	Color    Color
}

// inside is the smallest part whose percentage has room on it (research R19).
const inside = 0.08

// holdsText is whether the percentage has room on the slice. Parts are thousandths of the circle,
// so what is a little less by its arithmetic is not.
func (s Slice) holdsText() bool { return s.To-s.From > inside-0.0005 }

func (s Slice) middle() float64 { return (s.From + s.To) / 2 }

// around is where in the circle each small slice's percentage stands: at its slice, or further
// back where it would touch the one after it.
func (d *Document) around(small []Slice, style Style, from float64, at func(turn, from float64) fpdf.PointType) []float64 {
	turns := make([]float64, len(small))
	for i := len(small) - 1; i >= 0; i-- {
		turns[i] = small[i].middle()
		if i == len(small)-1 {
			continue
		}
		after := d.beside(small[i+1].Text, style, turns[i+1], from, at)
		turns[i] = min(turns[i], turns[i+1])
		for {
			one := d.beside(small[i].Text, style, turns[i], from, at)
			if math.Abs(one.X-after.X) >= (d.Wide(small[i].Text, style)+d.Wide(small[i+1].Text, style))/2+5 || math.Abs(one.Y-after.Y) >= style.Tall(1)-1 {
				break
			}
			turns[i] -= 0.002
		}
	}

	return turns
}

// beside is the top middle of a text that stands outside the circle, just touching it at from.
func (d *Document) beside(text string, style Style, turn, from float64, at func(turn, from float64) fpdf.PointType) fpdf.PointType {
	edge, angle, high := at(turn, from), 2*math.Pi*turn-math.Pi/2, style.Tall(1)

	return fpdf.PointType{X: edge.X + d.Wide(text, style)/2*math.Cos(angle), Y: edge.Y + high/2*math.Sin(angle) - high/2}
}

// ShareChart is the parts of a whole.
type ShareChart struct {
	Slices []Slice
	// Ring leaves the middle open, for the whole and what it is.
	Ring        bool
	Whole, Name string
}

// ShareChart draws a doughnut or a pie.
func (d *Document) ShareChart(place Box, chart ShareChart) { d.draw(d.parts(place, chart)) }

func (d *Document) parts(place Box, chart ShareChart) []mark {
	percent := Style{Size: 14, Bold: true, Color: Ink}
	middleX, middleY := place.X+place.W/2, place.Y+place.H/2
	at := func(turn, from float64) fpdf.PointType {
		angle := 2*math.Pi*turn - math.Pi/2

		return fpdf.PointType{X: middleX + from*math.Cos(angle), Y: middleY + from*math.Sin(angle)}
	}
	small := []Slice{}
	for _, slice := range chart.Slices {
		if slice.To > slice.From && !slice.holdsText() {
			small = append(small, slice)
		}
	}
	// Room around the circle for the percentages of small parts, and for the lines to those that
	// had to move.
	radius, reach, turns := 0.0, 0.0, []float64{}
	for range 3 {
		radius = min(place.W-2*(d.Wide("88.8%", percent)+10+reach), place.H-2*(percent.Tall(1)+8+reach)) / 2
		turns = d.around(small, percent, radius+7+reach, at)
		moved := 0
		for i, turn := range turns {
			if turn != small[i].middle() {
				moved++
			}
		}
		if most := 3 * float64(moved); most > reach {
			reach = most
		} else {
			break
		}
	}
	hole := 0.0
	if chart.Ring {
		hole = radius * 0.56
	}
	marks, texts := []mark{}, []mark{}
	outer, level := 0, 0.0
	for _, slice := range chart.Slices {
		if slice.To <= slice.From {
			continue
		}
		wedge := mark{name: markPart, closed: true, fill: &slice.Color, line: &Paper, width: 2}
		pieces := max(int(math.Ceil((slice.To-slice.From)*360)), 1)
		for i := range pieces + 1 {
			wedge.points = append(wedge.points, at(slice.From+(slice.To-slice.From)*float64(i)/float64(pieces), radius))
		}
		switch {
		case hole > 0:
			for i := pieces; i >= 0; i-- {
				wedge.points = append(wedge.points, at(slice.From+(slice.To-slice.From)*float64(i)/float64(pieces), hole))
			}
		case slice.To-slice.From < 1:
			wedge.points = append(wedge.points, fpdf.PointType{X: middleX, Y: middleY})
		}
		marks = append(marks, wedge)

		half, style := slice.middle(), percent
		if slice.holdsText() {
			// On a narrow ring it gets smaller letters.
			for hole > 0 && style.Size > 9 && d.Wide(slice.Text, style) > radius-hole-4 {
				style.Size -= 0.5
			}
			style.Color = on(slice.Color)
			from := radius * 0.68
			if hole > 0 {
				from = (radius + hole) / 2
			}
			point := at(half, from)
			point.Y -= style.Tall(1) / 2
			texts = append(texts, mark{name: markPercent, text: slice.Text, points: []fpdf.PointType{point}, style: style})

			continue
		}
		turn := turns[outer]
		outer++
		texts = append(texts, mark{name: markPercent, text: slice.Text, points: []fpdf.PointType{d.beside(slice.Text, style, turn, radius+7+reach, at)}, style: style})
		if reach == 0 {
			continue
		}
		// Out of its slice, around to its percentage, and out to it. Each goes around further out
		// than the one before, so no two cross.
		lead := mark{name: markLead, points: []fpdf.PointType{at(half, radius+2), at(half, radius+3+level)}, line: &Muted, width: 0.6}
		if turn != half {
			steps := max(int(math.Ceil((half-turn)*180)), 1)
			for i := range steps {
				lead.points = append(lead.points, at(half+(turn-half)*float64(i+1)/float64(steps), radius+3+level))
			}
			level += 3
		}
		lead.points = append(lead.points, at(turn, radius+4+reach))
		marks = append(marks, lead)
	}
	if hole > 0 && chart.Whole != "" {
		whole := Style{Size: 20, Bold: true, Color: Ink}
		for whole.Size > 11 && d.Wide(chart.Whole, whole) > 2*hole-16 {
			whole.Size--
		}
		lines := d.Wrap(chart.Name, Labels, 2*hole*0.8)
		y := middleY - (whole.Tall(1)+Labels.Tall(min(len(lines), 2)))/2
		texts = append(texts, label(chart.Whole, middleX, y, whole, 0))
		for i, line := range lines[:min(len(lines), 2)] {
			texts = append(texts, label(line, middleX, y+whole.Tall(1)+Labels.Tall(i), Labels, 0))
		}
	}

	return append(marks, texts...)
}

// on is the colour of large text on a fill: paper on a dark one, else ink.
func on(fill Color) Color {
	light := func(part int) float64 {
		value := float64(part) / 255
		if value <= 0.04045 {
			return value / 12.92
		}

		return math.Pow((value+0.055)/1.055, 2.4)
	}
	luminance := 0.2126*light(fill[0]) + 0.7152*light(fill[1]) + 0.0722*light(fill[2])
	if 1.05/(luminance+0.05) >= 3.5 {
		return Paper
	}

	return Ink
}

// When is how something was over the period: so, not so, or not known.
type When struct {
	Spans []Span
	Ticks []Tick
}

// Span is from and to as parts of the period. So is nil where nothing was reported.
type Span struct {
	From, To float64
	So       *bool
}

// WhenChart draws when something was so, as a band with its ticks under it.
func (d *Document) WhenChart(place Box, when When) { d.draw(d.when(place, when)) }

func (d *Document) when(place Box, when When) []mark {
	high := place.H
	if len(when.Ticks) > 0 {
		high -= 18
	}
	marks := []mark{}
	back := box(markWasNot, place.X, place.Y, place.W, high)
	back.fill = &Tint
	marks = append(marks, back)
	for _, span := range when.Spans {
		left := place.X + span.From*place.W
		wide := (span.To - span.From) * place.W
		one := box(markWasNot, left, place.Y, wide, high)
		switch {
		case span.So == nil:
			one.name, one.fill, one.hatch = markUnknown, &Paper, &Color{0x8a, 0x93, 0xa1}
		case *span.So:
			// A short one is still seen.
			one = box(markWas, left, place.Y, max(wide, 1.2), high)
			one.fill = &Main
		default:
			continue
		}
		marks = append(marks, one)
	}
	edge := box(markGrid, place.X, place.Y, place.W, high)
	edge.line, edge.width = &Muted, 0.7
	marks = append(marks, edge)
	end := math.Inf(-1)
	for _, tick := range when.Ticks {
		half, x := d.Wide(tick.Text, Labels)/2, place.X+tick.At*place.W
		x = min(max(x, place.X+half), place.Right()-half)
		if x-half < end+8 {
			continue
		}
		end = x + half
		marks = append(marks, label(tick.Text, x, place.Y+high+4, Labels, 0))
	}

	return marks
}

// RowBar is a row's bar beside the compared period's and its target, each a value on the scale.
type RowBar struct {
	Value, Compared, Target *float64
}

func (d *Document) rowBar(place Box, scale Scale, bar RowBar) []mark {
	marks := []mark{}
	zero := place.X + scale.part(0)*place.W
	draw := func(name string, value, y, high float64) mark {
		x := place.X + scale.part(value)*place.W

		return box(name, min(x, zero), y, math.Abs(x-zero), high)
	}
	high, y := min(place.H*0.5, 11), place.Y+place.H/2
	top := y - high/2
	if bar.Compared != nil {
		top = y - (high+high*0.6+1)/2
		marks = append(marks, compared(draw(markCompared, *bar.Compared, top+high+1, high*0.6)))
	}
	if bar.Value != nil {
		one := draw(markBar, *bar.Value, top, high)
		one.fill = &Main
		marks = append(marks, one)
	}
	if bar.Target != nil {
		x := place.X + scale.part(*bar.Target)*place.W
		marks = append(marks, mark{name: markTargetBar, points: []fpdf.PointType{{X: x, Y: top - 3}, {X: x, Y: top + high + 3}}, line: &Ink, width: 2})
	}
	marks = append(marks, mark{name: markGrid, points: []fpdf.PointType{{X: zero, Y: place.Y}, {X: zero, Y: place.Bottom()}}, line: &Muted, width: 0.7})

	return marks
}

// Key explains a mark beside a chart.
type Key struct {
	Text string
	// Kind is `line`, `bar`, `compared bar`, `compared line`, `target`, `target line`, `limit line`,
	// `was`, `was not`, `unknown` or `cut`.
	Kind string
	Look int
}

// Keys writes what the marks stand for on one line, from the left, and returns where the last
// line of them ends.
func (d *Document) Keys(place Box, keys []Key) float64 {
	x, y := place.X, place.Y
	for _, key := range keys {
		wide := 18 + 5 + d.Wide(key.Text, Labels) + 18
		if x > place.X && x+wide-18 > place.Right() {
			x, y = place.X, y+Labels.Tall(1)+3
		}
		d.draw(key.marks(Box{X: x, Y: y, W: 18, H: Labels.Tall(1)}))
		d.Text(x+23, y, key.Text, Labels)
		x += wide
	}

	return y + Labels.Tall(1)
}

func (k Key) marks(place Box) []mark {
	middle := place.Y + place.H/2
	one := box(markBar, place.X+3, middle-4.5, 12, 9)
	switch k.Kind {
	case "line", "compared line":
		color, width, dash := lineLook(Line{Look: k.Look, Compared: k.Kind != "line"})

		return []mark{across(markLine, place.X, place.Right(), middle, color, width, dash)}
	case "target line", "limit line":
		color, dash := ruleLook(k.Kind == "limit line")

		return []mark{across(markRule, place.X, place.Right(), middle, color, 1.6, dash)}
	case "compared bar":
		return []mark{compared(one)}
	case "target":
		return []mark{{points: []fpdf.PointType{{X: place.X + 9, Y: middle - 6}, {X: place.X + 9, Y: middle + 6}}, line: &Ink, width: 2}}
	case "was not":
		one.fill, one.line, one.width = &Tint, &Muted, 0.7
	case "unknown":
		one.fill, one.hatch, one.line, one.width = &Paper, &Color{0x8a, 0x93, 0xa1}, &Muted, 0.7
	case "cut":
		one.fill, one.hatch, one.line, one.width = &Paper, &Main, &Main, 0.8
	default:
		one.fill = &Series[k.Look%len(Series)]
		if k.Kind == "bar" && k.Look%2 == 1 {
			one.hatch = &Paper
		}
	}

	return []mark{one}
}

// Part is where a moment is in a period, from 0 to 1.
func Part(at, from, to time.Time) float64 {
	return min(max(float64(at.Sub(from))/float64(to.Sub(from)), 0), 1)
}
