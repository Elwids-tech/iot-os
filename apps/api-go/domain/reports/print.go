package reports

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/support/pdf"
)

// The PDF of an edition (research R6, R17): each page of the content on a wide page, with its
// message, its component, its explanation and a footer. What has no room goes on to another page
// under the same message. Nothing here works out a figure: every text is the content's.

// printing is what the PDF says beside the content.
type printing struct {
	// At is when it was issued, or when a draft was drawn.
	At      time.Time
	Draft   bool
	Version int
	// Logo is a PNG, empty for none.
	Logo []byte
}

// The measures of a page.
const (
	edge       = 48.0
	inner      = pdf.WideWidth - 2*edge
	headTop    = 26.0
	messageTop = 62.0
	contentEnd = pdf.WideHeight - 50
	footTop    = pdf.WideHeight - 34
	// asideWidth is an explanation beside its component.
	asideWidth, wideAside = 230.0, 320.0
	asideGap              = 32.0
	// mostUnder is the room an explanation may take from the drawing above it.
	mostUnder = 90.0
)

var (
	headStrong  = pdf.Style{Size: 12, Bold: true, Color: pdf.Ink}
	headText    = pdf.Style{Size: 12, Color: pdf.Muted}
	footText    = pdf.Style{Size: 11, Color: pdf.Muted}
	draftText   = pdf.Style{Size: 12, Bold: true, Color: pdf.Limiting}
	bodyText    = pdf.Style{Size: 13, Color: pdf.Ink}
	pageText    = pdf.Style{Size: 16, Color: pdf.Ink}
	cellText    = pdf.Style{Size: 12, Color: pdf.Ink}
	cellStrong  = pdf.Style{Size: 12, Bold: true, Color: pdf.Ink}
	smallText   = pdf.Style{Size: 11, Color: pdf.Muted}
	betterText  = pdf.Style{Size: 11, Bold: true, Color: pdf.Good}
	worseText   = pdf.Style{Size: 11, Bold: true, Color: pdf.Limiting}
	sectionText = pdf.Style{Size: 13, Bold: true, Color: pdf.Ink}
)

type printer struct {
	*pdf.Document
	content  *Content
	about    printing
	zone     *time.Location
	from, to time.Time
	started  bool
	// problem is the first error of the logo.
	problem error
}

// inPrint is the content as it is printed and issued: a page with nothing on it is left out.
func (c *Content) inPrint() *Content {
	printed := *c
	printed.Pages = slices.DeleteFunc(slices.Clone(c.Pages), func(page ContentPage) bool { return page.empty() })

	return &printed
}

// draw is the content as a PDF. The same content and printing give the same bytes.
func (c *Content) draw(about printing) ([]byte, error) {
	zone, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return nil, err
	}
	period := span{}
	var known [2]bool
	period.first, known[0] = dayOf(c.Period.StartsOn)
	period.last, known[1] = dayOf(c.Period.EndsOn)
	if !known[0] || !known[1] {
		return nil, errPeriod
	}
	p := &printer{content: c, about: about, zone: zone}
	p.from, p.to = period.moments(zone)
	p.Document = pdf.NewWide(c.Title+", "+c.Period.Label, c.Organization, about.At.UTC())
	for i := range c.Pages {
		p.page(&c.Pages[i])
	}
	total := p.Pages()
	for number := range total {
		p.OnPage(number + 1)
		p.foot(number+1, total)
	}
	if p.problem != nil {
		return nil, p.problem
	}

	return p.Bytes()
}

// begin starts a page with its message and returns the place for its content.
func (p *printer) begin(page *ContentPage) pdf.Box {
	if p.started {
		p.NextPage()
	}
	p.started = true
	x := edge
	write := func(text string, style pdf.Style) {
		p.Text(x, headTop, text, style)
		x += p.Wide(text, style) + 12
	}
	right := 0.0
	if len(p.about.Logo) > 0 {
		wide, err := p.Picture("logo", p.about.Logo, pdf.Box{X: pdf.WideWidth - edge - 170, Y: headTop - 8, W: 170, H: 32})
		if err != nil && p.problem == nil {
			p.problem = err
		}
		right = wide
	} else {
		name := p.short(p.content.Organization, headStrong, inner*0.35)
		right = p.Wide(name, headStrong)
		p.TextEnd(pdf.WideWidth-edge, headTop, name, headStrong)
	}
	room := inner - right - 24
	period := p.period()
	write(p.short(p.content.Title, headStrong, max(room-p.Wide(period, headText)-80, room*0.4)), headStrong)
	write(p.short(period, headText, room-(x-edge)-60), headText)
	if p.about.Draft {
		write("Draft", draftText)
	}

	if p.content.Subtitle != nil && p.Pages() == 1 {
		p.Text(edge, headTop+headText.Tall(1)+1, p.short(*p.content.Subtitle, smallText, room), smallText)
	}

	y := messageTop
	if page.Message != nil {
		// A long message takes two lines, in smaller letters if it has to.
		style, lines := pdf.Style{Bold: true, Color: pdf.Ink}, []string{}
		for _, size := range []float64{25, 22, 20, 18, 16, 14} {
			style.Size = size
			if lines = p.Wrap(page.Message.Text, style, inner); len(lines) <= 2 {
				break
			}
		}
		y = p.Column(edge, y, lines, style)
	}

	return pdf.Box{X: edge, Y: y + 14, W: inner, H: contentEnd - y - 14}
}

func (p *printer) period() string {
	text := p.content.Period.Label
	if p.content.Compared != nil {
		text += ", compared with " + p.content.Compared.Label
	}
	if p.about.Version > 1 {
		text += " · version " + strconv.Itoa(p.about.Version)
	}

	return text
}

// short cuts a text that has no room.
func (p *printer) short(text string, style pdf.Style, width float64) string {
	if p.Wide(text, style) <= width {
		return text
	}
	letters := []rune(text)
	for len(letters) > 1 && p.Wide(string(letters)+"…", style) > width {
		letters = letters[:len(letters)-1]
	}

	return strings.TrimSpace(string(letters)) + "…"
}

func (p *printer) foot(number, total int) {
	p.Rule(edge, footTop-8, pdf.WideWidth-edge, footTop-8, pdf.Faint, 0.7)
	at := p.about.At.In(p.zone).Format("2 January 2006")
	left := p.content.Organization + " · Issued on " + at
	if p.about.Draft {
		left = p.content.Organization + " · Draft of " + at + ", not issued"
	}
	if until := p.content.Period.CountedUntil; until != nil {
		left += " · Readings until " + until.In(p.zone).Format("2 January 2006, 15:04")
	}
	p.Text(edge, footTop, p.short(left, footText, inner-150), footText)
	p.TextEnd(pdf.WideWidth-edge, footTop, "Page "+strconv.Itoa(number)+" of "+strconv.Itoa(total), footText)
}

func (p *printer) page(page *ContentPage) {
	place := p.begin(page)
	body := ""
	if page.Body != nil {
		body = page.Body.Text
	}
	if page.Component == textPage {
		p.explain(page, place, p.Wrap(body, pageText, 780), pageText)

		return
	}
	place, rest := p.aside(place, body, p.narrowest(page))
	if fixed := page.Comparison != nil && page.Comparison.Shares != nil || page.Component == figuresPage || page.Component == trendPage; fixed && len(rest) > 0 {
		// A drawing fills its page, so a short explanation gets its room before it.
		if under := bodyText.Tall(len(p.Wrap(body, bodyText, inner))) + 18; under <= mostUnder {
			place.H -= under
		}
	}
	end := place.Y
	switch page.Component {
	case figuresPage:
		end = p.figures(place, page.Figures)
	case comparisonPage:
		place, end = p.comparison(page, place)
	case trendPage:
		end = p.trend(place, page.Trend)
	case timesPage:
		place, end = p.times(page, place)
	case alertsPage:
		place, end = p.alerts(page, place)
	case actionsPage:
		place, end = p.actions(page, place)
	case aboutPage:
		place, end = p.behind(page, place)
	}
	if len(rest) == 0 {
		return
	}
	// What did not stand beside the component goes under it, else on a page of its own.
	rest = p.Wrap(body, bodyText, inner)
	if end+18+bodyText.Tall(len(rest)) <= contentEnd {
		p.Column(edge, end+18, rest, bodyText)

		return
	}
	p.explain(page, p.begin(page), p.Wrap(body, pageText, 780), pageText)
}

// narrowest is the least width the page's component needs.
func (p *printer) narrowest(page *ContentPage) float64 {
	switch {
	case page.Component == comparisonPage && page.Comparison != nil && (len(page.Comparison.Columns) > 1 || page.Comparison.Shares != nil || page.Comparison.targeted()),
		page.Component == aboutPage:
		return inner
	case page.Component == actionsPage, page.Component == alertsPage:
		return 560
	}

	return 500
}

// aside writes an explanation at the right, when the component leaves it room and all of it
// fits, and returns the place left. rest is what was not written.
func (p *printer) aside(place pdf.Box, text string, least float64) (left pdf.Box, rest []string) {
	if strings.TrimSpace(text) == "" {
		return place, nil
	}
	for _, width := range []float64{asideWidth, wideAside} {
		lines := p.Wrap(text, bodyText, width)
		if place.W-width-asideGap < least || bodyText.Tall(len(lines)) > place.H {
			continue
		}
		x := place.Right() - width
		p.Rule(x-asideGap/2, place.Y+2, x-asideGap/2, place.Bottom(), pdf.Faint, 0.9)
		p.Column(x, place.Y, lines, bodyText)
		place.W -= width + asideGap

		return place, nil
	}

	return place, []string{text}
}

// explain writes text over as many pages as it needs.
func (p *printer) explain(page *ContentPage, place pdf.Box, lines []string, style pdf.Style) {
	for len(lines) > 0 {
		fits := max(int(place.H/style.Tall(1)), 1)
		if len(lines) <= fits {
			p.Column(place.X, place.Y, lines, style)

			return
		}
		p.Column(place.X, place.Y, lines[:fits], style)
		lines, place = lines[fits:], p.begin(page)
	}
}

// grid writes a table over as many pages as it needs, and returns the last page's place and
// where the table ends.
func (p *printer) grid(page *ContentPage, place pdf.Box, grid pdf.Grid, keys []pdf.Key) (pdf.Box, float64) {
	next := 0
	for {
		at := place
		if len(keys) > 0 {
			at.Y = p.Keys(place, keys) + 10
			at.H = place.Bottom() - at.Y
		}
		written := p.WriteGrid(at, grid, next)
		if next = written.Next; next >= len(grid.Rows) {
			return place, written.Bottom
		}
		place = p.begin(page)
	}
}

func lines(runs ...pdf.Run) pdf.GridCell { return pdf.GridCell{Lines: runs} }

func plain(text string) pdf.GridCell { return lines(pdf.Run{Text: text, Style: cellText}) }

func plainOr(text *string) pdf.GridCell {
	if text == nil {
		return lines()
	}

	return plain(*text)
}

// verdictOf is better or worse as a word with a sign, so that it does not depend on its colour.
func verdictOf(verdict *string) (pdf.Run, bool) {
	switch {
	case verdict == nil:
		return pdf.Run{}, false
	case *verdict == "better":
		return pdf.Run{Text: "✓ Better", Style: betterText}, true
	}

	return pdf.Run{Text: "! Worse", Style: worseText}, true
}

func targetText(target *ShownTarget) pdf.Run {
	style := smallText
	if target.Met != nil {
		if style = worseText; *target.Met {
			style = betterText
		}
	}

	return pdf.Run{Text: target.DifferenceText, Style: style}
}

// marked is a text with the sign of a note on the last page.
func marked(text string, marks []string) string {
	if len(marks) == 0 {
		return text
	}

	return text + " *"
}

// targeted is whether any of them has a target.
func (s *ShownTimes) targeted() bool {
	return s.Combined != nil && s.Combined.Target != nil || slices.ContainsFunc(s.Rows, func(row TimesRow) bool { return row.Target != nil })
}

// targeted is whether a row has a target.
func (s *ShownComparison) targeted() bool {
	return slices.ContainsFunc(s.Rows, func(row ShownRow) bool {
		return slices.ContainsFunc(row.Cells, func(cell *Cell) bool { return cell != nil && cell.Target != nil })
	})
}

// upper starts a text with a capital letter, where it stands by itself.
func upper(text string) string {
	if text == "" {
		return ""
	}

	return strings.ToUpper(text[:1]) + text[1:]
}

const seeNotes = "* A note on this figure stands on the last page."

// figures draws up to four of them as cards.
func (p *printer) figures(place pdf.Box, figures []ShownFigure) float64 {
	const gap = 18.0
	across := min(len(figures), 2)
	if len(figures) == 3 && place.W == inner {
		across = 3
	}
	down := (len(figures) + across - 1) / max(across, 1)
	width := (place.W - gap*float64(across-1)) / float64(max(across, 1))
	height := min((place.H-gap*float64(down-1))/float64(max(down, 1)), 210)
	for i, figure := range figures {
		p.card(pdf.Box{X: place.X + float64(i%across)*(width+gap), Y: place.Y + float64(i/across)*(height+gap), W: width, H: height}, figure)
	}

	return place.Y + float64(down)*(height+gap) - gap
}

func (p *printer) card(place pdf.Box, figure ShownFigure) {
	p.Fill(place, pdf.Tint, 4)
	x, width := place.X+16, place.W-32
	y := place.Y + 12
	write := func(text string, style pdf.Style) {
		for _, line := range p.Wrap(text, style, width) {
			if y+style.Tall(1) > place.Bottom()-6 {
				return
			}
			p.Text(x, y, line, style)
			y += style.Tall(1)
		}
	}
	label := figure.Label
	if figure.Of.Name != "" {
		label += " · " + figure.Of.Name
	}
	write(p.short(label, cellStrong, 2*width-40), cellStrong)
	y += 2
	value := pdf.Style{Size: 32, Bold: true, Color: pdf.Ink}
	if figure.Problem != nil {
		value.Size, value.Color = 20, pdf.Muted
	}
	text := marked(figure.Text, figure.Marks)
	for value.Size > 16 && p.Wide(text, value) > width {
		value.Size--
	}
	p.Text(x, y, text, value)
	y += value.Tall(1) + 2
	if figure.DifferenceText != nil {
		lines := p.Wrap(upper(*figure.DifferenceText), cellText, width)
		for i, line := range lines {
			if i > 0 {
				y += cellText.Tall(1)
			}
			p.Text(x, y, line, cellText)
		}
		if verdict, said := verdictOf(figure.Verdict); said {
			if wide := p.Wide(lines[len(lines)-1], cellText) + 10; wide+p.Wide(verdict.Text, verdict.Style) <= width {
				p.Text(x+wide, y+0.6, verdict.Text, verdict.Style)
			} else {
				y += cellText.Tall(1)
				p.Text(x, y, verdict.Text, verdict.Style)
			}
		}
		y += cellText.Tall(1)
	}
	if figure.Target != nil {
		run := targetText(figure.Target)
		write(run.Text+", which is "+figure.Target.Text, run.Style)
	}
	if figure.ComparedText != nil {
		write(*figure.ComparedText, smallText)
	}
	if figure.PerDay != nil {
		daily := figure.PerDay.Text
		if figure.PerDay.DifferenceText != nil {
			daily += ", " + *figure.PerDay.DifferenceText
		}
		write(daily, smallText)
	}
	if figure.Price != nil {
		write(*figure.Price, smallText)
	}
	if figure.CoveredPercent != nil && figure.Problem == nil && slices.Contains(figure.Marks, markLowCoverage) {
		write("* Readings for "+number(*figure.CoveredPercent, 1)+"% of the time", smallText)
	}
}

// comparison writes the rows with their bars, or a doughnut or pie with its rows.
func (p *printer) comparison(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	shown := page.Comparison
	if shown.Shares != nil {
		place, end := p.shares(page, place)

		return p.devices(page, place, end)
	}
	written := tableOf(shown)
	grid, keys := written.grid(p.content)
	for _, row := range shown.Rows {
		grid.Rows = append(grid.Rows, written.row(row.Name, row.Cells, false))
	}
	if shown.Combined != nil {
		grid.Rows = append(grid.Rows, written.row(shown.Combined.Name, shown.Combined.Cells, true))
	}
	place, end := p.grid(page, place, grid, keys)

	return p.devices(page, place, p.noted(end, shown))
}

// devices writes those of each group on a page after it, if the author wants them: a table of
// their own, with bars on the scale of the groups. A doughnut or a pie has no bars.
func (p *printer) devices(page *ContentPage, place pdf.Box, end float64) (pdf.Box, float64) {
	shown := page.Comparison
	if !shown.PrintDevices {
		return place, end
	}
	devices := *shown
	devices.Rows, devices.Combined = nil, nil
	for _, group := range shown.Rows {
		for _, device := range group.Devices {
			devices.Rows = append(devices.Rows, ShownRow{Name: device.Name, Cells: device.Cells})
		}
	}
	if len(devices.Rows) == 0 {
		return place, end
	}
	written := tableOf(&devices)
	grid, keys := written.grid(p.content)
	for _, group := range shown.Rows {
		if len(group.Devices) > 0 {
			grid.Rows = append(grid.Rows, pdf.GridRow{Heading: group.Name})
		}
		for _, device := range group.Devices {
			grid.Rows = append(grid.Rows, written.row(device.Name, device.Cells, false))
		}
	}

	return p.grid(page, p.begin(page), grid, keys)
}

// noted writes the line about marked figures under a table.
func (p *printer) noted(end float64, shown *ShownComparison) float64 {
	has := func(cells []*Cell) bool {
		return slices.ContainsFunc(cells, func(cell *Cell) bool { return cell != nil && len(cell.Marks) > 0 })
	}
	if !slices.ContainsFunc(shown.Rows, func(row ShownRow) bool { return has(row.Cells) }) || end+6+smallText.Tall(1) > contentEnd {
		return end
	}
	p.Text(edge, end+6, seeNotes, smallText)

	return end + 6 + smallText.Tall(1)
}

// table is how a comparison is written: which of its columns have a difference and a target. One
// or two figures have them in columns of their own. More stand under each other.
type table struct {
	*ShownComparison
	stacked bool
	// joined writes a target under the change, where the table has half a page.
	joined           bool
	changes, targets []bool
}

func tableOf(shown *ShownComparison) table {
	made := table{ShownComparison: shown, stacked: len(shown.Columns) > 2, changes: make([]bool, len(shown.Columns)), targets: make([]bool, len(shown.Columns))}
	look := func(cells []*Cell) {
		for i, cell := range cells {
			made.changes[i] = made.changes[i] || cell != nil && cell.DifferenceText != nil
			made.targets[i] = made.targets[i] || cell != nil && cell.Target != nil
		}
	}
	for _, row := range shown.Rows {
		look(row.Cells)
	}
	if shown.Combined != nil {
		look(shown.Combined.Cells)
	}

	return made
}

// grid is an empty table with the columns of the comparison, and what its bars stand for.
func (t table) grid(content *Content) (pdf.Grid, []pdf.Key) {
	grid := pdf.Grid{Columns: []pdf.GridColumn{{Share: 1, Least: 130}}}
	if t.Bars != nil {
		grid.Scale = pdf.Scale{Lowest: t.Bars.Lowest, Highest: t.Bars.Highest}
		grid.Columns = append(grid.Columns, pdf.GridColumn{Share: 1.4, Least: 110})
		if t.stacked {
			grid.Columns[0].Share, grid.Columns[1].Share, grid.Columns[1].Least = 2, 1, 80
		}
	}
	for i, column := range t.Columns {
		head := column.Label
		if column.Unit != nil {
			head += ", " + *column.Unit
		}
		grid.Columns = append(grid.Columns, pdf.GridColumn{Head: head, End: true})
		if t.changes[i] && !t.stacked {
			grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Change", End: true})
		}
		if t.targets[i] && !t.stacked && !(t.joined && t.changes[i]) {
			grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Against its target", End: true})
		}
	}
	if t.Bars == nil {
		return grid, nil
	}
	barred := func(has func(cell *Cell) bool) bool {
		return slices.ContainsFunc(t.Rows, func(row ShownRow) bool {
			cell := row.Cells[t.Bars.Column]

			return cell != nil && has(cell)
		})
	}
	keys := []pdf.Key{{Text: t.Columns[t.Bars.Column].Label + ", " + content.Period.Label, Kind: "bar"}}
	if content.Compared != nil && barred(func(cell *Cell) bool { return cell.ComparedValue != nil }) {
		keys = append(keys, pdf.Key{Text: content.Compared.Label, Kind: "compared bar"})
	}
	if barred(func(cell *Cell) bool { return cell.Target != nil }) {
		keys = append(keys, pdf.Key{Text: "Target", Kind: "target"})
	}

	return grid, keys
}

func (t table) row(name string, cells []*Cell, strong bool) pdf.GridRow {
	row := pdf.GridRow{Cells: []pdf.GridCell{plain(name)}, Strong: strong}
	switch {
	case t.Bars == nil:
	case strong:
		// All of them together are longer than any bar.
		row.Cells = append(row.Cells, lines())
	default:
		bar := &pdf.RowBar{}
		if cell := cells[t.Bars.Column]; cell != nil {
			bar.Value, bar.Compared = cell.Value, cell.ComparedValue
			if cell.Target != nil {
				bar.Target = &cell.Target.Value
			}
		}
		row.Cells = append(row.Cells, pdf.GridCell{Bar: bar})
	}
	for i, cell := range cells {
		value, change, target := partsOf(cell)
		if t.stacked {
			row.Cells = append(row.Cells, lines(slices.Concat(value, change, target)...))

			continue
		}
		row.Cells = append(row.Cells, lines(value...))
		if t.joined && t.changes[i] {
			row.Cells = append(row.Cells, lines(slices.Concat(change, target)...))

			continue
		}
		if t.changes[i] {
			row.Cells = append(row.Cells, lines(change...))
		}
		if t.targets[i] {
			row.Cells = append(row.Cells, lines(target...))
		}
	}

	return row
}

// partsOf are a cell's value, its difference and how it stands against its target.
func partsOf(cell *Cell) (value, change, target []pdf.Run) {
	if cell == nil {
		return []pdf.Run{{Text: "–", Style: smallText}}, nil, nil
	}
	value = []pdf.Run{{Text: marked(cell.Text, cell.Marks), Style: cellText}}
	if cell.Problem != nil {
		value[0].Style = smallText
	}
	if cell.DifferenceText != nil {
		change = []pdf.Run{{Text: *cell.DifferenceText, Style: smallText}}
		if verdict, said := verdictOf(cell.Verdict); said {
			change[0] = pdf.Run{Text: *cell.DifferenceText + " " + verdict.Text, Style: verdict.Style}
		}
	}
	if cell.Target != nil {
		target = []pdf.Run{targetText(cell.Target)}
	}

	return value, change, target
}

// shares draws the parts of a whole, with their rows beside them: percentage and value, so that
// nothing depends on telling colours apart (research R19).
func (p *printer) shares(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	shown := page.Comparison
	chart := pdf.ShareChart{Ring: shown.Draw == "doughnut", Whole: shown.Shares.WholeText, Name: shown.Columns[0].Label}
	percents, colors := map[int]string{}, map[int]pdf.Color{}
	for i, part := range shown.Shares.Parts {
		color := pdf.Series[i%len(pdf.Series)]
		chart.Slices = append(chart.Slices, pdf.Slice{From: part.From, To: part.To, Text: part.Text, Color: color})
		percents[part.Row], colors[part.Row] = part.Text, color
	}
	if others := shown.Shares.Others; others != nil {
		chart.Slices = append(chart.Slices, pdf.Slice{From: others.From, To: others.To, Text: others.Text, Color: pdf.Together})
		for _, row := range others.Rows {
			percents[row.Row], colors[row.Row] = row.Text, pdf.Together
		}
	}
	order := []int{}
	for _, part := range shown.Shares.Parts {
		order = append(order, part.Row)
	}
	if shown.Shares.Others != nil {
		for _, row := range shown.Shares.Others.Rows {
			order = append(order, row.Row)
		}
	}
	for i := range shown.Rows {
		if !slices.Contains(order, i) {
			order = append(order, i)
		}
	}
	written := tableOf(shown)
	written.joined = true
	grid, _ := written.grid(p.content)
	grid.Close = true
	grid.Columns = slices.Insert(grid.Columns, 1, pdf.GridColumn{Head: "Share", End: true})
	others := false
	for _, i := range order {
		row := written.row(shown.Rows[i].Name, shown.Rows[i].Cells, false)
		percent := pdf.Run{Text: percents[i], Style: cellStrong}
		if percents[i] == "" {
			percent = pdf.Run{Text: "–", Style: smallText}
		}
		if color, drawn := colors[i]; drawn {
			row.Cells[0].Part = &color
			if color == pdf.Together && !others {
				others = true
			}
		}
		row.Cells = slices.Insert(row.Cells, 1, lines(percent))
		grid.Rows = append(grid.Rows, row)
	}
	if shown.Combined != nil {
		row := written.row(shown.Combined.Name, shown.Combined.Cells, true)
		whole := lines()
		if len(chart.Slices) > 0 {
			whole = lines(pdf.Run{Text: "100%", Style: cellStrong})
		}
		row.Cells = slices.Insert(row.Cells, 1, whole)
		grid.Rows = append(grid.Rows, row)
	}
	beside := place
	if len(chart.Slices) > 0 {
		wide := min(place.H+30, 380)
		p.ShareChart(pdf.Box{X: place.X, Y: place.Y, W: wide, H: place.H}, chart)
		beside.X, beside.W = place.X+wide+asideGap, place.W-wide-asideGap
	}
	table := p.WriteGrid(beside, grid, 0)
	end := table.Bottom
	notes := []string{}
	if others {
		notes = append(notes, "The last part is the smallest ones together, "+shown.Shares.Others.Text+".")
	}
	if len(shown.Shares.LeftOut) > 0 && len(chart.Slices) > 0 {
		notes = append(notes, "Shares are of the ones with readings. Without: "+listedWords(shown.Shares.LeftOut)+".")
	}
	for _, note := range notes {
		wrapped := p.Wrap(note, smallText, beside.W)
		if end+6+smallText.Tall(len(wrapped)) > place.Bottom() {
			break
		}
		end = p.Column(beside.X, end+6, wrapped, smallText)
	}
	if table.Next < len(grid.Rows) {
		place = p.begin(page)
		rest := grid
		rest.Rows = grid.Rows[table.Next:]

		return p.grid(page, place, rest, nil)
	}

	return place, max(end, place.Bottom())
}

// heading writes what a chart shows above it, with its unit, and returns the place left.
func (p *printer) heading(place pdf.Box, text string) pdf.Box {
	p.Text(place.X, place.Y, p.short(text, cellStrong, place.W), cellStrong)
	high := cellStrong.Tall(1) + 6

	return pdf.Box{X: place.X, Y: place.Y + high, W: place.W, H: place.H - high}
}

// none writes why there is nothing to draw.
func (p *printer) none(place pdf.Box, problem *Problem) float64 {
	p.Fill(pdf.Box{X: place.X, Y: place.Y, W: place.W, H: 90}, pdf.Tint, 4)
	p.TextMiddle(place.X+place.W/2, place.Y+36, problem.Message, pdf.Style{Size: 14, Color: pdf.Muted})

	return place.Y + 90
}

func (p *printer) trend(place pdf.Box, shown *ShownTrend) float64 {
	title := shown.Label
	if shown.Unit != nil {
		title += ", " + *shown.Unit
	}
	if shown.Bucket != nil {
		title += map[string]string{"1h": " an hour", "1d": " a day", "1w": " a week"}[*shown.Bucket]
	}
	place = p.heading(place, title)
	if shown.Problem != nil || shown.Axis == nil {
		problem := shown.Problem
		if problem == nil {
			problem = &Problem{Message: "No readings"}
		}

		return p.none(place, problem)
	}
	axis := pdf.Scale{Lowest: shown.Axis.Lowest, Highest: shown.Axis.Highest, Steps: []pdf.Step{}}
	decimals := 0
	for _, step := range shown.Axis.Steps {
		decimals = max(decimals, decimalsFor(&step))
	}
	for _, step := range shown.Axis.Steps {
		axis.Steps = append(axis.Steps, pdf.Step{Value: step, Text: number(step, decimals)})
	}
	// Over bars a text would hide some of them, so the keys have it.
	rules, ruled := []pdf.Rule{}, []pdf.Key{}
	for _, line := range shown.Lines {
		rule, key := pdf.Rule{Value: line.Value, Text: line.Label, Limit: line.Kind == "limit"}, pdf.Key{Text: line.Label, Kind: "target line"}
		if rule.Limit {
			key.Kind = "limit line"
		}
		if shown.Kind == "use" {
			rule.Text, ruled = "", append(ruled, key)
		}
		rules = append(rules, rule)
	}
	kind := "bar"
	if shown.Kind != "use" {
		kind = "line"
	}
	keys, look, cut := []pdf.Key{}, -1, false
	looks := make([]int, len(shown.Series))
	for i, series := range shown.Series {
		key := pdf.Key{Kind: kind}
		if series.Period == "compared" {
			key.Kind = "compared " + kind
			key.Text = series.Name + ", " + p.comparedLabel()
		} else {
			look++
			key.Text = series.Name
			if p.content.Compared != nil && slices.ContainsFunc(shown.Series, func(other TrendShown) bool { return other.Period == "compared" }) {
				key.Text += ", " + p.content.Period.Label
			}
		}
		looks[i], key.Look = look, look
		keys = append(keys, key)
		cut = cut || slices.ContainsFunc(series.Points, func(point TrendPoint) bool { return point.Cut && point.Value != nil })
	}
	keys = append(keys, ruled...)
	if cut {
		keys = append(keys, pdf.Key{Text: "Not covered to its end", Kind: "cut"})
	}
	top := p.Keys(place, keys) + 8
	plot := pdf.Box{X: place.X, Y: top, W: place.W, H: place.Bottom() - top}
	if len(shown.Marks) > 0 {
		plot.H -= smallText.Tall(1) + 4
		p.Text(place.X, plot.Bottom()+6, seeNotes, smallText)
	}
	if shown.Kind == "use" {
		p.UseChart(plot, p.useChart(shown, axis, rules, looks))
	} else {
		p.LineChart(plot, p.lineChart(shown, axis, rules, looks))
	}

	return plot.Bottom()
}

func (p *printer) comparedLabel() string {
	if p.content.Compared == nil {
		return "before"
	}

	return p.content.Compared.Label
}

// since is the day a trend is marked from.
func (p *printer) since(shown *ShownTrend, at func(time.Time) float64) *pdf.Since {
	if shown.MarkedFrom == nil {
		return nil
	}
	first, known := dayOf(*shown.MarkedFrom)
	if !known {
		return nil
	}

	return &pdf.Since{At: at(midnight(first, p.zone)), Text: "From " + first.Format("2 January")}
}

func (p *printer) lineChart(shown *ShownTrend, axis pdf.Scale, rules []pdf.Rule, looks []int) pdf.LineChart {
	// A compared period stands over this one from its first moment, and may be longer.
	from, to, longest := map[string]time.Time{"current": p.from}, p.to, p.to.Sub(p.from)
	if before := p.content.Compared; before != nil {
		first, _ := dayOf(before.StartsOn)
		last, _ := dayOf(before.EndsOn)
		start, end := span{first, last}.moments(p.zone)
		from["compared"] = start
		if slices.ContainsFunc(shown.Series, func(series TrendShown) bool { return series.Period == "compared" }) {
			longest = max(longest, end.Sub(start))
		}
	}
	to = p.from.Add(longest)
	chart := pdf.LineChart{Scale: axis, Rules: rules, Ticks: p.ticks(p.from, to)}
	chart.Since = p.since(shown, func(at time.Time) float64 { return pdf.Part(at, p.from, to) })
	current := 0
	for _, series := range shown.Series {
		if series.Period != "compared" {
			current++
		}
	}
	for i, series := range shown.Series {
		line := pdf.Line{Look: looks[i], Compared: series.Period == "compared"}
		line.Range = !line.Compared && current == 1
		for _, point := range series.Points {
			line.Points = append(line.Points, pdf.LinePoint{At: float64(point.At.Sub(from[series.Period])) / float64(longest), Value: point.Value, Lowest: point.Lowest, Highest: point.Highest})
		}
		chart.Lines = append(chart.Lines, line)
	}
	// The compared period is drawn first, under this one.
	slices.SortStableFunc(chart.Lines, func(a, b pdf.Line) int {
		switch {
		case a.Compared == b.Compared:
			return 0
		case a.Compared:
			return -1
		}

		return 1
	})

	return chart
}

// slot is the place of a use in its period: its day or week, counted from the first, and its hour. The
// hour a clock change repeats has a place of its own.
type slot struct{ day, hour, again int }

func (p *printer) useChart(shown *ShownTrend, axis pdf.Scale, rules []pdf.Rule, looks []int) pdf.UseChart {
	chart := pdf.UseChart{Scale: axis, Rules: rules, Series: len(shown.Series)}
	places := make([][]slot, len(shown.Series))
	all, starts := []slot{}, map[slot]time.Time{}
	for i, series := range shown.Series {
		first := p.from
		if series.Period == "compared" && p.content.Compared != nil {
			on, _ := dayOf(p.content.Compared.StartsOn)
			first = midnight(on, p.zone)
		}
		began := asDay(first.In(p.zone))
		seen := map[slot]int{}
		for _, point := range series.Points {
			at := point.At.In(p.zone)
			place := slot{day: int(asDay(at).Sub(began).Hours() / 24), hour: at.Hour()}
			if shown.Bucket != nil && *shown.Bucket == weekly {
				// Weeks begin on Monday, whatever day the period begins on.
				place.day = (place.day + int(began.Weekday()+6)%7) / 7
			}
			seen[place]++
			place.again = seen[place]
			places[i] = append(places[i], place)
			if !slices.Contains(all, place) {
				all = append(all, place)
			}
			if series.Period != "compared" {
				starts[place] = at
			}
		}
	}
	slices.SortFunc(all, func(a, b slot) int {
		return 2*2*sign(a.day-b.day) + 2*sign(a.hour-b.hour) + sign(a.again-b.again)
	})
	every := everyth(len(all))
	at := map[slot]int{}
	for i, place := range all {
		at[place] = i
		one := pdf.UseSlot{}
		if start, known := starts[place]; known {
			hourly := shown.Bucket != nil && *shown.Bucket == "1h"
			one.Name = p.tickText(start, hourly && p.content.Period.Days == 1)
			if i%every == 0 {
				one.Text = one.Name
			}
			if hourly && p.content.Period.Days > 1 {
				one.Name += ", " + start.Format("15:04")
			}
		} else if shown.Bucket != nil && *shown.Bucket == "1h" {
			// The hour a clock change leaves out.
			one.Name = fmt.Sprintf("%02d:00", place.hour)
		}
		chart.Slots = append(chart.Slots, one)
	}
	for i, series := range shown.Series {
		for n, point := range series.Points {
			if point.Value == nil {
				continue
			}
			slot := &chart.Slots[at[places[i][n]]]
			slot.Bars = append(slot.Bars, pdf.UseBar{Value: *point.Value, Series: i, Look: looks[i], Compared: series.Period == "compared", Cut: point.Cut})
		}
	}
	if len(all) > 0 {
		chart.Since = p.since(shown, func(from time.Time) float64 {
			for i, place := range all {
				if start, known := starts[place]; known && !start.Before(from) {
					return float64(i) / float64(len(all))
				}
			}

			return 1
		})
	}

	return chart
}

func asDay(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
}

func sign(of int) int {
	switch {
	case of < 0:
		return -1
	case of > 0:
		return 1
	}

	return 0
}

// mostTicks is how many labels stand under a chart.
const mostTicks = 11

// everyth is how many places there are from one label to the next.
func everyth(places int) int {
	for _, every := range []int{1, 2, 3, 4, 6, 7, 12, 14, 24, 28} {
		if places <= every*mostTicks {
			return every
		}
	}

	return places/mostTicks + 1
}

func (p *printer) tickText(at time.Time, hourly bool) string {
	if hourly {
		return at.In(p.zone).Format("15:04")
	}

	return at.In(p.zone).Format("2 Jan")
}

// ticks are round moments of the period: hours in a day or two, then days, then months.
func (p *printer) ticks(from, to time.Time) []pdf.Tick {
	first := from.In(p.zone)
	days := to.Sub(from).Hours() / 24
	ticks := []pdf.Tick{}
	add := func(hourly bool, next func(i int) time.Time) {
		for i := 0; ; i++ {
			at := next(i)
			if !at.Before(to) {
				return
			}
			if at.Before(from) {
				continue
			}
			text := p.tickText(at, hourly)
			if !hourly && days > 200 {
				text = at.Format("Jan")
			}
			ticks = append(ticks, pdf.Tick{At: pdf.Part(at, from, to), Text: text})
		}
	}
	switch {
	case days < 1.5:
		add(true, func(i int) time.Time {
			return time.Date(first.Year(), first.Month(), first.Day(), 3*i, 0, 0, 0, p.zone)
		})
	case days > 200:
		add(false, func(i int) time.Time {
			return time.Date(first.Year(), first.Month()+time.Month(i), 1, 0, 0, 0, 0, p.zone)
		})
	default:
		every := everyth(int(days))
		add(false, func(i int) time.Time {
			return time.Date(first.Year(), first.Month(), first.Day()+i*every, 0, 0, 0, 0, p.zone)
		})
	}

	return ticks
}

// times draws how long each row was so, beside the compared period, and when.
func (p *printer) times(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	shown := page.Times
	place = p.heading(place, shown.Label)
	grid := pdf.Grid{Scale: pdf.Scale{Lowest: 0, Highest: shown.Highest}, Columns: []pdf.GridColumn{{Share: 1, Least: 110}, {Share: 1.6, Least: 140}, {Head: p.content.Period.Label, End: true}}}
	keys := []pdf.Key{{Text: p.content.Period.Label, Kind: "bar"}}
	hasCompared := p.content.Compared != nil && slices.ContainsFunc(shown.Rows, func(row TimesRow) bool { return row.ComparedText != nil })
	if hasCompared {
		grid.Columns = append(grid.Columns, pdf.GridColumn{Head: p.content.Compared.Label, End: true})
		keys = append(keys, pdf.Key{Text: p.content.Compared.Label, Kind: "compared bar"})
	}
	hasTarget := shown.targeted()
	if hasTarget {
		grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Against its target", End: true})
	}
	// The total has no bar to mark its target on.
	if slices.ContainsFunc(shown.Rows, func(row TimesRow) bool { return row.Target != nil }) {
		keys = append(keys, pdf.Key{Text: "Target", Kind: "target"})
	}
	against := func(target *ShownTarget) pdf.GridCell {
		if target == nil {
			return lines()
		}

		return lines(targetText(target))
	}
	hasMarks := false
	for _, row := range shown.Rows {
		style := cellStrong
		if row.Problem != nil {
			style = smallText
		}
		hasMarks = hasMarks || len(row.Marks) > 0
		bar := &pdf.RowBar{Value: row.Value, Compared: row.ComparedValue}
		if row.Target != nil {
			bar.Target = &row.Target.Value
		}
		cells := []pdf.GridCell{plain(row.Name), {Bar: bar}, lines(pdf.Run{Text: marked(row.Text, row.Marks), Style: style})}
		if hasCompared {
			cells = append(cells, plainOr(row.ComparedText))
		}
		if hasTarget {
			cells = append(cells, against(row.Target))
		}
		grid.Rows = append(grid.Rows, pdf.GridRow{Cells: cells})
	}
	if shown.Combined != nil {
		cells := []pdf.GridCell{plain("All together"), lines(), plain(shown.Combined.Text)}
		if hasCompared {
			cells = append(cells, plainOr(shown.Combined.ComparedText))
		}
		if hasTarget {
			cells = append(cells, against(shown.Combined.Target))
		}
		grid.Rows = append(grid.Rows, pdf.GridRow{Cells: cells, Strong: true})
	}
	place, end := p.grid(page, place, grid, keys)
	if hasMarks && end+6+smallText.Tall(1) <= contentEnd {
		p.Text(edge, end+6, seeNotes, smallText)
		end += 6 + smallText.Tall(1)
	}

	return p.when(page, place, end)
}

// when draws the moments of each row that has them under each other.
func (p *printer) when(page *ContentPage, place pdf.Box, end float64) (pdf.Box, float64) {
	shown := page.Times
	drawn := slices.DeleteFunc(slices.Clone(shown.Rows), func(row TimesRow) bool { return len(row.Spans) == 0 })
	if len(drawn) == 0 {
		return place, end
	}
	const high, apart = 20.0, 9.0
	wide := func(text string) float64 { return p.Wide(text, cellText) }
	names := besideStrips(drawn, wide)
	need := cellStrong.Tall(1) + 4 + smallText.Tall(1) + 8 + float64(len(drawn))*(high+apart) + 18
	y := end + 22
	if y+need > contentEnd {
		place = p.begin(page)
		y = place.Y
	}
	keys := []pdf.Key{{Text: shown.Label, Kind: "was"}, {Text: "Not so", Kind: "was not"}}
	if slices.ContainsFunc(drawn, func(row TimesRow) bool {
		return slices.ContainsFunc(row.Spans, func(one TimeSpan) bool { return one.So == nil })
	}) {
		keys = append(keys, pdf.Key{Text: "No readings", Kind: "unknown"})
	}
	p.Text(place.X, y, "When", cellStrong)
	y = p.Keys(pdf.Box{X: place.X, Y: y + cellStrong.Tall(1) + 4, W: place.W}, keys) + 8
	for i, row := range drawn {
		p.Text(place.X, y+(high-cellText.Tall(1))/2, bothEnds(row.Name, names-10, wide), cellText)
		when := pdf.When{}
		for _, one := range row.Spans {
			when.Spans = append(when.Spans, pdf.Span{From: pdf.Part(one.From, p.from, p.to), To: pdf.Part(one.To, p.from, p.to), So: one.So})
		}
		tall := high
		if i == len(drawn)-1 {
			when.Ticks, tall = p.ticks(p.from, p.to), high+18
		}
		p.WhenChart(pdf.Box{X: place.X + names, Y: y, W: place.W - names, H: tall}, when)
		y += tall + apart
	}

	return place, y - apart
}

// besideStrips is the room for the names beside the strips: what the longest needs, within limits.
func besideStrips(rows []TimesRow, wide func(string) float64) float64 {
	names := 100.0
	for _, row := range rows {
		names = max(names, wide(row.Name)+10)
	}

	return min(names, 200)
}

// bothEnds cuts a name that has no room in its middle: devices of one line often begin alike, and
// differ at the end.
func bothEnds(name string, width float64, wide func(string) float64) string {
	letters := []rune(name)
	if wide(name) <= width {
		return name
	}
	for keep := len(letters) - 1; keep > 1; keep-- {
		first := (keep + 1) / 2
		if cut := strings.TrimSpace(string(letters[:first])) + "…" + strings.TrimSpace(string(letters[len(letters)-(keep-first):])); wide(cut) <= width {
			return cut
		}
	}

	return "…"
}

// alerts writes how many there were, by group or one by one.
func (p *printer) alerts(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	shown := page.Alerts
	if shown.Problem != nil {
		return place, p.none(place, shown.Problem)
	}
	big := pdf.Style{Size: 36, Bold: true, Color: pdf.Ink}
	text := strconv.Itoa(shown.Count)
	p.Text(place.X, place.Y, text, big)
	beside := place.X + p.Wide(text, big) + 14
	word := "alerts, "
	if shown.Count == 1 {
		word = "alert, "
	}
	p.Text(beside, place.Y+7, word+p.content.Period.Label, cellStrong)
	if shown.ComparedCount != nil && p.content.Compared != nil {
		p.Text(beside, place.Y+7+cellStrong.Tall(1), strconv.Itoa(*shown.ComparedCount)+", "+p.content.Compared.Label, headText)
	}
	place.Y += big.Tall(1) + 12
	place.H -= big.Tall(1) + 12
	end := place.Y
	if len(shown.Groups) > 0 {
		grid := pdf.Grid{Columns: []pdf.GridColumn{{Head: "Where", Share: 1, Least: 120}, {Head: "Alerts", End: true}}}
		compared := p.content.Compared != nil && slices.ContainsFunc(shown.Groups, func(group AlertsGroup) bool { return group.ComparedCount != nil })
		if compared {
			grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Before", End: true})
		}
		grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "The longest", Share: 1.8, Least: 180})
		for _, group := range shown.Groups {
			cells := []pdf.GridCell{plain(group.Name), lines(pdf.Run{Text: strconv.Itoa(group.Count), Style: cellStrong})}
			if compared {
				before := lines()
				if group.ComparedCount != nil {
					before = plain(strconv.Itoa(*group.ComparedCount))
				}
				cells = append(cells, before)
			}
			grid.Rows = append(grid.Rows, pdf.GridRow{Cells: append(cells, plainOr(group.Longest))})
		}
		place, end = p.grid(page, place, grid, nil)
	}
	if len(shown.Listed) == 0 {
		return place, end
	}
	if len(shown.Groups) > 0 {
		if place.Y, place.H = end+16, contentEnd-end-16; place.H < 110 {
			place = p.begin(page)
		}
	}
	grid := pdf.Grid{Columns: []pdf.GridColumn{{Head: "Severity"}, {Head: "Alert", Share: 1, Least: 160}, {Head: "Began"}, {Head: "Lasted"}}}
	for _, alert := range shown.Listed {
		style := cellText
		if alert.Severity == "critical" {
			style = worseText
			style.Size = cellText.Size
		}
		lasted := []pdf.Run{{Text: alert.LastedText, Style: cellText}}
		if alert.ActiveAtEnd {
			lasted = append(lasted, pdf.Run{Text: "still active at the end", Style: smallText})
		}
		grid.Rows = append(grid.Rows, pdf.GridRow{Cells: []pdf.GridCell{lines(pdf.Run{Text: upper(alert.Severity), Style: style}), plain(alert.Name),
			plain(alert.StartedAt.In(p.zone).Format("2 January, 15:04")), lines(lasted...)}})
	}
	place, end = p.grid(page, place, grid, nil)
	if !shown.ShownAll && end+6+smallText.Tall(1) <= contentEnd {
		p.Text(place.X, end+6, strconv.Itoa(len(shown.Listed))+" of the "+strconv.Itoa(shown.Count)+" alerts are listed.", smallText)
		end += 6 + smallText.Tall(1)
	}

	return place, end
}

func (p *printer) actions(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	end := place.Y
	if len(page.Actions) > 0 {
		grid := pdf.Grid{Columns: []pdf.GridColumn{{Head: "What", Share: 1, Least: 220}, {Head: "Who"}, {Head: "By"}, {Head: "State"}}}
		for _, action := range page.Actions {
			what := []pdf.Run{{Text: action.What, Style: cellText}}
			if action.Note != nil {
				what = append(what, pdf.Run{Text: *action.Note, Style: smallText})
			}
			by := lines()
			if action.ByDate != nil {
				by = plain(*action.ByDate)
				if on, known := dayOf(*action.ByDate); known {
					by = plain(on.Format("2 January 2006"))
				}
			}
			state := pdf.Run{Text: "Open", Style: cellStrong}
			if action.State == "done" {
				state = pdf.Run{Text: "✓ Done", Style: cellText}
			}
			grid.Rows = append(grid.Rows, pdf.GridRow{Cells: []pdf.GridCell{lines(what...), plainOr(action.Who), by, lines(state)}})
		}
		place, end = p.grid(page, place, grid, nil)
		end += 20
	}
	if page.Decision == nil {
		return place, end
	}
	style := pdf.Style{Size: 15, Bold: true, Color: pdf.Ink}
	wrapped := p.Wrap(*page.Decision, style, place.W-40)
	high := 28 + smallText.Tall(1) + 4 + style.Tall(len(wrapped))
	if end+high > contentEnd {
		place = p.begin(page)
		end = place.Y
	}
	p.Fill(pdf.Box{X: place.X, Y: end, W: place.W, H: high}, pdf.Tint, 4)
	p.Fill(pdf.Box{X: place.X, Y: end, W: 4, H: high}, pdf.Main, 0)
	p.Text(place.X+20, end+14, "Decision needed", smallText)
	p.Column(place.X+20, end+14+smallText.Tall(1)+4, wrapped, style)

	return place, end + high
}

// behind writes how complete the readings are, what to know, and every device.
func (p *printer) behind(page *ContentPage, place pdf.Box) (pdf.Box, float64) {
	percent := func(value *float64) string {
		if value == nil || *value == 0 {
			return "No readings"
		}

		return number(*value, 1) + "%"
	}
	end := place.Y
	section := func(title string, least float64) {
		if end > place.Y {
			end += 16
		}
		if end+least > contentEnd {
			place = p.begin(page)
			end = place.Y
		}
		p.Text(place.X, end, title, sectionText)
		end += sectionText.Tall(1) + 6
		place = pdf.Box{X: place.X, Y: end, W: place.W, H: contentEnd - end}
	}
	if len(page.Coverage) > 0 {
		section("How complete the readings are", 100)
		grid := pdf.Grid{Columns: []pdf.GridColumn{{Head: "Devices of", Share: 1, Least: 160}, {Head: "Devices", End: true}, {Head: "Readings for at least", End: true}, {Head: "The least complete", Share: 1, Least: 160}}}
		for _, group := range page.Coverage {
			grid.Rows = append(grid.Rows, pdf.GridRow{Cells: []pdf.GridCell{plain(group.Name), plain(strconv.Itoa(group.Devices)), plain(percent(group.LowestCoveredPercent)), plainOr(group.LowestDevice)}})
		}
		place, end = p.grid(page, place, grid, nil)
	}
	if len(page.Notes) > 0 {
		section("What to know", 60)
		for _, note := range page.Notes {
			wrapped := p.Wrap(note.Message, cellText, place.W-14)
			if end+cellText.Tall(len(wrapped)) > contentEnd {
				place = p.begin(page)
				end = place.Y
			}
			p.Text(place.X, end, "•", cellText)
			end = p.Column(place.X+14, end, wrapped, cellText) + 3
		}
	}
	if len(page.Devices) > 0 {
		section("Every device", 120)
		grouped := slices.ContainsFunc(page.Devices, func(device ShownDevice) bool { return device.Group != nil })
		grid := pdf.Grid{Close: true, Columns: []pdf.GridColumn{{Head: "Device", Share: 1.4, Least: 180}, {Head: "Reading", Share: 1, Least: 110}}}
		if grouped {
			grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Group", Share: 1, Least: 110})
		}
		grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Readings for", End: true})
		compared := p.content.Compared != nil
		if compared {
			grid.Columns = append(grid.Columns, pdf.GridColumn{Head: "Before", End: true})
		}
		for _, device := range page.Devices {
			cells := []pdf.GridCell{plain(device.Device), plain(device.Reading)}
			if grouped {
				cells = append(cells, plainOr(device.Group))
			}
			cells = append(cells, plain(percent(device.CoveredPercent)))
			if compared {
				cells = append(cells, plain(percent(device.ComparedCoveredPercent)))
			}
			grid.Rows = append(grid.Rows, pdf.GridRow{Cells: cells})
		}
		place, end = p.grid(page, place, grid, nil)
	}
	if end+8+smallText.Tall(1) <= contentEnd {
		p.Text(place.X, end+8, "Days begin at midnight in "+p.content.Timezone+".", smallText)
		end += 8 + smallText.Tall(1)
	}

	return place, end
}

// unprintable are the words of the document the PDF cannot print, each with the page it stands
// on: nil for the title and the names on every page.
type unprintable struct {
	page  *string
	words []string
}

func (c *Content) unprintable() ([]unprintable, error) {
	found, said := []unprintable{}, map[string]bool{}
	look := func(page *string, texts []string) error {
		one := unprintable{page: page}
		for _, text := range texts {
			if !beyondLatin(text) {
				continue
			}
			for _, word := range strings.Fields(text) {
				if said[word] || !beyondLatin(word) {
					continue
				}
				missing, err := pdf.Missing(word)
				if err != nil {
					return err
				}
				if missing != "" {
					said[word] = true
					one.words = append(one.words, word)
				}
			}
		}
		if len(one.words) > 0 {
			found = append(found, one)
		}

		return nil
	}
	head := []string{c.Title, c.Organization}
	if c.Subtitle != nil {
		head = append(head, *c.Subtitle)
	}
	if err := look(nil, head); err != nil {
		return nil, err
	}
	for i := range c.Pages {
		if err := look(&c.Pages[i].ID, textsIn(reflect.ValueOf(c.Pages[i]), nil)); err != nil {
			return nil, err
		}
	}

	return found, nil
}

func beyondLatin(text string) bool {
	return strings.ContainsFunc(text, func(char rune) bool { return char >= 0x250 })
}

// textsIn are all texts of a value, whatever holds them.
func textsIn(value reflect.Value, texts []string) []string {
	switch value.Kind() {
	case reflect.String:
		return append(texts, value.String())
	case reflect.Pointer:
		if !value.IsNil() {
			return textsIn(value.Elem(), texts)
		}
	case reflect.Slice:
		if value.Type().Elem() == reflect.TypeFor[TrendPoint]() || value.Type().Elem() == reflect.TypeFor[TimeSpan]() {
			return texts
		}
		for i := range value.Len() {
			texts = textsIn(value.Index(i), texts)
		}
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			return texts
		}
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() {
				texts = textsIn(value.Field(i), texts)
			}
		}
	}

	return texts
}
