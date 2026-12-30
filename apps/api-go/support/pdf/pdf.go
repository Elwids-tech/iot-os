// Package pdf typesets the documents the application hands out as PDF: paragraphs, text
// in two columns and tables on A4, in DejaVu Sans (research R17). It measures as dompdf
// does, so a document looks like the PHP application's: sizes are in points, a line is
// 1.5365 times its font's size, and a table's columns share its width by their content.
package pdf

import (
	"bytes"
	_ "embed"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"
)

//go:embed fonts/DejaVuSans.ttf
var regular []byte

//go:embed fonts/DejaVuSans-Bold.ttf
var bold []byte

// The page and the measures of text on it.
const (
	pageWidth  = 595.28
	pageHeight = 841.89
	margin     = 34.016 // 1.2 cm
	// Width is what a page leaves for its content.
	Width = pageWidth - 2*margin

	lineRatio     = 1.53648 // a line's height over its font's size
	baselineRatio = 1.22924 // from a line's top to its baseline, over the size
	ruleWidth     = 0.75
)

// Color is red, green and blue, 0 to 255.
type Color [3]int

// Style is how a run of text looks.
type Style struct {
	Size  float64
	Bold  bool
	Color Color
	// Spacing is added after each character.
	Spacing float64
}

// LineHeight is how far one line of the style is from the next.
func (s Style) LineHeight() float64 { return s.Size * lineRatio }

// Run is text in one style.
type Run struct {
	Text  string
	Style Style
}

// Document is a PDF being written, top to bottom.
type Document struct {
	file *fpdf.Fpdf
	y    float64
}

// New starts a document with its first page. The time is kept as when it was made.
func New(title string, at time.Time) *Document {
	return newDocument(fpdf.New("P", "pt", "A4", ""), title, at)
}

func newDocument(file *fpdf.Fpdf, title string, at time.Time) *Document {
	file.SetAutoPageBreak(false, 0)
	file.SetMargins(0, 0, 0)
	file.SetTitle(Clean(title), true)
	file.SetCreationDate(at)
	file.SetModificationDate(at)
	// The same document is the same bytes each time.
	file.SetCatalogSort(true)
	file.AddUTF8FontFromBytes("DejaVu", "", regular)
	file.AddUTF8FontFromBytes("DejaVu", "B", bold)
	file.SetLineWidth(ruleWidth)
	document := &Document{file: file}
	document.page()

	return document
}

// Bytes ends the document.
func (d *Document) Bytes() ([]byte, error) {
	var out bytes.Buffer
	if err := d.file.Output(&out); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// Clean is text the fonts can be asked for: control characters are left out, and a
// character outside the basic plane (an emoji) becomes the replacement character.
func Clean(text string) string {
	return strings.Map(func(char rune) rune {
		switch {
		case char == '\n' || char == '\t':
			return char
		case char < ' ' || char == 0x7F:
			return -1
		case char >= 0xFFFE:
			return '�'
		}

		return char
	}, text)
}

func (d *Document) page() {
	d.file.AddPage()
	d.y = margin
}

// room starts a new page unless this one has the height left.
func (d *Document) room(height float64) {
	if d.y+height > pageHeight-margin && d.y > margin {
		d.page()
	}
}

// Space leaves room before what follows; none at the top of a page.
func (d *Document) Space(height float64) { d.y += height }

func (d *Document) font(style Style) {
	weight := ""
	if style.Bold {
		weight = "B"
	}
	d.file.SetFont("DejaVu", weight, style.Size)
}

func (d *Document) width(text string, style Style) float64 {
	d.font(style)

	return d.file.GetStringWidth(text) + style.Spacing*float64(len([]rune(text)))
}

// put writes text with its line's top at y.
func (d *Document) put(x, y float64, text string, style Style) {
	if text == "" {
		return
	}
	d.font(style)
	d.file.SetTextColor(style.Color[0], style.Color[1], style.Color[2])
	if style.Spacing != 0 {
		d.file.RawWriteStr(spacing(style.Spacing))
		defer d.file.RawWriteStr(spacing(0))
	}
	d.file.Text(x, y+style.Size*baselineRatio, text)
}

// words are the text's words, whatever is between them.
func words(text string) []string { return strings.Fields(Clean(text)) }

// wrap breaks text at its spaces into lines no wider than the width; a word wider than
// that is broken where it has to be.
func (d *Document) wrap(text string, style Style, width float64) []string {
	lines, line := []string{}, ""
	for _, word := range words(text) {
		joined := word
		if line != "" {
			joined = line + " " + word
		}
		if d.width(joined, style) <= width+0.01 {
			line = joined

			continue
		}
		if line != "" {
			lines = append(lines, line)
		}
		for d.width(word, style) > width+0.01 {
			letters := []rune(word)
			fits := 1
			for fits < len(letters)-1 && d.width(string(letters[:fits+1]), style) <= width+0.01 {
				fits++
			}
			if fits >= len(letters) {
				break
			}
			lines, word = append(lines, string(letters[:fits])), string(letters[fits:])
		}
		line = word
	}
	if line != "" {
		lines = append(lines, line)
	}

	return lines
}

// Paragraph writes text across the page, wrapped.
func (d *Document) Paragraph(text string, style Style) {
	for _, line := range d.wrap(text, style, Width) {
		d.room(style.LineHeight())
		d.put(margin, d.y, line, style)
		d.y += style.LineHeight()
	}
}

// Lines writes text that keeps its line breaks.
func (d *Document) Lines(text string, style Style) {
	for _, line := range strings.Split(strings.TrimSpace(Clean(text)), "\n") {
		if len(words(line)) == 0 {
			d.y += style.LineHeight()

			continue
		}
		d.Paragraph(line, style)
	}
}

// Inline writes runs of different styles and one size on a line, a space between them.
func (d *Document) Inline(runs ...Run) {
	x, height := margin, 0.0
	for _, run := range runs {
		text := strings.Join(words(run.Text), " ")
		d.put(x, d.y, text, run.Style)
		plain := run.Style
		plain.Bold = false
		x += d.width(text, run.Style) + d.width(" ", plain)
		height = max(height, run.Style.LineHeight())
	}
	d.y += height
}

// Side is one of two columns: a heading, then lines of text.
type Side struct {
	Heading string
	Text    []string
}

// Sides writes two columns of half the page each, their headings level.
func (d *Document) Sides(left, right Side, heading, text Style, gap, between float64) {
	half := Width / 2
	d.room(heading.LineHeight() + gap + text.LineHeight())
	d.put(margin, d.y, left.Heading, heading)
	d.put(margin+half, d.y, right.Heading, heading)
	d.y += heading.LineHeight() + gap
	var columns [2][]string
	for i, side := range []Side{left, right} {
		for _, part := range side.Text {
			if len(words(part)) == 0 {
				continue
			}
			for _, line := range strings.Split(strings.TrimSpace(Clean(part)), "\n") {
				wrapped := d.wrap(line, text, half-between)
				if len(wrapped) == 0 {
					wrapped = []string{""}
				}
				columns[i] = append(columns[i], wrapped...)
			}
		}
	}
	for n := range max(len(columns[0]), len(columns[1])) {
		d.room(text.LineHeight())
		for i, column := range columns {
			if n < len(column) {
				d.put(margin+half*float64(i), d.y, column[n], text)
			}
		}
		d.y += text.LineHeight()
	}
}
