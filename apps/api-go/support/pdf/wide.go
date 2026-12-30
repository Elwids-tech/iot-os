package pdf

import (
	"bytes"
	"image/png"
	"strings"
	"sync"
	"time"
	"unicode"

	"codeberg.org/go-pdf/fpdf"
	"golang.org/x/image/font/sfnt"
)

// A wide page is 16 to 9, the size of a slide: 13.33 by 7.5 inches. A printer fits it to A4
// or Letter (spec 046, research R17).
const (
	WideWidth  = 960.0
	WideHeight = 540.0
)

// NewWide starts a document of wide pages, with its first one.
func NewWide(title, author string, at time.Time) *Document {
	// The library wants the shorter side first, whichever way the page lies.
	file := fpdf.NewCustom(&fpdf.InitType{OrientationStr: "L", UnitStr: "pt", Size: fpdf.SizeType{Wd: WideHeight, Ht: WideWidth}})
	file.SetLang("en")
	file.SetAuthor(Clean(author), true)

	return newDocument(file, title, at)
}

// NextPage starts another page.
func (d *Document) NextPage() { d.page() }

// Pages is how many pages there are.
func (d *Document) Pages() int { return d.file.PageCount() }

// OnPage goes back to a page, counted from 1, to write what is known only at the end.
func (d *Document) OnPage(number int) { d.file.SetPage(number) }

// Box is a place on a page, in points from its top left corner.
type Box struct{ X, Y, W, H float64 }

// Right and Bottom are the box's other edges.
func (b Box) Right() float64  { return b.X + b.W }
func (b Box) Bottom() float64 { return b.Y + b.H }

// Leading is how far apart the lines of placed text are, over the font's size. It is less
// than a document's, whose lines are as far apart as dompdf's.
const Leading = 1.32

// Tall is the height of some lines of placed text.
func (s Style) Tall(lines int) float64 { return s.Size * Leading * float64(lines) }

// Text writes text on one line, its top at y.
func (d *Document) Text(x, y float64, text string, style Style) {
	// put leaves the room a document's line has above its letters.
	d.put(x, y-style.Size*(lineRatio-Leading)/2, strings.Join(words(text), " "), style)
}

// TextEnd writes text that ends at right.
func (d *Document) TextEnd(right, y float64, text string, style Style) {
	d.Text(right-d.Wide(text, style), y, text, style)
}

// TextMiddle writes text around the middle.
func (d *Document) TextMiddle(middle, y float64, text string, style Style) {
	d.Text(middle-d.Wide(text, style)/2, y, text, style)
}

// Wide is how wide the text is.
func (d *Document) Wide(text string, style Style) float64 {
	return d.width(strings.Join(words(text), " "), style)
}

// Wrap breaks text into lines no wider than the width, and keeps its own line breaks.
func (d *Document) Wrap(text string, style Style, width float64) []string {
	lines := []string{}
	for _, part := range strings.Split(strings.TrimSpace(Clean(text)), "\n") {
		if len(words(part)) == 0 {
			lines = append(lines, "")

			continue
		}
		lines = append(lines, d.wrap(part, style, width)...)
	}

	return lines
}

// Column writes lines under each other from y and returns where they end.
func (d *Document) Column(x, y float64, lines []string, style Style) float64 {
	for _, line := range lines {
		d.Text(x, y, line, style)
		y += style.Tall(1)
	}

	return y
}

// Fill paints a box, its corners rounded by the radius.
func (d *Document) Fill(box Box, color Color, radius float64) {
	d.file.SetFillColor(color[0], color[1], color[2])
	if radius > 0 {
		d.file.RoundedRect(box.X, box.Y, box.W, box.H, radius, "1234", "F")

		return
	}
	d.file.Rect(box.X, box.Y, box.W, box.H, "F")
}

// Rule draws a line.
func (d *Document) Rule(x1, y1, x2, y2 float64, color Color, width float64) {
	d.file.SetDrawColor(color[0], color[1], color[2])
	d.file.SetLineWidth(width)
	d.file.Line(x1, y1, x2, y2)
	d.file.SetLineWidth(ruleWidth)
}

// Picture puts a PNG inside the box, as large as it fits, at its right and in its middle, and
// returns its width.
func (d *Document) Picture(name string, content []byte, box Box) (float64, error) {
	size, err := png.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return 0, err
	}
	d.file.RegisterImageOptionsReader(name, fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(content))
	scale := min(box.W/float64(size.Width), box.H/float64(size.Height))
	width, height := float64(size.Width)*scale, float64(size.Height)*scale
	d.file.ImageOptions(name, box.Right()-width, box.Y+(box.H-height)/2, width, height, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")

	return width, d.file.Error()
}

// unjoined are the scripts whose letters the library puts side by side in the order they are
// typed: written from the right, joined, or stacked, they come out wrong though the font has them.
var unjoined = []*unicode.RangeTable{unicode.Arabic, unicode.Hebrew, unicode.Nko, unicode.Syriac, unicode.Thaana, unicode.Lao}

var faces = sync.OnceValues(func() ([]*sfnt.Font, error) {
	read := []*sfnt.Font{}
	for _, file := range [][]byte{regular, bold} {
		face, err := sfnt.Parse(file)
		if err != nil {
			return nil, err
		}
		read = append(read, face)
	}

	return read, nil
})

// Missing are the characters of the text that cannot be printed correctly, each once.
func Missing(text string) (string, error) {
	fonts, err := faces()
	if err != nil {
		return "", err
	}
	var buffer sfnt.Buffer
	missing := []rune{}
	seen := map[rune]bool{}
	for _, char := range text {
		if seen[char] || unicode.IsSpace(char) || unicode.IsControl(char) {
			continue
		}
		seen[char] = true
		printed := char < 0xFFFE && !unicode.In(char, unjoined...)
		for _, face := range fonts {
			if !printed {
				break
			}
			glyph, err := face.GlyphIndex(&buffer, char)
			if err != nil {
				return "", err
			}
			printed = glyph != 0
		}
		if !printed {
			missing = append(missing, char)
		}
	}

	return string(missing), nil
}
