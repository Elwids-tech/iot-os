package pdf

import (
	"math"
	"strconv"
	"testing"
	"time"

	"codeberg.org/go-pdf/fpdf"
)

// A chart's marks stand where its values say (spec 046, research R19), and what differs by
// colour also differs in black and white.

func sheet(t *testing.T) *Document {
	t.Helper()

	return NewWide("Test", "Example Foods", time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC))
}

func named(marks []mark, name string) []mark {
	found := []mark{}
	for _, one := range marks {
		if one.name == name {
			found = append(found, one)
		}
	}

	return found
}

// span is the box around a mark.
func (m mark) span() (left, top, right, bottom float64) {
	left, top, right, bottom = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, point := range m.points {
		left, top, right, bottom = min(left, point.X), min(top, point.Y), max(right, point.X), max(bottom, point.Y)
	}

	return left, top, right, bottom
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s is %.2f, want %.2f", what, got, want)
	}
}

func count(t *testing.T, marks []mark, name string, want int) []mark {
	t.Helper()
	found := named(marks, name)
	if len(found) != want {
		t.Fatalf("there are %d of %q, want %d", len(found), name, want)
	}

	return found
}

// The scale has no text at its steps, so the values stand from 8 to the right edge, and from 8
// to 22 above the bottom.
var (
	chartAt  = Box{X: 100, Y: 50, W: 408, H: 230}
	valuesAt = Box{X: 108, Y: 58, W: 400, H: 200}
	hundreds = Scale{Lowest: 0, Highest: 100, Steps: []Step{{Value: 0}, {Value: 50}, {Value: 100}}}
)

func points(values ...float64) []LinePoint {
	line := []LinePoint{}
	for i, value := range values {
		point := LinePoint{At: float64(i) / float64(len(values)-1)}
		if !math.IsNaN(value) {
			point.Value = new(value)
		}
		line = append(line, point)
	}

	return line
}

func TestALineLeavesAGapOpen(t *testing.T) {
	gap := math.NaN()
	marks := sheet(t).lines(chartAt, LineChart{Scale: hundreds, Lines: []Line{{Points: points(0, 50, gap, 100, 100, gap, 25, gap, 50)}}})
	runs := count(t, marks, markLine, 2)
	if len(runs[0].points) != 2 || len(runs[1].points) != 2 {
		t.Fatalf("the lines have %d and %d points", len(runs[0].points), len(runs[1].points))
	}
	near(t, "the first point", runs[0].points[0].X, valuesAt.X)
	near(t, "zero", runs[0].points[0].Y, valuesAt.Bottom())
	near(t, "half", runs[0].points[1].Y, valuesAt.Y+100)
	near(t, "the second line's beginning", runs[1].points[0].X, valuesAt.X+valuesAt.W*3/8)
	near(t, "the highest", runs[1].points[0].Y, valuesAt.Y)
	// A point between two gaps is still seen.
	dots := count(t, marks, markPoint, 2)
	left, _, right, _ := dots[0].span()
	near(t, "the point alone", (left+right)/2, valuesAt.X+valuesAt.W*6/8)
}

func TestLinesDifferWithoutTheirColour(t *testing.T) {
	lines := []Line{{Points: points(1, 2), Compared: true}}
	for look := range 4 {
		lines = append(lines, Line{Points: points(1, 2), Look: look})
	}
	marks := sheet(t).lines(chartAt, LineChart{Scale: hundreds, Lines: lines})
	seen := map[string]bool{}
	for _, one := range append(count(t, marks, markCompared, 1), count(t, marks, markLine, 4)...) {
		look := ""
		for _, part := range one.dash {
			look += strconv.FormatFloat(part, 'f', 1, 64) + " "
		}
		if seen[look] {
			t.Errorf("two lines have the dashes %q", look)
		}
		seen[look] = true
	}
}

func TestARangeAndTheRulesOfALine(t *testing.T) {
	line := Line{Range: true, Points: points(50, 50)}
	for i := range line.Points {
		line.Points[i].Lowest, line.Points[i].Highest = new(25.0), new(75.0)
	}
	marks := sheet(t).lines(chartAt, LineChart{Scale: hundreds, Lines: []Line{line}, Since: &Since{At: 0.5, Text: "Since then"},
		Rules: []Rule{{Value: 75, Text: "Limit 75", Limit: true}, {Value: 25, Text: "Target 25"}}})
	_, top, _, bottom := count(t, marks, markRange, 1)[0].span()
	near(t, "the highest of the range", top, valuesAt.Y+50)
	near(t, "the lowest of the range", bottom, valuesAt.Y+150)
	rules := count(t, marks, markRule, 2)
	near(t, "the limit", rules[0].points[0].Y, valuesAt.Y+50)
	near(t, "the target", rules[1].points[0].Y, valuesAt.Y+150)
	if len(rules[0].dash) == 0 || rules[0].dash[0] == rules[1].dash[0] {
		t.Errorf("the limit and the target look the same: %v and %v", rules[0].dash, rules[1].dash)
	}
	left, _, right, _ := count(t, marks, markSince, 2)[0].span()
	near(t, "the beginning of what changed", left, valuesAt.X+200)
	near(t, "its end", right, valuesAt.Right())
	said := map[string]bool{}
	for _, one := range named(marks, markLabel) {
		said[one.text] = true
	}
	for _, want := range []string{"Limit 75", "Target 25", "Since then"} {
		if !said[want] {
			t.Errorf("%q is not written", want)
		}
	}
}

func TestBarsStandInTheirSlots(t *testing.T) {
	scale := Scale{Lowest: -50, Highest: 50, Steps: []Step{{Value: -50}, {Value: 0}, {Value: 50}}}
	marks := sheet(t).uses(chartAt, UseChart{Scale: scale, Series: 2, Slots: []UseSlot{
		{Bars: []UseBar{{Value: 25}, {Value: 50, Series: 1, Compared: true}}},
		{},
		{Bars: []UseBar{{Value: -50, Cut: true}, {Value: 50, Series: 1, Look: 1}}},
		{Bars: []UseBar{{Value: 0}}},
	}})
	zero := valuesAt.Y + 100
	bars := count(t, marks, markBar, 3)
	left, top, right, bottom := bars[0].span()
	near(t, "a bar's top", top, zero-50)
	near(t, "a bar's foot", bottom, zero)
	if left < valuesAt.X || right > valuesAt.X+50 {
		t.Errorf("the first of two bars goes from %.1f to %.1f in a slot of 100", left-valuesAt.X, right-valuesAt.X)
	}
	before, top, _, _ := count(t, marks, markCompared, 1)[0].span()
	near(t, "the compared bar's top", top, zero-100)
	if before < right {
		t.Errorf("the compared bar begins at %.1f, inside the other, which ends at %.1f", before, right)
	}
	// A use below zero hangs from zero. One that is cut is hatched, so it differs in grey.
	cut := count(t, marks, markCut, 1)[0]
	left, top, _, bottom = cut.span()
	near(t, "zero", top, zero)
	near(t, "a use below zero", bottom, zero+100)
	if left < valuesAt.X+200 || left > valuesAt.X+300 {
		t.Errorf("the third slot's bar begins at %.1f", left-valuesAt.X)
	}
	if cut.hatch == nil || bars[1].hatch == nil || bars[0].hatch != nil {
		t.Error("the bars differ only by colour")
	}
}

func TestEverySliceHasItsPercentage(t *testing.T) {
	for _, parts := range [][]float64{
		{0.42, 0.3, 0.14, 0.08, 0.03, 0.02, 0.01},
		// One large machine and many small ones.
		{0.926, 0.012, 0.012, 0.011, 0.01, 0.01, 0.01, 0.009},
		{0.31, 0.3, 0.079, 0.079, 0.079, 0.05, 0.05, 0.05, 0.003},
		{0.5, 0.5},
	} {
		everySlice(t, parts, true)
		everySlice(t, parts, false)
	}
	// One part is the whole.
	marks := sheet(t).parts(Box{W: 340, H: 340}, ShareChart{Slices: []Slice{{From: 0, To: 1, Text: "100%", Color: Main}, {From: 1, To: 1, Text: "0%"}}})
	count(t, marks, markPart, 1)
	count(t, marks, markPercent, 1)
}

func everySlice(t *testing.T, parts []float64, ring bool) {
	t.Helper()
	chart := ShareChart{Ring: ring, Whole: "1,310,000 m", Name: "Fabric"}
	from := 0.0
	for i, part := range parts {
		chart.Slices = append(chart.Slices, Slice{From: from, To: from + part, Text: strconv.FormatFloat(part*100, 'f', 1, 64) + "%", Color: Series[i%len(Series)]})
		from += part
	}
	document, place := sheet(t), Box{X: 120, Y: 120, W: 300, H: 300}
	marks := document.parts(place, chart)
	count(t, marks, markPart, len(parts))
	texts := count(t, marks, markPercent, len(parts))
	radius := 0.0
	for i, slice := range count(t, marks, markPart, len(parts)) {
		if slice.width == 0 || slice.line == nil {
			t.Error("no gap stands between two slices")
		}
		point := slice.points[0]
		radius = math.Hypot(point.X-270, point.Y-270)
		turn := math.Mod(math.Atan2(point.X-270, 270-point.Y)/(2*math.Pi)+1, 1)
		near(t, "where slice "+strconv.Itoa(i)+" begins", turn, chart.Slices[i].From)
	}
	boxes := [][4]float64{}
	for i, text := range texts {
		if text.text != chart.Slices[i].Text {
			t.Errorf("slice %d says %q", i, text.text)
		}
		wide, high := document.Wide(text.text, text.style), text.style.Tall(1)
		one := [4]float64{text.points[0].X - wide/2, text.points[0].Y, text.points[0].X + wide/2, text.points[0].Y + high}
		if one[0] < place.X || one[1] < place.Y || one[2] > place.Right() || one[3] > place.Bottom() {
			t.Errorf("%q runs out of its place", text.text)
		}
		for n, other := range boxes {
			if one[0] < other[2] && other[0] < one[2] && one[1] < other[3]-3 && other[1] < one[3]-3 {
				t.Errorf("%q covers %q", text.text, texts[n].text)
			}
		}
		boxes = append(boxes, one)
		distance := math.Hypot(text.points[0].X-270, text.points[0].Y+high/2-270)
		if on := distance < radius; on != (parts[i] >= inside) {
			t.Errorf("%q stands on its slice: %v", text.text, on)
		}
	}
	// The lines to those that moved cross no other, and run around outside the circle.
	leads := named(marks, markLead)
	for i, one := range leads {
		for n := range one.points[1:] {
			if middle := math.Hypot((one.points[n].X+one.points[n+1].X)/2-270, (one.points[n].Y+one.points[n+1].Y)/2-270); middle < radius {
				t.Errorf("the line of %d runs over the circle", i)
			}
			for _, other := range leads[:i] {
				for m := range other.points[1:] {
					if cross(one.points[n], one.points[n+1], other.points[m], other.points[m+1]) {
						t.Errorf("two lines of %v cross", parts)
					}
				}
			}
		}
	}
}

func cross(a, b, c, d fpdf.PointType) bool {
	side := func(p, q, r fpdf.PointType) float64 { return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X) }

	return side(a, b, c)*side(a, b, d) < 0 && side(c, d, a)*side(c, d, b) < 0
}

func TestAPercentageIsReadOnItsSlice(t *testing.T) {
	light := func(color Color) float64 {
		part := func(of int) float64 {
			value := float64(of) / 255
			if value <= 0.04045 {
				return value / 12.92
			}

			return math.Pow((value+0.055)/1.055, 2.4)
		}

		return 0.2126*part(color[0]) + 0.7152*part(color[1]) + 0.0722*part(color[2])
	}
	for _, color := range append(Series, Together) {
		one, other := light(color), light(on(color))
		// Large bold text needs 3 to 1.
		if contrast := (max(one, other) + 0.05) / (min(one, other) + 0.05); contrast < 3 {
			t.Errorf("text on %v has a contrast of %.1f", color, contrast)
		}
	}
}

func TestWhenSomethingWasSo(t *testing.T) {
	yes, no := true, false
	marks := sheet(t).when(Box{X: 100, Y: 10, W: 400, H: 30}, When{Spans: []Span{{0, 0.25, &yes}, {0.25, 0.5, &no}, {0.5, 0.75, nil}, {0.9, 0.9001, &yes}}})
	was := count(t, marks, markWas, 2)
	left, _, right, _ := was[0].span()
	near(t, "it began", left, 100)
	near(t, "it ended", right, 200)
	left, _, right, _ = was[1].span()
	if near(t, "a moment", left, 460); right-left < 1 {
		t.Error("a moment is not seen")
	}
	unknown := count(t, marks, markUnknown, 1)[0]
	left, _, right, _ = unknown.span()
	near(t, "unknown from", left, 300)
	near(t, "unknown until", right, 400)
	if unknown.hatch == nil || was[0].hatch != nil {
		t.Error("what is not known differs only by colour")
	}
}

func TestARowsBar(t *testing.T) {
	document, place := sheet(t), Box{X: 100, Y: 10, W: 200, H: 24}
	marks := document.rowBar(place, hundreds, RowBar{Value: new(50.0), Compared: new(75.0), Target: new(25.0)})
	left, top, right, bottom := count(t, marks, markBar, 1)[0].span()
	near(t, "zero", left, 100)
	near(t, "the value", right, 200)
	_, under, right, _ := count(t, marks, markCompared, 1)[0].span()
	near(t, "the compared value", right, 250)
	if under < bottom {
		t.Error("the compared bar covers the value's")
	}
	x, above, _, below := count(t, marks, markTargetBar, 1)[0].span()
	if near(t, "the target", x, 150); above >= top || below <= bottom {
		t.Error("the target does not cross the bar")
	}
	count(t, document.rowBar(place, hundreds, RowBar{Compared: new(1.0)}), markBar, 0)
}

// A table with much in its cells is no wider than its place.
func TestAGridStaysInItsPlace(t *testing.T) {
	grid, row := Grid{Columns: []GridColumn{{Head: "Device", Share: 1, Least: 130}}}, GridRow{Cells: []GridCell{{Lines: []Run{{Text: "A machine with a long name", Style: Labels}}}}}
	for range 4 {
		grid.Columns = append(grid.Columns, GridColumn{Head: "Against its target", End: true})
		row.Cells = append(row.Cells, GridCell{Lines: []Run{{Text: "173,840 kWh over target", Style: Labels}}})
	}
	grid.Rows = []GridRow{row}
	for _, width := range []float64{430, 600, 860} {
		total := gridAcross * float64(len(grid.Columns)-1)
		for _, one := range sheet(t).widths(grid, width) {
			total += one
		}
		if total > width+0.01 {
			t.Errorf("a table for %.0f is %.1f wide", width, total)
		}
	}
}

// A table goes on where it stopped, with all of its rows once.
func TestAGridGoesOn(t *testing.T) {
	document := sheet(t)
	grid := Grid{Columns: []GridColumn{{Head: "Device", Share: 1, Least: 100}, {Head: "Energy", End: true}}, Scale: hundreds}
	cell := func(text string) GridCell { return GridCell{Lines: []Run{{Text: text, Style: Labels}}} }
	grid.Rows = append(grid.Rows, GridRow{Heading: "North hall"})
	for i := range 20 {
		grid.Rows = append(grid.Rows, GridRow{Cells: []GridCell{cell("Meter " + strconv.Itoa(i)), cell("1")}})
	}
	grid.Rows = append(grid.Rows, GridRow{Strong: true, Cells: []GridCell{cell("All"), cell("20")}})
	// The first row alone is what the table begins with.
	one := document.WriteGrid(Box{W: 400, H: 1}, grid, 0)
	if one.Next < 1 {
		t.Fatal("nothing is written where there is little room")
	}
	first, ends := 0, []int{}
	for first < len(grid.Rows) {
		if len(ends) > 30 {
			t.Fatal("it never ends")
		}
		written := document.WriteGrid(Box{W: 400, H: 150}, grid, first)
		if written.Next-first > 1 && written.Bottom > 150 {
			t.Errorf("rows %d to %d end at %.1f of 150", first, written.Next, written.Bottom)
		}
		ends, first = append(ends, written.Next), written.Next
	}
	if len(ends) < 3 {
		t.Fatalf("20 rows stood on %d pages", len(ends))
	}
	// The row for all of them never stands alone.
	if before := ends[len(ends)-2]; before == len(grid.Rows)-1 {
		t.Error("the total stands alone on the last page")
	}
}
