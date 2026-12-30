package pptx

import "strings"

// The program that opens a file lays its text out, so the writer has to know beforehand how much
// room a text takes. These are the widths of Arial, in thousandths of its size, from the blank to
// the tilde.
var arial = [...]float64{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584}

// lineHigh is how far apart lines are, over the size of their letters.
const lineHigh = 1.25

// Wide is how wide a text is on one line, in points. Bold letters are a little wider.
func Wide(text string, size float64, bold bool) float64 {
	wide := 0.0
	for _, char := range text {
		switch {
		case char >= ' ' && char <= '~':
			wide += arial[char-' ']
		case char < 0x2E80:
			wide += 610
		default:
			wide += 1000
		}
	}
	if bold {
		wide *= 1.08
	}

	return wide * size / 1000
}

// Wrap is a text as the lines it takes in a width. A word that has no room is broken.
func Wrap(text string, size float64, bold bool, width float64) []string {
	lines := []string{}
	for _, paragraph := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			if joined := strings.TrimSpace(line + " " + word); Wide(joined, size, bold) <= width {
				line = joined

				continue
			}
			if line != "" {
				lines = append(lines, line)
			}
			line = ""
			for _, char := range word {
				if line != "" && Wide(line+string(char), size, bold) > width {
					lines = append(lines, line)
					line = ""
				}
				line += string(char)
			}
		}
		lines = append(lines, line)
	}

	return lines
}

// Tall is the height some paragraphs take in a width.
func Tall(lines []Line, width float64) float64 {
	tall := 0.0
	for _, line := range lines {
		text, size, bold := strings.Builder{}, 0.0, false
		for _, run := range line.Runs {
			text.WriteString(run.Text)
			size, bold = max(size, run.Size), bold || run.Bold
		}
		tall += float64(len(Wrap(text.String(), size, bold, width)))*size*lineHigh + line.After
	}

	return tall
}

// High is the height of a row whose cells have the given widths.
func High(cells []Cell, widths []float64) float64 {
	high := 0.0
	for i, cell := range cells {
		high = max(high, Tall(cell.Lines, widths[i]-2*cellSide))
	}

	return high + 2*cellOver
}

// Natural is the width of a cell none of whose lines breaks.
func Natural(cell Cell) float64 {
	wide := 0.0
	for _, line := range cell.Lines {
		one := 0.0
		for _, run := range line.Runs {
			one += Wide(run.Text, run.Size, run.Bold)
		}
		wide = max(wide, one)
	}

	// Programs differ a little in how wide they set the same letters.
	return wide*1.03 + 2*cellSide + 6
}
