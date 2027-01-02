package pptx

import (
	"fmt"
	"math"
	"strings"
)

// Box is a place on a slide, in points from its top left corner.
type Box struct{ X, Y, W, H float64 }

// Right and Bottom are the box's other edges.
func (b Box) Right() float64  { return b.X + b.W }
func (b Box) Bottom() float64 { return b.Y + b.H }

func (b Box) xfrm(space string) string {
	return fmt.Sprintf(`<%s:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></%s:xfrm>`, space, emu(b.X), emu(b.Y), emu(max(b.W, 0)), emu(max(b.H, 0)), space)
}

// Color is one of the theme's: tx1 and tx2 for text, bg1 and bg2 for what is behind it, accent1 to
// accent6. Light makes it paler and Dark darker, both in percent.
type Color struct {
	Name        string
	Light, Dark int
}

// The colours of text.
var (
	Ink   = Color{Name: "tx1"}
	Muted = Color{Name: "tx2"}
	Paper = Color{Name: "bg1"}
	Tint  = Color{Name: "bg2"}
)

func (c Color) xml() string {
	change := ""
	switch {
	case c.Light > 0:
		change = fmt.Sprintf(`<a:lumMod val="%d"/><a:lumOff val="%d"/>`, (100-c.Light)*1000, c.Light*1000)
	case c.Dark > 0:
		change = fmt.Sprintf(`<a:lumMod val="%d"/>`, (100-c.Dark)*1000)
	}

	return `<a:schemeClr val="` + c.Name + `">` + change + `</a:schemeClr>`
}

func (c Color) fill() string {
	if c.Name == "" {
		return `<a:noFill/>`
	}

	return `<a:solidFill>` + c.xml() + `</a:solidFill>`
}

// Run is some text of one look.
type Run struct {
	Text  string
	Size  float64
	Bold  bool
	Color Color
}

// Line is a paragraph. After is the room under it.
type Line struct {
	Runs  []Run
	After float64
}

// Say is a paragraph of one look.
func Say(text string, size float64, bold bool, color Color) Line {
	return Line{Runs: []Run{{Text: text, Size: size, Bold: bold, Color: color}}}
}

func (l Line) xml(align string) string {
	out := &strings.Builder{}
	fmt.Fprintf(out, `<a:p><a:pPr algn="%s"><a:spcBef><a:spcPts val="0"/></a:spcBef><a:spcAft><a:spcPts val="%d"/></a:spcAft></a:pPr>`, align, int(l.After*100))
	for _, run := range l.Runs {
		bold := 0
		if run.Bold {
			bold = 1
		}
		fmt.Fprintf(out, `<a:r><a:rPr lang="en-GB" sz="%d" b="%d">%s</a:rPr><a:t>%s</a:t></a:r>`, int(math.Round(run.Size*100)), bold, run.Color.fill(), escaped(run.Text))
	}
	out.WriteString(`</a:p>`)

	return out.String()
}

// Slide is one slide.
type Slide struct {
	deck   *Deck
	title  string
	size   float64
	shapes strings.Builder
	last   int
	charts []int
	notes  []string
}

// next is the id of another shape. The first three are the group, the title and the number.
func (s *Slide) next() int {
	s.last++

	return s.last + 3
}

// Title is the slide's message, in its template's title. It returns where the title ends.
func (s *Slide) Title(text string) float64 {
	s.title = text
	for s.size = TitleSize; s.size > 14 && len(Wrap(text, s.size, true, s.deck.TitleWide())) > 2; {
		s.size -= 2
	}

	return titleTop + min(float64(len(Wrap(text, s.size, true, s.deck.TitleWide())))*s.size*lineHigh, titleHigh)
}

// Notes adds a paragraph to what the speaker sees.
func (s *Slide) Notes(texts ...string) { s.notes = append(s.notes, texts...) }

// Text writes a text box. Behind fills it, and inset is the room around its text.
func (s *Slide) Text(name string, place Box, lines []Line, behind Color, inset float64) {
	body := &strings.Builder{}
	for _, line := range lines {
		body.WriteString(line.xml("l"))
	}
	if len(lines) == 0 {
		body.WriteString(`<a:p/>`)
	}
	fmt.Fprintf(&s.shapes, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>%s</p:spPr><p:txBody><a:bodyPr wrap="square" lIns="%d" tIns="%d" rIns="%d" bIns="%d" anchor="t"><a:noAutofit/></a:bodyPr><a:lstStyle/>%s</p:txBody></p:sp>`,
		s.next(), escaped(name), place.xfrm("a"), behind.fill(), emu(inset), emu(inset), emu(inset), emu(inset), body)
}

// Middle writes one line in the middle of a place.
func (s *Slide) Middle(name string, place Box, line Line) {
	fmt.Fprintf(&s.shapes, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/></p:spPr><p:txBody><a:bodyPr wrap="square" lIns="0" tIns="0" rIns="0" bIns="0" anchor="ctr"><a:noAutofit/></a:bodyPr><a:lstStyle/>%s</p:txBody></p:sp>`,
		s.next(), escaped(name), place.xfrm("a"), line.xml("ctr"))
}

// Piece is a rectangle.
type Piece struct {
	Place Box
	Fill  Color
	// Outlined draws only its edge.
	Outlined bool
}

// Pieces draws rectangles as one group. Described says what they show to whoever cannot see it.
func (s *Slide) Pieces(name, described string, place Box, pieces []Piece) {
	at := place.xfrm("a")
	inner := strings.NewReplacer("<a:xfrm>", "", "</a:xfrm>", "", "a:off", "a:chOff", "a:ext", "a:chExt").Replace(at)
	fmt.Fprintf(&s.shapes, `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="%d" name="%s" descr="%s"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr>%s</p:grpSpPr>`, s.next(), escaped(name), escaped(described), strings.Replace(at, "</a:xfrm>", inner+"</a:xfrm>", 1))
	for _, piece := range pieces {
		fill, line := piece.Fill.fill(), `<a:ln><a:noFill/></a:ln>`
		if piece.Outlined {
			fill, line = `<a:noFill/>`, `<a:ln w="6350">`+piece.Fill.fill()+`<a:prstDash val="dash"/></a:ln>`
		}
		id := s.next()
		fmt.Fprintf(&s.shapes, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="Part %d"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr>%s<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>%s%s</p:spPr></p:sp>`, id, id, piece.Place.xfrm("a"), fill, line)
	}
	s.shapes.WriteString(`</p:grpSp>`)
}

// Cell is a cell of a table. Behind fills it.
type Cell struct {
	Lines  []Line
	End    bool
	Behind Color
}

// Row is a row of a table. A strong one has a heavier line above it.
type Row struct {
	Cells        []Cell
	High         float64
	Head, Strong bool
}

const (
	cellSide = 5.0
	cellOver = 3.5
)

// Table writes a table with columns of the given widths.
func (s *Slide) Table(name string, x, y float64, widths []float64, rows []Row) {
	wide, high := 0.0, 0.0
	columns := &strings.Builder{}
	for _, width := range widths {
		wide += width
		fmt.Fprintf(columns, `<a:gridCol w="%d"/>`, emu(width))
	}
	for _, row := range rows {
		high += row.High
	}
	fmt.Fprintf(&s.shapes, `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="%d" name="%s"/><p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr/></p:nvGraphicFramePr>%s<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblPr firstRow="1"/><a:tblGrid>%s</a:tblGrid>`,
		s.next(), escaped(name), Box{x, y, wide, high}.xfrm("p"), columns)
	for i, row := range rows {
		fmt.Fprintf(&s.shapes, `<a:tr h="%d">`, emu(row.High))
		for _, cell := range row.Cells {
			align := "l"
			if cell.End {
				align = "r"
			}
			s.shapes.WriteString(`<a:tc><a:txBody><a:bodyPr/><a:lstStyle/>`)
			for _, line := range cell.Lines {
				s.shapes.WriteString(line.xml(align))
			}
			if len(cell.Lines) == 0 {
				s.shapes.WriteString(`<a:p><a:endParaRPr lang="en-GB" sz="800"/></a:p>`)
			}
			over, under := edgeOf("lnT", 0, Color{}), edgeOf("lnB", 0.5, Color{Name: "tx2", Light: 60})
			if row.Strong {
				over = edgeOf("lnT", 1, Muted)
			}
			if row.Head || i+1 < len(rows) && rows[i+1].Strong {
				under = edgeOf("lnB", 1, Muted)
			}
			fmt.Fprintf(&s.shapes, `</a:txBody><a:tcPr marL="%d" marR="%d" marT="%d" marB="%d" anchor="ctr">%s%s%s%s%s</a:tcPr></a:tc>`, emu(cellSide), emu(cellSide), emu(cellOver), emu(cellOver),
				edgeOf("lnL", 0, Color{}), edgeOf("lnR", 0, Color{}), over, under, cell.Behind.fill())
		}
		s.shapes.WriteString(`</a:tr>`)
	}
	s.shapes.WriteString(`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`)
}

func edgeOf(side string, width float64, color Color) string {
	return fmt.Sprintf(`<a:%s w="%d">%s</a:%s>`, side, emu(width), color.fill(), side)
}

// Chart writes a chart whose values a person can edit in its own sheet.
func (s *Slide) Chart(name string, place Box, chart Chart) {
	s.deck.charts = append(s.deck.charts, chart)
	s.charts = append(s.charts, len(s.deck.charts)-1)
	fmt.Fprintf(&s.shapes, `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="%d" name="%s" descr="%s"/><p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr/></p:nvGraphicFramePr>%s<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" r:id="rId%d"/></a:graphicData></a:graphic></p:graphicFrame>`,
		s.next(), escaped(name), escaped(chart.Described), place.xfrm("p"), len(s.charts)+2)
}

func (s *Slide) xml(number string) string {
	size := ""
	if s.size != TitleSize && s.size > 0 {
		size = fmt.Sprintf(` sz="%d"`, int(s.size*100))
	}

	return fmt.Sprintf(`<p:sld%s><p:cSld><p:spTree>%s%s%s%s</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:sld>`, spaces, noGroup,
		placeholder(2, "Title", `type="title"`, Box{}, `<a:bodyPr/>`, `<a:p><a:r><a:rPr lang="en-GB"`+size+`/><a:t>`+escaped(s.title)+`</a:t></a:r></a:p>`),
		s.shapes.String(), placeholder(3, "Slide number", `type="sldNum" sz="quarter" idx="10"`, Box{}, `<a:bodyPr/>`, slideNumber(number)))
}

func (s *Slide) notesXML() string {
	text := &strings.Builder{}
	for _, note := range s.notes {
		text.WriteString(`<a:p><a:r><a:rPr lang="en-GB"/><a:t>` + escaped(note) + `</a:t></a:r></a:p>`)
	}
	if len(s.notes) == 0 {
		text.WriteString(`<a:p/>`)
	}

	return fmt.Sprintf(`<p:notes%s><p:cSld><p:spTree>%s<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide"/><p:cNvSpPr><a:spLocks noGrp="1" noRot="1" noChangeAspect="1"/></p:cNvSpPr><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>%s</p:spTree></p:cSld><p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr></p:notes>`,
		spaces, noGroup, placeholder(3, "Notes", `type="body" idx="1"`, Box{}, `<a:bodyPr/>`, text.String()))
}
