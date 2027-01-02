package reports

import (
	"math"
	"slices"
)

// maxWhole is how many parts a doughnut or a pie draws one by one. The smallest beyond them are
// one part, "Others".
const maxWhole = 8

// ShownShares are the parts of a whole (FR-049; research R19).
type ShownShares struct {
	// WholeText stands in the middle of a doughnut.
	WholeText string `json:"whole_text"`
	// Parts go clockwise from the top, the largest first. Their percentages add up to 100.
	Parts  []SharePart  `json:"parts"`
	Others *OthersShare `json:"others"`
	// LeftOut names the rows without readings, which are no part.
	LeftOut []string `json:"left_out"`
}

// SharePart is one part. From and To are parts of the circle.
type SharePart struct {
	Row     int     `json:"row"`
	Percent float64 `json:"percent"`
	Text    string  `json:"text"`
	From    float64 `json:"from"`
	To      float64 `json:"to"`
}

// OthersShare is several small rows drawn as one part.
type OthersShare struct {
	Percent float64    `json:"percent"`
	Text    string     `json:"text"`
	From    float64    `json:"from"`
	To      float64    `json:"to"`
	Rows    []RowShare `json:"rows"`
}

// RowShare is a row's percentage inside "Others".
type RowShare struct {
	Row     int     `json:"row"`
	Percent float64 `json:"percent"`
	Text    string  `json:"text"`
}

// sharesOf are the parts of some rows' values; a null has no readings. The percentages have one
// decimal and are rounded by the largest remainder, so that they add up to 100. When every value
// is zero there are no parts.
func sharesOf(names []string, values []*float64, whole string) *ShownShares {
	shares := &ShownShares{WholeText: whole, Parts: []SharePart{}, LeftOut: []string{}}
	total, rows := 0.0, []int{}
	for i, value := range values {
		if value == nil {
			shares.LeftOut = append(shares.LeftOut, names[i])

			continue
		}
		total += max(*value, 0)
		rows = append(rows, i)
	}
	if total <= 0 {
		return shares
	}
	// The largest first; of two equal ones the one named first.
	slices.SortStableFunc(rows, func(a, b int) int {
		switch {
		case *values[a] > *values[b]:
			return -1
		case *values[a] < *values[b]:
			return 1
		}

		return 0
	})
	tenths, left := make(map[int]int, len(rows)), 1000
	for _, row := range rows {
		tenths[row] = int(math.Floor(max(*values[row], 0) / total * 1000))
		left -= tenths[row]
	}
	remainder := func(row int) float64 { return max(*values[row], 0)/total*1000 - float64(tenths[row]) }
	byRemainder := slices.Clone(rows)
	slices.SortStableFunc(byRemainder, func(a, b int) int {
		switch x, y := remainder(a), remainder(b); {
		case x > y:
			return -1
		case x < y:
			return 1
		}

		return 0
	})
	for i := 0; left > 0; i, left = i+1, left-1 {
		tenths[byRemainder[i%len(byRemainder)]]++
	}
	turned := 0
	part := func(size int) (percent float64, text string, from, to float64) {
		from = float64(turned) / 1000
		turned += size

		return float64(size) / 10, number(float64(size)/10, 1) + "%", from, float64(turned) / 1000
	}
	for _, row := range rows[:min(len(rows), maxWhole)] {
		one := SharePart{Row: row}
		one.Percent, one.Text, one.From, one.To = part(tenths[row])
		shares.Parts = append(shares.Parts, one)
	}
	if len(rows) > maxWhole {
		others, together := &OthersShare{Rows: []RowShare{}}, 0
		for _, row := range rows[maxWhole:] {
			together += tenths[row]
			size := float64(tenths[row]) / 10
			others.Rows = append(others.Rows, RowShare{row, size, number(size, 1) + "%"})
		}
		others.Percent, others.Text, others.From, others.To = part(together)
		shares.Others = others
	}

	return shares
}
