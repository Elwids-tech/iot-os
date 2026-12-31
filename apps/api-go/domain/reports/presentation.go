package reports

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/support/pdf"
	"app/support/pptx"
)

// The presentation of an issued edition (FR-033, FR-034; research R14): each page of the content
// on a slide of the PDF's size, with its message as the title. Text, tables and charts are objects
// a person can edit. What has no room goes on to another slide under the same message, as in the
// PDF. Nothing here works out a figure: a text is the content's, and a chart holds its values.

// The sizes of text on a slide.
const (
	slideBody  = 13.0
	slideCell  = 11.0
	slideSmall = 10.0
	slideEnd   = pptx.Height - 46
	slideWide  = pptx.Width - 2*pptx.Edge
	// leastChart and mostChart are how much of a slide a chart takes beside its table.
	leastChart, mostChart = 0.32, 0.52
)

// presenter writes the slides. It uses the printer's places of a chart, and none of its drawing.
type presenter struct {
	printer
	deck  *pptx.Deck
	slide *pptx.Slide
	// notes are what a reader must know, by code.
	notes []Note
}

func hexOf(color pdf.Color) string { return fmt.Sprintf("%02X%02X%02X", color[0], color[1], color[2]) }

func slideTheme() pptx.Theme {
	theme := pptx.Theme{Ink: hexOf(pdf.Ink), Paper: hexOf(pdf.Paper), Muted: hexOf(pdf.Muted), Tint: hexOf(pdf.Tint), Font: "Arial"}
	for i := range theme.Accents {
		theme.Accents[i] = hexOf(pdf.Series[i])
	}

	return theme
}

// present is the content as a presentation. The same content and printing give the same bytes.
func (c *Content) present(about printing) ([]byte, error) {
	zone, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return nil, err
	}
	first, known := dayOf(c.Period.StartsOn)
	last, also := dayOf(c.Period.EndsOn)
	if !known || !also {
		return nil, errPeriod
	}
	deck, err := pptx.New(c.Title+", "+c.Period.Label, c.Organization, about.At, slideTheme(), about.Logo)
	if err != nil {
		return nil, err
	}
	p := &presenter{printer: printer{content: c, about: about, zone: zone}, deck: deck}
	p.from, p.to = span{first, last}.moments(zone)
	for _, page := range c.Pages {
		p.notes = append(p.notes, page.Notes...)
	}
	for i := range c.Pages {
		p.present(&c.Pages[i])
	}

	return deck.Bytes()
}

/* -------------------------------------------------------------- a slide */

// begin starts a slide with the page's message and the line that says where it is from.
func (p *presenter) begin(page *ContentPage) pptx.Box {
	p.slide = p.deck.Slide()
	message := p.content.Title
	if page.Message != nil {
		message = page.Message.Text
	}
	top := p.slide.Title(message) + 16
	if p.deck.Slides() == 1 {
		head := []pptx.Run{{Text: p.content.Title, Size: slideSmall, Bold: true, Color: pptx.Muted}}
		if p.content.Subtitle != nil {
			head = append(head, pptx.Run{Text: "  " + *p.content.Subtitle, Size: slideSmall, Color: pptx.Muted})
		}
		p.slide.Text("Report", pptx.Box{X: pptx.Edge, Y: 16, W: p.deck.TitleWide(), H: 14}, []pptx.Line{{Runs: head}}, pptx.Color{}, 0)
	}
	// A slide may be copied into another deck, so each says what it is part of (FR-034).
	source := []string{p.content.Title, p.content.Organization, p.period(), "Issued on " + p.about.At.In(p.zone).Format("2 January 2006")}
	if until := p.content.Period.CountedUntil; until != nil {
		source = append(source, "Readings until "+until.In(p.zone).Format("2 January 2006, 15:04"))
	}
	marks := marksOf(page)
	if len(marks) > 0 {
		source = append(source, "* Some readings are missing or differ, see the notes")
	}
	text, size := strings.Join(source, " · "), slideSmall
	for size > 7 && pptx.Wide(text, size, false) > pptx.Source.W {
		size -= 0.5
	}
	p.slide.Text("Source", pptx.Source, []pptx.Line{pptx.Say(text, size, false, pptx.Muted)}, pptx.Color{}, 0)
	for _, note := range p.notes {
		if slices.Contains(marks, note.Code) {
			p.slide.Notes("* " + note.Message)
		}
	}

	return pptx.Box{X: pptx.Edge, Y: top, W: slideWide, H: slideEnd - top}
}

// marksOf are the codes of the notes that a page's figures refer to.
func marksOf(page *ContentPage) []string {
	marks := []string{}
	add := func(more []string, problem *Problem) {
		marks = append(marks, more...)
		if problem != nil {
			marks = append(marks, problem.Code)
		}
	}
	cells := func(cells []*Cell) {
		for _, cell := range cells {
			if cell != nil {
				add(cell.Marks, cell.Problem)
			}
		}
	}
	for _, figure := range page.Figures {
		add(figure.Marks, figure.Problem)
	}
	if shown := page.Comparison; shown != nil {
		for _, row := range shown.Rows {
			cells(row.Cells)
		}
	}
	if shown := page.Trend; shown != nil {
		add(shown.Marks, shown.Problem)
	}
	if shown := page.Times; shown != nil {
		for _, row := range shown.Rows {
			add(row.Marks, row.Problem)
		}
	}
	slices.Sort(marks)

	return slices.Compact(marks)
}

func (p *presenter) present(page *ContentPage) {
	place := p.begin(page)
	body := ""
	if page.Body != nil {
		body = strings.TrimSpace(page.Body.Text)
	}
	if page.Component == textPage {
		p.said(page, place, body, 16)

		return
	}
	// An explanation stands at the right of what is narrow, else below it, else on its own.
	left := body
	if width := pdfAside(page); body != "" && width > 0 && linesTall(body, slideBody, width) <= place.H {
		place.W -= width + asideGap
		p.slide.Text("Explanation", pptx.Box{X: place.Right() + asideGap, Y: place.Y, W: width, H: place.H}, saidLines(body, slideBody), pptx.Color{}, 0)
		left = ""
	}
	if under := linesTall(left, slideBody, slideWide) + 14; left != "" && under <= mostUnder {
		place.H -= under
	}
	switch page.Component {
	case figuresPage:
		p.showFigures(place, page.Figures)
	case comparisonPage:
		place = p.showComparison(page, place)
	case trendPage:
		place = p.showTrend(place, page.Trend)
	case timesPage:
		place = p.showTimes(page, place)
	case alertsPage:
		place = p.showAlerts(page, place)
	case actionsPage:
		place = p.showActions(page, place)
	case aboutPage:
		place = p.showAbout(page, place)
	}
	if left == "" {
		return
	}
	if y := place.Bottom() + 14; y+linesTall(left, slideBody, slideWide) <= slideEnd+1 {
		p.slide.Text("Explanation", pptx.Box{X: pptx.Edge, Y: y, W: slideWide, H: slideEnd - y + 4}, saidLines(left, slideBody), pptx.Color{}, 0)

		return
	}
	p.said(page, p.begin(page), left, 16)
}

// pdfAside is how wide an explanation may be beside a component, 0 for one that needs the width.
func pdfAside(page *ContentPage) float64 {
	switch page.Component {
	case figuresPage, trendPage, actionsPage, alertsPage:
		return asideWidth
	}

	return 0
}

func saidLines(text string, size float64) []pptx.Line {
	lines := []pptx.Line{}
	for _, paragraph := range strings.Split(text, "\n") {
		if strings.TrimSpace(paragraph) != "" {
			line := pptx.Say(paragraph, size, false, pptx.Ink)
			line.After = size / 2
			lines = append(lines, line)
		}
	}

	return lines
}

func linesTall(text string, size, width float64) float64 {
	return pptx.Tall(saidLines(text, size), width)
}

// said writes text over as many slides as it needs, whole paragraphs where they fit.
func (p *presenter) said(page *ContentPage, place pptx.Box, text string, size float64) {
	const wide = 780.0
	lines, taken := []pptx.Line{}, 0.0
	write := func() {
		p.slide.Text("Text", pptx.Box{X: place.X, Y: place.Y, W: wide, H: place.H}, lines, pptx.Color{}, 0)
	}
	for _, line := range saidLines(text, size) {
		for tall := pptx.Tall([]pptx.Line{line}, wide); len(lines) > 0 && taken+tall > place.H || tall > place.H; tall = pptx.Tall([]pptx.Line{line}, wide) {
			if len(lines) == 0 {
				// A paragraph longer than a slide goes on, on the next.
				wrapped := pptx.Wrap(line.Runs[0].Text, size, false, wide)
				fits := max(int(place.H/(size*1.25)), 1)
				lines = saidLines(strings.Join(wrapped[:fits], " "), size)
				line = saidLines(strings.Join(wrapped[fits:], " "), size)[0]
			}
			write()
			place, lines, taken = p.begin(page), nil, 0
		}
		lines, taken = append(lines, line), taken+pptx.Tall([]pptx.Line{line}, wide)
	}
	write()
}

/* -------------------------------------------------------------- a table */

// showColumn is a column of a table: the first with Grows takes what is left.
type showColumn struct {
	head       string
	end, grows bool
	// most is the widest it gets before its text breaks, 0 for any.
	most float64
}

func cellOf(lines ...pptx.Line) pptx.Cell { return pptx.Cell{Lines: lines} }

func inCell(text string) pptx.Line     { return pptx.Say(text, slideCell, false, pptx.Ink) }
func saidStrong(text string) pptx.Line { return pptx.Say(text, slideCell, true, pptx.Ink) }
func saidSmall(text string) pptx.Line  { return pptx.Say(text, slideSmall, false, pptx.Muted) }

// turned are the runs of a printed cell as the lines of a slide's.
func turned(runs []pdf.Run) []pptx.Line {
	lines := []pptx.Line{}
	for _, run := range runs {
		line := inCell(run.Text)
		if run.Style.Color == pdf.Muted {
			line = saidSmall(run.Text)
		}
		line.Runs[0].Bold = run.Style.Bold
		lines = append(lines, line)
	}

	return lines
}

// saidAgainst is how a figure stands against its target.
func saidAgainst(target *ShownTarget) pptx.Cell {
	if target == nil {
		return pptx.Cell{}
	}
	return cellOf(turned([]pdf.Run{targetText(target)})...)
}

func saidOr(text *string) pptx.Cell {
	if text == nil {
		return cellOf()
	}

	return cellOf(inCell(*text))
}

// widthsOf shares a width out between columns: each gets what its text needs, and the ones that
// grow get the rest. When there is too little, the widest ones break their texts first.
func widthsOf(columns []showColumn, rows []pptx.Row, width float64) []float64 {
	widths, growing, taken := make([]float64, len(columns)), 0.0, 0.0
	for i, column := range columns {
		for _, row := range rows {
			widths[i] = max(widths[i], pptx.Natural(row.Cells[i]))
		}
		if column.most > 0 {
			widths[i] = min(widths[i], column.most)
		}
		taken += widths[i]
		if column.grows {
			growing += widths[i]
		}
	}
	if taken <= width {
		for i, column := range columns {
			if column.grows && growing > 0 {
				widths[i] += (width - taken) * widths[i] / growing
			}
		}

		return widths
	}
	// A name gets more of it than a figure.
	weight := func(i int) float64 {
		if columns[i].grows {
			return 1.6
		}

		return 1
	}
	fits := make([]bool, len(columns))
	for {
		left, weights, changed := width, 0.0, false
		for i, one := range widths {
			if fits[i] {
				left -= one
			} else {
				weights += weight(i)
			}
		}
		for i, one := range widths {
			if !fits[i] && one <= left*weight(i)/weights {
				fits[i], changed = true, true
			}
		}
		if changed {
			continue
		}
		for i := range widths {
			if !fits[i] {
				widths[i] = left * weight(i) / weights
			}
		}

		return widths
	}
}

// tablePart is a part of a table on one slide.
type tablePart struct {
	place    pptx.Box
	from, to int
	end      float64
}

// spread writes a table over as many slides as it needs. beside is called for each part, with the
// rows on it, to draw what stands next to them.
func (p *presenter) spread(page *ContentPage, name string, place pptx.Box, inset float64, columns []showColumn, rows []pptx.Row, beside func(tablePart)) pptx.Box {
	heads := pptx.Row{Head: true}
	for _, column := range columns {
		heads.Cells = append(heads.Cells, pptx.Cell{Lines: []pptx.Line{pptx.Say(column.head, slideSmall, true, pptx.Muted)}, End: column.end})
	}
	for i := range rows {
		for n := range rows[i].Cells {
			rows[i].Cells[n].End = columns[n].end
		}
	}
	widths := widthsOf(columns, append([]pptx.Row{heads}, rows...), place.W-inset)
	heads.High = pptx.High(heads.Cells, widths)
	next := 0
	for {
		part, high, from := []pptx.Row{heads}, heads.High, next
		for ; next < len(rows); next++ {
			row := rows[next]
			row.High = pptx.High(row.Cells, widths)
			// A strong row is the sum of those before it, and does not stand alone.
			if len(part) > 1 && (high+row.High > place.H || next == len(rows)-2 && rows[next+1].Strong && high+row.High+pptx.High(rows[next+1].Cells, widths) > place.H) {
				break
			}
			part, high = append(part, row), high+row.High
		}
		p.slide.Table(name, place.X+inset, place.Y, widths, part)
		if beside != nil {
			beside(tablePart{place: place, from: from, to: next, end: place.Y + high})
		}
		if next >= len(rows) {
			place.H = high

			return place
		}
		place = p.begin(page)
	}
}

/* ---------------------------------------------------------- the components */

func (p *presenter) showFigures(place pptx.Box, figures []ShownFigure) {
	const gap = 16.0
	across := min(len(figures), 2)
	if len(figures) == 3 && place.W == slideWide {
		across = 3
	}
	down := (len(figures) + across - 1) / max(across, 1)
	width := (place.W - gap*float64(across-1)) / float64(max(across, 1))
	most := (place.H - gap*float64(down-1)) / float64(max(down, 1))
	cards, height := [][]pptx.Line{}, 110.0
	for _, figure := range figures {
		label := figure.Label
		if figure.Of.Name != "" {
			label += " · " + figure.Of.Name
		}
		text, size, color := marked(figure.Text, figure.Marks), 30.0, pptx.Ink
		if figure.Problem != nil {
			size, color = 18, pptx.Muted
		}
		for size > 14 && pptx.Wide(text, size, true) > width-30 {
			size--
		}
		lines := []pptx.Line{pptx.Say(label, 12, true, pptx.Ink), pptx.Say(text, size, true, color)}
		if figure.DifferenceText != nil {
			difference := pptx.Line{Runs: []pptx.Run{{Text: upper(*figure.DifferenceText), Size: 12, Color: pptx.Ink}}}
			if verdict, known := verdictOf(figure.Verdict); known {
				difference.Runs = append(difference.Runs, pptx.Run{Text: "  " + verdict.Text, Size: 12, Bold: true, Color: pptx.Ink})
			}
			lines = append(lines, difference)
		}
		small := func(text string) { lines = append(lines, pptx.Say(text, 11, false, pptx.Muted)) }
		if figure.Target != nil {
			small(figure.Target.DifferenceText + ", which is " + figure.Target.Text)
		}
		if figure.ComparedText != nil {
			small(*figure.ComparedText)
		}
		if figure.PerDay != nil {
			daily := figure.PerDay.Text
			if figure.PerDay.DifferenceText != nil {
				daily += ", " + *figure.PerDay.DifferenceText
			}
			small(daily)
		}
		if figure.Price != nil {
			small(*figure.Price)
		}
		if figure.CoveredPercent != nil && figure.Problem == nil && slices.Contains(figure.Marks, markLowCoverage) {
			small("* Readings for " + number(*figure.CoveredPercent, 1) + "% of the time")
		}
		for len(lines) > 2 && pptx.Tall(lines, width-28) > most-28 {
			lines = lines[:len(lines)-1]
		}
		cards, height = append(cards, lines), max(height, pptx.Tall(lines, width-28)+34)
	}
	height = min(height, most)
	for i, lines := range cards {
		p.slide.Text(lines[0].Runs[0].Text, pptx.Box{X: place.X + float64(i%across)*(width+gap), Y: place.Y + float64(i/across)*(height+gap), W: width, H: height}, lines, pptx.Tint, 14)
	}
}

func (p *presenter) showComparison(page *ContentPage, place pptx.Box) pptx.Box {
	shown := page.Comparison
	p.slide.Notes(shown.Described)
	p.devicesNoted(shown)
	if shown.Shares != nil {
		return p.showShares(page, place)
	}
	table := tableOf(shown)
	columns, rows := p.tabled(table, nil)
	inset := 0.0
	if shown.Bars != nil && slices.ContainsFunc(shown.Rows, func(row ShownRow) bool { return valueOf(row.Cells[shown.Bars.Column]) != nil }) {
		inset = besideTable(place.W, columns, rows)
	}

	return p.spread(page, "Figures", place, inset, columns, rows, func(part tablePart) {
		drawn := shown.Rows[min(part.from, len(shown.Rows)):min(part.to, len(shown.Rows))]
		if inset == 0 || len(drawn) == 0 {
			return
		}
		column := shown.Columns[shown.Bars.Column]
		name := column.Label
		if column.Unit != nil {
			name += ", " + *column.Unit
		}
		chart := pptx.Chart{Kind: pptx.Bars, Lowest: shown.Bars.Lowest, Highest: shown.Bars.Highest, Title: name, Described: shown.Described}
		now, before := pptx.Series{Name: p.content.Period.Label, Color: accent(0)}, pptx.Series{Name: p.comparedLabel(), Color: paler(accent(0))}
		values := []*float64{}
		for _, row := range drawn {
			cell := row.Cells[shown.Bars.Column]
			chart.Categories = append(chart.Categories, row.Name)
			now.Values = append(now.Values, valueOf(cell))
			var compared *float64
			if cell != nil {
				compared = cell.ComparedValue
			}
			before.Values = append(before.Values, compared)
			values = append(values, compared)
		}
		chart.Series = []pptx.Series{now}
		if slices.ContainsFunc(values, func(value *float64) bool { return value != nil }) {
			chart.Series = append(chart.Series, before)
		}
		chart.Format = formatOf(decimalsFor(&chart.Highest))
		p.slide.Chart(column.Label, pptx.Box{X: part.place.X, Y: part.place.Y, W: inset - 18, H: max(part.end-part.place.Y, min(270, part.place.H))}, chart)
	})
}

// besideTable is the room a chart gets beside a table, with the gap between them: what the table's
// texts leave, within reason.
func besideTable(width float64, columns []showColumn, rows []pptx.Row) float64 {
	heads := pptx.Row{}
	for _, column := range columns {
		heads.Cells = append(heads.Cells, pptx.Cell{Lines: []pptx.Line{pptx.Say(column.head, slideSmall, true, pptx.Muted)}})
	}
	taken := 0.0
	for i, column := range columns {
		widest := 0.0
		for _, row := range append([]pptx.Row{heads}, rows...) {
			widest = max(widest, pptx.Natural(row.Cells[i]))
		}
		if column.most > 0 {
			widest = min(widest, column.most)
		}
		taken += widest
	}

	return min(max(width-taken-18, width*leastChart), width*mostChart) + 18
}

func valueOf(cell *Cell) *float64 {
	if cell == nil {
		return nil
	}

	return cell.Value
}

func accent(i int) pptx.Color {
	color := pptx.Color{Name: "accent" + strconv.Itoa(i%6+1)}
	if i >= 6 {
		color.Dark = 45
	}

	return color
}

func paler(color pptx.Color) pptx.Color { return pptx.Color{Name: color.Name, Light: 60} }

// formatOf is how a sheet writes a number with so many decimals.
func formatOf(decimals int) string {
	if decimals == 0 {
		return "#,##0"
	}

	return "#,##0." + strings.Repeat("0", decimals)
}

// tabled are the columns and rows of a comparison. first is written before the values of a row,
// nil for nothing.
func (p *presenter) tabled(t table, first func(row int) pptx.Cell) ([]showColumn, []pptx.Row) {
	columns := []showColumn{{grows: true, most: 260}}
	for i, column := range t.Columns {
		head := column.Label
		if column.Unit != nil {
			head += ", " + *column.Unit
		}
		columns = append(columns, showColumn{head: head, end: true, most: 170})
		if t.stacked {
			continue
		}
		if t.changes[i] {
			columns = append(columns, showColumn{head: "Change", end: true, most: 130})
		}
		if t.targets[i] && !(t.joined && t.changes[i]) {
			columns = append(columns, showColumn{head: "Against its target", end: true, most: 150})
		}
	}
	write := func(name string, cells []*Cell, strong bool) pptx.Row {
		title := inCell(name)
		title.Runs[0].Bold = strong
		row := pptx.Row{Cells: []pptx.Cell{cellOf(title)}, Strong: strong}
		for i, cell := range cells {
			value, change, target := partsOf(cell)
			lines := turned(value)
			lines[0].Runs[0].Bold = strong
			if t.stacked {
				row.Cells = append(row.Cells, cellOf(append(append(lines, turned(change)...), turned(target)...)...))

				continue
			}
			row.Cells = append(row.Cells, cellOf(lines...))
			joined := t.joined && t.changes[i]
			if joined {
				row.Cells = append(row.Cells, cellOf(append(turned(change), turned(target)...)...))

				continue
			}
			if t.changes[i] {
				row.Cells = append(row.Cells, cellOf(turned(change)...))
			}
			if t.targets[i] {
				row.Cells = append(row.Cells, cellOf(turned(target)...))
			}
		}

		return row
	}
	rows := []pptx.Row{}
	for _, row := range t.Rows {
		rows = append(rows, write(row.Name, row.Cells, false))
	}
	if t.Combined != nil {
		rows = append(rows, write(t.Combined.Name, t.Combined.Cells, true))
	}
	if first != nil {
		for i := range rows {
			rows[i].Cells = slices.Insert(rows[i].Cells, 1, first(i))
		}
	}

	return columns, rows
}

// devicesNoted puts the devices of each group in the notes, with their figures.
func (p *presenter) devicesNoted(shown *ShownComparison) {
	for _, group := range shown.Rows {
		if len(group.Devices) == 0 {
			continue
		}
		p.slide.Notes("", group.Name+":")
		for _, device := range group.Devices {
			texts := []string{}
			for i, cell := range device.Cells {
				if cell == nil {
					continue
				}
				text := cell.Text
				if unit := shown.Columns[i].Unit; unit != nil && cell.Problem == nil {
					text += " " + *unit
				}
				if len(shown.Columns) > 1 {
					text = shown.Columns[i].Label + " " + text
				}
				if cell.DifferenceText != nil {
					text += " (" + *cell.DifferenceText + ")"
				}
				texts = append(texts, text)
			}
			p.slide.Notes("• " + device.Name + ": " + strings.Join(texts, ", "))
		}
	}
}

// showShares draws the parts of a whole beside their rows. Each row has the colour of its part and
// its percentage, so nothing depends on telling colours apart.
func (p *presenter) showShares(page *ContentPage, place pptx.Box) pptx.Box {
	shown, shares := page.Comparison, page.Comparison.Shares
	chart := pptx.Chart{Kind: pptx.Pie, Format: `0.0"%"`, Described: shown.Described}
	if shown.Draw == "doughnut" {
		chart.Kind = pptx.Ring
	}
	parts := pptx.Series{Name: shown.Columns[0].Label + ", share in %"}
	texts, colors, order := map[int]string{}, map[int]pptx.Color{}, []int{}
	add := func(name string, percent float64, color, label pptx.Color) {
		// A narrow part has no room for its text, which stands in the table.
		if percent < 4 {
			label = pptx.Color{}
		}
		chart.Categories = append(chart.Categories, name)
		parts.Values, parts.Colors, parts.Labels = append(parts.Values, &percent), append(parts.Colors, color), append(parts.Labels, label)
	}
	for i, part := range shares.Parts {
		color, label := accent(i), pptx.Ink
		if slices.Contains([]int{0, 5, 6, 7}, i) {
			label = pptx.Paper
		}
		add(shown.Rows[part.Row].Name, part.Percent, color, label)
		texts[part.Row], colors[part.Row], order = part.Text, color, append(order, part.Row)
	}
	if others := shares.Others; others != nil {
		together := pptx.Color{Name: "tx2", Light: 60}
		add("Others", others.Percent, together, pptx.Ink)
		for _, row := range others.Rows {
			texts[row.Row], colors[row.Row], order = row.Text, together, append(order, row.Row)
		}
	}
	for i := range shown.Rows {
		if !slices.Contains(order, i) {
			order = append(order, i)
		}
	}
	chart.Series = []pptx.Series{parts}
	// The rows follow the parts around the circle.
	sorted := *shown
	sorted.Rows = nil
	for _, i := range order {
		sorted.Rows = append(sorted.Rows, shown.Rows[i])
	}
	made := tableOf(&sorted)
	made.joined = true
	columns, rows := p.tabled(made, func(row int) pptx.Cell {
		switch {
		case row >= len(order) && len(parts.Values) > 0:
			return cellOf(saidStrong("100%"))
		case row >= len(order):
			return cellOf()
		case texts[order[row]] == "":
			return cellOf(saidSmall("–"))
		}

		return cellOf(saidStrong(texts[order[row]]))
	})
	columns = slices.Insert(columns, 1, showColumn{head: "Share", end: true})
	// The colour of a row's part stands before its name.
	columns = slices.Insert(columns, 0, showColumn{most: 12})
	for i := range rows {
		mark := cellOf()
		if i < len(order) {
			mark.Behind = colors[order[i]]
		}
		rows[i].Cells = slices.Insert(rows[i].Cells, 0, mark)
	}
	inset := 0.0
	if len(parts.Values) > 0 {
		inset = min(place.H, 360) + asideGap
	}
	begun := place
	end := p.spread(page, "Shares", place, inset, columns, rows, func(part tablePart) {
		if inset == 0 || part.from > 0 {
			return
		}
		side := pptx.Box{X: part.place.X, Y: part.place.Y, W: inset - asideGap, H: min(part.place.H, inset-asideGap)}
		p.slide.Chart(shown.Columns[0].Label, side, chart)
		if chart.Kind == pptx.Ring && shares.WholeText != "" {
			size := 20.0
			for size > 11 && pptx.Wide(shares.WholeText, size, true) > side.W*0.42 {
				size--
			}
			p.slide.Middle("The whole", pptx.Box{X: side.X + side.W*0.25, Y: side.Y + side.H/2 - 16, W: side.W * 0.5, H: 32}, pptx.Say(shares.WholeText, size, true, pptx.Ink))
		}
	})
	notes := []string{}
	if shares.Others != nil {
		notes = append(notes, "The grey part is the smallest ones together, "+shares.Others.Text+".")
	}
	if len(shares.LeftOut) > 0 && len(parts.Values) > 0 {
		notes = append(notes, "Shares are of the ones with readings. Without: "+listedWords(shares.LeftOut)+".")
	}
	if text := strings.Join(notes, " "); text != "" {
		width := slideWide - inset
		if high := pptx.Tall([]pptx.Line{saidSmall(text)}, width); end.Bottom()+6+high <= begun.Bottom()+1 {
			p.slide.Text("About the shares", pptx.Box{X: end.X + inset, Y: end.Bottom() + 6, W: width, H: high + 2}, []pptx.Line{saidSmall(text)}, pptx.Color{}, 0)
			end.H += 8 + high
		} else {
			p.slide.Notes(text)
		}
	}
	if end.Y == begun.Y && inset > 0 {
		end.H = max(end.H, min(begun.H, inset-asideGap))
	}

	return end
}

// nothing writes why there is nothing to draw.
func (p *presenter) nothing(place pptx.Box, problem *Problem) pptx.Box {
	place.H = 70
	p.slide.Text("No figures", place, []pptx.Line{pptx.Say(problem.Message, 14, false, pptx.Muted)}, pptx.Tint, 24)

	return place
}

func (p *presenter) showTrend(place pptx.Box, shown *ShownTrend) pptx.Box {
	p.slide.Notes(shown.Described)
	title := shown.Label
	if shown.Unit != nil {
		title += ", " + *shown.Unit
	}
	if shown.Bucket != nil {
		title += map[string]string{"1h": " an hour", "1d": " a day", "1w": " a week"}[*shown.Bucket]
	}
	if len(shown.Series) == 1 {
		title += ": " + shown.Series[0].Name
	}
	if shown.Problem != nil || shown.Axis == nil {
		p.slide.Text("What it shows", pptx.Box{X: place.X, Y: place.Y, W: place.W, H: 16}, []pptx.Line{pptx.Say(title, 12, true, pptx.Ink)}, pptx.Color{}, 0)
		place.Y, place.H = place.Y+20, place.H-20
		problem := shown.Problem
		if problem == nil {
			problem = &Problem{Message: "No readings"}
		}

		return p.nothing(place, problem)
	}
	axis, decimals := shown.Axis, 0
	for _, step := range axis.Steps {
		decimals = max(decimals, decimalsFor(&step))
	}
	chart := pptx.Chart{Title: title, Lowest: axis.Lowest, Highest: axis.Highest, Format: formatOf(decimals), Described: shown.Described}
	if len(axis.Steps) > 1 {
		chart.Step = axis.Steps[1] - axis.Steps[0]
	}
	hasCompared := slices.ContainsFunc(shown.Series, func(series TrendShown) bool { return series.Period == "compared" })
	names, looks, look := make([]string, len(shown.Series)), make([]int, len(shown.Series)), -1
	for i, series := range shown.Series {
		names[i] = series.Name
		if series.Period == "compared" {
			names[i] += ", " + p.comparedLabel()
		} else if look++; hasCompared {
			names[i] += ", " + p.content.Period.Label
		}
		looks[i] = max(look, 0)
	}
	under := []string{}
	if shown.Kind == "use" {
		if p.columns(&chart, shown, names, looks) {
			under = append(under, "A paler bar is not covered to its end.")
		}
	} else {
		p.points(&chart, shown, names, looks)
	}
	if shown.MarkedFrom != nil && shown.Kind == "use" {
		if first, known := dayOf(*shown.MarkedFrom); known {
			under = append(under, "Marked from "+first.Format("2 January")+".")
		}
	}
	if len(shown.Marks) > 0 {
		under = append(under, "* A note on this figure stands in the notes.")
	}
	drawn := place
	if len(under) > 0 {
		drawn.H -= 18
		p.slide.Text("About the chart", pptx.Box{X: place.X, Y: drawn.Bottom() + 4, W: place.W, H: 14}, []pptx.Line{saidSmall(strings.Join(under, " "))}, pptx.Color{}, 0)
	}
	p.slide.Chart(shown.Label, drawn, chart)

	return place
}

// ruled is a target or a limit across a chart.
func ruled(line TrendLine, values []*float64, at []float64) pptx.Series {
	one := pptx.Series{Name: line.Label, Values: values, At: at, Color: pptx.Ink, Width: 1.25, Dashed: true, Rule: true}
	if line.Kind == "limit" {
		one.Color = pptx.Color{Name: "accent2", Dark: 25}
	}

	return one
}

// columns fills a chart of use, and says whether a bar is not covered to its end.
func (p *presenter) columns(chart *pptx.Chart, shown *ShownTrend, names []string, looks []int) bool {
	used := p.useChart(shown, pdf.Scale{}, nil, looks)
	chart.Kind, chart.Skip = pptx.Columns, everyth(len(used.Slots))
	for _, slot := range used.Slots {
		chart.Categories = append(chart.Categories, slot.Name)
	}
	cut := false
	for i, series := range shown.Series {
		one := pptx.Series{Name: names[i], Values: make([]*float64, len(used.Slots)), Colors: make([]pptx.Color, len(used.Slots)), Color: accent(looks[i])}
		if series.Period == "compared" {
			one.Color = paler(one.Color)
		}
		for n, slot := range used.Slots {
			for _, bar := range slot.Bars {
				if bar.Series == i {
					one.Values[n] = &bar.Value
					if bar.Cut {
						one.Colors[n] = pptx.Color{Name: one.Color.Name, Light: 80}
						cut = true
					}
				}
			}
		}
		chart.Series = append(chart.Series, one)
	}
	for _, line := range shown.Lines {
		values := make([]*float64, len(used.Slots))
		for i := range values {
			values[i] = &line.Value
		}
		chart.Series = append(chart.Series, ruled(line, values, nil))
	}

	return cut
}

// points fills a chart of lines. A compared period stands over this one from its first moment.
func (p *presenter) points(chart *pptx.Chart, shown *ShownTrend, names []string, looks []int) {
	drawn := p.lineChart(shown, pdf.Scale{}, nil, looks)
	from, longest := pptx.Day(p.from.In(p.zone)), p.to.Sub(p.from)
	if before := p.content.Compared; before != nil && slices.ContainsFunc(shown.Series, func(series TrendShown) bool { return series.Period == "compared" }) {
		first, _ := dayOf(before.StartsOn)
		last, _ := dayOf(before.EndsOn)
		start, end := span{first, last}.moments(p.zone)
		longest = max(longest, end.Sub(start))
	}
	days := longest.Hours() / 24
	chart.Kind, chart.From, chart.To = pptx.Lines, from, from+days
	switch {
	case days < 1.5:
		chart.Every, chart.DayFormat = 0.125, "hh:mm"
	case days > 200:
		chart.Every, chart.DayFormat = 61, "mmm"
	default:
		chart.Every, chart.DayFormat = float64(everyth(int(math.Round(days)))), "d mmm"
	}
	// lineChart puts the compared lines first, so each is found again by its look.
	for _, line := range drawn.Lines {
		i := slices.IndexFunc(shown.Series, func(series TrendShown) bool { return (series.Period == "compared") == line.Compared })
		for ; i < len(looks) && (looks[i] != line.Look || (shown.Series[i].Period == "compared") != line.Compared); i++ {
		}
		color := accent(line.Look)
		one := pptx.Series{Name: names[i], Color: color, Width: 2}
		if line.Compared {
			one.Color, one.Width = paler(color), 1.75
		}
		lowest, highest, wider := []*float64{}, []*float64{}, false
		for _, point := range line.Points {
			one.At = append(one.At, from+point.At*days)
			one.Values = append(one.Values, point.Value)
			lowest, highest = append(lowest, point.Lowest), append(highest, point.Highest)
			wider = wider || point.Lowest != nil && point.Highest != nil && *point.Lowest < *point.Highest
		}
		if line.Range && wider {
			// What was between two points of the line may be further out than both.
			for _, edge := range []struct {
				name   string
				values []*float64
			}{{"lowest", lowest}, {"highest", highest}} {
				chart.Series = append(chart.Series, pptx.Series{Name: names[i] + ", " + edge.name, At: one.At, Values: edge.values, Color: paler(color), Width: 0.75})
			}
		}
		chart.Series = append(chart.Series, one)
	}
	for _, line := range shown.Lines {
		chart.Series = append(chart.Series, ruled(line, []*float64{&line.Value, &line.Value}, []float64{chart.From, chart.To}))
	}
	if shown.MarkedFrom != nil {
		if first, known := dayOf(*shown.MarkedFrom); known {
			at := pptx.Day(midnight(first, p.zone))
			chart.Series = append(chart.Series, pptx.Series{Name: "From " + first.Format("2 January"), At: []float64{at, at}, Values: []*float64{&chart.Lowest, &chart.Highest}, Color: pptx.Muted, Width: 1, Dashed: true})
		}
	}
}

func (p *presenter) showTimes(page *ContentPage, place pptx.Box) pptx.Box {
	shown := page.Times
	p.slide.Notes(shown.Described)
	hasCompared := p.content.Compared != nil && slices.ContainsFunc(shown.Rows, func(row TimesRow) bool { return row.ComparedText != nil })
	columns := []showColumn{{grows: true, most: 260}, {head: p.content.Period.Label, end: true, most: 170}}
	if hasCompared {
		columns = append(columns, showColumn{head: p.content.Compared.Label, end: true, most: 170})
	}
	hasTarget := shown.targeted()
	if hasTarget {
		columns = append(columns, showColumn{head: "Against its target", end: true, most: 170})
	}
	rows, has := []pptx.Row{}, false
	for _, row := range shown.Rows {
		has = has || row.Value != nil
		text := saidStrong(marked(row.Text, row.Marks))
		if row.Problem != nil {
			text = saidSmall(row.Text)
		}
		cells := []pptx.Cell{cellOf(inCell(row.Name)), cellOf(text)}
		if hasCompared {
			cells = append(cells, saidOr(row.ComparedText))
		}
		if hasTarget {
			cells = append(cells, saidAgainst(row.Target))
		}
		rows = append(rows, pptx.Row{Cells: cells})
	}
	if shown.Combined != nil {
		cells := []pptx.Cell{cellOf(saidStrong("All together")), cellOf(saidStrong(shown.Combined.Text))}
		if hasCompared {
			cells = append(cells, saidOr(shown.Combined.ComparedText))
		}
		if hasTarget {
			cells = append(cells, saidAgainst(shown.Combined.Target))
		}
		rows = append(rows, pptx.Row{Cells: cells, Strong: true})
	}
	inset := 0.0
	if has {
		inset = besideTable(place.W, columns, rows)
	}
	unit, name := 3600.0, "hours"
	if shown.Highest < 7200 {
		unit, name = 60, "minutes"
	}
	scaled := func(value *float64) *float64 {
		if value == nil {
			return nil
		}

		return new(math.Round(*value/unit*1000) / 1000)
	}
	p.slide.Text("What it shows", pptx.Box{X: place.X, Y: place.Y, W: place.W, H: 16}, []pptx.Line{pptx.Say(shown.Label, 12, true, pptx.Ink)}, pptx.Color{}, 0)
	place.Y, place.H = place.Y+20, place.H-20
	place = p.spread(page, "Times", place, inset, columns, rows, func(part tablePart) {
		drawn := shown.Rows[min(part.from, len(shown.Rows)):min(part.to, len(shown.Rows))]
		if inset == 0 || len(drawn) == 0 {
			return
		}
		chart := pptx.Chart{Kind: pptx.Bars, Highest: *scaled(&shown.Highest), Described: shown.Described}
		if len(shown.Steps) > 1 {
			chart.Step = (shown.Steps[1] - shown.Steps[0]) / unit
		}
		if chart.Step != math.Trunc(chart.Step) {
			chart.Format = "0.0"
		}
		now, before := pptx.Series{Name: p.content.Period.Label + ", " + name, Color: accent(0)}, pptx.Series{Name: p.comparedLabel(), Color: paler(accent(0))}
		for _, row := range drawn {
			chart.Categories = append(chart.Categories, row.Name)
			now.Values, before.Values = append(now.Values, scaled(row.Value)), append(before.Values, scaled(row.ComparedValue))
		}
		chart.Series = []pptx.Series{now}
		if hasCompared {
			chart.Series = append(chart.Series, before)
		}
		p.slide.Chart(shown.Label, pptx.Box{X: part.place.X, Y: part.place.Y, W: inset - 18, H: max(min(part.end-part.place.Y+26, part.place.H), min(130, part.place.H))}, chart)
	})
	if has {
		place.H = max(place.H+26, min(130, slideEnd-place.Y))
	}

	return p.moments(page, place)
}

// moments draws when each row was so, under each other.
func (p *presenter) moments(page *ContentPage, place pptx.Box) pptx.Box {
	shown := page.Times
	drawn := slices.DeleteFunc(slices.Clone(shown.Rows), func(row TimesRow) bool { return len(row.Spans) == 0 })
	if len(drawn) == 0 {
		return place
	}
	const high, apart, names = 16.0, 9.0, 150.0
	need := 22 + float64(len(drawn))*(high+apart) + 14
	if place.Bottom()+18+need > slideEnd {
		place = p.begin(page)
	} else {
		place.Y = place.Bottom() + 18
	}
	unknown := slices.ContainsFunc(drawn, func(row TimesRow) bool {
		return slices.ContainsFunc(row.Spans, func(one TimeSpan) bool { return one.So == nil })
	})
	key := "When: a filled part is " + shown.Label + ", a pale one is not"
	if unknown {
		key += ", and a dashed one has no readings"
	}
	p.slide.Text("When", pptx.Box{X: place.X, Y: place.Y, W: slideWide, H: 16}, []pptx.Line{pptx.Say(key+".", slideCell, true, pptx.Ink)}, pptx.Color{}, 0)
	y, across := place.Y+22, slideWide-names
	for _, row := range drawn {
		p.slide.Text(row.Name, pptx.Box{X: place.X, Y: y, W: names - 8, H: high}, []pptx.Line{inCell(pptxShort(row.Name, slideCell, names-8))}, pptx.Color{}, 0)
		pieces := []pptx.Piece{}
		for _, one := range row.Spans {
			from, to := pdf.Part(one.From, p.from, p.to), pdf.Part(one.To, p.from, p.to)
			piece := pptx.Piece{Place: pptx.Box{X: place.X + names + from*across, Y: y, W: (to - from) * across, H: high}, Fill: pptx.Color{Name: "accent1", Light: 80}}
			switch {
			case one.So == nil:
				piece.Fill, piece.Outlined = pptx.Muted, true
			case *one.So:
				piece.Fill = accent(0)
			}
			pieces = append(pieces, piece)
		}
		p.slide.Pieces("When, "+row.Name, row.Name+": "+shown.Label+" for "+row.Text, pptx.Box{X: place.X + names, Y: y, W: across, H: high}, pieces)
		y += high + apart
	}
	for _, tick := range p.ticks(p.from, p.to) {
		p.slide.Text("Moment", pptx.Box{X: place.X + names + tick.At*across, Y: y - 4, W: 60, H: 13}, []pptx.Line{pptx.Say(tick.Text, 9, false, pptx.Muted)}, pptx.Color{}, 0)
	}
	place.H = y + 10 - place.Y

	return place
}

// pptxShort cuts a text that has no room.
func pptxShort(text string, size, width float64) string {
	if pptx.Wide(text, size, false) <= width {
		return text
	}
	letters := []rune(text)
	for len(letters) > 1 && pptx.Wide(string(letters)+"…", size, false) > width {
		letters = letters[:len(letters)-1]
	}

	return strings.TrimSpace(string(letters)) + "…"
}

func (p *presenter) showAlerts(page *ContentPage, place pptx.Box) pptx.Box {
	shown := page.Alerts
	if shown.Problem != nil {
		return p.nothing(place, shown.Problem)
	}
	word := " alerts, "
	if shown.Count == 1 {
		word = " alert, "
	}
	count := pptx.Line{Runs: []pptx.Run{{Text: strconv.Itoa(shown.Count), Size: 30, Bold: true, Color: pptx.Ink}, {Text: word + p.content.Period.Label, Size: 13, Bold: true, Color: pptx.Ink}}}
	if shown.ComparedCount != nil && p.content.Compared != nil {
		count.Runs = append(count.Runs, pptx.Run{Text: "    " + strconv.Itoa(*shown.ComparedCount) + ", " + p.content.Compared.Label, Size: 13, Color: pptx.Muted})
	}
	p.slide.Text("How many", pptx.Box{X: place.X, Y: place.Y, W: place.W, H: 38}, []pptx.Line{count}, pptx.Color{}, 0)
	whole := place
	place.Y, place.H = place.Y+46, place.H-46
	end := pptx.Box{X: whole.X, Y: whole.Y, W: whole.W, H: 40}
	if len(shown.Groups) > 0 {
		columns := []showColumn{{head: "Where", grows: true}, {head: "Alerts", end: true}}
		compared := p.content.Compared != nil && slices.ContainsFunc(shown.Groups, func(group AlertsGroup) bool { return group.ComparedCount != nil })
		if compared {
			columns = append(columns, showColumn{head: "Before", end: true})
		}
		columns = append(columns, showColumn{head: "The longest", grows: true})
		rows := []pptx.Row{}
		for _, group := range shown.Groups {
			cells := []pptx.Cell{cellOf(inCell(group.Name)), cellOf(saidStrong(strconv.Itoa(group.Count)))}
			if compared {
				before := cellOf()
				if group.ComparedCount != nil {
					before = cellOf(inCell(strconv.Itoa(*group.ComparedCount)))
				}
				cells = append(cells, before)
			}
			rows = append(rows, pptx.Row{Cells: append(cells, saidOr(group.Longest))})
		}
		end = p.spread(page, "Alerts by group", place, 0, columns, rows, nil)
	}
	if len(shown.Listed) == 0 {
		return end
	}
	if len(shown.Groups) > 0 {
		place.Y = end.Bottom() + 16
		if place.H = slideEnd - place.Y; place.H < 110 {
			place = p.begin(page)
		}
	}
	rows := []pptx.Row{}
	for _, alert := range shown.Listed {
		severity := inCell(upper(alert.Severity))
		severity.Runs[0].Bold = alert.Severity == "critical"
		lasted := []pptx.Line{inCell(alert.LastedText)}
		if alert.ActiveAtEnd {
			lasted = append(lasted, saidSmall("still active at the end"))
		}
		rows = append(rows, pptx.Row{Cells: []pptx.Cell{cellOf(severity), cellOf(inCell(alert.Name)), cellOf(inCell(alert.StartedAt.In(p.zone).Format("2 January, 15:04"))), cellOf(lasted...)}})
	}
	end = p.spread(page, "Alerts", place, 0, []showColumn{{head: "Severity"}, {head: "Alert", grows: true}, {head: "Began"}, {head: "Lasted"}}, rows, nil)
	if !shown.ShownAll {
		text := strconv.Itoa(len(shown.Listed)) + " of the " + strconv.Itoa(shown.Count) + " alerts are listed."
		if end.Bottom()+20 > slideEnd {
			p.slide.Notes(text)

			return end
		}
		p.slide.Text("How many are listed", pptx.Box{X: place.X, Y: end.Bottom() + 5, W: place.W, H: 14}, []pptx.Line{saidSmall(text)}, pptx.Color{}, 0)
		end.H += 20
	}

	return end
}

func (p *presenter) showActions(page *ContentPage, place pptx.Box) pptx.Box {
	end := pptx.Box{X: place.X, Y: place.Y, W: place.W}
	if len(page.Actions) > 0 {
		rows := []pptx.Row{}
		for _, action := range page.Actions {
			what := []pptx.Line{inCell(action.What)}
			if action.Note != nil {
				what = append(what, saidSmall(*action.Note))
			}
			by := cellOf()
			if action.ByDate != nil {
				by = cellOf(inCell(*action.ByDate))
				if on, known := dayOf(*action.ByDate); known {
					by = cellOf(inCell(on.Format("2 January 2006")))
				}
			}
			state := saidStrong("Open")
			if action.State == "done" {
				state = inCell("✓ Done")
			}
			rows = append(rows, pptx.Row{Cells: []pptx.Cell{cellOf(what...), saidOr(action.Who), by, cellOf(state)}})
		}
		end = p.spread(page, "Actions", place, 0, []showColumn{{head: "What", grows: true}, {head: "Who", most: 160}, {head: "By"}, {head: "State"}}, rows, nil)
		end.H += 18
	}
	if page.Decision == nil {
		return end
	}
	lines := []pptx.Line{pptx.Say("Decision needed", 11, false, pptx.Muted), pptx.Say(*page.Decision, 15, true, pptx.Ink)}
	high := pptx.Tall(lines, place.W-36) + 30
	y := end.Bottom()
	if y+high > slideEnd {
		y = p.begin(page).Y
	}
	p.slide.Pieces("Edge", "", pptx.Box{X: place.X, Y: y, W: 4, H: high}, []pptx.Piece{{Place: pptx.Box{X: place.X, Y: y, W: 4, H: high}, Fill: accent(0)}})
	p.slide.Text("Decision needed", pptx.Box{X: place.X + 4, Y: y, W: place.W - 4, H: high}, lines, pptx.Tint, 14)

	return pptx.Box{X: place.X, Y: y, W: place.W, H: high}
}

// showAbout writes how complete the readings are, what to know, and every device.
func (p *presenter) showAbout(page *ContentPage, place pptx.Box) pptx.Box {
	percent := func(value *float64) pptx.Cell {
		if value == nil || *value == 0 {
			return cellOf(saidSmall("No readings"))
		}

		return cellOf(inCell(number(*value, 1) + "%"))
	}
	end, started := pptx.Box{X: place.X, Y: place.Y, W: place.W}, false
	section := func(title string, least float64) {
		y := end.Bottom()
		if started {
			y += 14
		}
		if y+least > slideEnd {
			y = p.begin(page).Y
		}
		started = true
		p.slide.Text(title, pptx.Box{X: place.X, Y: y, W: place.W, H: 17}, []pptx.Line{pptx.Say(title, 13, true, pptx.Ink)}, pptx.Color{}, 0)
		place.Y = y + 20
		place.H = slideEnd - place.Y
		end = pptx.Box{X: place.X, Y: place.Y, W: place.W}
	}
	if len(page.Coverage) > 0 {
		section("How complete the readings are", 80)
		rows := []pptx.Row{}
		for _, group := range page.Coverage {
			rows = append(rows, pptx.Row{Cells: []pptx.Cell{cellOf(inCell(group.Name)), cellOf(inCell(strconv.Itoa(group.Devices))), percent(group.LowestCoveredPercent), saidOr(group.LowestDevice)}})
		}
		end = p.spread(page, "How complete the readings are", place, 0, []showColumn{{head: "Devices of", grows: true}, {head: "Devices", end: true}, {head: "Readings for at least", end: true}, {head: "The least complete", grows: true}}, rows, nil)
	}
	for i := 0; i < len(page.Notes); {
		section("What to know", 60)
		lines := []pptx.Line{}
		for ; i < len(page.Notes); i++ {
			line := inCell("• " + page.Notes[i].Message)
			line.After = 3
			if len(lines) > 0 && pptx.Tall(append(slices.Clone(lines), line), place.W) > place.H {
				break
			}
			lines = append(lines, line)
		}
		end.H = pptx.Tall(lines, place.W)
		p.slide.Text("Notes", end, lines, pptx.Color{}, 0)
		if i < len(page.Notes) {
			end.H = slideEnd - end.Y
		}
	}
	if len(page.Devices) == 0 {
		return end
	}
	section("Every device", 100)
	grouped := slices.ContainsFunc(page.Devices, func(device ShownDevice) bool { return device.Group != nil })
	columns := []showColumn{{head: "Device", grows: true}, {head: "Reading", grows: true}}
	if grouped {
		columns = append(columns, showColumn{head: "Group", grows: true})
	}
	columns = append(columns, showColumn{head: "Readings for", end: true})
	compared := p.content.Compared != nil
	if compared {
		columns = append(columns, showColumn{head: "Before", end: true})
	}
	rows := []pptx.Row{}
	for _, device := range page.Devices {
		cells := []pptx.Cell{cellOf(inCell(device.Device)), cellOf(inCell(device.Reading))}
		if grouped {
			cells = append(cells, saidOr(device.Group))
		}
		cells = append(cells, percent(device.CoveredPercent))
		if compared {
			cells = append(cells, percent(device.ComparedCoveredPercent))
		}
		rows = append(rows, pptx.Row{Cells: cells})
	}
	end = p.spread(page, "Every device", place, 0, columns, rows, nil)
	p.slide.Notes("Days begin at midnight in " + p.content.Timezone + ".")

	return end
}
