package pdf

// Grid is a table on a wide page, whose cells may hold a bar. It is written as far as the page
// goes, and goes on where it stopped.
type Grid struct {
	Columns []GridColumn
	Rows    []GridRow
	// Scale is of the bars.
	Scale Scale
	// Close leaves less room around the rows, for a long list.
	Close bool
}

// GridColumn is one column. Its width is what its content needs, or a share of what is left.
type GridColumn struct {
	Head string
	// Share is above 0 for a column that takes a part of the room the others leave.
	Share float64
	// Least is the smallest width of a column with a share.
	Least float64
	End   bool
}

// GridRow is one row.
type GridRow struct {
	Cells []GridCell
	// Strong is the row for all of the others: bold, under a rule.
	Strong bool
	// Heading is the name of the rows after it.
	Heading string
}

// GridCell is a cell: lines of text, each in its style, or a bar.
type GridCell struct {
	Lines []Run
	Bar   *RowBar
	// Part is the colour of a slice, before the text.
	Part *Color
}

const (
	gridAcross = 14.0 // between two columns
	gridDown   = 5.0  // above and below a row's text
	gridClose  = 3.0
	swatch     = 15.0
	mostHead   = 92.0 // how wide a heading may make its column
)

var (
	gridHead = Style{Size: 11, Bold: true, Color: Muted}
	gridName = Style{Size: 12, Bold: true, Color: Ink}
)

// widths gives each column its place.
func (d *Document) widths(grid Grid, width float64) []float64 {
	widths, left, shares := make([]float64, len(grid.Columns)), width-gridAcross*float64(len(grid.Columns)-1), 0.0
	for i, column := range grid.Columns {
		if column.Share > 0 {
			shares += column.Share

			continue
		}
		for _, row := range grid.Rows {
			if row.Heading != "" {
				continue
			}
			for _, line := range row.Cells[i].Lines {
				style := line.Style
				style.Bold = style.Bold || row.Strong
				widths[i] = max(widths[i], d.Wide(line.Text, style))
			}
		}
		widths[i] = min(widths[i]+0.1, width/3)
		for _, word := range words(column.Head) {
			widths[i] = max(widths[i], d.Wide(word, gridHead)+0.1)
		}
		// A heading takes two lines, or more once its column is wide enough.
		for widths[i] < mostHead && len(d.Wrap(column.Head, gridHead, widths[i])) > 2 {
			widths[i] += 4
		}
		left -= widths[i]
	}
	// The widest give way, and their cells take more lines, before the table is wider than its place.
	least := 0.0
	for _, column := range grid.Columns {
		if column.Share > 0 {
			least += column.Least
		}
	}
	for left < least {
		widest := 0
		for i, column := range grid.Columns {
			if column.Share == 0 && (grid.Columns[widest].Share > 0 || widths[i] > widths[widest]) {
				widest = i
			}
		}
		if grid.Columns[widest].Share > 0 || widths[widest] < 40 {
			break
		}
		widths[widest] -= 4
		left += 4
	}
	for i, column := range grid.Columns {
		if column.Share > 0 {
			widths[i] = max(left*column.Share/shares, column.Least)
		}
	}

	return widths
}

// Written is how far a grid got.
type Written struct {
	// Next is the row to go on with, the number of rows when all are written.
	Next   int
	Bottom float64
}

// WriteGrid writes the headings and as many rows from the first as the place has room for. At
// least one is written, or a page would never end.
func (d *Document) WriteGrid(place Box, grid Grid, first int) Written {
	widths := d.widths(grid, place.W)
	xs, x := make([]float64, len(widths)), place.X
	for i, width := range widths {
		xs[i] = x
		x += width + gridAcross
	}
	heads, tall := make([][]string, len(widths)), 0
	for i, column := range grid.Columns {
		heads[i] = d.Wrap(column.Head, gridHead, widths[i])
		tall = max(tall, len(heads[i]))
	}
	y := place.Y
	for i, column := range grid.Columns {
		top := y + gridHead.Tall(tall-len(heads[i]))
		for n, line := range heads[i] {
			if column.End {
				d.TextEnd(xs[i]+widths[i], top+gridHead.Tall(n), line, gridHead)
			} else {
				d.Text(xs[i], top+gridHead.Tall(n), line, gridHead)
			}
		}
	}
	y += gridHead.Tall(tall) + 5
	d.Rule(place.X, y, place.Right(), y, Muted, 0.9)
	next := first
	if first < len(grid.Rows) && grid.Rows[first].Heading == "" {
		// Rows that go on say again whose they are.
		for before := first - 1; before >= 0; before-- {
			if name := grid.Rows[before].Heading; name != "" {
				d.Text(place.X, y+gridDown+4, name, gridName)
				y += gridHead.Tall(1) + 2*gridDown + 4
				d.Rule(place.X, y, place.Right(), y, Faint, 0.7)

				break
			}
		}
	}
	for ; next < len(grid.Rows); next++ {
		row := grid.Rows[next]
		cells, high := d.row(grid, row, widths)
		need := high
		if next+1 < len(grid.Rows) && (row.Heading != "" || grid.Rows[next+1].Strong) {
			// The name of some rows stays with the first of them, and the row for all with the last.
			_, after := d.row(grid, grid.Rows[next+1], widths)
			need += after
		}
		if next > first && y+need > place.Bottom() {
			break
		}
		if row.Heading != "" {
			d.Text(place.X, y+high-gridDown-gridHead.Tall(1), row.Heading, gridName)
			y += high
			d.Rule(place.X, y, place.Right(), y, Faint, 0.7)

			continue
		}
		if row.Strong {
			d.Fill(Box{place.X, y, place.W, high}, Tint, 0)
			d.Rule(place.X, y, place.Right(), y, Muted, 0.9)
		}
		for i, cell := range cells {
			if cell.bar != nil {
				d.draw(d.rowBar(Box{xs[i], y + 1, widths[i], high - 2}, grid.Scale, *cell.bar))

				continue
			}
			left := xs[i]
			top := y + (high-cell.high)/2
			if color := row.Cells[i].Part; color != nil {
				d.Fill(Box{left, top + 2, 9, 9}, *color, 0)
				left += swatch
			}
			for _, line := range cell.lines {
				if grid.Columns[i].End {
					d.TextEnd(xs[i]+widths[i], top, line.Text, line.Style)
				} else {
					d.Text(left, top, line.Text, line.Style)
				}
				top += line.Style.Tall(1)
			}
		}
		y += high
		d.Rule(place.X, y, place.Right(), y, Faint, 0.7)
	}

	return Written{next, y}
}

type gridCell struct {
	lines []Run
	bar   *RowBar
	high  float64
}

// row breaks a row's texts into lines and says how high it is.
func (d *Document) row(grid Grid, row GridRow, widths []float64) ([]gridCell, float64) {
	if row.Heading != "" {
		return nil, gridHead.Tall(1) + 2*gridDown + 8
	}
	around := gridDown
	if grid.Close {
		around = gridClose
	}
	cells, high := make([]gridCell, len(row.Cells)), 0.0
	for i, cell := range row.Cells {
		if cell.Bar != nil {
			cells[i].bar = cell.Bar
			high = max(high, 18)

			continue
		}
		width := widths[i]
		if cell.Part != nil {
			width -= swatch
		}
		for _, line := range cell.Lines {
			style := line.Style
			style.Bold = style.Bold || row.Strong
			for _, text := range d.Wrap(line.Text, style, width) {
				cells[i].lines = append(cells[i].lines, Run{text, style})
				cells[i].high += style.Tall(1)
			}
		}
		high = max(high, cells[i].high)
	}

	return cells, high + 2*around
}
