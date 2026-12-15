package pdf

import "strconv"

// Cell is one cell of a table: its text, and a note under it.
type Cell struct {
	Text, Note string
	// End sets the cell at its column's right edge, never wrapped.
	End bool
}

// Row is one row of a table.
type Row struct {
	Cells []Cell
	Style Style
	// Above and Below draw a rule on that side.
	Above, Below *Color
}

// Table is rows that share their columns' widths.
type Table struct {
	Rows []Row
	// Note is the style of the cells' notes.
	Note Style
	// Last is the last column's share of the width, 0 for what its content asks.
	Last float64
	// Across and Down are the space around a cell's text.
	Across, Down float64
}

// columns are the columns' widths as dompdf gives them: each asks for its widest line
// and at least its widest word, and what is left over, or missing, is shared in
// proportion.
func (d *Document) columns(table Table) []float64 {
	count := len(table.Rows[0].Cells)
	if table.Last > 0 {
		return []float64{Width * (1 - table.Last), Width * table.Last}
	}
	least, most := make([]float64, count), make([]float64, count)
	for _, row := range table.Rows {
		for i, cell := range row.Cells {
			around := 2 * table.Across
			for _, part := range []Run{{cell.Text, row.Style}, {cell.Note, table.Note}} {
				line := 0.0
				for n, word := range words(part.Text) {
					if n > 0 {
						line += d.width(" ", part.Style)
					}
					wide := d.width(word, part.Style)
					line += wide
					if !cell.End {
						// A word too wide for its column is broken.
						least[i] = max(least[i], min(wide, Width/3)+around)
					}
				}
				most[i] = max(most[i], line+around)
				if cell.End {
					least[i] = most[i]
				}
			}
		}
	}
	least, most = shares(least, most)

	return most
}

// shares gives each column its share of the page's width, as the second list.
func shares(least, most []float64) ([]float64, []float64) {
	sum := func(of []float64) (total float64) {
		for _, width := range of {
			total += width
		}

		return total
	}
	smallest, widest := sum(least), sum(most)
	for i := range most {
		switch {
		case widest <= Width:
			most[i] *= Width / widest
		case smallest < Width:
			most[i] = least[i] + (Width-smallest)*(most[i]-least[i])/(widest-smallest)
		default:
			most[i] = least[i] * Width / smallest
		}
	}

	return least, most
}

// Table writes a table; a row that does not fit goes to the next page whole. The
// heading, if any, stays with the first two rows.
func (d *Document) Table(heading *Run, gap float64, table Table) {
	widths := d.columns(table)
	type block struct {
		texts, notes [][]string
		height       float64
	}
	blocks := make([]block, len(table.Rows))
	for n, row := range table.Rows {
		lines := 1.0
		made := block{}
		for i, cell := range row.Cells {
			text := d.wrap(cell.Text, row.Style, widths[i]-2*table.Across)
			note := d.wrap(cell.Note, table.Note, widths[i]-2*table.Across)
			made.texts, made.notes = append(made.texts, text), append(made.notes, note)
			lines = max(lines, float64(len(text)+len(note)))
		}
		made.height = lines*row.Style.LineHeight() + 2*table.Down
		if row.Above != nil {
			made.height += ruleWidth
		}
		if row.Below != nil {
			made.height += ruleWidth
		}
		blocks[n] = made
	}
	if heading != nil {
		height := heading.Style.LineHeight() + gap + blocks[0].height
		if len(blocks) > 1 {
			height += blocks[1].height
		}
		d.room(height)
		d.put(margin, d.y, heading.Text, heading.Style)
		d.y += heading.Style.LineHeight() + gap
	}
	for n, row := range table.Rows {
		made := blocks[n]
		d.room(made.height)
		top := d.y
		if row.Above != nil {
			d.rule(top+ruleWidth/2, *row.Above)
			top += ruleWidth
		}
		x := margin
		for i, cell := range row.Cells {
			y := top + table.Down
			for _, part := range []struct {
				lines []string
				style Style
			}{{made.texts[i], row.Style}, {made.notes[i], table.Note}} {
				for _, line := range part.lines {
					left := x + table.Across
					if cell.End {
						left = x + widths[i] - table.Across - d.width(line, part.style)
					}
					d.put(left, y, line, part.style)
					y += part.style.LineHeight()
				}
			}
			x += widths[i]
		}
		d.y += made.height
		if row.Below != nil {
			d.rule(d.y-ruleWidth/2, *row.Below)
		}
	}
}

func (d *Document) rule(y float64, color Color) {
	d.file.SetDrawColor(color[0], color[1], color[2])
	d.file.Line(margin, y, margin+Width, y)
}

// spacing sets the space added after each character.
func spacing(points float64) string {
	return strconv.FormatFloat(points, 'f', 3, 64) + " Tc"
}
